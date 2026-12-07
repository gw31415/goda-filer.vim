package plugins

import (
	"context"
	"testing"

	"github.com/gw31415/goda-filer.vim/backend"
)

func TestRegisterInOrder(t *testing.T) {
	none := backend.OpenerFunc(func(context.Context, string) (backend.Root, bool, error) { return backend.Root{}, false, nil })
	marker := MarkerFunc(func(context.Context, backend.Backend, string, []string) (map[string]Mark, error) { return nil, nil })
	for _, p := range []Plugin{
		{Name: "test-c", Order: 5, Opener: none},
		{Name: "test-b", Order: 1, Marker: marker},
		{Name: "test-a", Order: 5, Opener: none},
	} {
		Register(p)
	}
	t.Cleanup(func() {
		for _, n := range []string{"test-a", "test-b", "test-c"} {
			delete(registry, n)
		}
	})
	var names []string
	for _, p := range All() {
		if len(p.Name) > 5 && p.Name[:5] == "test-" {
			names = append(names, p.Name)
		}
	}
	want := []string{"test-b", "test-a", "test-c"}
	if len(names) != 3 || names[0] != want[0] || names[1] != want[1] || names[2] != want[2] {
		t.Fatalf("got %v, want %v", names, want)
	}
	for _, bad := range []Plugin{{Name: "test-a", Opener: none}, {Name: "test-d"}} {
		func() {
			defer func() {
				if recover() == nil {
					t.Fatalf("%+v did not panic", bad)
				}
			}()
			Register(bad)
		}()
	}
}
