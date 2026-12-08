// Package godafiler is the goda.vim plugin "filer" of goda-filer.vim: the
// requests of the Lua side (lua/goda_filer) to the core (package filer).
package godafiler

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"

	"github.com/Shougo/goda.vim/sdk"

	"github.com/gw31415/goda-filer.vim/backend"
	"github.com/gw31415/goda-filer.vim/filer"
	"github.com/gw31415/goda-filer.vim/lsp"
	"github.com/gw31415/goda-filer.vim/plugins"
)

// ScriptVersion goes with s:version in autoload/goda_filer/internal/goda.vim.
const ScriptVersion = 4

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
	s    *filer.Session
	host atomic.Pointer[sdk.Host] // the editor, once it asked something
	lsp  *lsp.Server

	lspOnce sync.Once
	lspAddr map[string]any // where the server listens, for the Lua side
	lspErr  error
}

// Plugin is the plugin "filer".
func Plugin(opts Options) sdk.Plugin {
	p := &plugin{}
	p.s = filer.NewSession(filer.Options{
		Backends:    opts.Backends,
		Trashes:     opts.Trashes,
		Markers:     opts.Markers,
		MarksLater:  p.marksLater,
		Diagnostics: p.diagnostics,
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
			dir := filepath.Join(os.TempDir(), fmt.Sprintf("goda-filer-%d", os.Getuid()))
			sock := filepath.Join(dir, fmt.Sprintf("lsp-%d.sock", os.Getpid()))
			l, p.lspErr = lsp.Listen("unix:" + sock)
			p.lspAddr = map[string]any{"pipe": sock}
		}
		if p.lspErr != nil {
			p.lspAddr = nil
			return
		}
		go p.lsp.Serve(l)
	})
	return p.lspAddr, p.lspErr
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

func (*plugin) Name() string       { return "filer" }
func (*plugin) ScriptVersion() int { return ScriptVersion }

type openOpts struct {
	Hidden bool `json:"hidden"`
}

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

		// resolve(spec) -> the spec written the one way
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
		// entry(id) -> {id, spec, local_path, dir, name}
		"entry": func(ctx context.Context, _ sdk.Host, params []any) (any, error) {
			var id int
			if err := sdk.DecodeArgs(params, &id); err != nil {
				return nil, err
			}
			return p.s.Entry(id)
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
		// states([{buf, uri, lines, visible, labels}]) -> [{buf, states}]: what saving
		// does to each line ("new", "copy", "moved" or ""), for the colours.
		"states": func(ctx context.Context, _ sdk.Host, params []any) (any, error) {
			var edits []filer.Edit
			if err := sdk.DecodeArgs(params, &edits); err != nil {
				return nil, err
			}
			return p.s.States(edits), nil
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
		// apply(plan) -> {ok, ops (with status), left}
		"apply": func(ctx context.Context, _ sdk.Host, params []any) (any, error) {
			var id int
			if err := sdk.DecodeArgs(params, &id); err != nil {
				return nil, err
			}
			return p.s.Apply(context.WithoutCancel(ctx), id)
		},
		"discard": func(ctx context.Context, _ sdk.Host, params []any) (any, error) {
			var id int
			if err := sdk.DecodeArgs(params, &id); err != nil {
				return nil, err
			}
			p.s.Discard(id)
			return nil, nil
		},
		// lsp() -> {pipe} or {host, port}: where the language server of the
		// filer buffers listens (started at the first call).
		"lsp": func(context.Context, sdk.Host, []any) (any, error) {
			return p.listen()
		},
		// read(spec) -> {text, read_only}; write(spec, text): a file of a
		// backend with no local path, in a buffer.
		"read": func(ctx context.Context, _ sdk.Host, params []any) (any, error) {
			var spec string
			if err := sdk.DecodeArgs(params, &spec); err != nil {
				return nil, err
			}
			return p.s.Read(ctx, spec)
		},
		"write": func(ctx context.Context, _ sdk.Host, params []any) (any, error) {
			var spec, text string
			if err := sdk.DecodeArgs(params, &spec, &text); err != nil {
				return nil, err
			}
			return nil, p.s.Write(ctx, spec, text)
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
