// Package plugins is the plugin API of goda-filer.vim, the Go side.
//
// A plugin gives the filer one capability, and the configuration module
// (config/main.go) declares them in godafiler.Options:
//
//	Backends  backend.Opener by domain: opens the specs "domain:path" (plugins/local, plugins/rclonefs)
//	Trashes   Trash: takes a delete to a trash (plugins/trash)
//	Markers   Marker: marks the entries of a directory (plugins/git: Git status)
//
// The core of the filer has none of these capabilities itself. A spec always
// names its backend ("local:/home/me", "rclone:drive:photos"): there is no
// default backend. Trashes and markers are asked in the order they are
// listed. The built-in plugins are no different from the others. The
// Lua side has its own form (lua/goda_filer/plugin.lua): a plugin is a
// table of capabilities, found on 'runtimepath'.
package plugins

import (
	"context"

	"github.com/gw31415/goda-filer.vim/backend"
)

// Trash is a trash: Takes says, when the plan is made, whether p of b can
// go to it (and changes nothing); Trash moves it there.
type Trash interface {
	Takes(b backend.Backend, p string) bool
	Trash(ctx context.Context, b backend.Backend, p string) error
}

// Marker gives marks to the entries of dir of b, by name (a backend marks
// its own entries itself: backend.SelfMarker). An error or no mark is no
// mark: a marker must not stop the listing.
type Marker interface {
	Marks(ctx context.Context, b backend.Backend, dir string, names []string) (map[string]backend.Mark, error)
}

// Late makes m a marker that may take a while (it runs a command, say): a
// listing waits for it only briefly. When it is late, the listing shows the
// marks it gave last for the directory, and its new marks follow when it
// answers.
func Late(m Marker) Marker { return LateMarker{m} }

// LateMarker is a Marker made late by Late.
type LateMarker struct{ Marker }

// TrashFunc makes a Trash of two functions.
type TrashFunc struct {
	TakesFunc func(b backend.Backend, p string) bool
	TrashFunc func(ctx context.Context, b backend.Backend, p string) error
}

func (t TrashFunc) Takes(b backend.Backend, p string) bool { return t.TakesFunc(b, p) }
func (t TrashFunc) Trash(ctx context.Context, b backend.Backend, p string) error {
	return t.TrashFunc(ctx, b, p)
}

// MarkerFunc makes a Marker of a function.
type MarkerFunc func(ctx context.Context, b backend.Backend, dir string, names []string) (map[string]backend.Mark, error)

func (f MarkerFunc) Marks(ctx context.Context, b backend.Backend, dir string, names []string) (map[string]backend.Mark, error) {
	return f(ctx, b, dir, names)
}

// LocalPath is the path of p of b in the local file system, for a plugin
// that works on local files (backend.Localizer).
func LocalPath(b backend.Backend, p string) (string, bool) {
	l, ok := backend.As[backend.Localizer](b)
	if !ok {
		return "", false
	}
	return l.LocalPath(p)
}
