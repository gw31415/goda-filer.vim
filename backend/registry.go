package backend

import (
	"fmt"
	"sort"
	"sync"
)

// Plugin is a backend plugin of goda-filer.vim. A plugin registers itself
// in an init function, and a configuration module (config/main.go) turns
// it on by importing its package. The built-in plugins are no different:
// plugins/local (local files) and plugins/rclonefs (rclone remotes), both
// turned on by importing plugins/builtin.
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
		if out[i].Order != out[j].Order {
			return out[i].Order < out[j].Order
		}
		return out[i].Name < out[j].Name
	})
	return out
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
