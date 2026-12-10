package filer_test

import (
	"context"
	"strings"
	"testing"

	"github.com/gw31415/goda-filer.vim/backend"
	"github.com/gw31415/goda-filer.vim/internal/filer"
	"github.com/gw31415/goda-filer.vim/plugins/local"
)

// twins is the local files with a second entry of each name in names,
// listed beside the first, as Google Drive lists two files of one name
// in a folder: a path names either.
type twins struct {
	rw
	names map[string]bool // paths, as the backend has them
}

func (t twins) Unwrap() backend.Backend { return t.rw }

func (t twins) List(c context.Context, dir string) ([]backend.Entry, error) {
	es, err := t.rw.List(c, dir)
	var out []backend.Entry
	for _, e := range es {
		out = append(out, e)
		if t.names[backend.Join(dir, e.Name)] {
			out = append(out, e)
		}
	}
	return out, err
}

func twinsOpener(names ...string) backend.Opener {
	set := map[string]bool{}
	for _, n := range names {
		set[backend.Clean(n)] = true
	}
	return backend.OpenerFunc(func(c context.Context, p string) (backend.Root, error) {
		r, err := local.Opener().OpenRoot(c, p)
		if err != nil {
			return r, err
		}
		r.B = twins{r.B.(rw), set}
		return r, nil
	})
}

func twinsSession(names ...string) *filer.Session {
	return filer.NewSession(filer.Options{Backends: map[string]backend.Opener{
		"local": local.Opener(),
		"twins": twinsOpener(names...),
	}})
}

func openSpec(t *testing.T, s *filer.Session, n int, spec string) *buf {
	t.Helper()
	if _, err := s.Open(ctx, n, spec); err != nil {
		t.Fatal(err)
	}
	b := &buf{t: t, s: s, n: n}
	b.render()
	return b
}

// Two entries of one name are left out and counted: a line would name
// both (one ID), and every edit of it, of a path, would reach either.
// The rest of the directory is edited as ever.
func TestSameNames(t *testing.T) {
	dir := t.TempDir()
	tree(t, dir, "a.txt", "b.txt", "d/x.txt")
	s := twinsSession(dir+"/a.txt", dir+"/d/x.txt")
	b := openSpec(t, s, 1, "twins:"+dir)
	eq(t, b.shown(), []string{"d/", "b.txt"})
	b.expand("d/")
	eq(t, b.shown(), []string{"d/", "b.txt"})
	info, err := s.RootInfo(1)
	if err != nil {
		t.Fatal(err)
	}
	if info["bad_names"] != 4 || info["bad_count"] != 2 { // two of a.txt, two of x.txt
		t.Fatalf("bad_names, bad_count: %v, %v", info["bad_names"], info["bad_count"])
	}
	// d/ holds only the two: it says so, and does not look empty.
	if hidden, bad := s.HiddenIn(1, b.idOf("d/")); hidden != 0 || bad != 2 {
		t.Fatalf("d/: hidden %d, bad %d", hidden, bad)
	}
	ls, err := s.Render(ctx, 1, filer.State{Hidden: true, Expanded: []int{b.idOf("d/")}})
	if err != nil {
		t.Fatal(err)
	}
	if ls[0].Name != "d" || ls[0].Bad != 2 {
		t.Fatalf("d/ line: %+v", ls[0])
	}
	// Read again with d/ closed: what it held is no more counted.
	b.expanded = nil
	b.render()
	if info, _ := s.RootInfo(1); info["bad_names"] != 2 {
		t.Fatalf("bad_names after d/ closed: %v", info["bad_names"])
	}

	// The others are saved: no line ends where another does.
	b.set(b.find("b.txt"), strings.Replace(b.lines[b.find("b.txt")], "b.txt", "c.txt", 1))
	save(t, s, b)
	eq(t, list(t, dir), []string{"a.txt", "c.txt", "d/", "d/x.txt"})

	// A new line of the name is refused: an entry not shown is there.
	b.render()
	b.add("a.txt")
	if _, err := trySave(s, b); err == nil {
		t.Fatal("a new a.txt over the two not shown was saved")
	}
	eq(t, list(t, dir), []string{"a.txt", "c.txt", "d/", "d/x.txt"})
}

// A directory that holds two entries of one name is not copied, nor
// moved into another backend (a copy and a delete): the copy would read
// one of them twice and the delete would lose the other.
func TestSameNamesCopy(t *testing.T) {
	src, dst := t.TempDir(), t.TempDir()
	tree(t, src, "d/a.txt", "d/b.txt")
	s := twinsSession(src + "/d/a.txt")
	a := openSpec(t, s, 1, "twins:"+src)
	b := openSpec(t, s, 2, "local:"+dst)
	line := a.lines[a.find("d/")]
	a.del("d/")
	b.add(strings.TrimSpace(line))
	r, err := trySave(s, a, b)
	if err != nil {
		t.Fatal(err)
	}
	if r.OK {
		t.Fatal("the move was done")
	}
	var es []string
	for _, op := range r.Ops {
		es = append(es, op.Error)
	}
	if !strings.Contains(strings.Join(es, " "), "two entries named") {
		t.Fatalf("errors: %q", es)
	}
	eq(t, list(t, src), []string{"d/", "d/a.txt", "d/b.txt"})
}
