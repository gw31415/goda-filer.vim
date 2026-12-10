package filer_test

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/gw31415/goda-filer.vim/backend"
	"github.com/gw31415/goda-filer.vim/internal/filer"
	"github.com/gw31415/goda-filer.vim/plugins/local"
)

// shelf is a backend of directories that each hold the root of another
// backend (backend.Nester), by name; it has nothing of its own.
type shelf struct {
	nests map[string]string
}

func (s *shelf) Info() backend.Info { return backend.Info{Name: "shelf"} }

func (s *shelf) Stat(_ context.Context, p string) (backend.Entry, error) {
	if p == "" {
		return backend.Entry{Type: backend.Dir, Size: -1}, nil
	}
	if _, ok := s.nests[p]; ok {
		return backend.Entry{Name: p, Type: backend.Dir, Size: -1}, nil
	}
	return backend.Entry{}, fs.ErrNotExist
}

func (s *shelf) List(_ context.Context, dir string) ([]backend.Entry, error) {
	if dir != "" {
		return nil, errors.New("a shelf has nothing of its own in " + dir)
	}
	var out []backend.Entry
	for name := range s.nests {
		out = append(out, backend.Entry{Name: name, Type: backend.Dir, Size: -1})
	}
	return out, nil
}

func (s *shelf) Open(context.Context, string) (io.ReadCloser, error) {
	return nil, backend.ErrNotSupported
}

func (s *shelf) Nest(p string) (string, bool) {
	spec, ok := s.nests[p]
	return spec, ok
}

// editShelf is a shelf saved as a whole (backend.Editor), as the lists of
// the mounts and of ghq are: it tells what it was given.
type editShelf struct {
	*shelf
	edits []backend.Edit
}

func (e *editShelf) Check(_ context.Context, ed backend.Edit, _ bool) ([]backend.Change, []backend.Problem) {
	var cs []backend.Change
	for i, it := range ed.Items {
		if it.Path == "" {
			cs = append(cs, backend.Change{Item: i, What: "add " + it.At})
		}
	}
	for _, p := range ed.Gone {
		cs = append(cs, backend.Change{Item: -1, What: "drop " + p})
	}
	return cs, nil
}

func (e *editShelf) Apply(_ context.Context, ed backend.Edit) error {
	e.edits = append(e.edits, ed)
	return nil
}

func shelfOpener(b backend.Backend) backend.Opener {
	return backend.OpenerFunc(func(_ context.Context, p string) (backend.Root, error) {
		return backend.Root{B: b, Key: "", Dir: backend.Clean(p)}, nil
	})
}

// plainFS is the local files with no Mover nor Copier: a move into it is
// a copy and a remove.
type plainFS struct{ rw }

func plainOpener() backend.Opener {
	return backend.OpenerFunc(func(c context.Context, p string) (backend.Root, error) {
		r, err := local.Opener().OpenRoot(c, p)
		r.B = plainFS{r.B.(rw)}
		return r, err
	})
}

func roOpener() backend.Opener {
	return backend.OpenerFunc(func(c context.Context, p string) (backend.Root, error) {
		r, err := local.Opener().OpenRoot(c, p)
		r.B = backend.ReadOnly(r.B)
		return r, err
	})
}

// nestWorld: a shelf whose a, b hold two local directories, c a directory
// of another backend (plain), ro a read-only one, bad one that is not
// there, loop the shelf itself, and other a second shelf whose back holds
// the first one (a cycle through two).
type nestWorld struct {
	s                *filer.Session
	sh               *shelf
	dirA, dirB, dirC string
	dirRO            string
}

func newNestWorld(t *testing.T) *nestWorld {
	w := &nestWorld{dirA: t.TempDir(), dirB: t.TempDir(), dirC: t.TempDir(), dirRO: t.TempDir()}
	tree(t, w.dirA, "f.txt", "sub/g.txt")
	tree(t, w.dirB, "h.txt")
	tree(t, w.dirRO, "r.txt")
	w.sh = &shelf{nests: map[string]string{
		"a":     "local:" + w.dirA,
		"b":     "local:" + w.dirB,
		"c":     "plain:" + w.dirC,
		"ro":    "ro:" + w.dirRO,
		"bad":   "local:" + filepath.Join(w.dirA, "nowhere"),
		"loop":  "shelf:",
		"other": "other:",
	}}
	other := &shelf{nests: map[string]string{"back": "shelf:"}}
	w.s = filer.NewSession(filer.Options{Backends: map[string]backend.Opener{
		"local": local.Opener(),
		"plain": plainOpener(),
		"ro":    roOpener(),
		"shelf": shelfOpener(w.sh),
		"other": shelfOpener(other),
	}})
	return w
}

func (w *nestWorld) open(t *testing.T, n int, spec string) *buf {
	t.Helper()
	if _, err := w.s.Open(ctx, n, spec); err != nil {
		t.Fatal(err)
	}
	b := &buf{t: t, s: w.s, n: n}
	b.render()
	return b
}

// idOf is the ID of the line whose name is name.
func (b *buf) idOf(name string) int {
	b.t.Helper()
	m := idRe.FindString(b.lines[b.find(name)])
	id, err := strconv.Atoi(strings.TrimSpace(strings.TrimPrefix(m, "/")))
	if err != nil {
		b.t.Fatal(err)
	}
	return id
}

// A directory of a Nester shows the root it holds in place, opened when it
// is expanded; its entries are the other backend's.
func TestNestExpand(t *testing.T) {
	w := newNestWorld(t)
	b := w.open(t, 1, "shelf:")
	eq(t, b.shown(), []string{"a/", "b/", "bad/", "c/", "loop/", "other/", "ro/"})
	host, err := w.s.Entry(b.idOf("a/"))
	if err != nil {
		t.Fatal(err)
	}
	if host.Nest != "local:"+w.dirA || !host.Dir || host.Spec != "shelf:a" {
		t.Errorf("host = %+v", host)
	}
	b.expand("a/")
	eq(t, b.shown(), []string{"a/", "  sub/", "  f.txt", "b/", "bad/", "c/", "loop/", "other/", "ro/"})
	e, _ := w.s.Entry(b.idOf("f.txt"))
	if e.Spec != "local:"+filepath.Join(w.dirA, "f.txt") || e.Domain != "local" {
		t.Errorf("nested entry = %+v", e)
	}
	// What is nested is a tree as any: its directories open.
	b.expand("sub/")
	eq(t, b.shown()[:4], []string{"a/", "  sub/", "    g.txt", "  f.txt"})
	// Rendered again, as the editor keeps it open.
	b.render()
	eq(t, b.shown()[:4], []string{"a/", "  sub/", "    g.txt", "  f.txt"})
	ls, _ := w.s.Render(ctx, 1, filer.State{Expanded: b.expanded})
	if !ls[0].Nest || !ls[0].Expanded || ls[1].Nest {
		t.Errorf("lines = %+v", ls[:2])
	}
}

// The root of a nest that cannot be opened is said on the line of its
// entry, closed; the rest is shown. A root shown above is not opened again.
func TestNestOpenFails(t *testing.T) {
	w := newNestWorld(t)
	b := w.open(t, 1, "shelf:")
	for _, name := range []string{"bad/", "loop/"} {
		id := b.idOf(name)
		if _, err := w.s.Expand(ctx, 1, id, 1, filer.State{}, false); err == nil {
			t.Errorf("%s expanded", name)
		}
	}
	bad := b.idOf("bad/")
	ls, err := w.s.Render(ctx, 1, filer.State{Expanded: []int{bad, b.idOf("a/")}})
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range ls {
		if l.ID == bad && (l.Expanded || l.Mark.Group != "DiagnosticError" || !strings.Contains(l.Mark.Text, "nowhere")) {
			t.Errorf("bad = %+v", l)
		}
	}
	if len(ls) != 9 {
		t.Errorf("the rest is not shown: %d lines", len(ls))
	}
	// Through another backend: shelf -> other -> back to the shelf.
	b.expand("other/")
	back := b.idOf("back/")
	_, err = w.s.Expand(ctx, 1, back, 2, filer.State{Expanded: b.expanded}, false)
	if err == nil || !strings.Contains(err.Error(), "cycle") {
		t.Errorf("cycle: %v", err)
	}
	ls, err = w.s.Render(ctx, 1, filer.State{Expanded: append(slices.Clone(b.expanded), back)})
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range ls {
		if l.ID == back && (l.Expanded || !strings.Contains(l.Mark.Text, "cycle")) {
			t.Errorf("back = %+v", l)
		}
	}
	// A deep expand does not open the nests.
	ls, err = w.s.Expand(ctx, 1, b.idOf("other/"), 1, filer.State{}, true)
	if err != nil || len(ls) != 1 || ls[0].Expanded {
		t.Errorf("deep = %+v, %v", ls, err)
	}
}

// The lines under the entry of a nest are saved in the backend nested, in
// the one plan of the save: created, renamed, deleted, moved between two
// nests.
func TestNestSavePlan(t *testing.T) {
	w := newNestWorld(t)
	b := w.open(t, 1, "shelf:")
	b.expand("a/")
	b.expand("b/")
	// a/: f.txt renamed, sub/ deleted, new.txt made; b/: h.txt moved to a/.
	b.set(b.find("f.txt"), strings.Replace(b.lines[b.find("f.txt")], "f.txt", "f2.txt", 1))
	b.del("sub/")
	h := b.lines[b.find("h.txt")]
	b.del("h.txt")
	at := b.find("a/")
	b.lines = slices.Insert(b.lines, at+1, "  new.txt", h)
	c := w.s.Check([]filer.Edit{{Buf: 1, Lines: b.lines, Visible: b.visible}})
	if len(c.Problems) != 0 {
		t.Fatalf("problems: %+v", c.Problems)
	}
	if got := c.States[0].States; !slices.Contains(got, "new") || !slices.Contains(got, "moved") {
		t.Errorf("states = %q", got)
	}
	p, err := w.s.Plan(ctx, []filer.Edit{{Buf: 1, Lines: b.lines, Visible: b.visible}})
	if err != nil {
		t.Fatal(err)
	}
	var ops []string
	for _, op := range p.Ops {
		ops = append(ops, op.Kind+" "+op.Src+" "+op.Dst)
	}
	slices.Sort(ops)
	eq(t, ops, []string{
		"create  local:" + filepath.Join(w.dirA, "new.txt"),
		"delete local:" + filepath.Join(w.dirA, "sub") + " ",
		"move local:" + filepath.Join(w.dirA, "f.txt") + " local:" + filepath.Join(w.dirA, "f2.txt"),
		"move local:" + filepath.Join(w.dirB, "h.txt") + " local:" + filepath.Join(w.dirA, "h.txt"),
	})
	if r, err := w.s.Apply(ctx, p.ID); err != nil || !r.OK {
		t.Fatalf("apply: %v %+v", err, r)
	}
	eq(t, list(t, w.dirA), []string{"f2.txt", "h.txt", "new.txt"})
	eq(t, list(t, w.dirB), nil)
	b.render()
	eq(t, b.shown()[:4], []string{"a/", "  f2.txt", "  h.txt", "  new.txt"})
}

// A line moved from a nest of one backend into the nest of another is a
// move between backends: a copy and a remove (the second has no Mover),
// as between two buffers. So is a move into another buffer.
func TestNestCrossDomainMove(t *testing.T) {
	w := newNestWorld(t)
	b := w.open(t, 1, "shelf:")
	b.expand("a/")
	b.expand("c/")
	f := b.lines[b.find("f.txt")]
	b.del("f.txt")
	b.lines = slices.Insert(b.lines, b.find("c/")+1, f)
	p, err := w.s.Plan(ctx, []filer.Edit{{Buf: 1, Lines: b.lines, Visible: b.visible}})
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Ops) != 1 || p.Ops[0].Kind != "move" || p.Ops[0].Dst != "plain:"+filepath.Join(w.dirC, "f.txt") {
		t.Fatalf("ops = %+v", p.Ops[0])
	}
	if r, err := w.s.Apply(ctx, p.ID); err != nil || !r.OK {
		t.Fatalf("apply: %v %+v", err, r)
	}
	eq(t, list(t, w.dirA), []string{"sub/", "sub/g.txt"})
	eq(t, list(t, w.dirC), []string{"f.txt"})
	if content(t, filepath.Join(w.dirC, "f.txt")) != "content of f.txt" {
		t.Error("not the same content")
	}

	// From the nest to a buffer of its own, and back: as between two
	// buffers.
	b.render()
	o := open(t, w.s, 2, w.dirB)
	g := b.lines[b.find("sub/")]
	b.del("sub/")
	o.add(strings.TrimLeft(g, " "))
	save(t, w.s, b, o)
	eq(t, list(t, w.dirA), nil)
	eq(t, list(t, w.dirB), []string{"h.txt", "sub/", "sub/g.txt"})

	// Deleted in its own buffer, the nest not saved: deleted.
	b.render()
	b.expand("b/")
	o.render()
	o.del("h.txt")
	save(t, w.s, o)
	eq(t, list(t, w.dirB), []string{"sub/", "sub/g.txt"})
}

// A read-only backend nested is read-only there.
func TestNestReadOnly(t *testing.T) {
	w := newNestWorld(t)
	b := w.open(t, 1, "shelf:")
	b.expand("ro/")
	b.lines = slices.Insert(b.lines, b.find("ro/")+1, "  new.txt")
	_, err := w.s.Plan(ctx, []filer.Edit{{Buf: 1, Lines: b.lines, Visible: b.visible}})
	var pe *filer.ProblemsError
	if !errors.As(err, &pe) || pe.Problems[0].Code != "read-only" {
		t.Fatalf("plan: %v", err)
	}
	b.render()
	b.del("r.txt")
	if _, err := w.s.Plan(ctx, []filer.Edit{{Buf: 1, Lines: b.lines, Visible: b.visible}}); err == nil {
		t.Fatal("a delete in a read-only nest")
	}
	if _, err := os.Stat(filepath.Join(w.dirRO, "r.txt")); err != nil {
		t.Fatal(err)
	}
}

// The entry of a nest copied is what it holds; copied into it, it is a
// directory copied into itself.
func TestNestCopyHost(t *testing.T) {
	w := newNestWorld(t)
	b := w.open(t, 1, "shelf:")
	b.expand("a/")
	host := strings.TrimLeft(b.lines[b.find("a/")], " ")
	b.lines = slices.Insert(b.lines, b.find("a/")+1, "  "+host)
	_, err := w.s.Plan(ctx, []filer.Edit{{Buf: 1, Lines: b.lines, Visible: b.visible}})
	var pe *filer.ProblemsError
	if !errors.As(err, &pe) || pe.Problems[0].Code != "into-itself" {
		t.Fatalf("into itself: %v", err)
	}
	// b/ (not opened) put in a/: what b holds is copied there.
	b.render()
	hostB := strings.TrimLeft(b.lines[b.find("b/")], " ")
	b.lines = slices.Insert(b.lines, b.find("a/")+1, "  "+hostB)
	save(t, w.s, b)
	eq(t, list(t, w.dirA), []string{"b/", "b/h.txt", "f.txt", "sub/", "sub/g.txt"})
	eq(t, list(t, w.dirB), []string{"h.txt"})
}

// The spec of the entry of a nest opens the root it holds, named by the
// entry, whose parent is the entry's parent; so does the root itself once
// it was nested.
func TestNestParent(t *testing.T) {
	w := newNestWorld(t)
	b := w.open(t, 1, "shelf:a")
	eq(t, b.shown(), []string{"sub/", "f.txt"})
	info, err := w.s.RootInfo(1)
	if err != nil {
		t.Fatal(err)
	}
	if info["spec"] != "shelf:a" || info["parent"] != "shelf:" || info["parent_name"] != "a" || info["domain"] != "local" || info["local_path"] != w.dirA {
		t.Errorf("root = %v", info)
	}
	// Saved there, as a local directory.
	b.add("new.txt")
	save(t, w.s, b)
	eq(t, list(t, w.dirA), []string{"f.txt", "new.txt", "sub/", "sub/g.txt"})
	o := open(t, w.s, 2, w.dirA)
	info, _ = w.s.RootInfo(2)
	if info["spec"] != "local:"+w.dirA || info["parent"] != "shelf:" || info["parent_name"] != "a" {
		t.Errorf("root = %v", info)
	}
	_ = o
	// Below it, the local directories as ever.
	open(t, w.s, 3, filepath.Join(w.dirA, "sub"))
	info, _ = w.s.RootInfo(3)
	if info["parent"] != "local:"+w.dirA || info["parent_name"] != "sub" {
		t.Errorf("root = %v", info)
	}
	// A spec of a nest that cannot be opened is an error.
	if _, err := w.s.Open(ctx, 4, "shelf:bad"); err == nil {
		t.Error("opened shelf:bad")
	}
}

// In the buffer of an Editor, its own lines are its own (saved as a
// whole), and the lines nested are saved line by line, in the same plan.
// What is nested in an entry deleted goes with it: not deleted by itself.
func TestNestInEditor(t *testing.T) {
	dirA, dirB := t.TempDir(), t.TempDir()
	tree(t, dirA, "f.txt")
	tree(t, dirB, "h.txt")
	es := &editShelf{shelf: &shelf{nests: map[string]string{"a": "local:" + dirA, "b": "local:" + dirB}}}
	s := filer.NewSession(filer.Options{Backends: map[string]backend.Opener{
		"local": local.Opener(),
		"shelf": shelfOpener(es),
	}})
	if _, err := s.Open(ctx, 1, "shelf:"); err != nil {
		t.Fatal(err)
	}
	b := &buf{t: t, s: s, n: 1}
	b.render()
	b.expand("a/")
	b.expand("b/")
	// a/ deleted (with f.txt), a new line in b/, a new line of the shelf.
	b.del("a/")
	b.del("f.txt")
	b.lines = slices.Insert(b.lines, b.find("b/")+1, "  new.txt")
	b.add("z")
	p, err := s.Plan(ctx, []filer.Edit{{Buf: 1, Lines: b.lines, Visible: b.visible}})
	if err != nil {
		t.Fatal(err)
	}
	var ops []string
	for _, op := range p.Ops {
		ops = append(ops, op.Kind+" "+op.Note+op.Dst)
	}
	slices.Sort(ops)
	eq(t, ops, []string{"create local:" + filepath.Join(dirB, "new.txt"), "edit add z", "edit drop a"})
	if r, err := s.Apply(ctx, p.ID); err != nil || !r.OK {
		t.Fatalf("apply: %v %+v", err, r)
	}
	eq(t, list(t, dirA), []string{"f.txt"}) // the shelf's to say
	eq(t, list(t, dirB), []string{"h.txt", "new.txt"})
	if len(es.edits) != 1 || len(es.edits[0].Items) != 2 || !slices.Equal(es.edits[0].Gone, []string{"a"}) {
		t.Errorf("edit = %+v", es.edits)
	}
	// A line nested put among the shelf's own: refused.
	b.render() // b/ still open
	h := strings.TrimLeft(b.lines[b.find("h.txt")], " ")
	b.del("h.txt")
	b.add(h)
	if _, err := s.Plan(ctx, []filer.Edit{{Buf: 1, Lines: b.lines, Visible: b.visible}}); err == nil || !strings.Contains(err.Error(), "cannot go here") {
		t.Errorf("plan = %v", err)
	}
}

// The lines nested from an Editor (or a labeled backend) are shown, not
// saved, where they are nested.
func TestNestFrozen(t *testing.T) {
	dir := t.TempDir()
	tree(t, dir, "f.txt")
	inner := &editShelf{shelf: &shelf{nests: map[string]string{"x": "local:" + dir}}}
	s := filer.NewSession(filer.Options{Backends: map[string]backend.Opener{
		"local": local.Opener(),
		"inner": shelfOpener(inner),
		"shelf": shelfOpener(&shelf{nests: map[string]string{"in": "inner:"}}),
	}})
	if _, err := s.Open(ctx, 1, "shelf:"); err != nil {
		t.Fatal(err)
	}
	b := &buf{t: t, s: s, n: 1}
	b.render()
	b.expand("in/")
	b.expand("x/")
	eq(t, b.shown(), []string{"in/", "  x/", "    f.txt"})
	// As it is: nothing to do.
	p, err := s.Plan(ctx, []filer.Edit{{Buf: 1, Lines: b.lines, Visible: b.visible}})
	if err != nil || len(p.Ops) != 0 {
		t.Fatalf("plan = %+v, %v", p, err)
	}
	// Renamed: refused. What is nested in it (local) is saved.
	x := b.find("x/")
	b.set(x, strings.Replace(b.lines[x], "x/", "y/", 1))
	if _, err := s.Plan(ctx, []filer.Edit{{Buf: 1, Lines: b.lines, Visible: b.visible}}); err == nil || !strings.Contains(err.Error(), "read-only") {
		t.Errorf("rename: %v", err)
	}
	b.set(x, strings.Replace(b.lines[x], "y/", "x/", 1))
	b.add("    g.txt")
	p, err = s.Plan(ctx, []filer.Edit{{Buf: 1, Lines: b.lines, Visible: b.visible}})
	if err != nil || len(p.Ops) != 1 || p.Ops[0].Dst != "local:"+filepath.Join(dir, "g.txt") {
		t.Fatalf("plan = %+v, %v", p, err)
	}
	s.Discard(p.ID)
	// Deleted: refused.
	b.del("x/")
	b.del("g.txt")
	b.del("f.txt")
	if _, err := s.Plan(ctx, []filer.Edit{{Buf: 1, Lines: b.lines, Visible: b.visible}}); err == nil {
		t.Error("a delete of a frozen line")
	}
}

// A new line under the entry of a nest is completed by the backend nested.
func TestNestComplete(t *testing.T) {
	dir := t.TempDir()
	tree(t, dir, "f.txt")
	c := &completing{}
	open := backend.OpenerFunc(func(ctx context.Context, path string) (backend.Root, error) {
		r, err := local.Opener().OpenRoot(ctx, path)
		c.Backend = r.B
		r.B = c
		return r, err
	})
	s := filer.NewSession(filer.Options{Backends: map[string]backend.Opener{
		"local": open,
		"shelf": shelfOpener(&shelf{nests: map[string]string{"a": "local:" + dir}}),
	}})
	if _, err := s.Open(ctx, 1, "shelf:"); err != nil {
		t.Fatal(err)
	}
	b := &buf{t: t, s: s, n: 1}
	b.render()
	b.expand("a/")
	s.SetDoc(1, "doc")
	lines := append(slices.Clone(b.lines), "  ne")
	if _, _, _, _, ok := s.Complete(ctx, "doc", lines, len(lines)-1, 4); !ok || c.dir != backend.Clean(dir) || c.text != "ne" {
		t.Errorf("completed in %q: %q, %v", c.dir, c.text, ok)
	}
	// At the top: the shelf, which has no completer.
	lines = append(slices.Clone(b.lines), "ne")
	if _, _, _, _, ok := s.Complete(ctx, "doc", lines, len(lines)-1, 2); ok {
		t.Error("completed the shelf")
	}
}
