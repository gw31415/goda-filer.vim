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
const ScriptVersion = 8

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
	p := &plugin{cancels: map[int]context.CancelFunc{}}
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
			return p.page(ctx, buf, st)
		},
		// render(buf, state) -> {root, lines}: the view again, as state
		// shows it (the directories open, the dot files).
		// root(buf) -> info: the root of buf as it is now (a save may have
		// moved it), without listing it.
		"root": func(ctx context.Context, _ sdk.Host, params []any) (any, error) {
			var buf int
			if err := sdk.DecodeArgs(params, &buf); err != nil {
				return nil, err
			}
			return p.s.RootInfo(buf)
		},
		"render": func(ctx context.Context, _ sdk.Host, params []any) (any, error) {
			var (
				buf int
				st  filer.State
			)
			if err := sdk.DecodeArgs(params, &buf, sdk.Optional(&st)); err != nil {
				return nil, err
			}
			return p.page(ctx, buf, st)
		},
		// expand(buf, id, depth, state, deep) -> {lines, hidden}: the lines
		// to insert under the line of id (with every directory in it open,
		// deep), and how many of its entries are dot files not shown.
		"expand": func(ctx context.Context, _ sdk.Host, params []any) (any, error) {
			var (
				buf, id, depth int
				st             filer.State
				deep           bool
			)
			if err := sdk.DecodeArgs(params, &buf, &id, &depth, sdk.Optional(&st), sdk.Optional(&deep)); err != nil {
				return nil, err
			}
			lines, err := p.s.Expand(ctx, buf, id, depth, st, deep)
			if err != nil {
				return nil, err
			}
			hidden, bad := p.s.HiddenIn(buf, id)
			return map[string]any{"lines": lines, "hidden": hidden, "bad": bad}, nil
		},
		"close": func(ctx context.Context, _ sdk.Host, params []any) (any, error) {
			var buf int
			if err := sdk.DecodeArgs(params, &buf); err != nil {
				return nil, err
			}
			p.s.Close(buf)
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
		// read(spec) -> {data, read_only, path}; write(spec, data): a file
		// of a backend with no local path, in a buffer. data is base64:
		// the bytes as they are, whatever their encoding.
		"read": func(ctx context.Context, _ sdk.Host, params []any) (any, error) {
			var spec string
			if err := sdk.DecodeArgs(params, &spec); err != nil {
				return nil, err
			}
			return p.s.Read(ctx, spec)
		},
		"write": func(ctx context.Context, _ sdk.Host, params []any) (any, error) {
			var spec, data string
			if err := sdk.DecodeArgs(params, &spec, &data); err != nil {
				return nil, err
			}
			b, err := base64.StdEncoding.DecodeString(data)
			if err != nil {
				return nil, fmt.Errorf("write: the data is not base64: %w", err)
			}
			return nil, p.s.Write(ctx, spec, b)
		},
	}
}

func (p *plugin) page(ctx context.Context, buf int, st filer.State) (any, error) {
	lines, err := p.s.Render(ctx, buf, st)
	if err != nil {
		return nil, err
	}
	root, err := p.s.RootInfo(buf)
	if err != nil {
		return nil, err
	}
	return map[string]any{"root": root, "lines": lines}, nil
}
