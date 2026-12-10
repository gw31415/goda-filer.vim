// Package godafiler is the goda.vim plugin "filer" of goda-filer.vim: the
// requests of the Lua side (lua/goda_filer) to the core (package filer).
package godafiler

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"runtime"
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
const ScriptVersion = 7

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

// Plugin is the plugin "filer".
func Plugin(opts Options) sdk.Plugin {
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

// listen starts the language server, once: on a Unix socket of this
// process ({pipe}), or on TCP of the loopback on MS-Windows ({host, port}).
func (p *plugin) listen() (map[string]any, error) {
	p.lspOnce.Do(func() {
		var l net.Listener
		if runtime.GOOS == "windows" {
			l, p.lspErr = net.Listen("tcp", "127.0.0.1:0")
			if p.lspErr == nil {
				a := l.Addr().(*net.TCPAddr)
				p.lspAddr = map[string]any{"host": "127.0.0.1", "port": a.Port}
			}
		} else {
			var dir string
			if dir, p.lspErr = userdir.Make(); p.lspErr == nil {
				removeDeadSockets(dir)
				sock := filepath.Join(dir, fmt.Sprintf("lsp-%d.sock", os.Getpid()))
				l, p.lspErr = lsp.Listen("unix:" + sock)
				p.lspAddr = map[string]any{"pipe": sock}
			}
		}
		if p.lspErr != nil {
			p.lspAddr = nil
			return
		}
		go p.lsp.Serve(l)
	})
	return p.lspAddr, p.lspErr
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
			return map[string]any{"lines": lines, "hidden": p.s.HiddenIn(buf, id)}, nil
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
		// lsp(buf, uri) -> {pipe} or {host, port}: where the language
		// server of the filer buffers listens (started at the first call),
		// for buf, whose document the server knows by uri (its new lines
		// are completed by it). buf and uri may be left out.
		"lsp": func(_ context.Context, _ sdk.Host, params []any) (any, error) {
			var (
				buf int
				uri string
			)
			if err := sdk.DecodeArgs(params, sdk.Optional(&buf), sdk.Optional(&uri)); err != nil {
				return nil, err
			}
			if buf > 0 && uri != "" {
				p.s.SetDoc(buf, lsp.Key(uri))
			}
			return p.listen()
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
