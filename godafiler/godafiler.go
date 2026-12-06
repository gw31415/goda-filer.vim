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
const ScriptVersion = 1

// Options of the plugin.
type Options struct {
	// Openers open the root specs, the first that takes a spec wins: for
	// instance local.Opener(), then rclonefs.Opener().
	Openers []backend.Opener
}

type plugin struct {
	s *filer.Session
}

// Plugin is the plugin "filer".
func Plugin(opts Options) sdk.Plugin {
	return &plugin{s: filer.NewSession(filer.Options{Openers: opts.Openers, Trash: true})}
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

		// open(buf, spec, {hidden}) -> {root, lines}
		"open": func(ctx context.Context, _ sdk.Host, params []any) (any, error) {
			var (
				buf  int
				spec string
				o    openOpts
			)
			if err := sdk.DecodeArgs(params, &buf, &spec, sdk.Optional(&o)); err != nil {
				return nil, err
			}
			if _, err := p.s.Open(ctx, buf, spec, o.Hidden); err != nil {
				return nil, err
			}
			return p.page(ctx, buf)
		},
		// render(buf) -> {root, lines}: the view again, edits dropped.
		"render": func(ctx context.Context, _ sdk.Host, params []any) (any, error) {
			var buf int
			if err := sdk.DecodeArgs(params, &buf); err != nil {
				return nil, err
			}
			return p.page(ctx, buf)
		},
		// expand(buf, id, depth) -> lines to insert under the line of id.
		"expand": func(ctx context.Context, _ sdk.Host, params []any) (any, error) {
			var buf, id, depth int
			if err := sdk.DecodeArgs(params, &buf, &id, &depth); err != nil {
				return nil, err
			}
			return p.s.Expand(ctx, buf, id, depth)
		},
		// collapse(buf, id, ids): the lines of ids under id were removed.
		"collapse": func(ctx context.Context, _ sdk.Host, params []any) (any, error) {
			var (
				buf, id int
				ids     []int
			)
			if err := sdk.DecodeArgs(params, &buf, &id, &ids); err != nil {
				return nil, err
			}
			return nil, p.s.Collapse(buf, id, ids)
		},
		"close": func(ctx context.Context, _ sdk.Host, params []any) (any, error) {
			var buf int
			if err := sdk.DecodeArgs(params, &buf); err != nil {
				return nil, err
			}
			p.s.Close(buf)
			return nil, nil
		},
		"toggle_hidden": func(ctx context.Context, _ sdk.Host, params []any) (any, error) {
			var buf int
			if err := sdk.DecodeArgs(params, &buf); err != nil {
				return nil, err
			}
			return p.s.ToggleHidden(buf)
		},
		// entry(id) -> {id, spec, local_path, dir, name}
		"entry": func(ctx context.Context, _ sdk.Host, params []any) (any, error) {
			var id int
			if err := sdk.DecodeArgs(params, &id); err != nil {
				return nil, err
			}
			return p.s.Entry(id)
		},
		// plan([{buf, lines}]) -> {id, ops, simple, bufs}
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
		"set_trash": func(ctx context.Context, _ sdk.Host, params []any) (any, error) {
			var on bool
			if err := sdk.DecodeArgs(params, &on); err != nil {
				return nil, err
			}
			p.s.SetTrash(on)
			return nil, nil
		},
	}
}

func (p *plugin) page(ctx context.Context, buf int) (any, error) {
	lines, err := p.s.Render(ctx, buf)
	if err != nil {
		return nil, err
	}
	root, err := p.s.RootInfo(buf)
	if err != nil {
		return nil, err
	}
	return map[string]any{"root": root, "lines": lines}, nil
}
