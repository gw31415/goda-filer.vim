package plugins

import (
	"context"
	"testing"

	"github.com/gw31415/goda-filer.vim/backend"
)

func TestRegister(t *testing.T) {
	saved := registry
	t.Cleanup(func() { registry = saved })
	registry = Registry{}

	none := backend.OpenerFunc(func(context.Context, string) (backend.Root, error) { return backend.Root{}, nil })
	mark := func(text string) Marker {
		return MarkerFunc(func(context.Context, backend.Backend, string, []string) (map[string]Mark, error) {
			return map[string]Mark{"x": {Text: text}}, nil
		})
	}
	RegisterBackend("b", none)
	RegisterBackend("a-1", none)
	RegisterMarker(mark("first"))
	RegisterMarker(mark("second"))

	r := Registered()
	if len(r.Backends) != 2 || r.Backends[0].Name != "b" || r.Backends[1].Name != "a-1" {
		t.Fatalf("backends not in the order registered: %+v", r.Backends)
	}
	if _, ok := r.Backend("a-1"); !ok {
		t.Fatal("a-1 not found")
	}
	if _, ok := r.Backend("c"); ok {
		t.Fatal("c found")
	}
	if ms, _ := r.Markers[0].Marks(context.Background(), nil, "", nil); ms["x"].Text != "first" {
		t.Fatal("markers not in the order registered")
	}
	for _, name := range []string{"b", "", "A", "1a", "a:b", "a b"} {
		func() {
			defer func() {
				if recover() == nil {
					t.Fatalf("RegisterBackend(%q) did not panic", name)
				}
			}()
			RegisterBackend(name, none)
		}()
	}
}
