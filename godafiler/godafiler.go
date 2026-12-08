// Package godafiler is the goda.vim plugin "filer" of goda-filer.vim: the
// requests of the Lua side (lua/goda_filer) to the core (package filer).
package godafiler

import (
	"context"
	"errors"
	"sync/atomic"

	"github.com/Shougo/goda.vim/sdk"

	"github.com/gw31415/goda-filer.vim/backend"
	"github.com/gw31415/goda-filer.vim/filer"
	"github.com/gw31415/goda-filer.vim/plugins"
)

// ScriptVersion goes with s:version in autoload/goda_filer/internal/goda.vim.
const ScriptVersion = 3

// Options of the plugin: the Go plugins, declared by the configuration
// module (config/main.go).
type Options struct {
	// Backends open the specs "domain:path", by domain ("local", "rclone").
	Backends map[string]backend.Opener
	// Trashes: a delete goes to the first that takes it, else it is for good.
	Trashes []plugins.Trash
	// Markers mark the entries; for an entry two mark, the first wins.
	Markers []plugins.Marker
	// Reporters are told the problems that keep the edits from being
	// saved, by buffer (an LSP server, say).
	Reporters []plugins.Reporter
}

type plugin struct {
	s    *filer.Session
	host atomic.Pointer[sdk.Host] // the editor, once it asked something
}

// Plugin is the plugin "filer".
func Plugin(opts Options) sdk.Plugin {
	p := &plugin{}
	p.s = filer.NewSession(filer.Options{
		Backends:   opts.Backends,
		Trashes:    opts.Trashes,
		Markers:    opts.Markers,
		Reporters:  opts.Reporters,
		MarksLater: p.marksLater,
	})
	return p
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
		// expand(buf, id, depth, state) -> {lines, hidden}: the lines to
		// insert under the line of id, and how many of its entries are dot
		// files not shown.
		"expand": func(ctx context.Context, _ sdk.Host, params []any) (any, error) {
			var (
				buf, id, depth int
				st             filer.State
			)
			if err := sdk.DecodeArgs(params, &buf, &id, &depth, sdk.Optional(&st)); err != nil {
				return nil, err
			}
			lines, err := p.s.Expand(ctx, buf, id, depth, st)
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
		// plan([{buf, lines, visible}]) -> {id, ops, simple, bufs}, or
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
		// states([{buf, lines, visible}]) -> [{buf, states}]: what saving
		// does to each line ("new", "copy", "moved" or ""), for the colours.
		"states": func(ctx context.Context, _ sdk.Host, params []any) (any, error) {
			var edits []filer.Edit
			if err := sdk.DecodeArgs(params, &edits); err != nil {
				return nil, err
			}
			return p.s.States(edits), nil
		},
		// check([{buf, lines, visible}]) -> {states, problems}: the states,
		// and the problems that keep the edits from being saved (Diagnostic
		// shaped, 0-based lines), for the colours and the diagnostics.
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
		// long_label(id) -> {text, filetype, line}: the whole label of an
		// entry, to edit in a buffer; line_label(id, text) -> the label
		// of its line for that whole (backend.LongLabeler).
		"long_label": func(ctx context.Context, _ sdk.Host, params []any) (any, error) {
			var id int
			if err := sdk.DecodeArgs(params, &id); err != nil {
				return nil, err
			}
			return p.s.LongLabel(ctx, id)
		},
		"line_label": func(ctx context.Context, _ sdk.Host, params []any) (any, error) {
			var id int
			var text string
			if err := sdk.DecodeArgs(params, &id, &text); err != nil {
				return nil, err
			}
			return p.s.LineLabel(id, text)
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
