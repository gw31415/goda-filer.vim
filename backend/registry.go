package backend

import (
	"context"
	"fmt"
	"sort"
	"sync"
)

// Plugin is a backend plugin of goda-filer.vim. A plugin registers itself
// in an init function, and a configuration module (config/main.go) turns
// it on by importing its package. The built-in plugins are no different:
// plugins/local (local files) and plugins/rclonefs (rclone remotes), turned
// on, with the trash plugin plugins/trash, by importing plugins/builtin.
type Plugin struct {
	// Name of the plugin, unique: "local", "rclone".
	Name string
	// Order: the openers are tried from the lowest Order (then by Name),
	// and the first that takes a root spec opens it.
	Order int
	// Opener opens the root specs of the plugin.
	Opener Opener
}

var (
	regMu    sync.Mutex
	registry = map[string]Plugin{}
)

// Register adds a plugin. It panics on a plugin with no name or opener, or
// a name registered already: both are mistakes of the program.
func Register(p Plugin) {
	regMu.Lock()
	defer regMu.Unlock()
	if p.Name == "" || p.Opener == nil {
		panic("goda-filer: a backend plugin needs a name and an opener")
	}
	if _, dup := registry[p.Name]; dup {
		panic(fmt.Sprintf("goda-filer: backend plugin %q registered twice", p.Name))
	}
	registry[p.Name] = p
}

// Plugins are the registered plugins, in the order their openers are tried.
func Plugins() []Plugin {
	regMu.Lock()
	defer regMu.Unlock()
	out := make([]Plugin, 0, len(registry))
	for _, p := range registry {
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool {
		return before(out[i].Order, out[i].Name, out[j].Order, out[j].Name)
	})
	return out
}

func before(oi int, ni string, oj int, nj string) bool {
	if oi != oj {
		return oi < oj
	}
	return ni < nj
}

// Openers are the openers of the registered plugins, in order.
func Openers() []Opener {
	ps := Plugins()
	out := make([]Opener, len(ps))
	for i, p := range ps {
		out[i] = p.Opener
	}
	return out
}

// TrashPlugin is a trash plugin of goda-filer.vim: a delete of an entry it
// takes moves the entry to its trash, and the plan shows it as "trash". An
// entry no trash plugin takes is deleted for good. Like a backend plugin, it
// registers itself in an init function and is turned on by importing its
// package; the built-in one is plugins/trash (local files).
type TrashPlugin struct {
	// Name of the plugin, unique among the trash plugins: "trash".
	Name string
	// Order: the plugins are asked from the lowest Order (then by Name).
	Order int
	// Takes reports whether p of b can go to this trash. It is called when
	// the plan is made, and must not change anything.
	Takes func(b Backend, p string) bool
	// Trash moves p of b to the trash.
	Trash func(ctx context.Context, b Backend, p string) error
}

var trashRegistry = map[string]TrashPlugin{}

// RegisterTrash adds a trash plugin. It panics on a plugin with no name,
// Takes or Trash, or a name registered already.
func RegisterTrash(t TrashPlugin) {
	regMu.Lock()
	defer regMu.Unlock()
	if t.Name == "" || t.Takes == nil || t.Trash == nil {
		panic("goda-filer: a trash plugin needs a name, Takes and Trash")
	}
	if _, dup := trashRegistry[t.Name]; dup {
		panic(fmt.Sprintf("goda-filer: trash plugin %q registered twice", t.Name))
	}
	trashRegistry[t.Name] = t
}

// TrashPlugins are the registered trash plugins, in the order they are
// asked.
func TrashPlugins() []TrashPlugin {
	regMu.Lock()
	defer regMu.Unlock()
	out := make([]TrashPlugin, 0, len(trashRegistry))
	for _, t := range trashRegistry {
		out = append(out, t)
	}
	sort.Slice(out, func(i, j int) bool {
		return before(out[i].Order, out[i].Name, out[j].Order, out[j].Name)
	})
	return out
}
