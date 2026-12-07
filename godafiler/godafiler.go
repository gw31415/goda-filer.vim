// Package godafiler is the goda.vim plugin "filer" of goda-filer.vim: the
// requests of the Lua side (lua/goda_filer) to the core (package filer).
package godafiler

import (
	"context"

	"github.com/Shougo/goda.vim/sdk"

	"github.com/gw31415/goda-filer.vim/backend"
	"github.com/gw31415/goda-filer.vim/filer"
)

// ScriptVersion goes with s:version in autoload/goda_filer/internal/goda.vim.
const ScriptVersion = 2

// Options of the plugin.
type Options struct {
	// Openers open the root specs, the first that takes a spec wins. Nil
	// for the openers of the registered plugins (backend.Openers).
	Openers []backend.Opener
	// Trash: the trash plugins. Nil for the registered ones
	// (backend.TrashPlugins); empty for none (deletes are for good).
	Trash []backend.TrashPlugin
}

type plugin struct {
	s *filer.Session
}

// Plugin is the plugin "filer".
func Plugin(opts Options) sdk.Plugin {
	openers := opts.Openers
	if openers == nil {
		openers = backend.Openers()
	}
	trash := opts.Trash
	if trash == nil {
		trash = backend.TrashPlugins()
	}
	return &plugin{s: filer.NewSession(filer.Options{Openers: openers, Trash: trash})}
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
		// expand(buf, id, depth, state) -> lines to insert under the line
		// of id.
		"expand": func(ctx context.Context, _ sdk.Host, params []any) (any, error) {
			var (
				buf, id, depth int
				st             filer.State
			)
			if err := sdk.DecodeArgs(params, &buf, &id, &depth, sdk.Optional(&st)); err != nil {
				return nil, err
			}
			return p.s.Expand(ctx, buf, id, depth, st)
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
		// plan([{buf, lines, visible}]) -> {id, ops, simple, bufs}
		"plan": func(ctx context.Context, _ sdk.Host, params []any) (any, error) {
			var edits []filer.Edit
			if err := sdk.DecodeArgs(params, &edits); err != nil {
				return nil, err
			}
			return p.s.Plan(ctx, edits)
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
		// read(spec) -> text; write(spec, text): a file of a backend with
		// no local path, in a buffer.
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
