package rclonefs_test

import (
	"context"
	"fmt"
	"io"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rclone/rclone/fs"

	"github.com/gw31415/goda-filer.vim/backend"
	"github.com/gw31415/goda-filer.vim/internal/filer"
	"github.com/gw31415/goda-filer.vim/plugins/rclonefs"
)

// countFs is an rclone Fs that counts the calls that reach the remote (a
// call of the API of a real one), and may make each of them slow.
type countFs struct {
	fs.Fs
	delay time.Duration
	mu    sync.Mutex
	n     map[string]int
	feat  *fs.Features
}

func newCountFs(t *testing.T, root string, delay time.Duration) *countFs {
	t.Helper()
	// A root of its own each time: the memory remote outlives a test (and
	// go test -count=2 runs it again in the same process).
	runs++
	if strings.HasSuffix(root, ":") {
		root += fmt.Sprintf("run%d", runs)
	} else {
		root += fmt.Sprintf("-run%d", runs)
	}
	f, err := fs.NewFs(ctx, root)
	if err == nil {
		err = f.Mkdir(ctx, "")
	}
	if err != nil {
		t.Fatal(err)
	}
	c := &countFs{Fs: f, delay: delay, n: map[string]int{}}
	ft := *f.Features()
	wrap := func(name string) { c.inc(name) }
	if cp := ft.Copy; cp != nil {
		ft.Copy = func(ctx context.Context, src fs.Object, remote string) (fs.Object, error) {
			wrap("Copy")
			return cp(ctx, src, remote)
		}
	}
	if mv := ft.Move; mv != nil {
		ft.Move = func(ctx context.Context, src fs.Object, remote string) (fs.Object, error) {
			wrap("Move")
			return mv(ctx, src, remote)
		}
	}
	if dm := ft.DirMove; dm != nil {
		ft.DirMove = func(ctx context.Context, src fs.Fs, a, b string) error {
			wrap("DirMove")
			if cf, ok := src.(*countFs); ok {
				src = cf.Fs
			}
			return dm(ctx, src, a, b)
		}
	}
	if lp := ft.ListP; lp != nil {
		ft.ListP = func(ctx context.Context, dir string, callback fs.ListRCallback) error {
			wrap("List")
			return lp(ctx, dir, callback)
		}
	}
	if pu := ft.Purge; pu != nil {
		ft.Purge = func(ctx context.Context, dir string) error {
			wrap("Purge")
			return pu(ctx, dir)
		}
	}
	c.feat = &ft
	return c
}

func (c *countFs) inc(name string) {
	c.mu.Lock()
	c.n[name]++
	c.mu.Unlock()
	time.Sleep(c.delay)
}

func (c *countFs) Features() *fs.Features { return c.feat }

func (c *countFs) List(ctx context.Context, dir string) (fs.DirEntries, error) {
	c.inc("List")
	return c.Fs.List(ctx, dir)
}

func (c *countFs) NewObject(ctx context.Context, remote string) (fs.Object, error) {
	c.inc("NewObject")
	return c.Fs.NewObject(ctx, remote)
}

func (c *countFs) Put(ctx context.Context, in io.Reader, src fs.ObjectInfo, options ...fs.OpenOption) (fs.Object, error) {
	c.inc("Put")
	return c.Fs.Put(ctx, in, src, options...)
}

func (c *countFs) Mkdir(ctx context.Context, dir string) error {
	c.inc("Mkdir")
	return c.Fs.Mkdir(ctx, dir)
}

func (c *countFs) Rmdir(ctx context.Context, dir string) error {
	c.inc("Rmdir")
	return c.Fs.Rmdir(ctx, dir)
}

// take returns the counts since the last take ("List=2 NewObject=1"), and
// their total.
func (c *countFs) take() (string, int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	var parts []string
	total := 0
	for k, v := range c.n {
		parts = append(parts, fmt.Sprintf("%s=%d", k, v))
		total += v
	}
	sort.Strings(parts)
	c.n = map[string]int{}
	return strings.Join(parts, " "), total
}

func countOpener(c *countFs) backend.Opener {
	r := rclonefs.New(c)
	return backend.OpenerFunc(func(_ context.Context, p string) (backend.Root, error) {
		return backend.Root{B: r, Key: "", Dir: backend.Clean(p)}, nil
	})
}

// The calls of the remote for what the filer does on a directory: open it
// (resolve, open, list), enter a directory in it, and save. The counts are
// logged (go test -v -run TestCalls) and bounded.
func TestCalls(t *testing.T) {
	c := newCountFs(t, ":memory:calls", 0)
	b := rclonefs.New(c)
	for _, d := range []string{"top", "top/sub", "top/sub/deep"} {
		if err := b.Mkdir(ctx, d); err != nil {
			t.Fatal(err)
		}
	}
	for _, p := range []string{"top/a.txt", "top/b.txt", "top/sub/x.txt", "top/sub/y.txt", "top/sub/deep/z.txt"} {
		if _, err := b.Put(ctx, p, strings.NewReader("data of "+p), backend.PutHint{Size: int64(len("data of " + p))}); err != nil {
			t.Fatal(err)
		}
	}
	c.take()
	s := filer.NewSession(filer.Options{Backends: map[string]backend.Opener{"r": countOpener(c)}})
	step := func(name string, max int, f func()) {
		t.Helper()
		c.take()
		f()
		got, n := c.take()
		t.Logf("%-28s %2d calls: %s", name, n, got)
		if n > max {
			t.Errorf("%s: %d calls of the remote (at most %d): %s", name, n, max, got)
		}
	}
	var lines []filer.Line
	step("open top (resolve+open+list)", 3, func() {
		if _, err := s.Resolve(ctx, "r:top"); err != nil {
			t.Fatal(err)
		}
		if _, err := s.Open(ctx, 1, "r:top"); err != nil {
			t.Fatal(err)
		}
		var err error
		if lines, err = s.Render(ctx, 1, filer.State{}); err != nil {
			t.Fatal(err)
		}
	})
	step("enter top/sub", 1, func() {
		if _, err := s.Resolve(ctx, "r:top/sub"); err != nil {
			t.Fatal(err)
		}
		if _, err := s.Open(ctx, 2, "r:top/sub"); err != nil {
			t.Fatal(err)
		}
		if _, err := s.Render(ctx, 2, filer.State{}); err != nil {
			t.Fatal(err)
		}
	})
	id := func(name string) filer.Line {
		for _, l := range lines {
			if l.Name == name {
				return l
			}
		}
		t.Fatalf("no %s", name)
		return filer.Line{}
	}
	var texts []string
	for _, l := range lines {
		texts = append(texts, l.Text)
	}
	a, sub := id("a.txt"), id("sub")
	// a.txt renamed, sub copied, a new file.
	edited := append([]string{}, texts...)
	for i, t := range edited {
		if t == a.Text {
			edited[i] = strings.Replace(t, "a.txt", "a2.txt", 1)
		}
	}
	edited = append(edited, strings.Replace(sub.Text, "sub/", "sub2/", 1), "new.txt")
	step("save (rename, copy dir, new)", 16, func() {
		p, err := s.Plan(ctx, []filer.Edit{{Buf: 1, Lines: edited, Visible: ids(lines)}})
		if err != nil {
			t.Fatal(err)
		}
		res, err := s.Apply(ctx, p.ID)
		if err != nil || !res.OK {
			t.Fatal(err, res)
		}
	})
	want := []string{"a2.txt", "b.txt", "new.txt", "sub/", "sub2/"}
	if got := names(t, b, "top"); strings.Join(got, " ") != strings.Join(want, " ") {
		t.Fatal(got)
	}
	if got := names(t, b, "top/sub2/deep"); strings.Join(got, " ") != "z.txt" {
		t.Fatal(got)
	}
	step("reload after the save", 1, func() {
		if _, err := s.Render(ctx, 1, filer.State{}); err != nil {
			t.Fatal(err)
		}
	})
}

func ids(lines []filer.Line) []int {
	var out []int
	for _, l := range lines {
		out = append(out, l.ID)
	}
	return out
}

// The listing kept answers again for a while, not after a change made
// through the Remote, nor for a call with backend.Fresh; a write never
// goes over a file the listing kept does not have.
func TestListingKept(t *testing.T) {
	c := newCountFs(t, ":memory:kept", 0)
	b := rclonefs.New(c)
	if _, err := b.Put(ctx, "d/a", strings.NewReader("a"), backend.PutHint{Size: 1}); err != nil {
		t.Fatal(err)
	}
	if got := names(t, b, "d"); strings.Join(got, " ") != "a" {
		t.Fatal(got)
	}
	c.take()
	// Made from elsewhere: not in the listing kept, but there for Fresh.
	other := rclonefs.New(c.Fs)
	if _, err := other.Put(ctx, "d/b", strings.NewReader("b"), backend.PutHint{Size: 1}); err != nil {
		t.Fatal(err)
	}
	if got := names(t, b, "d"); strings.Join(got, " ") != "a" {
		t.Fatal("not kept:", got)
	}
	if _, n := c.take(); n != 0 {
		t.Fatalf("%d calls for a listing kept", n)
	}
	es, err := b.List(backend.Fresh(ctx), "d")
	if err != nil || len(es) != 2 {
		t.Fatal("fresh:", es, err)
	}
	if got := names(t, b, "d"); strings.Join(got, " ") != "a b" {
		t.Fatal("not kept after fresh:", got)
	}
	// Not over a file the listing kept does not have.
	if _, err := other.Put(ctx, "d/c", strings.NewReader("c"), backend.PutHint{Size: 1}); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Stat(ctx, "d/c"); err == nil {
		t.Fatal("the listing kept has d/c")
	}
	if _, err := b.Put(ctx, "d/c", strings.NewReader("x"), backend.PutHint{Size: 1}); err == nil {
		t.Fatal("Put went over d/c")
	}
	if err := b.Move(ctx, "d/a", "d/c"); err == nil {
		t.Fatal("Move went over d/c")
	}
	if err := b.Copy(ctx, "d/a", "d/c"); err == nil {
		t.Fatal("Copy went over d/c")
	}
	// A change through the Remote drops the listing.
	if err := b.Move(ctx, "d/a", "d/a2"); err != nil {
		t.Fatal(err)
	}
	if got := names(t, b, "d"); strings.Join(got, " ") != "a2 b c" {
		t.Fatal("after a move:", got)
	}
	// A directory is not moved or copied into one there.
	for _, p := range []string{"e/x", "f/y"} {
		if _, err := b.Put(ctx, p, strings.NewReader(p), backend.PutHint{Size: 3}); err != nil {
			t.Fatal(err)
		}
	}
	if err := b.Copy(ctx, "e", "f"); err == nil {
		t.Fatal("Copy merged e into f")
	}
	if err := b.Move(ctx, "e", "f"); err == nil {
		t.Fatal("Move merged e into f")
	}
	if err := b.Copy(ctx, "e", "g"); err != nil {
		t.Fatal(err)
	}
	if got := names(t, b, "g"); strings.Join(got, " ") != "x" {
		t.Fatal("copy of e:", got)
	}
}

// A directory copied on the remote: its files at once (--transfers), on
// the server.
func TestCopyDirAtOnce(t *testing.T) {
	c := newCountFs(t, ":memory:many", 20*time.Millisecond)
	b := rclonefs.New(c)
	for i := range 16 {
		p := fmt.Sprintf("src/f%02d", i)
		if _, err := b.Put(ctx, p, strings.NewReader(p), backend.PutHint{Size: int64(len(p))}); err != nil {
			t.Fatal(err)
		}
	}
	c.take()
	start := time.Now()
	if err := b.Copy(ctx, "src", "dst"); err != nil {
		t.Fatal(err)
	}
	took := time.Since(start)
	got, _ := c.take()
	t.Logf("%v: %s", took, got)
	if len(names(t, b, "dst")) != 16 {
		t.Fatal(names(t, b, "dst"))
	}
	if !strings.Contains(got, "Copy=16") {
		t.Fatalf("not copied on the server: %s", got)
	}
	// One at a time would be 16 copies of 20ms.
	if took > 200*time.Millisecond {
		t.Fatalf("one at a time: %v", took)
	}
}

// A file put deep in a remote with no directories of its own makes the
// directories it is in: the listings of all of them are dropped.
func TestListingDroppedAbove(t *testing.T) {
	c := newCountFs(t, ":memory:", 0)
	b := rclonefs.New(c)
	before := names(t, b, "")
	if _, err := b.Put(ctx, "above-new/sub/f", strings.NewReader("f"), backend.PutHint{Size: 1}); err != nil {
		t.Fatal(err)
	}
	after := names(t, b, "")
	if len(after) != len(before)+1 {
		t.Fatalf("the root listed %q after the put, %q before", after, before)
	}
}
