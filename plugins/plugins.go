// Package plugins is the plugin API of goda-filer.vim, the Go side.
//
// A plugin is a Plugin value with a name, an order and one or more
// capabilities. It registers itself in an init function, and a
// configuration module (config/main.go) turns it on by importing its
// package. The core of the filer has none of these capabilities itself: it
// asks the plugins that have one, in order.
//
//	Opener  opens a root spec: a backend (plugins/local, plugins/rclonefs)
//	Trash   takes a delete to a trash (plugins/trash)
//	Marker  marks the entries of a directory (plugins/git: Git status)
//
// The built-in plugins are no different from the others; plugins/builtin
// imports them all. The Lua side has the same shape (lua/goda_filer/
// plugins.lua): a plugin is a table of capabilities, found on 'runtimepath'.
package plugins

import (
	"context"
	"fmt"
	"sort"
	"sync"

	"github.com/gw31415/goda-filer.vim/backend"
)

// Plugin is a plugin. Each capability is optional, but a plugin has at
// least one.
type Plugin struct {
	// Name of the plugin, unique: "local", "trash".
	Name string
	// Order: the plugins are asked from the lowest Order (then by Name).
	Order int

	// Opener opens the root specs it takes. The first opener that takes a
	// spec opens it.
	Opener backend.Opener
	// Trash takes deletes to a trash. A delete goes to the trash of the
	// first plugin that takes the entry, else it is for good.
	Trash Trash
	// Marker marks entries. Every marker is asked; for an entry two mark,
	// the first in order wins.
	Marker Marker
}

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

var (
	mu       sync.Mutex
	registry = map[string]Plugin{}
)

// Register adds a plugin. It panics on a plugin with no name or no
// capability, or a name registered already: mistakes of the program.
func Register(p Plugin) {
	mu.Lock()
	defer mu.Unlock()
	if p.Name == "" || (p.Opener == nil && p.Trash == nil && p.Marker == nil) {
		panic("goda-filer: a plugin needs a name and a capability")
	}
	if _, dup := registry[p.Name]; dup {
		panic(fmt.Sprintf("goda-filer: plugin %q registered twice", p.Name))
	}
	registry[p.Name] = p
}

// All are the registered plugins, in order.
func All() []Plugin {
	mu.Lock()
	defer mu.Unlock()
	out := make([]Plugin, 0, len(registry))
	for _, p := range registry {
		out = append(out, p)
	}
	Sort(out)
	return out
}

// Sort sorts ps in order: by Order, then by Name.
func Sort(ps []Plugin) {
	sort.SliceStable(ps, func(i, j int) bool {
		if ps[i].Order != ps[j].Order {
			return ps[i].Order < ps[j].Order
		}
		return ps[i].Name < ps[j].Name
	})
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
