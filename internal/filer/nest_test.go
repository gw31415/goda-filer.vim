package filer_test

import (
	"context"
	"errors"
	"fmt"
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
	// remove is what removing a line gone does to what it holds (ghq
	// trashes the clone of a repository); nil when the Edit does nothing.
	remove func(p string)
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
	if e.remove != nil {
		for _, p := range ed.Gone {
			e.remove(p)
		}
	}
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

// The spec of the entry of a nest opens the root it holds, by the root's
// own spec, whose parent is the entry's parent; so does the root itself
// once it was nested.
func TestNestParent(t *testing.T) {
	w := newNestWorld(t)
	// Resolved, the entry names the root it holds (not opened yet).
	r, err := w.s.Resolve(ctx, "shelf:a")
	if err != nil {
		t.Fatal(err)
	}
	if r.Spec != "shelf:a" || r.Nest != "local:"+w.dirA || !r.Dir || !r.Exists {
		t.Errorf("resolved = %+v", r)
	}
	if r, err := w.s.Resolve(ctx, "shelf:"); err != nil || r.Spec != "shelf:" || r.Nest != "" {
		t.Errorf("resolved shelf: = %+v, %v", r, err)
	}
	b := w.open(t, 1, "shelf:a")
	eq(t, b.shown(), []string{"sub/", "f.txt"})
	info, err := w.s.RootInfo(1)
	if err != nil {
		t.Fatal(err)
	}
	if info["spec"] != "local:"+w.dirA || info["parent"] != "shelf:" || info["parent_name"] != "a" || info["domain"] != "local" || info["local_path"] != w.dirA {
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
	if r, err := w.s.Resolve(ctx, "shelf:bad"); err != nil || r.Nest == "" {
		t.Errorf("resolved shelf:bad = %+v, %v (opened only when opened)", r, err)
	}
}

// A root opened by its own spec, on a session that never opened its
// host, has its own parent; Adopt of an entry that holds it makes the
// entry its host (the parent the entry's), and of one that does not
// changes nothing.
func TestNestAdopt(t *testing.T) {
	w := newNestWorld(t)
	open(t, w.s, 1, w.dirA)
	parent := func() string {
		info, err := w.s.RootInfo(1)
		if err != nil {
			t.Fatal(err)
		}
		return fmt.Sprint(info["parent"], " ", info["parent_name"])
	}
	own := parent()
	if own == "shelf: a" {
		t.Fatalf("parent before Adopt = %s", own)
	}
	for _, via := range []string{"shelf:", "shelf:b", "shelf:bad", "shelf:none", "nope:x"} {
		if w.s.Adopt(ctx, 1, via) {
			t.Errorf("Adopt %s: adopted", via)
		}
		if got := parent(); got != own {
			t.Errorf("Adopt %s: parent = %s, want %s", via, got, own)
		}
	}
	if !w.s.Adopt(ctx, 1, "shelf:a") {
		t.Error("Adopt shelf:a: not adopted")
	}
	if got := parent(); got != "shelf: a" {
		t.Errorf("Adopt shelf:a: parent = %s", got)
	}
	// A buffer that is not open: nothing.
	if w.s.Adopt(ctx, 9, "shelf:a") {
		t.Error("Adopt of buffer 9: adopted")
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

// treeNester is a tree of directories over the local files, as the tree
// of ghq is (hosts, owners and repositories), whose entries at some paths
// hold the roots of other backends. A host is a directory with nothing of
// its own, as a repository and a mount: its List is empty.
type treeNester struct {
	*local.FS
	hosts map[string]string // by path: the spec it holds
}

func (t treeNester) List(ctx context.Context, dir string) ([]backend.Entry, error) {
	if _, ok := t.hosts[dir]; ok {
		return nil, nil
	}
	return t.FS.List(ctx, dir)
}

func (t treeNester) Nest(p string) (string, bool) {
	spec, ok := t.hosts[p]
	return spec, ok
}

// nestTree: a tree (backend.Nester) whose good/ holds r1 and r2 (two
// local directories), and broken/ r3 and bad, whose root is not there.
// dest is a local directory to copy into.
type nestTree struct {
	s                *filer.Session
	tree, dirA, dirB string
	dest             string
}

func newNestTree(t *testing.T) *nestTree {
	w := &nestTree{tree: t.TempDir(), dirA: t.TempDir(), dirB: t.TempDir(), dest: t.TempDir()}
	tree(t, w.dirA, "f.txt", "sub/g.txt")
	tree(t, w.dirB, "h.txt")
	tree(t, w.tree, "good/r1/", "good/r2/", "broken/r3/", "broken/bad/")
	w.s = filer.NewSession(filer.Options{Backends: map[string]backend.Opener{
		"local": local.Opener(),
		"tree":  treeOpener(w.tree, treeHosts(w.tree, w.dirA, w.dirB), func(b backend.Backend) backend.Backend { return b }),
	}})
	return w
}

// treeHosts are the hosts of a tree: good/r1 holds dirA, good/r2 and
// broken/r3 dirB, broken/bad a directory that is not there.
func treeHosts(tree, dirA, dirB string) map[string]string {
	base := backend.Clean(tree)
	return map[string]string{
		backend.Join(base, "good/r1"):    "local:" + dirA,
		backend.Join(base, "good/r2"):    "local:" + dirB,
		backend.Join(base, "broken/r3"):  "local:" + dirB,
		backend.Join(base, "broken/bad"): "local:" + filepath.Join(dirA, "nowhere"),
	}
}

// treeOpener opens the tree of hosts at root as the backend given
// ("" opens the root), wrap making the backend of it.
func treeOpener(root string, hosts map[string]string, wrap func(backend.Backend) backend.Backend) backend.Opener {
	return backend.OpenerFunc(func(ctx context.Context, p string) (backend.Root, error) {
		if p == "" {
			p = root
		}
		r, err := local.Opener().OpenRoot(ctx, p)
		if err != nil {
			return r, err
		}
		r.B = wrap(treeNester{r.B.(*local.FS), hosts})
		return r, nil
	})
}

// editTree is a tree of hosts saved as a whole (backend.Editor), as the
// tree of ghq is; it tells the edits it was given, and remove is what
// removing a line gone does.
type editTree struct {
	treeNester
	edits  []backend.Edit
	remove func(dir string)
}

func (e *editTree) Check(_ context.Context, ed backend.Edit, _ bool) ([]backend.Change, []backend.Problem) {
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

func (e *editTree) Apply(_ context.Context, ed backend.Edit) error {
	e.edits = append(e.edits, ed)
	if e.remove != nil {
		for _, p := range ed.Gone {
			e.remove(p)
		}
	}
	return nil
}

func (w *nestTree) open(t *testing.T, n int) *buf {
	t.Helper()
	if _, err := w.s.Open(ctx, n, "tree:"); err != nil {
		t.Fatal(err)
	}
	b := &buf{t: t, s: w.s, n: n}
	b.render()
	return b
}

// A copy copies what each entry holds, opened or not: a directory of a
// Nester holds hosts whose nests were never opened (never expanded, never
// listed), and each is the root it holds, not the empty directory its
// backend lists. One whose root cannot be opened fails the copy, saying
// which; one copied into the root it holds is refused.
func TestNestCopyTreeOfHosts(t *testing.T) {
	w := newNestTree(t)
	b := w.open(t, 1)
	eq(t, b.shown(), []string{"broken/", "good/"})
	// r1 was expanded (its nest is open); r2 never was.
	b.expand("good/")
	b.expand("r1/")
	d := open(t, w.s, 2, w.dest)
	d.add(strings.TrimLeft(b.lines[b.find("good/")], " "))
	r := save(t, w.s, d)
	if len(r.Ops) != 1 || r.Ops[0].Kind != "copy" {
		t.Fatalf("ops: %+v", r.Ops)
	}
	eq(t, list(t, w.dest), []string{
		"good/", "good/r1/", "good/r1/f.txt", "good/r1/sub/", "good/r1/sub/g.txt",
		"good/r2/", "good/r2/h.txt",
	})

	// Within the backend of the tree (a Copier): entry by entry as well.
	b.add(b.id("good/") + "good2/")
	save(t, w.s, b)
	if content(t, filepath.Join(w.tree, "good2/r1/f.txt")) != "content of f.txt" ||
		content(t, filepath.Join(w.tree, "good2/r2/h.txt")) != "content of h.txt" {
		t.Errorf("good2: %q", list(t, filepath.Join(w.tree, "good2")))
	}

	// A host whose root cannot be opened: the copy fails, saying which.
	b.render()
	d.render()
	d.add(strings.TrimLeft(b.lines[b.find("broken/")], " "))
	r, err := trySave(w.s, d)
	if err != nil || r.OK || len(r.Ops) != 1 || !strings.Contains(r.Ops[0].Error, "nowhere") {
		t.Fatalf("copy of broken/: %v, %+v", err, r)
	}

	// Into the root one of them holds: refused, not copied without end
	// (the directory made before is left, as after any failed copy).
	out := filepath.Join(w.dirA, "out")
	if err := os.Mkdir(out, 0o755); err != nil {
		t.Fatal(err)
	}
	o := open(t, w.s, 3, out)
	o.add(strings.TrimLeft(b.lines[b.find("good/")], " "))
	r, err = trySave(w.s, o)
	if err != nil || r.OK || len(r.Ops) != 1 || !strings.Contains(r.Ops[0].Error, "into itself") {
		t.Fatalf("copy of good/ into its own root: %v, %+v", err, r)
	}
	eq(t, list(t, out), []string{"good/"})
	eq(t, list(t, w.tree), []string{"broken/", "broken/bad/", "broken/r3/", "good/", "good/r1/", "good/r2/", "good2/", "good2/r1/", "good2/r1/f.txt", "good2/r1/sub/", "good2/r1/sub/g.txt", "good2/r2/", "good2/r2/h.txt"})
}

// Where the entries of a copy hold each other (a cycle through two
// backends), it fails, not copying without end.
func TestNestCopyCycle(t *testing.T) {
	w := newNestWorld(t)
	b := w.open(t, 1, "shelf:")
	d := open(t, w.s, 2, t.TempDir())
	d.add(strings.TrimLeft(b.lines[b.find("other/")], " "))
	r, err := trySave(w.s, d)
	if err != nil || r.OK || len(r.Ops) != 1 || !strings.Contains(r.Ops[0].Error, "cycle") {
		t.Fatalf("copy of other/: %v, %+v", err, r)
	}
}

// openEditShelf opens a shelf saved as a whole (backend.Editor), as the
// list of the mounts and the tree of ghq are, whose a and b hold two
// local directories (a: f.txt, sub/g.txt; b: h.txt).
func openEditShelf(t *testing.T) (s *filer.Session, es *editShelf, b *buf, dirA, dirB string) {
	t.Helper()
	dirA, dirB = t.TempDir(), t.TempDir()
	tree(t, dirA, "f.txt", "sub/g.txt")
	tree(t, dirB, "h.txt")
	es = &editShelf{shelf: &shelf{nests: map[string]string{"a": "local:" + dirA, "b": "local:" + dirB}}}
	s = filer.NewSession(filer.Options{Backends: map[string]backend.Opener{
		"local": local.Opener(),
		"shelf": shelfOpener(es),
	}})
	if _, err := s.Open(ctx, 1, "shelf:"); err != nil {
		t.Fatal(err)
	}
	b = &buf{t: t, s: s, n: 1}
	b.render()
	return s, es, b, dirA, dirB
}

// opsOf is what a plan does, one line an op: an edit by its note, the
// rest by their source and destination.
func opsOf(p *filer.Plan) []string {
	var out []string
	for _, op := range p.Ops {
		switch {
		case op.Kind == "edit" || op.Kind == "warning":
			out = append(out, op.Kind+" "+op.Note)
		default:
			out = append(out, op.Kind+" "+op.Src+" > "+op.Dst)
		}
	}
	return out
}

// What was shown under a host goes with it when it leaves its place (its
// line deleted, or put in another buffer), though the root it held is
// gone meanwhile (a mount that ended): the lines under it are not
// deleted one by one, which would delete the files of the root that was
// mounted. Such a host, copied, is refused: what its line still shows
// is not there.
func TestNestHostRootGone(t *testing.T) {
	s, es, b, dirA, _ := openEditShelf(t)
	b.expand("a/")
	// The root it held is gone.
	delete(es.nests, "a")
	// Copied: refused, not an empty directory.
	dest := t.TempDir()
	d := open(t, s, 2, dest)
	d.add(strings.TrimLeft(b.lines[b.find("a/")], " "))
	_, err := s.Plan(ctx, []filer.Edit{{Buf: 2, Lines: d.lines, Visible: d.visible}})
	var pe *filer.ProblemsError
	if !errors.As(err, &pe) || pe.Problems[0].Code != "nest" || !strings.Contains(err.Error(), "no more") {
		t.Fatalf("copy of a host whose root is gone: %v", err)
	}
	// Its line deleted (with the lines under it): what was under it goes
	// with it.
	b.lines = b.lines[b.find("b/"):]
	p, err := s.Plan(ctx, []filer.Edit{{Buf: 1, Lines: b.lines, Visible: b.visible}})
	if err != nil {
		t.Fatal(err)
	}
	eq(t, opsOf(p), []string{"edit drop a"})
	if r, err := s.Apply(ctx, p.ID); err != nil || !r.OK {
		t.Fatalf("apply: %v %+v", err, r)
	}
	eq(t, list(t, dirA), []string{"f.txt", "sub/", "sub/g.txt"})
	eq(t, list(t, dest), nil)
	if len(es.edits) != 1 || !slices.Equal(es.edits[0].Gone, []string{"a"}) {
		t.Errorf("edit = %+v", es.edits)
	}

	// Cut with the lines under it and put in another buffer: it leaves
	// its place the same way, its root being there or not.
	s, _, b, _, _ = openEditShelf(t)
	b.expand("a/")
	dest = t.TempDir()
	d = open(t, s, 2, dest)
	d.add(strings.TrimLeft(b.lines[b.find("a/")], " "))
	b.lines = b.lines[b.find("b/"):]
	p, err = s.Plan(ctx, []filer.Edit{
		{Buf: 1, Lines: b.lines, Visible: b.visible},
		{Buf: 2, Lines: d.lines, Visible: d.visible},
	})
	if err != nil {
		t.Fatal(err)
	}
	eq(t, opsOf(p), []string{"edit drop a", "copy shelf:a > local:" + filepath.Join(dest, "a")})
	s.Discard(p.ID)

	// Under a host that stays where it is, a line deleted is deleted.
	s, _, b, dirA, _ = openEditShelf(t)
	b.expand("a/")
	b.del("f.txt")
	p, err = s.Plan(ctx, []filer.Edit{{Buf: 1, Lines: b.lines, Visible: b.visible}})
	if err != nil {
		t.Fatal(err)
	}
	eq(t, opsOf(p), []string{"delete local:" + filepath.Join(dirA, "f.txt") + " > "})
	s.Discard(p.ID)
}

// A copy or a move out of what an Editor's edit of the same save deletes
// is made before the edit. The line of a repository deleted in the tree
// of ghq and put in a local buffer is the way to move the repository out
// of ghq; the edit (the clone to the trash) ran first, and the copy
// failed on a clone already gone, leaving nothing where it was to go.
func TestNestOutOfEditorsDelete(t *testing.T) {
	s, es, b, dirA, _ := openEditShelf(t)
	es.remove = func(p string) {
		os.RemoveAll(strings.TrimPrefix(es.nests[p], "local:"))
	}
	dest := t.TempDir()
	d := open(t, s, 2, dest)
	d.add(strings.TrimLeft(b.lines[b.find("a/")], " "))
	b.del("a/")
	p, err := s.Plan(ctx, []filer.Edit{
		{Buf: 1, Lines: b.lines, Visible: b.visible},
		{Buf: 2, Lines: d.lines, Visible: d.visible},
	})
	if err != nil {
		t.Fatal(err)
	}
	eq(t, opsOf(p), []string{"edit drop a", "copy shelf:a > local:" + filepath.Join(dest, "a")})
	r, err := s.Apply(ctx, p.ID)
	if err != nil || !r.OK {
		t.Fatalf("apply: %v %+v", err, r)
	}
	eq(t, list(t, dest), []string{"a/", "a/f.txt", "a/sub/", "a/sub/g.txt"})
	if content(t, filepath.Join(dest, "a/f.txt")) != "content of f.txt" {
		t.Error("not the same content")
	}
	if _, err := os.Stat(dirA); !os.IsNotExist(err) {
		t.Errorf("the edit did not remove the clone: %v", err)
	}
	if len(r.Left) != 0 {
		t.Errorf("left: %q", r.Left)
	}

	// Cut with the lines under it and put there: the same, whole.
	s, es, b, _, _ = openEditShelf(t)
	es.remove = func(p string) {
		os.RemoveAll(strings.TrimPrefix(es.nests[p], "local:"))
	}
	dest = t.TempDir()
	d = open(t, s, 2, dest)
	b.expand("a/")
	block := slices.Clone(b.lines[:b.find("b/")])
	b.lines = b.lines[b.find("b/"):]
	d.lines = append(d.lines, block...)
	save(t, s, b, d)
	eq(t, list(t, dest), []string{"a/", "a/f.txt", "a/sub/", "a/sub/g.txt"})

	// A line from under it moved out in the same save: before the edit
	// too. The edit deletes the host alone, and this Editor's leaves the
	// root it held: the file is removed from it, as a move does (one that
	// removes the root, as ghq's, finds nothing to remove).
	s, es, b, dirA, _ = openEditShelf(t)
	dest = t.TempDir()
	d = open(t, s, 2, dest)
	b.expand("a/")
	f := strings.TrimLeft(b.lines[b.find("f.txt")], " ")
	b.lines = b.lines[b.find("b/"):] // a/ and the lines under it
	d.add(f)
	p, err = s.Plan(ctx, []filer.Edit{
		{Buf: 1, Lines: b.lines, Visible: b.visible},
		{Buf: 2, Lines: d.lines, Visible: d.visible},
	})
	if err != nil {
		t.Fatal(err)
	}
	eq(t, opsOf(p), []string{"edit drop a", "move local:" + filepath.Join(dirA, "f.txt") + " > local:" + filepath.Join(dest, "f.txt")})
	if r, err := s.Apply(ctx, p.ID); err != nil || !r.OK {
		t.Fatalf("apply: %v %+v", err, r)
	}
	eq(t, list(t, dest), []string{"f.txt"})
	eq(t, list(t, dest), []string{"f.txt"})
	eq(t, list(t, dirA), []string{"sub/", "sub/g.txt"}) // this Editor removes nothing: moved, the file left
	if len(es.edits) != 1 || !slices.Equal(es.edits[0].Gone, []string{"a"}) {
		t.Errorf("edit = %+v", es.edits)
	}

	// Under a directory the save makes: copied beside the nearest one
	// that is there, put in place after.
	s, es, b, _, _ = openEditShelf(t)
	es.remove = func(p string) {
		os.RemoveAll(strings.TrimPrefix(es.nests[p], "local:"))
	}
	dest = t.TempDir()
	d = open(t, s, 2, dest)
	host := strings.TrimLeft(b.lines[b.find("a/")], " ")
	d.add("new/")
	d.add("  " + host)
	b.del("a/")
	r = save(t, s, b, d)
	eq(t, list(t, dest), []string{"new/", "new/a/", "new/a/f.txt", "new/a/sub/", "new/a/sub/g.txt"})
	if len(r.Left) != 0 {
		t.Errorf("left: %q", r.Left)
	}

	// Into the root a deleted host holds: refused, as nothing may be
	// left there.
	s, _, b, dirA, _ = openEditShelf(t)
	b.expand("a/")
	in := open(t, s, 3, filepath.Join(dirA, "sub"))
	in.add("new.txt")
	b.lines = b.lines[b.find("b/"):]
	_, err = s.Plan(ctx, []filer.Edit{
		{Buf: 1, Lines: b.lines, Visible: b.visible},
		{Buf: 3, Lines: in.lines, Visible: in.visible},
	})
	var pe *filer.ProblemsError
	if !errors.As(err, &pe) || len(pe.Problems) != 1 || pe.Problems[0].Code != "nest-gone" || pe.Problems[0].Buf != 3 {
		t.Fatalf("a new line in a nest the save deletes: %v", err)
	}
	eq(t, list(t, dirA), []string{"f.txt", "sub/", "sub/g.txt"})

	// An owner of ghq (a directory of the tree, an Editor's entry) cut
	// with its repositories expanded and put in another buffer: the
	// repositories go with it, each what it holds.
	root, dirA, dirB := t.TempDir(), t.TempDir(), t.TempDir()
	tree(t, dirA, "f.txt")
	tree(t, dirB, "h.txt")
	tree(t, root, "good/r1/", "good/r2/", "broken/r3/", "broken/bad/")
	et := &editTree{}
	*et = editTree{treeNester: treeNester{FS: local.New(), hosts: treeHosts(root, dirA, dirB)}}
	hosts := et.hosts
	et.remove = func(dir string) {
		// As ghq: the repository goes, its clone with it.
		os.RemoveAll("/" + filepath.FromSlash(dir))
		if spec, ok := hosts[dir]; ok {
			os.RemoveAll(strings.TrimPrefix(spec, "local:"))
		}
	}
	s = filer.NewSession(filer.Options{Backends: map[string]backend.Opener{
		"local": local.Opener(),
		"tree": treeOpener(root, hosts, func(b backend.Backend) backend.Backend {
			et.treeNester = b.(treeNester)
			return et
		}),
	}})
	if _, err := s.Open(ctx, 1, "tree:"); err != nil {
		t.Fatal(err)
	}
	o := &buf{t: t, s: s, n: 1}
	o.render()
	eq(t, o.shown(), []string{"broken/", "good/"})
	o.expand("good/")
	block = slices.Clone(o.lines[o.find("good/"):])
	o.lines = o.lines[:o.find("good/")]
	dest = t.TempDir()
	d = open(t, s, 2, dest)
	d.lines = append(d.lines, block...)
	base := backend.Clean(root)
	p, err = s.Plan(ctx, []filer.Edit{
		{Buf: 1, Lines: o.lines, Visible: o.visible},
		{Buf: 2, Lines: d.lines, Visible: d.visible},
	})
	if err != nil {
		t.Fatal(err)
	}
	eq(t, opsOf(p), []string{
		"edit drop " + base + "/good", "edit drop " + base + "/good/r1", "edit drop " + base + "/good/r2",
		"copy tree:/" + base + "/good > local:" + filepath.Join(dest, "good"),
		"copy tree:/" + base + "/good/r1 > local:" + filepath.Join(dest, "good", "r1"),
		"copy tree:/" + base + "/good/r2 > local:" + filepath.Join(dest, "good", "r2"),
	})
	r, err = s.Apply(ctx, p.ID)
	if err != nil || !r.OK {
		for _, op := range r.Ops {
			t.Logf("%s %s -> %s: %s %s", op.Kind, op.Src, op.Dst, op.Status, op.Error)
		}
		t.Fatalf("apply: %v %+v", err, r)
	}
	eq(t, list(t, dest), []string{"good/", "good/r1/", "good/r1/f.txt", "good/r2/", "good/r2/h.txt"})
	eq(t, list(t, root), []string{"broken/", "broken/bad/", "broken/r3/"})
	if len(r.Left) != 0 {
		t.Errorf("left: %q", r.Left)
	}
}

// Two hosts of one root (two mounts of one directory), one of them
// deleted in the save: the root stays, held by the other, and a line goes
// in it under the other.
func TestNestTwoHostsOneRoot(t *testing.T) {
	s, es, b, dirA, _ := openEditShelf(t)
	es.nests["b"] = "local:" + dirA
	b.render()
	eq(t, b.shown(), []string{"a/", "b/"})
	b.expand("a/")
	b.expand("b/")
	// a/ cut with the lines under it; a new line under b/.
	i := b.find("a/")
	b.lines = slices.Delete(b.lines, i, i+3)
	b.lines = slices.Insert(b.lines, b.find("b/")+1, "  new.txt")
	save(t, s, b)
	eq(t, list(t, dirA), []string{"f.txt", "new.txt", "sub/", "sub/g.txt"})
}

// Expand is asked of the buffer whose entry it is: a line of another
// buffer (a stale ID, one put in from elsewhere) is not expanded here at
// any depth. A line of the buffer is, under a nest too, and so is a line
// of a buffer opened on the root an entry holds.
func TestNestExpandOfTheView(t *testing.T) {
	w := newNestWorld(t)
	b := w.open(t, 1, "shelf:")
	o := open(t, w.s, 2, w.dirA)
	sub := o.idOf("sub/")
	if _, err := w.s.Expand(ctx, 1, sub, 1, filer.State{}, false); err == nil || !strings.Contains(err.Error(), "unknown entry") {
		t.Fatalf("a directory of another buffer expanded: %v", err)
	}
	// Its own entry, at any depth.
	if ls, err := w.s.Expand(ctx, 1, b.idOf("a/"), 3, filer.State{}, true); err != nil || len(ls) != 3 {
		t.Errorf("its own entry: %d lines, %v", len(ls), err)
	}
	// A line under a nest of the buffer.
	b.expand("a/")
	if _, err := w.s.Expand(ctx, 1, sub, 2, filer.State{Expanded: b.expanded}, false); err != nil {
		t.Errorf("under the nest: %v", err)
	}
	// A buffer opened on the root an entry holds: its lines are its own;
	// the entry and its sisters are not.
	w.open(t, 3, "shelf:a")
	if _, err := w.s.Expand(ctx, 3, sub, 1, filer.State{}, false); err != nil {
		t.Errorf("in the buffer of the root: %v", err)
	}
	for _, name := range []string{"a/", "b/"} {
		if _, err := w.s.Expand(ctx, 3, b.idOf(name), 1, filer.State{}, false); err == nil || !strings.Contains(err.Error(), "unknown entry") {
			t.Errorf("%s expanded in the buffer of the root it holds: %v", name, err)
		}
	}
	if _, err := w.s.Expand(ctx, 3, o.idOf("f.txt"), 1, filer.State{}, false); err == nil || strings.Contains(err.Error(), "unknown entry") {
		t.Errorf("a file: %v", err)
	}
}

// Where roots nest each other (A: holds B:, B: holds A:), both opened,
// the parent of such a root goes up no further than once: parentOf used
// to recurse until the stack was gone.
func TestNestParentCycle(t *testing.T) {
	a := &shelf{nests: map[string]string{"": "b:"}}
	b := &shelf{nests: map[string]string{"": "a:"}}
	s := filer.NewSession(filer.Options{Backends: map[string]backend.Opener{
		"a": shelfOpener(a),
		"b": shelfOpener(b),
	}})
	if _, err := s.Open(ctx, 1, "a:"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Open(ctx, 2, "b:"); err != nil {
		t.Fatal(err)
	}
	// A ring has no end to go to: each spec is its own root.
	for n, spec := range map[int]string{1: "a:", 2: "b:"} {
		if info, err := s.RootInfo(n); err != nil || info["spec"] != spec {
			t.Errorf("buffer %d: %v %v", n, info, err)
		}
	}
	for _, n := range []int{1, 2} {
		info, err := s.RootInfo(n)
		if err != nil {
			t.Fatal(err)
		}
		if _, has := info["parent"]; has {
			t.Errorf("buffer %d: a parent of roots that nest each other: %v", n, info)
		}
	}
}

// localShelf is a shelf whose directories hold local directories
// (backend.LocalNester, and no Nester): it names no domain.
type localShelf struct {
	sh   *shelf
	dirs map[string]string
}

func newLocalShelf(dirs map[string]string) localShelf {
	sh := &shelf{nests: map[string]string{}}
	for name := range dirs {
		sh.nests[name] = ""
	}
	return localShelf{sh: sh, dirs: dirs}
}

func (s localShelf) Info() backend.Info { return s.sh.Info() }
func (s localShelf) Stat(c context.Context, p string) (backend.Entry, error) {
	return s.sh.Stat(c, p)
}
func (s localShelf) List(c context.Context, p string) ([]backend.Entry, error) {
	return s.sh.List(c, p)
}
func (s localShelf) Open(c context.Context, p string) (io.ReadCloser, error) {
	return s.sh.Open(c, p)
}
func (s localShelf) NestLocal(p string) (string, bool) {
	d, ok := s.dirs[p]
	return d, ok
}

// A LocalNester's directory holds a local directory, nested from the
// LocalOpener of the options under whatever domain it is given; with
// none, or two, the line says so and stays closed.
func TestNestLocal(t *testing.T) {
	dir := t.TempDir()
	tree(t, dir, "f.txt")
	ls := newLocalShelf(map[string]string{"a": dir})
	s := filer.NewSession(filer.Options{Backends: map[string]backend.Opener{
		"files": local.Opener(),
		"plain": plainOpener(), // opens local paths too, but is no LocalOpener
		"shelf": shelfOpener(ls),
	}})
	w := &nestWorld{s: s}
	b := w.open(t, 1, "shelf:")
	host, err := s.Entry(b.idOf("a/"))
	if err != nil {
		t.Fatal(err)
	}
	if host.Nest != "files:"+filepath.ToSlash(dir) || !host.Dir {
		t.Errorf("host = %+v", host)
	}
	b.expand("a/")
	eq(t, b.shown(), []string{"a/", "  f.txt"})
	e, _ := s.Entry(b.idOf("f.txt"))
	if e.Domain != "files" || e.Spec != "files:"+filepath.ToSlash(filepath.Join(dir, "f.txt")) {
		t.Errorf("nested entry = %+v", e)
	}

	s2 := filer.NewSession(filer.Options{Backends: map[string]backend.Opener{
		"plain": plainOpener(),
		"shelf": shelfOpener(ls),
	}})
	w2 := &nestWorld{s: s2}
	b2 := w2.open(t, 1, "shelf:")
	id := b2.idOf("a/")
	if _, err := s2.Expand(ctx, 1, id, 1, filer.State{}, false); err == nil || !strings.Contains(err.Error(), "local") {
		t.Errorf("expanded with no local opener: %v", err)
	}
	lines, err := s2.Render(ctx, 1, filer.State{Expanded: []int{id}})
	if err != nil {
		t.Fatal(err)
	}
	if len(lines) != 1 || lines[0].Expanded || lines[0].Mark.Group != "DiagnosticError" {
		t.Errorf("lines = %+v", lines)
	}

	// Two domains of the local files: which is meant cannot be told.
	s3 := filer.NewSession(filer.Options{Backends: map[string]backend.Opener{
		"files": local.Opener(),
		"more":  local.Opener(),
		"shelf": shelfOpener(ls),
	}})
	w3 := &nestWorld{s: s3}
	b3 := w3.open(t, 1, "shelf:")
	if _, err := s3.Expand(ctx, 1, b3.idOf("a/"), 1, filer.State{}, false); err == nil || !strings.Contains(err.Error(), "files, more") {
		t.Errorf("expanded with two local openers: %v", err)
	}
}

// A host deleted whose nest was never opened (its line not expanded)
// still holds its root: a file moved out of that root through a buffer
// of it opened as a local directory is copied aside before the edit, and
// a line put in it is refused. The roots are asked of the backend.
func TestNestGoneUnopened(t *testing.T) {
	s, es, b, dirA, _ := openEditShelf(t)
	es.remove = func(p string) {
		os.RemoveAll(strings.TrimPrefix(es.nests[p], "local:"))
	}
	in := open(t, s, 2, dirA)
	dest := t.TempDir()
	d := open(t, s, 3, dest)
	d.add(strings.TrimLeft(in.lines[in.find("f.txt")], " "))
	in.del("f.txt")
	b.del("a/")
	p, err := s.Plan(ctx, []filer.Edit{
		{Buf: 1, Lines: b.lines, Visible: b.visible},
		{Buf: 2, Lines: in.lines, Visible: in.visible},
		{Buf: 3, Lines: d.lines, Visible: d.visible},
	})
	if err != nil {
		t.Fatal(err)
	}
	eq(t, opsOf(p), []string{"edit drop a", "move local:" + filepath.Join(dirA, "f.txt") + " > local:" + filepath.Join(dest, "f.txt")})
	r, err := s.Apply(ctx, p.ID)
	if err != nil || !r.OK {
		for _, op := range r.Ops {
			t.Logf("%s %s -> %s: %s %s", op.Kind, op.Src, op.Dst, op.Status, op.Error)
		}
		t.Fatalf("apply: %v", err)
	}
	eq(t, list(t, dest), []string{"f.txt"})
	if content(t, filepath.Join(dest, "f.txt")) != "content of f.txt" {
		t.Error("not the same content")
	}
	if _, err := os.Stat(dirA); !os.IsNotExist(err) {
		t.Errorf("the edit did not remove the clone: %v", err)
	}

	// A line put in it: refused.
	s, _, b, dirA, _ = openEditShelf(t)
	in = open(t, s, 2, filepath.Join(dirA, "sub"))
	in.add("new.txt")
	b.del("a/")
	_, err = s.Plan(ctx, []filer.Edit{
		{Buf: 1, Lines: b.lines, Visible: b.visible},
		{Buf: 2, Lines: in.lines, Visible: in.visible},
	})
	var pe *filer.ProblemsError
	if !errors.As(err, &pe) || len(pe.Problems) != 1 || pe.Problems[0].Code != "nest-gone" || pe.Problems[0].Buf != 2 {
		t.Fatalf("a new line in a nest the save deletes: %v", err)
	}
	eq(t, list(t, dirA), []string{"f.txt", "sub/", "sub/g.txt"})
}

// A line deleted under a host renamed in its own backend: refused, not
// dropped (it would not be deleted) nor run (before or after the move).
func TestNestMovedHostDeletes(t *testing.T) {
	s, _, b, dirA, _ := openEditShelf(t)
	b.expand("a/")
	b.del("f.txt")
	b.set(b.find("a/"), b.id("a/")+"c/")
	_, err := s.Plan(ctx, []filer.Edit{{Buf: 1, Lines: b.lines, Visible: b.visible}})
	var pe *filer.ProblemsError
	if !errors.As(err, &pe) || !slices.ContainsFunc(pe.Problems, func(p filer.Problem) bool { return p.Code == "nest-moved" }) {
		t.Fatalf("a deletion under a renamed host: %v", err)
	}
	eq(t, list(t, dirA), []string{"f.txt", "sub/", "sub/g.txt"})
}

// A copy of a directory that has in it the root of a host the save
// deletes is of the directory as it is: made before the edit. A move of
// it, and a deletion in a buffer of the root, are refused.
func TestNestGoneInside(t *testing.T) {
	base, dest := t.TempDir(), t.TempDir()
	clone := filepath.Join(base, "top", "clone")
	tree(t, clone, "f.txt", "sub/g.txt")
	start := func() (*filer.Session, *buf, *buf) {
		es := &editShelf{shelf: &shelf{nests: map[string]string{"a": "local:" + clone}}}
		es.remove = func(p string) { os.RemoveAll(strings.TrimPrefix(es.nests[p], "local:")) }
		s := filer.NewSession(filer.Options{Backends: map[string]backend.Opener{
			"local": local.Opener(),
			"shelf": shelfOpener(es),
		}})
		if _, err := s.Open(ctx, 1, "shelf:"); err != nil {
			t.Fatal(err)
		}
		b := &buf{t: t, s: s, n: 1}
		b.render()
		return s, b, open(t, s, 2, base)
	}

	s, b, p := start()
	d := open(t, s, 3, dest)
	d.add(strings.TrimLeft(p.lines[p.find("top/")], " "))
	b.del("a/")
	pl, err := s.Plan(ctx, []filer.Edit{
		{Buf: 1, Lines: b.lines, Visible: b.visible},
		{Buf: 2, Lines: p.lines, Visible: p.visible},
		{Buf: 3, Lines: d.lines, Visible: d.visible},
	})
	if err != nil {
		t.Fatal(err)
	}
	r, err := s.Apply(ctx, pl.ID)
	if err != nil || !r.OK {
		for _, op := range r.Ops {
			t.Logf("%s %s -> %s: %s %s", op.Kind, op.Src, op.Dst, op.Status, op.Error)
		}
		t.Fatalf("apply: %v", err)
	}
	eq(t, list(t, dest), []string{"top/", "top/clone/", "top/clone/f.txt", "top/clone/sub/", "top/clone/sub/g.txt"})
	if _, err := os.Stat(clone); !os.IsNotExist(err) {
		t.Errorf("the edit did not remove the clone: %v", err)
	}

	refused := func(s *filer.Session, what string, edits []filer.Edit, buf int) {
		t.Helper()
		_, err := s.Plan(ctx, edits)
		var pe *filer.ProblemsError
		if !errors.As(err, &pe) || !slices.ContainsFunc(pe.Problems, func(p filer.Problem) bool { return p.Code == "nest-gone" && p.Buf == buf }) {
			t.Fatalf("%s: %v", what, err)
		}
	}
	tree(t, clone, "f.txt", "sub/g.txt")
	s, b, p = start()
	p.set(p.find("top/"), p.id("top/")+"moved/")
	b.del("a/")
	refused(s, "a move of a directory with the root in it", []filer.Edit{
		{Buf: 1, Lines: b.lines, Visible: b.visible},
		{Buf: 2, Lines: p.lines, Visible: p.visible},
	}, 2)

	s, b, _ = start()
	in := open(t, s, 3, clone)
	in.del("f.txt")
	b.del("a/")
	refused(s, "a deletion in a buffer of the root", []filer.Edit{
		{Buf: 1, Lines: b.lines, Visible: b.visible},
		{Buf: 3, Lines: in.lines, Visible: in.visible},
	}, 3)
	eq(t, list(t, clone), []string{"f.txt", "sub/", "sub/g.txt"})

	// Shown in a buffer above the root: refused there all the same.
	s, b, p = start()
	p.expand("top/")
	p.expand("clone/")
	p.del("f.txt")
	b.del("a/")
	refused(s, "a deletion in the root shown from above", []filer.Edit{
		{Buf: 1, Lines: b.lines, Visible: b.visible},
		{Buf: 2, Lines: p.lines, Visible: p.visible},
	}, 2)
	eq(t, list(t, clone), []string{"f.txt", "sub/", "sub/g.txt"})
}

// editLocalShelf is a localShelf saved as a whole (as editShelf is).
type editLocalShelf struct {
	localShelf
	remove func(p string)
}

func (e editLocalShelf) Check(c context.Context, ed backend.Edit, quick bool) ([]backend.Change, []backend.Problem) {
	return (&editShelf{}).Check(c, ed, quick)
}

func (e editLocalShelf) Apply(_ context.Context, ed backend.Edit) error {
	for _, p := range ed.Gone {
		e.remove(p)
	}
	return nil
}

// A root no domain can be told of (two serve the local files) is known
// by its local directory: a file moved out of it through one of them is
// copied aside before the edit deletes it.
func TestNestGoneTwoLocals(t *testing.T) {
	dir, dest := t.TempDir(), t.TempDir()
	tree(t, dir, "f.txt")
	s := filer.NewSession(filer.Options{Backends: map[string]backend.Opener{
		"files": local.Opener(),
		"more":  local.Opener(),
		"shelf": shelfOpener(editLocalShelf{newLocalShelf(map[string]string{"a": dir}), func(string) { os.RemoveAll(dir) }}),
	}})
	w := &nestWorld{s: s}
	b := w.open(t, 1, "shelf:")
	in := w.open(t, 2, "more:"+filepath.ToSlash(dir))
	d := w.open(t, 3, "files:"+filepath.ToSlash(dest))
	d.add(strings.TrimLeft(in.lines[in.find("f.txt")], " "))
	in.del("f.txt")
	b.del("a/")
	pl, err := s.Plan(ctx, []filer.Edit{
		{Buf: 1, Lines: b.lines, Visible: b.visible},
		{Buf: 2, Lines: in.lines, Visible: in.visible},
		{Buf: 3, Lines: d.lines, Visible: d.visible},
	})
	if err != nil {
		t.Fatal(err)
	}
	r, err := s.Apply(ctx, pl.ID)
	if err != nil || !r.OK {
		for _, op := range r.Ops {
			t.Logf("%s %s -> %s: %s %s", op.Kind, op.Src, op.Dst, op.Status, op.Error)
		}
		t.Fatalf("apply: %v", err)
	}
	eq(t, list(t, dest), []string{"f.txt"})
	if content(t, filepath.Join(dest, "f.txt")) != "content of f.txt" {
		t.Error("not the same content")
	}
}

// Two hosts of one root, the other opened once and closed: cut with the
// lines under it, a host leaves alone (what was under it is not deleted
// one by one from the root the other holds).
func TestNestTwoHostsOtherClosed(t *testing.T) {
	s, es, b, dirA, _ := openEditShelf(t)
	es.nests["b"] = "local:" + dirA
	b.render()
	b.expand("b/")
	b.expanded = nil
	b.render()
	b.expand("a/")
	i := b.find("a/")
	b.lines = slices.Delete(b.lines, i, i+3)
	p, err := s.Plan(ctx, []filer.Edit{{Buf: 1, Lines: b.lines, Visible: b.visible}})
	if err != nil {
		t.Fatal(err)
	}
	eq(t, opsOf(p), []string{"edit drop a"})
	s.Discard(p.ID)
	eq(t, list(t, dirA), []string{"f.txt", "sub/", "sub/g.txt"})
}

// repoTree is a tree of directories over the local files whose
// directories with a .git in them hold themselves (backend.LocalNester),
// saved as a whole as the tree of ghq is: a line gone removes every one
// of those in it, as it finds them on the disk when the edit is made.
type repoTree struct{ *local.FS }

func isRepoDir(dir string) bool {
	_, err := os.Stat(filepath.Join(dir, ".git"))
	return err == nil
}

func (t repoTree) List(ctx context.Context, dir string) ([]backend.Entry, error) {
	if lp, _ := t.LocalPath(dir); isRepoDir(lp) {
		return nil, nil
	}
	return t.FS.List(ctx, dir)
}

func (t repoTree) NestLocal(p string) (string, bool) {
	lp, _ := t.LocalPath(p)
	return lp, isRepoDir(lp)
}

func (t repoTree) Check(c context.Context, ed backend.Edit, quick bool) ([]backend.Change, []backend.Problem) {
	return (&editShelf{}).Check(c, ed, quick)
}

func (t repoTree) Apply(_ context.Context, ed backend.Edit) error {
	for _, p := range ed.Gone {
		lp, _ := t.LocalPath(p)
		filepath.WalkDir(lp, func(full string, d fs.DirEntry, err error) error {
			if err == nil && d.IsDir() && isRepoDir(full) {
				os.RemoveAll(full)
				return filepath.SkipDir
			}
			return nil
		})
	}
	return nil
}

// A copy made first (it has in it a root the save deletes, or its source
// goes with one) is made where the Editor's edit deletes nothing: not in
// the directory it deletes, whose repositories it finds on the disk then,
// the copy among them.
func TestNestStagedOutOfGone(t *testing.T) {
	start := func() (*filer.Session, string, *buf, *buf) {
		root := t.TempDir()
		tree(t, root, "github.com/alice/notes.txt", "github.com/alice/r/.git/HEAD", "github.com/alice/r/f.txt")
		s := filer.NewSession(filer.Options{Backends: map[string]backend.Opener{
			"local": local.Opener(),
			"repos": backend.OpenerFunc(func(c context.Context, p string) (backend.Root, error) {
				r, err := local.Opener().OpenRoot(c, root)
				if err != nil {
					return r, err
				}
				r.B = repoTree{r.B.(*local.FS)}
				return r, nil
			}),
		}})
		w := &nestWorld{s: s}
		b := w.open(t, 1, "repos:")
		return s, root, b, open(t, s, 2, filepath.Join(root, "github.com"))
	}
	apply := func(s *filer.Session, edits []filer.Edit) {
		t.Helper()
		pl, err := s.Plan(ctx, edits)
		if err != nil {
			t.Fatal(err)
		}
		r, err := s.Apply(ctx, pl.ID)
		if err != nil || !r.OK {
			for _, op := range r.Ops {
				t.Logf("%s %s -> %s: %s %s", op.Kind, op.Src, op.Dst, op.Status, op.Error)
			}
			t.Fatalf("apply: %v", err)
		}
		if len(r.Left) != 0 {
			t.Errorf("left: %v", r.Left)
		}
	}

	// A copy of what has the root in it, within one backend.
	s, root, b, p := start()
	dest := t.TempDir()
	d := open(t, s, 3, dest)
	d.add(strings.TrimLeft(p.lines[p.find("alice/")], " "))
	b.del("github.com/")
	apply(s, []filer.Edit{
		{Buf: 1, Lines: b.lines, Visible: b.visible},
		{Buf: 2, Lines: p.lines, Visible: p.visible},
		{Buf: 3, Lines: d.lines, Visible: d.visible},
	})
	eq(t, list(t, dest), []string{"alice/", "alice/notes.txt", "alice/r/", "alice/r/.git/", "alice/r/.git/HEAD", "alice/r/f.txt"})
	eq(t, list(t, root), []string{"github.com/", "github.com/alice/", "github.com/alice/notes.txt"})

	// The root renamed: its source goes with the edit, and it is copied
	// aside.
	s, root, b, p = start()
	p.expand("alice/")
	p.set(p.find("r/"), "  "+p.id("r/")+"r2/")
	b.del("github.com/")
	apply(s, []filer.Edit{
		{Buf: 1, Lines: b.lines, Visible: b.visible},
		{Buf: 2, Lines: p.lines, Visible: p.visible},
	})
	eq(t, list(t, root), []string{"github.com/", "github.com/alice/", "github.com/alice/notes.txt", "github.com/alice/r2/", "github.com/alice/r2/.git/", "github.com/alice/r2/.git/HEAD", "github.com/alice/r2/f.txt"})
}

// A line deleted in a buffer that did not show the host under which it
// was is a deletion of its own: the host leaving its place (put in a
// buffer of another backend, its root going with the edit) does not take
// it along, and as its root goes it is refused, the nest opened before or
// not.
func TestNestLeftHostElsewhere(t *testing.T) {
	s, es, b, dirA, _ := openEditShelf(t)
	es.remove = func(p string) { os.RemoveAll(strings.TrimPrefix(es.nests[p], "local:")) }
	b.expand("a/")
	b.expanded = nil
	b.render()
	in := open(t, s, 2, dirA)
	in.del("f.txt")
	d := open(t, s, 3, t.TempDir())
	d.add(strings.TrimLeft(b.lines[b.find("a/")], " "))
	b.del("a/")
	_, err := s.Plan(ctx, []filer.Edit{
		{Buf: 1, Lines: b.lines, Visible: b.visible},
		{Buf: 2, Lines: in.lines, Visible: in.visible},
		{Buf: 3, Lines: d.lines, Visible: d.visible},
	})
	var pe *filer.ProblemsError
	if !errors.As(err, &pe) || !slices.ContainsFunc(pe.Problems, func(p filer.Problem) bool { return p.Code == "nest-gone" && p.Buf == 2 }) {
		t.Fatalf("a deletion in a buffer of the root of a host put elsewhere: %v", err)
	}
	eq(t, list(t, dirA), []string{"f.txt", "sub/", "sub/g.txt"})
}

// mergeTree is a tree of directories over several local directories side
// by side (as ghq's roots are), the first that has a path showing it:
// its directories with a .git hold themselves, and a line gone removes
// every one of those in it, in all the roots (backend.MultiLocalizer).
type mergeTree struct{ roots []string }

func (t mergeTree) Info() backend.Info { return backend.Info{Name: "merge"} }

func (t mergeTree) at(p string) (string, bool) {
	for _, r := range t.roots {
		full := filepath.Join(r, filepath.FromSlash(p))
		if _, err := os.Lstat(full); err == nil {
			return full, true
		}
	}
	return "", false
}

func (t mergeTree) Stat(_ context.Context, p string) (backend.Entry, error) {
	if p == "" {
		return backend.Entry{Type: backend.Dir, Size: -1}, nil
	}
	full, ok := t.at(p)
	if !ok {
		return backend.Entry{}, fs.ErrNotExist
	}
	fi, err := os.Stat(full)
	if err != nil {
		return backend.Entry{}, err
	}
	if fi.IsDir() {
		return backend.Entry{Name: backend.Base(p), Type: backend.Dir, Size: -1}, nil
	}
	return backend.Entry{Name: backend.Base(p), Size: fi.Size()}, nil
}

func (t mergeTree) List(_ context.Context, dir string) ([]backend.Entry, error) {
	if full, ok := t.at(dir); ok && dir != "" && isRepoDir(full) {
		return nil, nil
	}
	var out []backend.Entry
	seen := map[string]bool{}
	for _, r := range t.roots {
		des, _ := os.ReadDir(filepath.Join(r, filepath.FromSlash(dir)))
		for _, de := range des {
			if seen[de.Name()] {
				continue
			}
			seen[de.Name()] = true
			e := backend.Entry{Name: de.Name(), Size: 0}
			if de.IsDir() {
				e.Type, e.Size = backend.Dir, -1
			}
			out = append(out, e)
		}
	}
	return out, nil
}

func (t mergeTree) Open(context.Context, string) (io.ReadCloser, error) {
	return nil, backend.ErrNotSupported
}

func (t mergeTree) LocalPath(p string) (string, bool) {
	if full, ok := t.at(p); ok {
		return full, true
	}
	return filepath.Join(t.roots[0], filepath.FromSlash(p)), true
}

func (t mergeTree) LocalPaths(p string) []string {
	var out []string
	for _, r := range t.roots {
		full := filepath.Join(r, filepath.FromSlash(p))
		if _, err := os.Lstat(full); err == nil {
			out = append(out, full)
		}
	}
	return out
}

func (t mergeTree) NestLocal(p string) (string, bool) {
	full, ok := t.at(p)
	return full, ok && isRepoDir(full)
}

func (t mergeTree) Check(c context.Context, ed backend.Edit, quick bool) ([]backend.Change, []backend.Problem) {
	return (&editShelf{}).Check(c, ed, quick)
}

func (t mergeTree) Apply(_ context.Context, ed backend.Edit) error {
	for _, p := range ed.Gone {
		for _, lp := range t.LocalPaths(p) {
			filepath.WalkDir(lp, func(full string, d fs.DirEntry, err error) error {
				if err == nil && d.IsDir() && isRepoDir(full) {
					os.RemoveAll(full)
					return filepath.SkipDir
				}
				return nil
			})
		}
	}
	return nil
}

// A copy made first out of what an Editor's edit deletes in a directory
// that is in more than one place (the second root of ghq) is made where
// none of them is.
func TestNestStagedOutOfGoneRoots(t *testing.T) {
	r1, r2, dest := t.TempDir(), t.TempDir(), t.TempDir()
	tree(t, r1, "github.com/bob/x/.git/HEAD")
	tree(t, r2, "github.com/alice/notes.txt", "github.com/alice/r/.git/HEAD", "github.com/alice/r/f.txt")
	mt := mergeTree{[]string{r1, r2}}
	s := filer.NewSession(filer.Options{Backends: map[string]backend.Opener{
		"local": local.Opener(),
		"merge": shelfOpener(mt),
	}})
	w := &nestWorld{s: s}
	b := w.open(t, 1, "merge:")
	p := open(t, s, 2, filepath.Join(r2, "github.com"))
	d := open(t, s, 3, dest)
	d.add(strings.TrimLeft(p.lines[p.find("alice/")], " "))
	b.del("github.com/")
	pl, err := s.Plan(ctx, []filer.Edit{
		{Buf: 1, Lines: b.lines, Visible: b.visible},
		{Buf: 2, Lines: p.lines, Visible: p.visible},
		{Buf: 3, Lines: d.lines, Visible: d.visible},
	})
	if err != nil {
		t.Fatal(err)
	}
	r, err := s.Apply(ctx, pl.ID)
	if err != nil || !r.OK || len(r.Left) != 0 {
		for _, op := range r.Ops {
			t.Logf("%s %s -> %s: %s %s", op.Kind, op.Src, op.Dst, op.Status, op.Error)
		}
		t.Fatalf("apply: %v, left %v", err, r.Left)
	}
	eq(t, list(t, dest), []string{"alice/", "alice/notes.txt", "alice/r/", "alice/r/.git/", "alice/r/.git/HEAD", "alice/r/f.txt"})
	eq(t, list(t, r2), []string{"github.com/", "github.com/alice/", "github.com/alice/notes.txt"})
}
