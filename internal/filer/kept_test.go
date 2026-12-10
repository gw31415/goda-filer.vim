package filer_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/gw31415/goda-filer.vim/internal/filer"
)

// A rendering with ListOpts.Kept shows the directories as they were last
// listed, and says so; a save forgets those listings.
func TestRenderKept(t *testing.T) {
	dir := t.TempDir()
	tree(t, dir, "a", "d/x")
	s := newSession()
	b := open(t, s, 1, dir)
	b.expand("d/")
	if err := os.WriteFile(filepath.Join(dir, "d", "y"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	st := filer.State{Hidden: true, Expanded: b.expanded}
	shown := func(lines []filer.Line) []string {
		var out []string
		for _, l := range lines {
			out = append(out, l.Name)
		}
		return out
	}
	lines, kept, err := s.RenderWith(ctx, 1, st, filer.ListOpts{Kept: true})
	if err != nil || !kept {
		t.Fatal(kept, err)
	}
	eq(t, shown(lines), []string{"d", "x", "a"})
	lines, kept, err = s.RenderWith(ctx, 1, st, filer.ListOpts{})
	if err != nil || kept {
		t.Fatal(kept, err)
	}
	eq(t, shown(lines), []string{"d", "x", "y", "a"})

	b.render()
	b.add("new")
	save(t, s, b)
	if _, kept, _ := s.RenderWith(ctx, 1, st, filer.ListOpts{Kept: true}); kept {
		t.Fatal("a listing kept after a save")
	}
}
