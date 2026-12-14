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
	"strings"
	"testing"

	"github.com/gw31415/goda-filer.vim/backend"
	"github.com/gw31415/goda-filer.vim/internal/filer"
	"github.com/gw31415/goda-filer.vim/plugins/local"
)

// twinfs is the local files, read as a remote that can hold two entries
// of one name in a directory (Google Drive): a file "a.txt#2" is an entry
// named "a.txt" with the ID 2, so "a.txt#1" and "a.txt#2" are two entries
// of one name. With refs, an entry of a repeated name has the Ref
// "a.txt@2", which every method takes in a path, as an rclone remote
// gives them; a name that two have is a path of neither (fs.ErrExist).
// Without refs, it gives none (a backend that cannot tell them apart).
// The ID is the entry's ID (backend.Entry.ID), which a move keeps.
type twinfs struct{ refs bool }

// disk splits a file name into its name and ID.
func disk(name string) (string, string) {
	n, id, _ := strings.Cut(name, "#")
	return n, id
}

func (twinfs) Info() backend.Info { return backend.Info{Name: "twins"} }

// file is the path in the file system of the path p: each element a Ref
// (of an entry there), else a name, which one entry has at most (else
// fs.ErrExist).
func (t twinfs) file(p string) (string, error) {
	at := "/"
	if p == "" {
		return at, nil
	}
	for el := range strings.SplitSeq(p, "/") {
		des, _ := os.ReadDir(at)
		found := ""
		if name, id, ok := strings.Cut(el, "@"); ok && t.refs {
			for _, de := range des {
				if n, i := disk(de.Name()); n == name && i == id {
					found = de.Name()
				}
			}
		}
		if found == "" {
			n := 0
			for _, de := range des {
				if name, _ := disk(de.Name()); name == el {
					found = de.Name()
					n++
				}
			}
			if n > 1 {
				return "", fmt.Errorf("%s: two entries have this name: %w", p, fs.ErrExist)
			}
			if n == 0 {
				found = el
			}
		}
		at = filepath.Join(at, found)
	}
	return at, nil
}

func (t twinfs) entries(dir string) ([]backend.Entry, error) {
	des, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	count := map[string]int{}
	for _, de := range des {
		n, _ := disk(de.Name())
		count[n]++
	}
	var out []backend.Entry
	for _, de := range des {
		n, id := disk(de.Name())
		e := backend.Entry{Name: n, ID: id, Type: backend.File, Size: -1}
		if de.IsDir() {
			e.Type = backend.Dir
		}
		if t.refs && count[n] > 1 {
			e.Ref = n + "@" + id
		}
		out = append(out, e)
	}
	return out, nil
}

func (t twinfs) Stat(_ context.Context, p string) (backend.Entry, error) {
	if p == "" {
		return backend.Entry{Type: backend.Dir, Size: -1}, nil
	}
	f, err := t.file(p)
	if err != nil {
		return backend.Entry{}, err
	}
	fi, err := os.Stat(f)
	if err != nil {
		return backend.Entry{}, err
	}
	n, id := disk(fi.Name())
	e := backend.Entry{Name: n, ID: id, Type: backend.File, Size: fi.Size()}
	if fi.IsDir() {
		e.Type = backend.Dir
	}
	if t.refs && backend.Base(p) != n {
		e.Ref = n + "@" + id
	}
	return e, nil
}

func (t twinfs) List(_ context.Context, dir string) ([]backend.Entry, error) {
	f, err := t.file(dir)
	if err != nil {
		return nil, err
	}
	return t.entries(f)
}

func (t twinfs) Open(_ context.Context, p string) (io.ReadCloser, error) {
	f, err := t.file(p)
	if err != nil {
		return nil, err
	}
	return os.Open(f)
}

// free is the file of a new entry p: its name, there being none.
func (t twinfs) free(p string) (string, error) {
	f, err := t.file(p)
	if err != nil {
		return "", err
	}
	if _, err := os.Lstat(f); err == nil {
		return "", fmt.Errorf("%s: %w", p, fs.ErrExist)
	}
	return f, nil
}

func (t twinfs) Put(_ context.Context, p string, r io.Reader, h backend.PutHint) (backend.Entry, error) {
	f, err := t.file(p)
	if err != nil {
		return backend.Entry{}, err
	}
	if _, err := os.Lstat(f); err == nil && !h.Overwrite {
		return backend.Entry{}, fmt.Errorf("%s: %w", p, fs.ErrExist)
	}
	data, err := io.ReadAll(r)
	if err != nil {
		return backend.Entry{}, err
	}
	if err := os.WriteFile(f, data, 0o644); err != nil {
		return backend.Entry{}, err
	}
	_, id := disk(filepath.Base(f))
	return backend.Entry{Name: backend.Base(p), ID: id, Type: backend.File, Size: int64(len(data))}, nil
}

func (t twinfs) Mkdir(_ context.Context, dir string) error {
	f, err := t.free(dir)
	if err != nil {
		return err
	}
	return os.Mkdir(f, 0o755)
}

func (t twinfs) Remove(_ context.Context, p string) error {
	f, err := t.file(p)
	if err != nil {
		return err
	}
	return os.Remove(f)
}

func (t twinfs) Move(_ context.Context, src, dst string) error {
	f, err := t.file(src)
	if err != nil {
		return err
	}
	g, err := t.free(dst)
	if err != nil {
		return err
	}
	if _, id := disk(filepath.Base(f)); id != "" {
		g += "#" + id // the entry itself: its ID stays
	}
	return os.Rename(f, g)
}

func twinsSession(refs bool) *filer.Session {
	return filer.NewSession(filer.Options{Backends: map[string]backend.Opener{
		"local": local.Opener(),
		"twins": backend.OpenerFunc(func(_ context.Context, p string) (backend.Root, error) {
			return backend.Root{B: twinfs{refs}, Key: "/", Dir: backend.Clean(p)}, nil
		}),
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

// nth is the index of the nth line (from 1) whose name is name.
func (b *buf) nth(name string, nth int) int {
	b.t.Helper()
	for i, l := range b.shown() {
		if strings.TrimSpace(l) == name {
			if nth--; nth == 0 {
				return i
			}
		}
	}
	b.t.Fatalf("no line %q in %q", name, b.shown())
	return -1
}

// idAt is the ID of the line i.
func (b *buf) idAt(i int) int {
	var id int
	fmt.Sscanf(strings.TrimSpace(b.lines[i]), "/%d ", &id)
	return id
}

// rename renames the line i to name.
func (b *buf) rename(i int, name string) {
	l := b.lines[i]
	id := strings.Index(l, "/")
	at := id + strings.Index(l[id:], " ")
	b.lines[i] = l[:at+1] + name
}

// root is the directory the buffer shows.
func (b *buf) root(t *testing.T) string {
	t.Helper()
	info, err := b.s.RootInfo(b.n)
	if err != nil {
		t.Fatal(err)
	}
	return "/" + info["path"].(string)
}

// Two entries of one name are both shown, each line by the entry's own
// path, and each is read and written as itself.
func TestSameNamesShown(t *testing.T) {
	dir := t.TempDir()
	tree(t, dir, "a.txt#1", "a.txt#2", "b.txt")
	s := twinsSession(true)
	b := openSpec(t, s, 1, "twins:"+dir)
	eq(t, b.shown(), []string{"a.txt", "a.txt", "b.txt"})
	if info, _ := s.RootInfo(1); info["bad_names"] != 0 {
		t.Fatalf("bad_names: %v", info["bad_names"])
	}
	first, second := b.idAt(b.nth("a.txt", 1)), b.idAt(b.nth("a.txt", 2))
	if first == second {
		t.Fatal("one ID for two entries")
	}
	es := s.Entries([]int{first, second})
	if es[0].Name != "a.txt" || es[1].Name != "a.txt" || es[0].Spec == es[1].Spec {
		t.Fatalf("entries: %+v", es)
	}
	f, err := s.Read(ctx, es[1].Spec)
	if err != nil {
		t.Fatal(err)
	}
	if string(f.Data) != "content of a.txt#2" || backend.Base(f.Path) != "a.txt" {
		t.Fatalf("read %q (%s)", f.Data, f.Path)
	}
	if _, err := s.Write(ctx, es[1].Spec, []byte("new"), filer.WriteOpts{ID: f.ID}); err != nil {
		t.Fatal(err)
	}
	if content(t, dir+"/a.txt#2") != "new" || content(t, dir+"/a.txt#1") != "content of a.txt#1" {
		t.Fatal("written to the other")
	}
	// Saved as they are: nothing to do.
	if got := plan(t, s, b); len(got) != 0 {
		t.Fatalf("plan: %q", got)
	}
}

// The first page cannot know that a later page repeats the name.
type pagedTwins struct {
	twinfs
	reverse  bool
	hiddenID string
}

func (*pagedTwins) Info() backend.Info { return backend.Info{Name: "twins", Ordered: true} }

func (p *pagedTwins) List(ctx context.Context, dir string) ([]backend.Entry, error) {
	es, err := p.twinfs.List(ctx, dir)
	for i := range es {
		es[i].Hidden = es[i].ID == p.hiddenID && p.hiddenID != ""
	}
	if p.reverse {
		slices.Reverse(es)
	}
	return es, err
}

func (p *pagedTwins) ListPages(ctx context.Context, dir string, page func([]backend.Entry) error) error {
	es, err := p.List(ctx, dir)
	if err != nil {
		return err
	}
	es[0].Ref = ""
	if err := page(es[:1]); err != nil {
		return err
	}
	return page(es[1:])
}

func TestSameNamesBadgePages(t *testing.T) {
	dir := t.TempDir()
	tree(t, dir, "a.txt#1", "a.txt#2")
	p := &pagedTwins{twinfs: twinfs{refs: true}}
	s := filer.NewSession(filer.Options{Backends: map[string]backend.Opener{
		"twins": backend.OpenerFunc(func(_ context.Context, path string) (backend.Root, error) {
			return backend.Root{B: p, Key: "/", Dir: backend.Clean(path)}, nil
		}),
	}})
	if _, err := s.Open(ctx, 1, "twins:"+dir); err != nil {
		t.Fatal(err)
	}
	var parts []filer.Line
	first, _, err := s.RenderWith(ctx, 1, filer.State{}, filer.ListOpts{
		Part: func(lines []filer.Line, _ bool) { parts = append(parts, lines...) },
	})
	if err != nil || len(parts) != 2 || parts[0].Badge != "" || parts[1].Badge != "" || parts[0].EntryID != "" || parts[1].EntryID != "" {
		t.Fatal(parts, err)
	}
	// The second page supplied a Ref first. Either entry may be A.
	if len(first) != 2 || !((first[0].Badge == "A" && first[1].Badge == "B") ||
		(first[0].Badge == "B" && first[1].Badge == "A")) {
		t.Fatal(first)
	}
	p.reverse = true
	next, err := s.Render(ctx, 1, filer.State{})
	if err != nil || len(next) != 2 {
		t.Fatal(next, err)
	}
	for i, l := range next {
		if want := first[1-i]; l.ID != want.ID || l.Badge != want.Badge {
			t.Fatalf("reordered row %+v, want %+v", l, want)
		}
	}
}

func TestSameNamesBadgeFiltered(t *testing.T) {
	dir := t.TempDir()
	tree(t, dir, "a.txt#1", "a.txt#2")
	p := &pagedTwins{twinfs: twinfs{refs: true}, hiddenID: "1"}
	s := filer.NewSession(filer.Options{Backends: map[string]backend.Opener{
		"twins": backend.OpenerFunc(func(_ context.Context, path string) (backend.Root, error) {
			return backend.Root{B: p, Key: "/", Dir: backend.Clean(path)}, nil
		}),
	}})
	if _, err := s.Open(ctx, 1, "twins:"+dir); err != nil {
		t.Fatal(err)
	}
	visible, err := s.Render(ctx, 1, filer.State{})
	if err != nil || len(visible) != 1 || visible[0].EntryID != "2" || visible[0].Badge == "" {
		t.Fatal(visible, err)
	}
	all, err := s.Render(ctx, 1, filer.State{Hidden: true})
	if err != nil || len(all) != 2 || all[1].ID != visible[0].ID || all[1].Badge != visible[0].Badge || all[0].Badge == "" || all[0].Badge == all[1].Badge {
		t.Fatal(all, visible, err)
	}
}

func TestSameNamesBadges(t *testing.T) {
	dir := t.TempDir()
	tree(t, dir, "a.txt#1", "a.txt#2", "literal@3#3", "sub/a.txt#4")
	s := twinsSession(true)
	b := openSpec(t, s, 1, "twins:"+dir)
	i, j := b.nth("a.txt", 1), b.nth("a.txt", 2)
	a, other := b.idAt(i), b.idAt(j)
	lines, err := s.Render(ctx, 1, filer.State{Expanded: []int{b.idAt(b.find("sub/"))}})
	if err != nil {
		t.Fatal(err)
	}
	if len(lines) != 5 {
		t.Fatalf("lines: %+v", lines)
	}
	for _, l := range lines {
		want := map[int]string{a: "A", other: "B"}[l.ID]
		if l.Badge != want || l.Text != filer.LineText(l.Depth, l.ID, l.Name, l.Type == "dir") {
			t.Fatalf("line: %+v, want badge %q", l, want)
		}
	}
	es := s.Entries([]int{a, other, b.idAt(b.find("literal@3"))})
	for k, elem := range []string{"a.txt@1", "a.txt@2", "literal@3"} {
		if es[k].Path != backend.Clean(dir+"/"+elem) || es[k].Spec != "twins:"+dir+"/"+elem {
			t.Fatalf("entry: %+v", es[k])
		}
	}
	literal, err := s.Read(ctx, es[2].Spec)
	if err != nil || literal.Badge != "" || backend.Base(literal.Path) != "literal@3" {
		t.Fatal(literal, err)
	}
	f, err := s.Read(ctx, es[0].Spec)
	if err != nil || f.ID != "1" || f.DisplayName != "a.txt" || f.Badge != "A" || string(f.Data) != "content of a.txt#1" {
		t.Fatal(f, err)
	}
	b.lines[i], b.lines[j] = b.lines[j], b.lines[i]
	if ops := plan(t, s, b); len(ops) != 0 {
		t.Fatalf("swap: %q", ops)
	}
	after := s.Entries([]int{b.idAt(j), b.idAt(i)})
	if after[0].ID != a || after[1].ID != other || after[0].Spec != es[0].Spec || after[1].Spec != es[1].Spec {
		t.Fatalf("after swap: %+v", after)
	}
	second, err := s.Read(ctx, after[1].Spec)
	if err != nil || second.Badge != "B" || second.ID != "2" || second.DisplayName != "a.txt" {
		t.Fatal(second, err)
	}
	w, err := s.Write(ctx, after[0].Spec, []byte("edited"), filer.WriteOpts{ID: f.ID, Name: after[0].Name})
	if err != nil || w.ID != "1" {
		t.Fatal(w, err)
	}
	eq(t, []string{content(t, dir+"/a.txt#1"), content(t, dir+"/a.txt#2")}, []string{"edited", "content of a.txt#2"})
	if got := content(t, dir+"/literal@3#3"); got != "content of literal@3#3" {
		t.Fatal(got)
	}
}

func TestSameNamesBadgeMembership(t *testing.T) {
	dir := t.TempDir()
	tree(t, dir, "a.txt#1", "a.txt#2", "a.txt#3")
	s := twinsSession(true)
	b := openSpec(t, s, 1, "twins:"+dir)
	id := b.idAt(b.nth("a.txt", 2))
	spec := s.Entries([]int{id})[0].Spec
	f, err := s.Read(ctx, spec)
	if err != nil || f.ID != "2" || f.Badge != "B" {
		t.Fatal(f, err)
	}
	for _, step := range []struct{ remove, want string }{{"1", "A"}, {"3", ""}} {
		if err := os.Remove(filepath.Join(dir, "a.txt#"+step.remove)); err != nil {
			t.Fatal(err)
		}
		lines, err := s.Render(ctx, 1, filer.State{})
		if err != nil || len(lines) == 0 {
			t.Fatal(lines, err)
		}
		l := lines[0]
		if l.EntryID != f.ID || l.Key != f.Key || l.Badge != step.want || l.Name != "a.txt" {
			t.Fatal(l, f)
		}
		// The original Ref still reads the survivor when it has become unique.
		got, err := s.Read(ctx, spec)
		if err != nil || got.ID != f.ID || got.Badge != step.want {
			t.Fatal(got, err)
		}
	}
}

// One of two entries of one name renamed, deleted, moved, copied: that
// one, never the other. The one left is of a name of its own then, by
// its name.
func TestSameNamesEdits(t *testing.T) {
	setup := func(t *testing.T) (string, *filer.Session, *buf) {
		dir := t.TempDir()
		tree(t, dir, "a.txt#1", "a.txt#2", "d/")
		s := twinsSession(true)
		b := openSpec(t, s, 1, "twins:"+dir)
		return dir, s, b
	}
	t.Run("rename", func(t *testing.T) {
		dir, s, b := setup(t)
		b.rename(b.nth("a.txt", 2), "c.txt")
		save(t, s, b)
		eq(t, list(t, dir), []string{"a.txt#1", "c.txt#2", "d/"})
		if content(t, dir+"/c.txt#2") != "content of a.txt#2" {
			t.Fatal("the other was renamed")
		}
		// The one left is a.txt alone now, a line of its own (a new
		// one: its path is its name), and is edited as any.
		b.render()
		eq(t, b.shown(), []string{"d/", "a.txt", "c.txt"})
		b.del("a.txt")
		save(t, s, b)
		eq(t, list(t, dir), []string{"c.txt#2", "d/"})
	})
	t.Run("delete", func(t *testing.T) {
		dir, s, b := setup(t)
		b.lines = slices.Delete(b.lines, b.nth("a.txt", 1), b.nth("a.txt", 1)+1)
		save(t, s, b)
		eq(t, list(t, dir), []string{"a.txt#2", "d/"})
	})
	t.Run("move", func(t *testing.T) {
		dir, s, b := setup(t)
		b.expand("d/")
		i := b.nth("a.txt", 2)
		line := strings.TrimSpace(b.lines[i])
		b.lines = slices.Delete(b.lines, i, i+1)
		b.lines = slices.Insert(b.lines, b.find("d/")+1, "  "+line)
		save(t, s, b)
		eq(t, list(t, dir), []string{"a.txt#1", "d/", "d/a.txt#2"})
		if content(t, dir+"/d/a.txt#2") != "content of a.txt#2" {
			t.Fatal("the other was moved")
		}
	})
	t.Run("copy", func(t *testing.T) {
		dir, s, b := setup(t)
		b.expand("d/")
		line := strings.TrimSpace(b.lines[b.nth("a.txt", 1)])
		b.lines = slices.Insert(b.lines, b.find("d/")+1, "  "+line)
		save(t, s, b)
		eq(t, list(t, dir), []string{"a.txt#1", "a.txt#2", "d/", "d/a.txt"})
		if content(t, dir+"/d/a.txt") != "content of a.txt#1" {
			t.Fatal("the other was copied")
		}
	})
	t.Run("copy here", func(t *testing.T) {
		dir, s, b := setup(t)
		// A line put again by it (yyp): a third entry of the name.
		i := b.nth("a.txt", 1)
		b.lines = slices.Insert(b.lines, i+1, b.lines[i])
		if got := check(s, b); !slices.Contains(got, fmt.Sprintf("duplicate 1:%d", i+2)) {
			t.Fatalf("problems: %q", got)
		}
		// Renamed, it is a copy of that one.
		b.rename(i+1, "c.txt")
		save(t, s, b)
		eq(t, list(t, dir), []string{"a.txt#1", "a.txt#2", "c.txt", "d/"})
		if content(t, dir+"/c.txt") != "content of a.txt#1" {
			t.Fatal("the other was copied")
		}
	})
	t.Run("typed again", func(t *testing.T) {
		_, s, b := setup(t)
		i := b.nth("a.txt", 2)
		b.lines[i] = "a.txt"
		if got := plan(t, s, b); len(got) != 0 {
			t.Fatalf("plan: %q", got)
		}
	})
}

// A save that would make two entries of one name in a directory is
// refused: a duplicate of a line shown, or an entry there not shown.
func TestSameNamesNewTwin(t *testing.T) {
	dir := t.TempDir()
	tree(t, dir, "a.txt#1", "a.txt#2", "b.txt", "d/k#1", "d/k#2")
	s := twinsSession(true)
	b := openSpec(t, s, 1, "twins:"+dir)
	eq(t, b.shown(), []string{"d/", "a.txt", "a.txt", "b.txt"})
	b.rename(b.find("b.txt"), "a.txt")
	if got := check(s, b); len(got) != 3 || !slices.Contains(got, "duplicate 1:4") {
		t.Fatalf("problems: %q", got)
	}
	b.render()
	b.add("a.txt")
	if got := check(s, b); !slices.Contains(got, "duplicate 1:5") {
		t.Fatalf("problems: %q", got)
	}
	// d/ is not open: its two k are not shown, and k is theirs.
	b.render()
	b.add("d/k")
	var pe *filer.ProblemsError
	if _, err := trySave(s, b); !errors.As(err, &pe) || pe.Problems[0].Code != "exists" {
		t.Fatalf("saved: %v", err)
	}
	// Both renamed away, a new line takes the name.
	b.render()
	b.rename(b.nth("a.txt", 1), "x")
	b.rename(b.nth("a.txt", 1), "y")
	b.add("a.txt")
	save(t, s, b)
	eq(t, list(t, dir), []string{"a.txt", "b.txt", "d/", "d/k#1", "d/k#2", "x#1", "y#2"})
	if content(t, dir+"/x#1") != "content of a.txt#1" || content(t, dir+"/y#2") != "content of a.txt#2" {
		t.Fatal("renamed the wrong way")
	}
}

// What two directories of one name hold is each's own.
func TestSameNamesDirs(t *testing.T) {
	dir := t.TempDir()
	tree(t, dir, "e#1/x.txt", "e#2/y.txt")
	s := twinsSession(true)
	b := openSpec(t, s, 1, "twins:"+dir)
	eq(t, b.shown(), []string{"e/", "e/"})
	b.expanded = []int{b.idAt(0), b.idAt(1)}
	b.render()
	eq(t, b.shown(), []string{"e/", "  x.txt", "e/", "  y.txt"})
	b.rename(b.find("x.txt"), "z.txt")
	b.del("y.txt")
	save(t, s, b)
	eq(t, list(t, dir), []string{"e#1/", "e#1/z.txt", "e#2/"})
	// One of them renamed: what is in it goes with it.
	b.render()
	b.rename(b.nth("e/", 1), "f/")
	save(t, s, b)
	eq(t, list(t, dir), []string{"e#2/", "f#1/", "f#1/z.txt"})
}

// A backend that gives no Refs: two entries of one name are left out and
// counted (a line would name both, one ID, and every edit of it, of a
// path, would reach either). The rest of the directory is edited as ever.
func TestSameNamesNoRefs(t *testing.T) {
	dir := t.TempDir()
	tree(t, dir, "a.txt#1", "a.txt#2", "b.txt", "d/x.txt#1", "d/x.txt#2")
	s := twinsSession(false)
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
	eq(t, list(t, dir), []string{"a.txt#1", "a.txt#2", "c.txt", "d/", "d/x.txt#1", "d/x.txt#2"})

	// A new line of the name is refused: an entry not shown is there.
	b.render()
	b.add("a.txt")
	if _, err := trySave(s, b); err == nil {
		t.Fatal("a new a.txt over the two not shown was saved")
	}
	eq(t, list(t, dir), []string{"a.txt#1", "a.txt#2", "c.txt", "d/", "d/x.txt#1", "d/x.txt#2"})
}

// A directory that holds two entries of one name is not copied entry by
// entry, nor moved into another backend (a copy and a delete): the copies
// of the two would have one path, and the delete would lose one.
func TestSameNamesCopy(t *testing.T) {
	for _, refs := range []bool{false, true} {
		t.Run(fmt.Sprint("refs ", refs), func(t *testing.T) {
			src, dst := t.TempDir(), t.TempDir()
			tree(t, src, "d/a.txt#1", "d/a.txt#2", "d/b.txt")
			s := twinsSession(refs)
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
			eq(t, list(t, src), []string{"d/", "d/a.txt#1", "d/a.txt#2", "d/b.txt"})
		})
	}
}

// moveOp is the move of a save (r), its source's ID.
func moveOp(t *testing.T, r *filer.Result) *filer.Op {
	t.Helper()
	for _, op := range r.Ops {
		if op.Kind == "move" {
			return op
		}
	}
	t.Fatal("no move")
	return nil
}

// A buffer of a file writes over the entry it read (its ID, File.ID),
// though the path it was read by (the name, or a Ref) is of another
// entry now, or of none: refused (filer.ErrChanged), and nothing written
// or made. The move of the entry tells its ID (Op.SrcID), for the buffer
// to follow it.
func TestSameNamesWriteByID(t *testing.T) {
	t.Run("a twin came", func(t *testing.T) {
		dir := t.TempDir()
		tree(t, dir, "a.txt#1")
		s := twinsSession(true)
		spec := "twins:" + dir + "/a.txt"
		f, err := s.Read(ctx, spec)
		if err != nil || f.ID != "1" {
			t.Fatal(f.ID, err)
		}
		tree(t, dir, "a.txt#2")
		b := openSpec(t, s, 1, "twins:"+dir)
		b.rename(b.nth("a.txt", 1), "a-old.txt")
		op := moveOp(t, save(t, s, b))
		if op.SrcID != "1" || backend.Base(op.Src) != "a.txt@1" {
			t.Fatalf("move of %s (%q)", op.Src, op.SrcID)
		}
		// Not followed: the name is the other's now.
		if _, err := s.Write(ctx, spec, []byte("mine"), filer.WriteOpts{ID: f.ID, Name: backend.Base(f.Path), Anew: true}); !errors.Is(err, filer.ErrChanged) {
			t.Fatal(err)
		}
		eq(t, list(t, dir), []string{"a-old.txt#1", "a.txt#2"})
		if content(t, dir+"/a.txt#2") != "content of a.txt#2" {
			t.Fatal("written over the other")
		}
		// Followed (the spec of the move): written.
		if w, err := s.Write(ctx, op.Dst, []byte("mine"), filer.WriteOpts{ID: f.ID}); err != nil || w.ID != "1" || w.Name != "a-old.txt" || w.Key != f.Key {
			t.Fatal(w, err)
		}
		if content(t, dir+"/a-old.txt#1") != "mine" {
			t.Fatal("not written")
		}
	})
	t.Run("the twin went", func(t *testing.T) {
		dir := t.TempDir()
		tree(t, dir, "a.txt#1", "a.txt#2")
		s := twinsSession(true)
		spec := "twins:" + dir + "/a.txt@1"
		f, err := s.Read(ctx, spec)
		if err != nil || f.ID != "1" || string(f.Data) != "content of a.txt#1" {
			t.Fatal(f, err)
		}
		if err := os.Remove(dir + "/a.txt#2"); err != nil {
			t.Fatal(err)
		}
		b := openSpec(t, s, 1, "twins:"+dir)
		b.rename(b.nth("a.txt", 1), "b.txt")
		op := moveOp(t, save(t, s, b))
		if op.SrcID != "1" || backend.Base(op.Src) != "a.txt" {
			t.Fatalf("move of %s (%q)", op.Src, op.SrcID)
		}
		// Not followed: the Ref is a path of nothing now, and would be
		// made as a name.
		if _, err := s.Write(ctx, spec, []byte("mine"), filer.WriteOpts{ID: f.ID, Name: backend.Base(f.Path), Anew: true}); !errors.Is(err, filer.ErrChanged) {
			t.Fatal(err)
		}
		eq(t, list(t, dir), []string{"b.txt#1"})
	})
	t.Run("no ID", func(t *testing.T) {
		dir := t.TempDir()
		tree(t, dir, "a.txt#1")
		s := twinsSession(true)
		if _, err := s.Write(ctx, "twins:"+dir+"/new.txt", []byte("new"), filer.WriteOpts{}); err != nil {
			t.Fatal(err)
		}
		if content(t, dir+"/new.txt") != "new" {
			t.Fatal("not made")
		}
	})
}

// A buffer of a directory shown by its Ref follows the entry when it is
// renamed by its name (its twin gone), by its ID.
func TestSameNamesRootFollows(t *testing.T) {
	dir := t.TempDir()
	tree(t, dir, "e#1/x.txt", "e#2/y.txt")
	s := twinsSession(true)
	in := openSpec(t, s, 2, "twins:"+dir+"/e@1")
	eq(t, in.shown(), []string{"x.txt"})
	if err := os.RemoveAll(dir + "/e#2"); err != nil {
		t.Fatal(err)
	}
	b := openSpec(t, s, 1, "twins:"+dir)
	b.rename(b.find("e/"), "f/")
	save(t, s, b)
	if got := in.root(t); got != dir+"/f" {
		t.Fatalf("root: %s", got)
	}
	in.render()
	eq(t, in.shown(), []string{"x.txt"})
}

// A new line, or one renamed, given the Ref of an entry of a repeated
// name (its path, "a.txt@1") is refused: the backend takes it for that
// entry.
func TestSameNamesRefTyped(t *testing.T) {
	dir := t.TempDir()
	tree(t, dir, "a.txt#1", "a.txt#2", "b.txt")
	s := twinsSession(true)
	b := openSpec(t, s, 1, "twins:"+dir)
	b.add("a.txt@1")
	if got := check(s, b); !slices.Contains(got, fmt.Sprintf("bad-name 1:%d", len(b.lines))) {
		t.Fatalf("problems: %q", got)
	}
	b.render()
	b.rename(b.find("b.txt"), "a.txt@2")
	if got := check(s, b); !slices.Contains(got, fmt.Sprintf("bad-name 1:%d", b.find("a.txt@2")+1)) {
		t.Fatalf("problems: %q", got)
	}
	eq(t, list(t, dir), []string{"a.txt#1", "a.txt#2", "b.txt"})
}

// failed is the error of a save (r, err) that did nothing: its plan's, or
// that of the op that failed.
func failed(t *testing.T, r *filer.Result, err error) error {
	t.Helper()
	if err != nil {
		return err
	}
	if r.OK {
		t.Fatal("saved")
	}
	for _, op := range r.Ops {
		if op.Status == "failed" {
			return errors.New(op.Error)
		}
	}
	t.Fatal("no op failed")
	return nil
}

// A line is of the entry it showed (its ID), not of what its path is now:
// another entry at the path since (the one shown gone, another of its
// name come) is not deleted nor moved by it, whether another buffer
// shows the new one or not, and whether it came before the save was
// planned or after.
func TestSameNamesLineOfItsEntry(t *testing.T) {
	setup := func(t *testing.T) (string, *filer.Session, *buf) {
		dir := t.TempDir()
		tree(t, dir, "a.txt#1", "b.txt")
		s := twinsSession(true)
		a := openSpec(t, s, 1, "twins:"+dir)
		eq(t, a.shown(), []string{"a.txt", "b.txt"})
		tree(t, dir, "a.txt#2")
		if err := os.Remove(dir + "/a.txt#1"); err != nil {
			t.Fatal(err)
		}
		return dir, s, a
	}
	changed := func(t *testing.T, err error) {
		t.Helper()
		if !strings.Contains(err.Error(), filer.ErrChanged.Error()) {
			t.Fatalf("not refused as changed: %v", err)
		}
	}
	t.Run("deleted, shown again in another buffer", func(t *testing.T) {
		dir, s, a := setup(t)
		b := openSpec(t, s, 2, "twins:"+dir)
		eq(t, b.shown(), []string{"a.txt", "b.txt"})
		if b.idAt(b.find("a.txt")) == a.idAt(a.find("a.txt")) {
			t.Fatal("one line ID for two entries")
		}
		a.del("a.txt")
		r, err := trySave(s, a)
		changed(t, failed(t, r, err))
		eq(t, list(t, dir), []string{"a.txt#2", "b.txt"})
		// The line of the other buffer is of the one there: deleted.
		b.del("a.txt")
		save(t, s, b)
		eq(t, list(t, dir), []string{"b.txt"})
	})
	t.Run("renamed", func(t *testing.T) {
		dir, s, a := setup(t)
		a.rename(a.find("a.txt"), "c.txt")
		r, err := trySave(s, a)
		changed(t, failed(t, r, err))
		eq(t, list(t, dir), []string{"a.txt#2", "b.txt"})
	})
	t.Run("after the plan", func(t *testing.T) {
		dir := t.TempDir()
		tree(t, dir, "a.txt#1", "b.txt", "d/")
		s := twinsSession(true)
		a := openSpec(t, s, 1, "twins:"+dir)
		a.rename(a.find("a.txt"), "c.txt")
		p, err := s.Plan(ctx, []filer.Edit{{Buf: 1, Lines: a.lines, Visible: a.visible}})
		if err != nil {
			t.Fatal(err)
		}
		tree(t, dir, "a.txt#2")
		if err := os.Remove(dir + "/a.txt#1"); err != nil {
			t.Fatal(err)
		}
		r, err := s.Apply(ctx, p.ID)
		changed(t, failed(t, r, err))
		eq(t, list(t, dir), []string{"a.txt#2", "b.txt", "d/"})
		// Deleted, the same.
		a.render()
		tree(t, dir, "a.txt#3")
		if err := os.Remove(dir + "/a.txt#2"); err != nil {
			t.Fatal(err)
		}
		a.del("a.txt")
		r, err = trySave(s, a)
		changed(t, failed(t, r, err))
		eq(t, list(t, dir), []string{"a.txt#3", "b.txt", "d/"})
	})
}

// A buffer's file gone (deleted elsewhere): its write is refused, and
// says the ways out; :write! (WriteOpts.Anew) makes it anew where the
// buffer's path is the file's name, never where it is a Ref (which would
// be made as a name), nor over another entry there or a name of two.
func TestSameNamesWriteAnew(t *testing.T) {
	dir := t.TempDir()
	tree(t, dir, "a.txt#1", "b.txt#3", "c.txt#5", "c.txt#6")
	s := twinsSession(true)
	read := func(spec string) filer.File {
		t.Helper()
		f, err := s.Read(ctx, spec)
		if err != nil || f.ID == "" {
			t.Fatal(f, err)
		}
		return f
	}
	opts := func(f filer.File, anew bool) filer.WriteOpts {
		return filer.WriteOpts{ID: f.ID, Name: backend.Base(f.Path), Anew: anew}
	}
	refused := func(spec string, o filer.WriteOpts, says string) {
		t.Helper()
		_, err := s.Write(ctx, spec, []byte("mine"), o)
		if !errors.Is(err, filer.ErrChanged) || !strings.Contains(err.Error(), says) {
			t.Fatalf("%s: %v", spec, err)
		}
	}
	// Gone, by its name.
	a := read("twins:" + dir + "/a.txt")
	os.Remove(dir + "/a.txt#1")
	refused("twins:"+dir+"/a.txt", opts(a, false), ":write! writes it anew")
	if w, err := s.Write(ctx, "twins:"+dir+"/a.txt", []byte("mine"), opts(a, true)); err != nil || w.Name != "a.txt" {
		t.Fatal(w, err)
	}
	if content(t, dir+"/a.txt") != "mine" {
		t.Fatal("not made")
	}
	// Another entry there: refused, :write! too.
	b := read("twins:" + dir + "/b.txt")
	os.Rename(dir+"/b.txt#3", dir+"/b.txt#4")
	refused("twins:"+dir+"/b.txt", opts(b, true), ":edit! reads it")
	// Its name two entries' now: refused, :write! too.
	tree(t, dir, "b.txt#9")
	refused("twins:"+dir+"/b.txt", opts(b, true), "open the one meant from the filer")
	// Gone, by its Ref: refused, :write! too.
	c := read("twins:" + dir + "/c.txt@5")
	os.Remove(dir + "/c.txt#5")
	os.Remove(dir + "/c.txt#6")
	refused("twins:"+dir+"/c.txt@5", opts(c, true), ":saveas {name} writes it elsewhere")
	eq(t, list(t, dir), []string{"a.txt", "b.txt#4", "b.txt#9"})
}

// A move tells the keys of the backends it is between, and the ID of the
// entry where it went (another, into another backend: a copy), for the
// buffers that follow it; and the other paths of the entry the session
// knows (its Ref, read while its name was of two), for the buffers of
// files in it read by them.
func TestSameNamesMoveOps(t *testing.T) {
	dir, out := t.TempDir(), t.TempDir()
	tree(t, dir, "e#1/x.txt#2", "e#3/y.txt#4", "a.txt#5")
	s := twinsSession(true)
	b := openSpec(t, s, 1, "twins:"+dir)
	eq(t, b.shown(), []string{"e/", "e/", "a.txt"})
	ref := b.idAt(b.nth("e/", 1))
	if sp := s.Entries([]int{ref})[0].Spec; !strings.HasSuffix(sp, "/e@1") {
		t.Fatal(sp)
	}
	// e#3 gone: e is e#1's name alone, and its Ref is known still.
	if err := os.RemoveAll(dir + "/e#3"); err != nil {
		t.Fatal(err)
	}
	b.render()
	b.rename(b.find("e/"), "f/")
	op := moveOp(t, save(t, s, b))
	if op.SrcID != "1" || op.DstID != "1" || op.SrcKey == "" || op.SrcKey != op.DstKey {
		t.Fatalf("op: %+v", op)
	}
	if !slices.Equal(op.SrcAlso, []string{"twins:" + dir + "/e@1"}) {
		t.Fatalf("also: %q", op.SrcAlso)
	}
	// Into another backend: another entry there.
	l := openSpec(t, s, 2, "local:"+out)
	b.render()
	line := strings.TrimSpace(b.lines[b.find("a.txt")])
	b.del("a.txt")
	l.add(line)
	op = moveOp(t, save(t, s, b, l))
	if op.SrcID != "5" || op.DstID != "" || op.SrcKey == op.DstKey {
		t.Fatalf("op: %+v", op)
	}
}
