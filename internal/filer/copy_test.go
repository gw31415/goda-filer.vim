package filer_test

import (
	"context"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gw31415/goda-filer.vim/backend"
	"github.com/gw31415/goda-filer.vim/internal/filer"
	"github.com/gw31415/goda-filer.vim/plugins/local"
)

// slowPut is a backend whose Put takes a while, and that notes how many
// run at once.
type slowPut struct {
	backend.Backend
	mu       sync.Mutex
	now, max int
	puts     atomic.Int32
}

func (s *slowPut) Unwrap() backend.Backend { return s.Backend }

func (s *slowPut) Put(ctx context.Context, p string, r io.Reader, h backend.PutHint) (backend.Entry, error) {
	s.mu.Lock()
	s.now++
	s.max = max(s.max, s.now)
	s.mu.Unlock()
	time.Sleep(20 * time.Millisecond)
	defer func() {
		s.mu.Lock()
		s.now--
		s.mu.Unlock()
	}()
	s.puts.Add(1)
	w, _ := backend.As[backend.Writer](s.Backend)
	return w.Put(ctx, p, r, h)
}

func (s *slowPut) Mkdir(ctx context.Context, dir string) error {
	w, _ := backend.As[backend.Writer](s.Backend)
	return w.Mkdir(ctx, dir)
}

func (s *slowPut) Remove(ctx context.Context, p string) error {
	w, _ := backend.As[backend.Writer](s.Backend)
	return w.Remove(ctx, p)
}

// A directory copied to another backend: its files several at once, each
// directory made before what is in it.
func TestCopyAcrossBackendsAtOnce(t *testing.T) {
	src, dst := t.TempDir(), t.TempDir()
	var paths []string
	for i := range 12 {
		paths = append(paths, fmt.Sprintf("d/f%02d", i), fmt.Sprintf("d/sub/g%02d", i))
	}
	tree(t, src, paths...)
	slow := &slowPut{}
	other := backend.OpenerFunc(func(ctx context.Context, p string) (backend.Root, error) {
		r, err := local.Opener().OpenRoot(ctx, p)
		if err == nil {
			slow.Backend = r.B
			r.B = slow
		}
		return r, err
	})
	s := filer.NewSession(filer.Options{Backends: map[string]backend.Opener{"local": local.Opener(), "other": other}})
	a := open(t, s, 1, src)
	if _, err := s.Open(ctx, 2, "other:"+dst); err != nil {
		t.Fatal(err)
	}
	b := &buf{t: t, s: s, n: 2}
	b.render()
	b.add(a.lines[a.find("d/")])
	start := time.Now()
	save(t, s, a, b)
	took := time.Since(start)
	want := append([]string{"d/", "d/sub/"}, paths...)
	if got := list(t, dst); len(got) != len(want) {
		t.Fatalf("copied %q", list(t, dst))
	}
	for _, p := range paths {
		if c := content(t, filepath.Join(dst, p)); c != "content of "+p {
			t.Fatalf("%s: %q", p, c)
		}
	}
	if slow.max < 2 {
		t.Fatalf("the files were copied one at a time (%d puts, %v)", slow.puts.Load(), took)
	}
	t.Logf("%d puts, at most %d at once, %v", slow.puts.Load(), slow.max, took)
}

// A copy that nothing else of the save touches goes straight to its place;
// one whose source is renamed in the same save, or that goes inside itself,
// is made first (through a hidden name).
func TestCopyStraightOrStaged(t *testing.T) {
	dir := t.TempDir()
	tree(t, dir, "d/x", "d/y/z")
	s := newSession()
	b := open(t, s, 1, dir)
	d := b.id("d/")
	b.set(b.find("d/"), d+"renamed/")
	b.add(d + "copy/")
	save(t, s, b)
	eq(t, list(t, dir), []string{"copy/", "copy/x", "copy/y/", "copy/y/z", "renamed/", "renamed/x", "renamed/y/", "renamed/y/z"})

	b.render()
	b.expand("renamed/")
	i := b.find("renamed/")
	id := b.id("renamed/")
	b.lines = append(b.lines[:i+1], append([]string{"  " + id + "inner/"}, b.lines[i+1:]...)...)
	save(t, s, b)
	for _, p := range list(t, dir) {
		if strings.Contains(p, ".goda-filer-") || strings.Count(p, "inner/") > 1 {
			t.Fatalf("left %q", list(t, dir))
		}
	}
	eq(t, list(t, filepath.Join(dir, "renamed", "inner")), []string{"x", "y/", "y/z"})
}

// A copy made first (what it copies is in a directory renamed) is not
// made in that directory: the rename would take it along.
func TestCopyOutOfRenamed(t *testing.T) {
	dir := t.TempDir()
	tree(t, dir, "d/x")
	s := newSession()
	b := open(t, s, 1, dir)
	b.expand("d/")
	b.set(b.find("d/"), b.id("d/")+"e/")
	b.add(strings.TrimSpace(b.lines[b.find("x")]))
	r := save(t, s, b)
	if len(r.Left) != 0 {
		t.Errorf("left %v", r.Left)
	}
	eq(t, list(t, dir), []string{"e/", "e/x", "x"})
}
