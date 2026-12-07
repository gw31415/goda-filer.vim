package backend

import (
	"context"
	"testing"
)

func TestPluginsInOrder(t *testing.T) {
	none := OpenerFunc(func(context.Context, string) (Root, bool, error) { return Root{}, false, nil })
	for _, p := range []Plugin{
		{Name: "test-c", Order: 5, Opener: none},
		{Name: "test-b", Order: 1, Opener: none},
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
	for _, p := range Plugins() {
		names = append(names, p.Name)
	}
	want := []string{"test-b", "test-a", "test-c"}
	if len(names) != 3 || names[0] != want[0] || names[1] != want[1] || names[2] != want[2] {
		t.Fatalf("got %v, want %v", names, want)
	}
	defer func() {
		if recover() == nil {
			t.Fatal("a name registered twice did not panic")
		}
	}()
	Register(Plugin{Name: "test-a", Opener: none})
}
