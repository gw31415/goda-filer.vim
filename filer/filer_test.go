package filer_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/gw31415/goda-filer.vim/backend"
	"github.com/gw31415/goda-filer.vim/filer"
	"github.com/gw31415/goda-filer.vim/plugins"
	"github.com/gw31415/goda-filer.vim/plugins/local"
	"github.com/gw31415/goda-filer.vim/plugins/trash"
)

var ctx = context.Background()

// tree writes files ("a/b.txt") and dirs ("a/") under dir.
func tree(t *testing.T, dir string, paths ...string) {
	t.Helper()
	for _, p := range paths {
		full := filepath.Join(dir, p)
		if strings.HasSuffix(p, "/") {
			if err := os.MkdirAll(full, 0o755); err != nil {
				t.Fatal(err)
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte("content of "+p), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// list is every path under dir ("a/", "a/b.txt"), sorted.
func list(t *testing.T, dir string) []string {
	t.Helper()
	var out []string
	err := filepath.Walk(dir, func(p string, fi os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if p == dir {
			return nil
		}
		rel, _ := filepath.Rel(dir, p)
		rel = filepath.ToSlash(rel)
		if fi.IsDir() {
			rel += "/"
		}
		out = append(out, rel)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(out)
	return out
}

func content(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// buf is a filer buffer: its lines, and its base (the IDs it showed and the
// directories open) as the editor keeps it.
type buf struct {
	t        *testing.T
	s        *filer.Session
	n        int
	lines    []string
	visible  []int
	expanded []int
	noHidden bool
}

func newSession() *filer.Session {
	return filer.NewSession(filer.Options{Backends: map[string]backend.Opener{"local": local.Opener()}})
}

func open(t *testing.T, s *filer.Session, n int, dir string) *buf {
	t.Helper()
	if _, err := s.Open(ctx, n, "local:"+dir); err != nil {
		t.Fatal(err)
	}
	b := &buf{t: t, s: s, n: n}
	b.render()
	return b
}

func (b *buf) render() {
	b.t.Helper()
	ls, err := b.s.Render(ctx, b.n, filer.State{Hidden: !b.noHidden, Expanded: b.expanded})
	if err != nil {
		b.t.Fatal(err)
	}
	b.lines, b.visible, b.expanded = nil, nil, nil
	for _, l := range ls {
		b.lines = append(b.lines, l.Text)
		b.visible = append(b.visible, l.ID)
		if l.Expanded {
			b.expanded = append(b.expanded, l.ID)
		}
	}
}

var idRe = regexp.MustCompile(`/\d+ `)

// shown is the lines without the IDs.
func (b *buf) shown() []string {
	var out []string
	for _, l := range b.lines {
		out = append(out, idRe.ReplaceAllString(l, ""))
	}
	return out
}

// find is the index of the line whose name (without ID) is name, as shown.
func (b *buf) find(name string) int {
	b.t.Helper()
	for i, l := range b.shown() {
		if strings.TrimSpace(l) == name {
			return i
		}
	}
	b.t.Fatalf("no line %q in %q", name, b.shown())
	return -1
}

// id is the "/N " of a line.
func (b *buf) id(name string) string {
	return idRe.FindString(b.lines[b.find(name)])
}

// expand opens the directory line name.
func (b *buf) expand(name string) {
	b.t.Helper()
	i := b.find(name)
	var id, depth int
	l := b.lines[i]
	depth = (len(l) - len(strings.TrimLeft(l, " "))) / 2
	fmt.Sscanf(strings.TrimSpace(l), "/%d ", &id)
	ls, err := b.s.Expand(ctx, b.n, id, depth+1, filer.State{Hidden: !b.noHidden, Expanded: b.expanded})
	if err != nil {
		b.t.Fatal(err)
	}
	b.expanded = append(b.expanded, id)
	var add []string
	for _, x := range ls {
		add = append(add, x.Text)
		b.visible = append(b.visible, x.ID)
		if x.Expanded {
			b.expanded = append(b.expanded, x.ID)
		}
	}
	b.lines = slices.Insert(b.lines, i+1, add...)
}

func (b *buf) set(i int, text string) { b.lines[i] = text }

func (b *buf) del(name string) {
	i := b.find(name)
	b.lines = slices.Delete(b.lines, i, i+1)
}

func (b *buf) add(text string) { b.lines = append(b.lines, text) }

func save(t *testing.T, s *filer.Session, bufs ...*buf) *filer.Result {
	t.Helper()
	r, err := trySave(s, bufs...)
	if err != nil {
		t.Fatal(err)
	}
	if !r.OK {
		for _, op := range r.Ops {
			t.Logf("%s %s -> %s: %s %s", op.Kind, op.Src, op.Dst, op.Status, op.Error)
		}
		t.Fatal("apply failed")
	}
	return r
}

func trySave(s *filer.Session, bufs ...*buf) (*filer.Result, error) {
	var edits []filer.Edit
	for _, b := range bufs {
		edits = append(edits, filer.Edit{Buf: b.n, Lines: b.lines, Visible: b.visible})
	}
	p, err := s.Plan(ctx, edits)
	if err != nil {
		return nil, err
	}
	return s.Apply(ctx, p.ID)
}

func eq(t *testing.T, got, want []string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Fatalf("got  %q\nwant %q", got, want)
	}
}

func TestRender(t *testing.T) {
	dir := t.TempDir()
	tree(t, dir, "b.txt", "a/x.txt", "C/", ".hidden")
	s := newSession()
	b := open(t, s, 1, dir)
	eq(t, b.shown(), []string{"a/", "C/", ".hidden", "b.txt"})
	b.expand("a/")
	eq(t, b.shown(), []string{"a/", "  x.txt", "C/", ".hidden", "b.txt"})
}

func TestCreate(t *testing.T) {
	dir := t.TempDir()
	tree(t, dir, "a/")
	s := newSession()
	b := open(t, s, 1, dir)
	b.add("new.txt")
	b.add("d/")
	b.add("p/q/r.txt")
	r := save(t, s, b)
	if len(r.Ops) != 3 {
		t.Fatalf("ops: %d", len(r.Ops))
	}
	eq(t, list(t, dir), []string{"a/", "d/", "new.txt", "p/", "p/q/", "p/q/r.txt"})
}

func TestCreateUnder(t *testing.T) {
	dir := t.TempDir()
	tree(t, dir, "a/")
	s := newSession()
	b := open(t, s, 1, dir)
	b.lines = append(b.lines[:1], append([]string{"  in.txt"}, b.lines[1:]...)...)
	save(t, s, b)
	eq(t, list(t, dir), []string{"a/", "a/in.txt"})
}

func TestRenameAndDelete(t *testing.T) {
	dir := t.TempDir()
	tree(t, dir, "a.txt", "b.txt", "d/x")
	s := newSession()
	b := open(t, s, 1, dir)
	b.set(b.find("a.txt"), b.id("a.txt")+"renamed.txt")
	b.del("d/")
	save(t, s, b)
	eq(t, list(t, dir), []string{"b.txt", "renamed.txt"})
	if got := content(t, filepath.Join(dir, "renamed.txt")); got != "content of a.txt" {
		t.Fatal(got)
	}
}

func TestCopy(t *testing.T) {
	dir := t.TempDir()
	tree(t, dir, "a.txt", "d/x", "d/y/z")
	s := newSession()
	b := open(t, s, 1, dir)
	b.add(b.id("a.txt") + "a2.txt")
	b.add(b.id("d/") + "e/")
	save(t, s, b)
	eq(t, list(t, dir), []string{"a.txt", "a2.txt", "d/", "d/x", "d/y/", "d/y/z", "e/", "e/x", "e/y/", "e/y/z"})
}

func TestMoveIntoDir(t *testing.T) {
	dir := t.TempDir()
	tree(t, dir, "a.txt", "d/x")
	s := newSession()
	b := open(t, s, 1, dir)
	b.expand("d/")
	line := b.lines[b.find("a.txt")]
	b.del("a.txt")
	b.lines = slices.Insert(b.lines, b.find("d/")+1, "  "+strings.TrimSpace(line))
	save(t, s, b)
	eq(t, list(t, dir), []string{"d/", "d/a.txt", "d/x"})
}

func TestRenameDirKeepsChildren(t *testing.T) {
	dir := t.TempDir()
	tree(t, dir, "d/x", "d/y/z")
	s := newSession()
	b := open(t, s, 1, dir)
	b.expand("d/")
	b.expand("y/")
	b.set(b.find("d/"), b.id("d/")+"e/")
	r := save(t, s, b)
	if len(r.Ops) != 1 || r.Ops[0].Kind != "move" {
		t.Fatalf("ops %+v", r.Ops)
	}
	eq(t, list(t, dir), []string{"e/", "e/x", "e/y/", "e/y/z"})
	// The IDs stay: a render shows the same IDs, still open.
	before := b.id("x")
	b.render()
	if b.id("x") != before {
		t.Fatalf("id changed: %s -> %s", before, b.id("x"))
	}
}

func TestSwap(t *testing.T) {
	dir := t.TempDir()
	tree(t, dir, "a", "b")
	s := newSession()
	b := open(t, s, 1, dir)
	ia, ib := b.id("a"), b.id("b")
	i, j := b.find("a"), b.find("b")
	b.set(i, ia+"b")
	b.set(j, ib+"a")
	save(t, s, b)
	if content(t, filepath.Join(dir, "a")) != "content of b" || content(t, filepath.Join(dir, "b")) != "content of a" {
		t.Fatal("not swapped")
	}
	eq(t, list(t, dir), []string{"a", "b"})
}

func TestMoveOutOfDeletedDir(t *testing.T) {
	dir := t.TempDir()
	tree(t, dir, "d/keep", "d/drop")
	s := newSession()
	b := open(t, s, 1, dir)
	b.expand("d/")
	keep := strings.TrimSpace(b.lines[b.find("keep")])
	b.lines = []string{keep}
	save(t, s, b)
	eq(t, list(t, dir), []string{"keep"})
}

func TestCopyThenDeleteInOriginal(t *testing.T) {
	dir := t.TempDir()
	tree(t, dir, "d/x", "d/y")
	s := newSession()
	b := open(t, s, 1, dir)
	b.expand("d/")
	// e/ is a copy of d/ with x and y; x is deleted from d/.
	d, x, y := b.id("d/"), b.id("x"), b.id("y")
	b.lines = []string{d + "d/", "  " + y + "y", d + "e/", "  " + x + "x", "  " + y + "y"}
	save(t, s, b)
	eq(t, list(t, dir), []string{"d/", "d/y", "e/", "e/x", "e/y"})
}

func TestNeverOverwrite(t *testing.T) {
	dir := t.TempDir()
	tree(t, dir, "a", ".hidden")
	s := newSession()
	if _, err := s.Open(ctx, 1, "local:"+dir); err != nil {
		t.Fatal(err)
	}
	b := &buf{t: t, s: s, n: 1, noHidden: true}
	b.render()
	eq(t, b.shown(), []string{"a"})
	b.set(0, b.id("a")+".hidden")
	r, err := trySave(s, b)
	if err != nil {
		t.Fatal(err)
	}
	if r.OK || r.Ops[0].Status != "failed" {
		t.Fatalf("not refused: %+v", r.Ops[0])
	}
	if content(t, filepath.Join(dir, ".hidden")) != "content of .hidden" {
		t.Fatal("replaced")
	}
}

func TestTwoBuffersMove(t *testing.T) {
	dir := t.TempDir()
	tree(t, dir, "A/f", "B/")
	s := newSession()
	a := open(t, s, 1, filepath.Join(dir, "A"))
	b := open(t, s, 2, filepath.Join(dir, "B"))
	line := a.lines[a.find("f")]
	a.del("f")
	b.add(line)
	r := save(t, s, a, b)
	if len(r.Ops) != 1 || r.Ops[0].Kind != "move" {
		t.Fatalf("ops %+v", r.Ops)
	}
	eq(t, list(t, dir), []string{"A/", "B/", "B/f"})
}

// A line put in a saved buffer from one that is not saved is a copy: the
// entry is still in the other buffer.
func TestTwoBuffersCopyFromUnsaved(t *testing.T) {
	dir := t.TempDir()
	tree(t, dir, "A/f", "A/d/g", "B/")
	s := newSession()
	a := open(t, s, 1, filepath.Join(dir, "A"))
	b := open(t, s, 2, filepath.Join(dir, "B"))
	b.add(a.lines[a.find("f")])
	b.add(a.lines[a.find("d/")])
	r := save(t, s, b)
	for _, op := range r.Ops {
		if op.Kind != "copy" {
			t.Fatalf("ops %+v", r.Ops)
		}
	}
	eq(t, list(t, dir), []string{"A/", "A/d/", "A/d/g", "A/f", "B/", "B/d/", "B/d/g", "B/f"})
}

// Shown in a saved buffer of the same root, a line put elsewhere is a move.
func TestTwoBuffersSameRootMove(t *testing.T) {
	dir := t.TempDir()
	tree(t, dir, "f", "d/")
	s := newSession()
	a := open(t, s, 1, dir)
	b := open(t, s, 2, filepath.Join(dir, "d"))
	line := a.lines[a.find("f")]
	a.del("f")
	b.add(line)
	save(t, s, a, b)
	eq(t, list(t, dir), []string{"d/", "d/f"})
}

func TestTwoBuffersConflict(t *testing.T) {
	dir := t.TempDir()
	tree(t, dir, "f")
	s := newSession()
	a := open(t, s, 1, dir)
	b := open(t, s, 2, dir)
	a.set(0, a.id("f")+"g")
	if _, err := trySave(s, a, b); err == nil {
		t.Fatal("no conflict")
	}
	// The same change in both is fine.
	b.set(0, b.id("f")+"g")
	save(t, s, a, b)
	eq(t, list(t, dir), []string{"g"})
}

func TestTwoBuffersSameRootOnlyOneSaved(t *testing.T) {
	dir := t.TempDir()
	tree(t, dir, "f", "g")
	s := newSession()
	a := open(t, s, 1, dir)
	open(t, s, 2, dir)
	a.del("g")
	save(t, s, a)
	eq(t, list(t, dir), []string{"f"})
}

func TestParseErrors(t *testing.T) {
	dir := t.TempDir()
	tree(t, dir, "f")
	s := newSession()
	b := open(t, s, 1, dir)
	b.add("  under-a-file")
	if _, err := trySave(s, b); err == nil {
		t.Fatal("no error for a line under a file")
	}
	b.lines = []string{b.lines[0], "x", "x"}
	if _, err := trySave(s, b); err == nil {
		t.Fatal("no error for two lines of one name")
	}
}

func plan(t *testing.T, s *filer.Session, bufs ...*buf) []string {
	t.Helper()
	var edits []filer.Edit
	for _, b := range bufs {
		edits = append(edits, filer.Edit{Buf: b.n, Lines: b.lines, Visible: b.visible})
	}
	p, err := s.Plan(ctx, edits)
	if err != nil {
		t.Fatal(err)
	}
	s.Discard(p.ID)
	var out []string
	for _, op := range p.Ops {
		base := func(p string) string {
			if p == "" {
				return ""
			}
			return filepath.Base(p)
		}
		out = append(out, op.Kind+" "+base(op.Src)+">"+base(op.Dst))
	}
	return out
}

// trashSession: a session with local and the trash, the
// trash in a temporary directory. The trash of macOS is the user's own, so
// a delete there goes to it: the tests delete only their own files.
func trashSession(t *testing.T) *filer.Session {
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	return filer.NewSession(filer.Options{
		Backends: map[string]backend.Opener{"local": local.Opener()},
		Trashes:  []plugins.Trash{trash.New()},
	})
}

// A delete goes to the trash of the first trash plugin that takes it, and
// is for good without one.
func TestTrashPlugin(t *testing.T) {
	dir := t.TempDir()
	tree(t, dir, "a", "b")
	s := newSession()
	b := open(t, s, 1, dir)
	b.del("a")
	eq(t, plan(t, s, b), []string{"delete a>"})

	s = trashSession(t)
	b = open(t, s, 1, dir)
	b.del("a")
	eq(t, plan(t, s, b), []string{"trash a>"})
	save(t, s, b)
	eq(t, list(t, dir), []string{"b"})
	if runtime.GOOS != "darwin" {
		eq(t, list(t, filepath.Join(os.Getenv("XDG_DATA_HOME"), "Trash", "files")), []string{"a"})
	}

	// A plugin that takes nothing leaves the deletes for good.
	none := plugins.TrashFunc{
		TakesFunc: func(backend.Backend, string) bool { return false },
		TrashFunc: func(context.Context, backend.Backend, string) error { return nil },
	}
	s = filer.NewSession(filer.Options{
		Backends: map[string]backend.Opener{"local": local.Opener()},
		Trashes:  []plugins.Trash{none},
	})
	b = open(t, s, 1, dir)
	b.del("b")
	eq(t, plan(t, s, b), []string{"delete b>"})
}

func TestTypedAgainIsTheSame(t *testing.T) {
	dir := t.TempDir()
	tree(t, dir, "d/x", "f")
	s := newSession()
	b := open(t, s, 1, dir)
	b.set(b.find("d/"), "d/")
	b.set(b.find("f"), "f")
	eq(t, plan(t, s, b), nil)
	// A directory where a file was is another entry.
	b.set(b.find("f"), "f/")
	eq(t, plan(t, s, b), []string{"create >f", "delete f>"})
}

func TestExpandGone(t *testing.T) {
	dir := t.TempDir()
	tree(t, dir, "d/x")
	s := trashSession(t)
	b := open(t, s, 1, dir)
	var id int
	fmt.Sscanf(b.id("d/"), "/%d ", &id)
	b.del("d/")
	save(t, s, b)
	if _, err := s.Expand(ctx, 1, id, 1, filer.State{}); err == nil {
		t.Fatal("expanded a deleted directory")
	}
}

// What the buffer did not read is not deleted: a file made by something
// else after the render is left alone by a save of the lines.
func TestOutsideIsKept(t *testing.T) {
	dir := t.TempDir()
	tree(t, dir, "a", "b")
	s := newSession()
	b := open(t, s, 1, dir)
	tree(t, dir, "outside", "outdir/x")
	b.del("a")
	eq(t, plan(t, s, b), []string{"delete a>"})
	save(t, s, b)
	eq(t, list(t, dir), []string{"b", "outdir/", "outdir/x", "outside"})
}

// A line of an entry a save deleted is unknown after it (the editor reads
// the disk again and starts a new undo history).
func TestDeletedIDIsUnknown(t *testing.T) {
	dir := t.TempDir()
	tree(t, dir, "f", "g")
	s := newSession()
	b := open(t, s, 1, dir)
	line := b.lines[b.find("f")]
	b.del("f")
	save(t, s, b)
	b.render()
	b.add(line)
	if _, err := trySave(s, b); err == nil {
		t.Fatal("a deleted entry came back")
	}
	eq(t, list(t, dir), []string{"g"})
}

// A spec names its backend: no default, no guess.
func TestSpecNamesBackend(t *testing.T) {
	dir := t.TempDir()
	s := newSession()
	for _, spec := range []string{dir, "rclone:x:y", ":" + dir, "local:relative/path"} {
		if _, err := s.Open(ctx, 1, spec); err == nil {
			t.Fatalf("%q opened", spec)
		}
	}
	got, err := s.Resolve(ctx, "local:"+dir+"/./")
	if err != nil || got != "local:"+filepath.ToSlash(dir) {
		t.Fatal(got, err)
	}
	home, _ := os.UserHomeDir()
	if got, _ := s.Resolve(ctx, "local:~"); got != "local:"+filepath.ToSlash(home) {
		t.Fatal(got)
	}
}

// A bad domain in the options is reported by every open.
func TestBadDomain(t *testing.T) {
	dir := t.TempDir()
	for _, d := range []string{"", "A", "1a", "a:b", "a b"} {
		s := filer.NewSession(filer.Options{Backends: map[string]backend.Opener{"local": local.Opener(), d: local.Opener()}})
		if _, err := s.Open(ctx, 1, "local:"+dir); err == nil || !strings.Contains(err.Error(), "bad domain") {
			t.Fatalf("domain %q: %v", d, err)
		}
	}
	s := filer.NewSession(filer.Options{Backends: map[string]backend.Opener{"local": local.Opener(), "none": nil}})
	if _, err := s.Open(ctx, 1, "local:"+dir); err == nil {
		t.Fatal("a domain without a backend opened")
	}
}

// A directory never moves into itself or below it: the save is refused
// and nothing changes.
func TestMoveIntoItself(t *testing.T) {
	dir := t.TempDir()
	tree(t, dir, "a/b/x")
	s := newSession()
	b := open(t, s, 1, dir)
	b.set(b.find("a/"), b.id("a/")+"a/b/a/")
	if _, err := trySave(s, b); err == nil || !strings.Contains(err.Error(), "into itself") {
		t.Fatalf("err %v", err)
	}
	eq(t, list(t, dir), []string{"a/", "a/b/", "a/b/x"})
}

// It is fine when a new directory takes its place: the directory moves
// out of the way first.
func TestMoveUnderNewOfSameName(t *testing.T) {
	dir := t.TempDir()
	tree(t, dir, "a/x")
	s := newSession()
	b := open(t, s, 1, dir)
	b.lines = []string{"a/", "  " + strings.TrimSpace(b.lines[b.find("a/")])}
	save(t, s, b)
	eq(t, list(t, dir), []string{"a/", "a/a/", "a/a/x"})
}
