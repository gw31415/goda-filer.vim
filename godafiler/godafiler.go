// Package godafiler is the goda.vim plugin "filer" of goda-filer.vim: the
// requests of the Lua side (lua/goda_filer) to the core (package filer).
package godafiler

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Shougo/goda.vim/sdk"

	"github.com/gw31415/goda-filer.vim/backend"
	"github.com/gw31415/goda-filer.vim/internal/filer"
	"github.com/gw31415/goda-filer.vim/internal/lsp"
	"github.com/gw31415/goda-filer.vim/internal/userdir"
	"github.com/gw31415/goda-filer.vim/plugins"
)

// ScriptVersion goes with s:version in autoload/goda_filer/internal/goda.vim.
const ScriptVersion = 11

// Options of the plugin: the Go plugins, declared by the configuration
// module (config/main.go).
type Options struct {
	// Backends open the specs "domain:path", by domain ("local", "rclone").
	Backends map[string]backend.Opener
	// Trashes: a delete goes to the first that takes it, else it is for good.
	Trashes []plugins.Trash
	// Markers mark the entries (after the backends' own marks); for an
	// entry two mark, the first wins.
	Markers []plugins.Marker
}

type plugin struct {
	s *filer.Session

	mu      sync.Mutex
	cancels map[int]context.CancelFunc // the plans being applied
	loads   map[int]*load              // the last listing asked for each buffer
	host    atomic.Pointer[sdk.Host]   // the editor, once it asked something
	lsp     *lsp.Server

	lspOnce sync.Once
	lspAddr map[string]any // where the server listens, for the Lua side
	lspErr  error
}

// Plugin is the plugin "filer". When the binary is started as
// "<binary> goda-filer-lsp ADDR" (LSPCommand), it is the stdio of a language
// client, relayed to the language server at ADDR, and it exits there: for
// the clients that start their server as a command.
func Plugin(opts Options) sdk.Plugin {
	if len(os.Args) >= 2 && os.Args[1] == LSPCommand {
		os.Exit(relayLSP(os.Args[2:]))
	}
	p := &plugin{cancels: map[int]context.CancelFunc{}, loads: map[int]*load{}}
	p.s = filer.NewSession(filer.Options{
		Backends:    opts.Backends,
		Trashes:     opts.Trashes,
		Markers:     opts.Markers,
		MarksLater:  p.marksLater,
		Diagnostics: p.diagnostics,
		Progress:    p.progress,
	})
	p.lsp = lsp.New("goda-filer", p.s)
	return p
}

// diagnostics sends the problems of the buffers to the LSP clients.
func (p *plugin) diagnostics(bufs []filer.BufProblems) {
	for _, b := range bufs {
		ds := make([]lsp.Diagnostic, 0, len(b.Problems))
		for _, pr := range b.Problems {
			d := lsp.Diagnostic{
				Range:    lsp.RangeOf(pr.Line, pr.Col, pr.EndCol),
				Severity: pr.Severity,
				Code:     pr.Code,
				Source:   "goda-filer",
				Message:  pr.Message,
			}
			for _, rel := range pr.Related {
				d.RelatedInformation = append(d.RelatedInformation, lsp.RelatedInformation{
					Location: lsp.Location{URI: rel.URI, Range: lsp.RangeOf(rel.Line, rel.Col, rel.EndCol)},
					Message:  rel.Message,
				})
			}
			ds = append(ds, d)
		}
		p.lsp.Publish(b.URI, ds)
	}
}

// LSPCommand is the first argument of the binary that makes it the relay
// of a language client to the server (Plugin).
const LSPCommand = "goda-filer-lsp"

// listen starts the language server, once: on a Unix socket ({pipe}), or
// on TCP of the loopback on MS-Windows ({host, port}). cmd is the command
// that relays a client's stdio to it. The socket is named by owner, the
// process of the editor (this process when 0), so that it stays where it
// is when the editor starts this process again: the relays of the clients
// find it there.
func (p *plugin) listen(owner int) (map[string]any, error) {
	p.lspOnce.Do(func() {
		var (
			l    net.Listener
			addr string
		)
		if runtime.GOOS == "windows" {
			l, p.lspErr = net.Listen("tcp", "127.0.0.1:0")
			if p.lspErr == nil {
				a := l.Addr().(*net.TCPAddr)
				p.lspAddr = map[string]any{"host": "127.0.0.1", "port": a.Port}
				addr = "tcp:" + a.String()
			}
		} else {
			var dir string
			if dir, p.lspErr = userdir.Make(); p.lspErr == nil {
				removeDeadSockets(dir)
				name := fmt.Sprintf("lsp-%d.sock", os.Getpid())
				if owner > 0 {
					name = fmt.Sprintf("lsp-e%d.sock", owner)
				}
				sock := filepath.Join(dir, name)
				l, p.lspErr = listenRetry("unix:" + sock)
				p.lspAddr = map[string]any{"pipe": sock}
				addr = "unix:" + sock
			}
		}
		if p.lspErr != nil {
			p.lspAddr = nil
			return
		}
		if exe, err := os.Executable(); err == nil {
			p.lspAddr["cmd"] = []string{exe, LSPCommand, addr}
		}
		go p.lsp.Serve(l)
	})
	return p.lspAddr, p.lspErr
}

// listenRetry is lsp.Listen, tried again for a while when a server
// listens there: the process of the editor before this one, ending.
func listenRetry(addr string) (net.Listener, error) {
	deadline := time.Now().Add(3 * time.Second)
	for {
		l, err := lsp.Listen(addr)
		if err == nil || time.Now().After(deadline) {
			return l, err
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// relayLSP relays stdin and stdout to the language server at args[0]
// (unix:PATH or tcp:HOST:PORT), tried for a while when nobody listens
// there yet (the editor starting this process again), and returns the
// exit code: 0 when either side ends.
func relayLSP(args []string) int {
	if len(args) != 1 {
		fmt.Fprintf(os.Stderr, "usage: %s %s unix:PATH|tcp:HOST:PORT\n", os.Args[0], LSPCommand)
		return 2
	}
	network, addr, ok := strings.Cut(args[0], ":")
	if !ok || network != "unix" && network != "tcp" {
		fmt.Fprintf(os.Stderr, "%s: %q: write it as unix:PATH or tcp:HOST:PORT\n", LSPCommand, args[0])
		return 2
	}
	var (
		c   net.Conn
		err error
	)
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(200 * time.Millisecond) {
		if c, err = net.Dial(network, addr); err == nil || time.Now().After(deadline) {
			break
		}
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "%s: %v\n", LSPCommand, err)
		return 1
	}
	defer c.Close()
	done := make(chan struct{}, 2)
	go func() { io.Copy(c, os.Stdin); done <- struct{}{} }()
	go func() { io.Copy(os.Stdout, c); done <- struct{}{} }()
	<-done
	return 0
}

// removeDeadSockets removes the sockets of the language servers of
// processes that ended without closing them (killed): nobody answers there.
func removeDeadSockets(dir string) {
	socks, _ := filepath.Glob(filepath.Join(dir, "lsp-*.sock"))
	for _, s := range socks {
		c, err := net.DialTimeout("unix", s, 200*time.Millisecond)
		if err == nil {
			c.Close()
			continue
		}
		_ = os.Remove(s)
	}
}

// marksLater sends the editor the marks of a late marker (plugins.Late),
// which it puts on the lines of those entries.
func (p *plugin) marksLater(updates []filer.MarkUpdate) {
	h := p.host.Load()
	if h == nil {
		return
	}
	v, err := sdk.Generic(updates)
	if err != nil {
		return
	}
	_ = (*h).Notify(context.Background(), "goda_filer#internal#goda#marks", v)
}

// notify calls the Vim function fn with v, once the editor asked
// something.
func (p *plugin) notify(fn string, v ...any) {
	h := p.host.Load()
	if h == nil {
		return
	}
	args := make([]any, len(v))
	for i, x := range v {
		g, err := sdk.Generic(x)
		if err != nil {
			return
		}
		args[i] = g
	}
	_ = (*h).Notify(context.Background(), fn, args...)
}

// progress tells the editor how far the plan being applied is.
func (p *plugin) progress(plan, done, total int, op *filer.Op) {
	p.notify("goda_filer#internal#goda#progress", plan, done, total, op)
}

func (*plugin) Name() string       { return "filer" }
func (*plugin) ScriptVersion() int { return ScriptVersion }

func (p *plugin) Handlers() map[string]sdk.Handler {
	hs := p.handlers()
	for name, h := range hs {
		// Typed results (with json tags) into the generic form.
		hs[name] = func(ctx context.Context, host sdk.Host, params []any) (any, error) {
			if p.host.Load() == nil {
				p.host.Store(&host)
			}
			v, err := h(ctx, host, params)
			if err != nil || v == nil {
				return nil, err
			}
			return sdk.Generic(v)
		}
	}
	return hs
}

func (p *plugin) handlers() map[string]sdk.Handler {
	return map[string]sdk.Handler{
		// The configuration is fine: nothing to check.
		"status": func(context.Context, sdk.Host, []any) (any, error) { return "", nil },

		// resolve(spec) -> {spec, dir, local_path}: the spec written the
		// one way, and what it names
		"resolve": func(ctx context.Context, _ sdk.Host, params []any) (any, error) {
			var spec string
			if err := sdk.DecodeArgs(params, &spec); err != nil {
				return nil, err
			}
			return p.s.Resolve(ctx, spec)
		},
		// open(buf, spec, state) -> {root, lines}
		"open": func(ctx context.Context, _ sdk.Host, params []any) (any, error) {
			var (
				buf  int
				spec string
				st   filer.State
			)
			if err := sdk.DecodeArgs(params, &buf, &spec, sdk.Optional(&st)); err != nil {
				return nil, err
			}
			if _, err := p.s.Open(ctx, buf, spec); err != nil {
				return nil, err
			}
			return p.page(ctx, buf, st, false)
		},
		// adopt(buf, via): the entry via made the host of the root that buf
		// shows, when it holds it (Session.Adopt), in the background: it
		// may open roots. Not a listing of buf, so no listing cancels it.
		// Adopted, the root (with its new parent) is sent by adopted().
		"adopt": func(ctx context.Context, _ sdk.Host, params []any) (any, error) {
			var (
				buf int
				via string
			)
			if err := sdk.DecodeArgs(params, &buf, &via); err != nil {
				return nil, err
			}
			go func() {
				ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), adoptTimeout)
				defer cancel()
				if !p.s.Adopt(ctx, buf, via) {
					return
				}
				if root, err := p.s.RootInfo(buf); err == nil {
					p.notify("goda_filer#internal#goda#adopted", buf, root)
				}
			}()
			return nil, nil
		},
		// root(buf) -> info: the root of buf as it is now (a save may have
		// moved it), without listing it.
		"root": func(ctx context.Context, _ sdk.Host, params []any) (any, error) {
			var buf int
			if err := sdk.DecodeArgs(params, &buf); err != nil {
				return nil, err
			}
			return p.s.RootInfo(buf)
		},
		// render(buf, state) -> {root, lines}: the view again, as state
		// shows it (the directories open, the dot files).
		"render": func(ctx context.Context, _ sdk.Host, params []any) (any, error) {
			var (
				buf   int
				st    filer.State
				fresh bool
			)
			if err := sdk.DecodeArgs(params, &buf, sdk.Optional(&st), sdk.Optional(&fresh)); err != nil {
				return nil, err
			}
			return p.page(ctx, buf, st, fresh)
		},
		// expand(buf, id, depth, state, deep) -> {lines, hidden, bad}: the
		// lines to insert under the line of id (with every directory in it
		// open, deep), how many of its entries are dot files not shown, and
		// how many are not shown for their names (bad).
		"expand": func(ctx context.Context, _ sdk.Host, params []any) (any, error) {
			var (
				buf, id, depth int
				st             filer.State
				deep           bool
			)
			if err := sdk.DecodeArgs(params, &buf, &id, &depth, sdk.Optional(&st), sdk.Optional(&deep)); err != nil {
				return nil, err
			}
			return p.listNow(ctx, buf, "expand", listReq{ID: id, Depth: depth, State: st, Deep: deep}, nil)
		},
		// list(seq, buf, kind, req) -> {done, result, error} or {pending}:
		// a listing in the background (see listAsync).
		"list": func(ctx context.Context, _ sdk.Host, params []any) (any, error) {
			var (
				seq, buf int
				kind     string
				r        listReq
			)
			if err := sdk.DecodeArgs(params, &seq, &buf, &kind, &r); err != nil {
				return nil, err
			}
			return p.listAsync(ctx, seq, buf, kind, r), nil
		},
		"close": func(ctx context.Context, _ sdk.Host, params []any) (any, error) {
			var buf int
			if err := sdk.DecodeArgs(params, &buf); err != nil {
				return nil, err
			}
			p.close(buf)
			return nil, nil
		},
		// entry(id) -> filer.EntryInfo
		"entry": func(ctx context.Context, _ sdk.Host, params []any) (any, error) {
			var id int
			if err := sdk.DecodeArgs(params, &id); err != nil {
				return nil, err
			}
			return p.s.Entry(id)
		},
		// entries([id]) -> [filer.EntryInfo] (an entry gone is left out)
		"entries": func(ctx context.Context, _ sdk.Host, params []any) (any, error) {
			var ids []int
			if err := sdk.DecodeArgs(params, &ids); err != nil {
				return nil, err
			}
			return p.s.Entries(ids), nil
		},
		// plan([{buf, uri, lines, visible, labels}]) -> {id, ops, simple, bufs}, or
		// {problems, message} when the edits cannot be saved
		"plan": func(ctx context.Context, _ sdk.Host, params []any) (any, error) {
			var edits []filer.Edit
			if err := sdk.DecodeArgs(params, &edits); err != nil {
				return nil, err
			}
			plan, err := p.s.Plan(ctx, edits)
			var pe *filer.ProblemsError
			if errors.As(err, &pe) {
				// Not an error of the call: the edits have problems.
				return map[string]any{"problems": pe.Problems, "message": pe.Error()}, nil
			}
			return plan, err
		},
		// check([{buf, uri, lines, visible, labels}]) -> {states, problems}:
		// the states, for the colours, and the problems that keep the edits
		// from being saved (Diagnostic shaped, 0-based lines), which the
		// language server sends too.
		"check": func(ctx context.Context, _ sdk.Host, params []any) (any, error) {
			var edits []filer.Edit
			if err := sdk.DecodeArgs(params, &edits); err != nil {
				return nil, err
			}
			return p.s.Check(edits), nil
		},
		// apply(plan): applies the plan in the background, and answers at
		// once. The editor is told how far it is
		// (goda_filer#internal#goda#progress(plan, done, total, op)), and
		// what it did when it is done
		// (goda_filer#internal#goda#applied(plan, {ok, ops, left}, error)).
		"apply": func(ctx context.Context, _ sdk.Host, params []any) (any, error) {
			var id int
			if err := sdk.DecodeArgs(params, &id); err != nil {
				return nil, err
			}
			actx, cancel := context.WithCancel(context.WithoutCancel(ctx))
			p.mu.Lock()
			p.cancels[id] = cancel
			p.mu.Unlock()
			go func() {
				res, err := p.s.Apply(actx, id)
				p.mu.Lock()
				delete(p.cancels, id)
				p.mu.Unlock()
				cancel()
				msg := ""
				if err != nil {
					msg = err.Error()
				}
				p.notify("goda_filer#internal#goda#applied", id, res, msg)
			}()
			return nil, nil
		},
		// cancel(plan): stops the plan being applied, before its next op.
		"cancel": func(ctx context.Context, _ sdk.Host, params []any) (any, error) {
			var id int
			if err := sdk.DecodeArgs(params, &id); err != nil {
				return nil, err
			}
			p.mu.Lock()
			if c := p.cancels[id]; c != nil {
				c()
			}
			p.mu.Unlock()
			return nil, nil
		},
		"discard": func(ctx context.Context, _ sdk.Host, params []any) (any, error) {
			var id int
			if err := sdk.DecodeArgs(params, &id); err != nil {
				return nil, err
			}
			p.s.Discard(id)
			return nil, nil
		},
		// lsp(buf, uri, owner) -> {pipe, cmd} or {host, port, cmd}: where
		// the language server of the filer buffers listens (started at the
		// first call), for buf, whose document the server knows by uri (its
		// new lines are completed by it). cmd relays a client's stdio to it.
		// owner is the process of the editor, which names the socket (see
		// listen). All may be left out.
		"lsp": func(_ context.Context, _ sdk.Host, params []any) (any, error) {
			var (
				buf, owner int
				uri        string
			)
			if err := sdk.DecodeArgs(params, sdk.Optional(&buf), sdk.Optional(&uri), sdk.Optional(&owner)); err != nil {
				return nil, err
			}
			if buf > 0 && uri != "" {
				p.s.SetDoc(buf, lsp.Key(uri))
			}
			return p.listen(owner)
		},
		// read(spec) -> {data, read_only, path, id, key}; write(spec,
		// data, id, name, anew) -> {id, key, name}: a file of a backend
		// with no local path, in a buffer. data is base64: the bytes as
		// they are, whatever their encoding. id (from read, or the write
		// before; may be left out) is the ID of the entry the buffer
		// holds: the write is refused when the file at spec is not that
		// entry (filer.ErrChanged). name is the entry's name (the last
		// element of path), and anew (:write!) makes the file again
		// where it is gone, when spec ends with that name (WriteOpts).
		"read": func(ctx context.Context, _ sdk.Host, params []any) (any, error) {
			var spec, key, id string
			if err := sdk.DecodeArgs(params, &spec, sdk.Optional(&key), sdk.Optional(&id)); err != nil {
				return nil, err
			}
			return p.s.ReadEntry(ctx, spec, key, id)
		},
		"write": func(ctx context.Context, _ sdk.Host, params []any) (any, error) {
			var (
				spec, data string
				o          filer.WriteOpts
			)
			if err := sdk.DecodeArgs(params, &spec, &data, sdk.Optional(&o.ID), sdk.Optional(&o.Name), sdk.Optional(&o.Anew), sdk.Optional(&o.ExpectedKey)); err != nil {
				return nil, err
			}
			b, err := base64.StdEncoding.DecodeString(data)
			if err != nil {
				return nil, fmt.Errorf("write: the data is not base64: %w", err)
			}
			return p.s.Write(ctx, spec, b, o)
		},
	}
}

func (p *plugin) page(ctx context.Context, buf int, st filer.State, fresh bool) (any, error) {
	return p.listNow(ctx, buf, "render", listReq{State: st, Fresh: fresh}, nil)
}

// adoptTimeout: how long an adopt may open roots (a remote that hangs).
const adoptTimeout = 2 * time.Minute

// listReq is what a listing in the background (list) reads: kind "open"
// (Spec in the buffer, as State shows it), "render" (the buffer again) or
// "expand" (the directory ID at Depth, every directory in it with Deep).
// Wait: how long, in milliseconds, the request waits for it before it
// answers that it is pending. Parts: once pending, the lines of the
// directory are sent as they come (see parts). Via (open): an entry that
// holds the root opened, made its host (Session.Adopt).
type listReq struct {
	Wait  int         `json:"wait"`
	Parts bool        `json:"parts"`
	Kept  bool        `json:"kept"`
	Fresh bool        `json:"fresh"`
	Spec  string      `json:"spec"`
	Via   string      `json:"via"`
	State filer.State `json:"state"`
	ID    int         `json:"id"`
	Depth int         `json:"depth"`
	Deep  bool        `json:"deep"`
}

// load is a listing of a buffer at work, or a close waiting for one. The
// listings of a buffer run one after the other: a new one cancels the one
// before and waits for it to end (the view of the buffer is that of the
// last).
type load struct {
	cancel context.CancelFunc
	done   chan struct{}

	mu       sync.Mutex
	finished bool
	async    bool // answered pending: the result goes by listed
	res      any
	err      error
}

// listAsync lists for buf in the background, after the listing of buf
// before it (cancelled). Done within r.Wait, the answer is the result
// ({done, result, error}); else {pending}, and once done the editor is
// told by goda_filer#internal#goda#listed(seq, result, error), unless
// another listing of buf (or a close) was asked meanwhile.
func (p *plugin) listAsync(ctx context.Context, seq, buf int, kind string, r listReq) map[string]any {
	lctx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	l := &load{cancel: cancel, done: make(chan struct{})}
	p.mu.Lock()
	prev := p.loads[buf]
	p.loads[buf] = l
	p.mu.Unlock()
	if prev != nil {
		prev.cancel()
	}
	var ps *parts
	if r.Parts {
		ps = &parts{p: p, seq: seq, buf: buf, l: l}
	}
	go func() {
		if prev != nil {
			<-prev.done
		}
		res, err := p.listNow(lctx, buf, kind, r, ps)
		cancel()
		ps.stop()
		l.mu.Lock()
		l.finished, l.res, l.err = true, res, err
		async := l.async
		l.mu.Unlock()
		close(l.done)
		p.mu.Lock()
		last := p.loads[buf] == l
		if last {
			delete(p.loads, buf)
		}
		p.mu.Unlock()
		if async && last {
			p.notify("goda_filer#internal#goda#listed", seq, res, errText(err))
		}
	}()
	t := time.NewTimer(time.Duration(max(0, r.Wait)) * time.Millisecond)
	defer t.Stop()
	select {
	case <-l.done:
	case <-t.C:
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.finished {
		return map[string]any{"done": true, "result": l.res, "error": errText(l.err)}
	}
	l.async = true
	return map[string]any{"pending": true}
}

// partEvery is how often the parts of a listing are sent, at most: the
// lines that came meanwhile go together.
const partEvery = 100 * time.Millisecond

// parts sends the lines of a listing pending as they come, by
// goda_filer#internal#goda#listed_part(seq, {lines, ordered, root}): those that
// came in partEvery together, none before the request answered that the
// listing is pending (a quick one has none), none after it is done (its
// result is sent after the last part), and none once another listing of
// the buffer was asked. The lines of a part are sorted, with a key
// (sort: the name in lower case) by which the Lua side puts them in place
// as backend.Sort orders them. root: the root of the buffer (RootInfo),
// once a listing of kind "open" has opened it, in the first part sent
// after (one with no lines if none came), so that the editor knows it
// (read-only or not) before the whole.
type parts struct {
	p   *plugin
	seq int
	buf int
	l   *load

	send    sync.Mutex // held while a part is sent
	mu      sync.Mutex
	lines   []map[string]any
	ordered bool
	timer   *time.Timer
	stopped bool
	root    map[string]any // to send
}

// setRoot sends root with the next part.
func (ps *parts) setRoot(root map[string]any) {
	ps.mu.Lock()
	defer ps.mu.Unlock()
	if ps.stopped {
		return
	}
	ps.root = root
	if ps.timer == nil {
		ps.timer = time.AfterFunc(partEvery, ps.flush)
	}
}

func (ps *parts) add(lines []filer.Line, ordered bool) {
	ps.mu.Lock()
	defer ps.mu.Unlock()
	if ps.stopped {
		return
	}
	ps.ordered = ordered
	for _, l := range lines {
		g, err := sdk.Generic(l)
		m, ok := g.(map[string]any)
		if err != nil || !ok {
			continue
		}
		m["sort"] = strings.ToLower(l.Name)
		ps.lines = append(ps.lines, m)
	}
	if ps.timer == nil {
		ps.timer = time.AfterFunc(partEvery, ps.flush)
	}
}

// flush sends the lines that came, once the listing is pending.
func (ps *parts) flush() {
	ps.send.Lock()
	defer ps.send.Unlock()
	ps.mu.Lock()
	ps.timer = nil
	if ps.stopped || len(ps.lines) == 0 && ps.root == nil {
		ps.mu.Unlock()
		return
	}
	ps.l.mu.Lock()
	async := ps.l.async
	ps.l.mu.Unlock()
	if !async {
		ps.timer = time.AfterFunc(partEvery, ps.flush)
		ps.mu.Unlock()
		return
	}
	lines, ordered, root := ps.lines, ps.ordered, ps.root
	ps.lines, ps.root = nil, nil
	ps.mu.Unlock()
	if !ordered {
		sort.SliceStable(lines, func(i, j int) bool { return partBefore(lines[i], lines[j]) })
	}
	ps.p.mu.Lock()
	last := ps.p.loads[ps.buf] == ps.l
	ps.p.mu.Unlock()
	if last {
		if lines == nil {
			lines = []map[string]any{}
		}
		part := map[string]any{"lines": lines, "ordered": ordered}
		if root != nil {
			part["root"] = root
		}
		ps.p.notify("goda_filer#internal#goda#listed_part", ps.seq, part)
	}
}

// partBefore: a before b as backend.Sort orders them.
func partBefore(a, b map[string]any) bool {
	dir := func(m map[string]any) bool { return m["type"] == "dir" || m["linkdir"] == true }
	if da, db := dir(a), dir(b); da != db {
		return da
	}
	ka, kb := a["sort"].(string), b["sort"].(string)
	if ka != kb {
		return ka < kb
	}
	return a["name"].(string) < b["name"].(string)
}

// stop sends no more parts (a nil ps does nothing); it returns once a part
// being sent is.
func (ps *parts) stop() {
	if ps == nil {
		return
	}
	ps.send.Lock()
	defer ps.send.Unlock()
	ps.mu.Lock()
	defer ps.mu.Unlock()
	ps.stopped = true
	ps.root = nil
	if ps.timer != nil {
		ps.timer.Stop()
		ps.timer = nil
	}
	ps.lines = nil
}

func errText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

// listNow does the listing r of kind for buf, its parts to ps (when not
// nil).
func (p *plugin) listNow(ctx context.Context, buf int, kind string, r listReq, ps *parts) (any, error) {
	complete := []map[string]string{}
	hiddenBadges := []filer.Line{}
	o := filer.ListOpts{Kept: r.Kept, Fresh: r.Fresh, Complete: func(key, path string) {
		complete = append(complete, map[string]string{"key": key, "path": path})
	}, HiddenBadges: func(line filer.Line) { hiddenBadges = append(hiddenBadges, line) }}
	if ps != nil {
		o.Part = ps.add
	}
	switch kind {
	case "open":
		if _, err := p.s.Open(ctx, buf, r.Spec); err != nil {
			return nil, err
		}
		if r.Via != "" {
			p.s.Adopt(ctx, buf, r.Via)
		}
		if ps != nil {
			if root, err := p.s.RootInfo(buf); err == nil {
				ps.setRoot(root)
			}
		}
		fallthrough
	case "render":
		lines, kept, err := p.s.RenderWith(ctx, buf, r.State, o)
		if err != nil {
			return nil, err
		}
		root, err := p.s.RootInfo(buf)
		if err != nil {
			return nil, err
		}
		return map[string]any{"root": root, "lines": lines, "kept": kept, "complete": complete, "hidden_badges": hiddenBadges}, nil
	case "expand":
		lines, kept, err := p.s.ExpandWith(ctx, buf, r.ID, r.Depth, r.State, r.Deep, o)
		if err != nil {
			return nil, err
		}
		hidden, bad := p.s.HiddenIn(buf, r.ID)
		return map[string]any{"lines": lines, "hidden": hidden, "bad": bad, "kept": kept, "complete": complete, "hidden_badges": hiddenBadges}, nil
	}
	return nil, fmt.Errorf("list: no kind %q (open, render, expand)", kind)
}

// close forgets the view of buf: now, or once the listing of buf at work
// (cancelled) is over.
func (p *plugin) close(buf int) {
	p.mu.Lock()
	prev := p.loads[buf]
	if prev == nil {
		p.mu.Unlock()
		p.s.Close(buf)
		return
	}
	c := &load{cancel: func() {}, done: make(chan struct{})}
	p.loads[buf] = c
	p.mu.Unlock()
	prev.cancel()
	go func() {
		<-prev.done
		p.s.Close(buf)
		close(c.done)
		p.mu.Lock()
		if p.loads[buf] == c {
			delete(p.loads, buf)
		}
		p.mu.Unlock()
	}()
}
