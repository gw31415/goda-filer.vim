// Package plugins is the plugin API of goda-filer.vim, the Go side.
//
// A plugin gives the filer one capability, and the configuration module
// (config/main.go) registers it, in its main before host.Main:
//
//	RegisterBackend(name, opener)  opens the specs "name:path" (plugins/local, plugins/rclonefs)
//	RegisterTrash(trash)           takes a delete to a trash (plugins/trash)
//	RegisterMarker(marker)         marks the entries of a directory (plugins/git: Git status)
//
// The core of the filer has none of these capabilities itself. A spec always
// names its backend ("local:/home/me", "rclone:drive:photos"): there is no
// default backend. Trashes and markers are asked in the order they were
// registered. The built-in plugins are no different from the others. The
// Lua side has its own form (lua/goda_filer/plugins.lua): a plugin is a
// table of capabilities, found on 'runtimepath'.
package plugins

import (
	"context"
	"fmt"
	"regexp"
	"sync"

	"github.com/gw31415/goda-filer.vim/backend"
)

// Trash is a trash: Takes says, when the plan is made, whether p of b can
// go to it (and changes nothing); Trash moves it there.
type Trash interface {
	Takes(b backend.Backend, p string) bool
	Trash(ctx context.Context, b backend.Backend, p string) error
}

// Mark is a decoration of an entry, shown after its name: its Git status.
type Mark struct {
	Text  string `json:"text"`  // a short text ("M", "?")
	Group string `json:"group"` // a highlight group
}

// Marker gives marks to the entries of dir of b, by name. An error or no
// mark is no mark: a marker must not stop the listing.
type Marker interface {
	Marks(ctx context.Context, b backend.Backend, dir string, names []string) (map[string]Mark, error)
}

// Backend is a registered backend: the specs "Name:path" go to Opener.
type Backend struct {
	Name   string
	Opener backend.Opener
}

// Registry is what is registered, in order.
type Registry struct {
	Backends []Backend
	Trashes  []Trash
	Markers  []Marker
}

// Backend returns the backend registered as name.
func (r Registry) Backend(name string) (backend.Opener, bool) {
	for _, b := range r.Backends {
		if b.Name == name {
			return b.Opener, true
		}
	}
	return nil, false
}

var (
	mu       sync.Mutex
	registry Registry
	nameRe   = regexp.MustCompile(`^[a-z][a-z0-9_-]*$`)
)

// RegisterBackend registers the opener of the specs "name:path". The name is
// lower case letters, digits, "-" and "_", from a letter. It panics on a bad
// or a taken name: mistakes of the configuration.
func RegisterBackend(name string, o backend.Opener) {
	mu.Lock()
	defer mu.Unlock()
	if !nameRe.MatchString(name) || o == nil {
		panic(fmt.Sprintf("goda-filer: bad backend %q", name))
	}
	if _, dup := registry.Backend(name); dup {
		panic(fmt.Sprintf("goda-filer: backend %q registered twice", name))
	}
	registry.Backends = append(registry.Backends, Backend{name, o})
}

// RegisterTrash registers a trash. A delete goes to the first trash that
// takes it, else it is for good.
func RegisterTrash(t Trash) {
	mu.Lock()
	defer mu.Unlock()
	registry.Trashes = append(registry.Trashes, t)
}

// RegisterMarker registers a marker. Every marker is asked; for an entry two
// mark, the first registered wins.
func RegisterMarker(m Marker) {
	mu.Lock()
	defer mu.Unlock()
	registry.Markers = append(registry.Markers, m)
}

// Registered is what is registered.
func Registered() Registry {
	mu.Lock()
	defer mu.Unlock()
	return Registry{
		Backends: append([]Backend(nil), registry.Backends...),
		Trashes:  append([]Trash(nil), registry.Trashes...),
		Markers:  append([]Marker(nil), registry.Markers...),
	}
}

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
type MarkerFunc func(ctx context.Context, b backend.Backend, dir string, names []string) (map[string]Mark, error)

func (f MarkerFunc) Marks(ctx context.Context, b backend.Backend, dir string, names []string) (map[string]Mark, error) {
	return f(ctx, b, dir, names)
}

// LocalPath is the path of p of b in the local file system, for a plugin
// that works on local files (backend.Localizer).
func LocalPath(b backend.Backend, p string) (string, bool) {
	l, ok := b.(backend.Localizer)
	if !ok {
		return "", false
	}
	return l.LocalPath(p)
}
