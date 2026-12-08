package filer_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/gw31415/goda-filer.vim/backend"
	"github.com/gw31415/goda-filer.vim/internal/filer"
	"github.com/gw31415/goda-filer.vim/plugins/local"
)

// roDirs: the local files, with the directories named "ro*" read-only
// (backend.Entry.ReadOnly).
type roDirs struct{ rw }

type rw interface {
	backend.Backend
	backend.Writer
}

func (b roDirs) mark(e backend.Entry) backend.Entry {
	if strings.HasPrefix(e.Name, "ro") && e.Type == backend.Dir {
		e.ReadOnly = true
	}
	return e
}

func (b roDirs) Stat(c context.Context, p string) (backend.Entry, error) {
	e, err := b.rw.Stat(c, p)
	if err == nil && e.Name == "" {
		e.Name = backend.Base(p)
	}
	return b.mark(e), err
}

func (b roDirs) List(c context.Context, dir string) ([]backend.Entry, error) {
	es, err := b.rw.List(c, dir)
	for i := range es {
		es[i] = b.mark(es[i])
	}
	return es, err
}

func (b roDirs) Move(c context.Context, src, dst string) error {
	return b.rw.(backend.Mover).Move(c, src, dst)
}

func roSession() *filer.Session {
	return filer.NewSession(filer.Options{Backends: map[string]backend.Opener{
		"local": backend.OpenerFunc(func(c context.Context, p string) (backend.Root, error) {
			r, err := local.Opener().OpenRoot(c, p)
			r.B = roDirs{r.B.(rw)}
			return r, err
		}),
	}})
}

// The entries of a read-only directory are not added, removed or renamed;
// the directory itself may be renamed, and deleted empty.
func TestReadOnlyDir(t *testing.T) {
	cases := []struct {
		name string
		edit func(b *buf)
		ok   bool
	}{
		{"create in it", func(b *buf) {
			b.expand("ro/")
			i := b.find("x.txt")
			b.lines = append(b.lines[:i+1], append([]string{"  new.txt"}, b.lines[i+1:]...)...)
		}, false},
		{"rename in it", func(b *buf) {
			b.expand("ro/")
			b.set(b.find("x.txt"), "  "+b.id("x.txt")+"y.txt")
		}, false},
		{"delete in it", func(b *buf) {
			b.expand("ro/")
			b.del("x.txt")
		}, false},
		{"move out of it", func(b *buf) {
			b.expand("ro/")
			id := b.id("x.txt")
			b.del("x.txt")
			b.add(id + "x.txt")
		}, false},
		{"move into it", func(b *buf) {
			b.expand("ro/")
			id := b.id("a.txt")
			b.del("a.txt")
			i := b.find("x.txt")
			b.lines = append(b.lines[:i+1], append([]string{"  " + id + "a.txt"}, b.lines[i+1:]...)...)
		}, false},
		{"delete it with what is in it", func(b *buf) { b.del("ro/") }, false},
		{"rename it", func(b *buf) { b.set(b.find("ro/"), b.id("ro/")+"ro2/") }, true},
		{"delete it empty", func(b *buf) { b.del("roempty/") }, true},
		{"rename beside it", func(b *buf) { b.set(b.find("a.txt"), b.id("a.txt")+"b.txt") }, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			tree(t, dir, "ro/x.txt", "roempty/", "a.txt")
			before := list(t, dir)
			s := roSession()
			b := open(t, s, 1, dir)
			c.edit(b)
			r, err := trySave(s, b)
			if c.ok {
				if err != nil || !r.OK {
					t.Fatalf("refused: %v", err)
				}
				return
			}
			if err == nil {
				t.Fatalf("saved: %v", r.Ops)
			}
			if !strings.Contains(err.Error(), backend.ErrReadOnly.Error()) && !errors.Is(err, backend.ErrReadOnly) {
				t.Fatalf("not for read-only: %v", err)
			}
			eq(t, list(t, dir), before)
		})
	}
}
