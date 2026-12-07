package gitstatus_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/gw31415/goda-filer.vim/backend"
	"github.com/gw31415/goda-filer.vim/filer"
	"github.com/gw31415/goda-filer.vim/plugins"
	"github.com/gw31415/goda-filer.vim/plugins/gitstatus"
	"github.com/gw31415/goda-filer.vim/plugins/trash"
)

var ctx = context.Background()

func run(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return string(out)
}

func write(t *testing.T, dir, p, text string) {
	t.Helper()
	full := filepath.Join(dir, p)
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

// repo makes a work tree: committed a.txt, b.txt, sub/c.txt, sub/d.txt, then
// a.txt changed and staged, b.txt changed (not staged), sub/c.txt staged and
// changed again, sub/d.txt deleted, new.txt and dir/n.txt untracked.
func repo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	run(t, dir, "init", "-q")
	for _, p := range []string{"a.txt", "b.txt", "sub/c.txt", "sub/d.txt"} {
		write(t, dir, p, p+"\n")
	}
	run(t, dir, "add", ".")
	run(t, dir, "commit", "-qm", "init")
	write(t, dir, "a.txt", "a2\n")
	write(t, dir, "b.txt", "b2\n")
	write(t, dir, "sub/c.txt", "c2\n")
	run(t, dir, "add", "a.txt", "sub/c.txt")
	write(t, dir, "sub/c.txt", "c3\n")
	os.Remove(filepath.Join(dir, "sub/d.txt"))
	write(t, dir, "new.txt", "new\n")
	write(t, dir, "dir/n.txt", "n\n")
	return dir
}

// same compares two lists of git status lines in any order.
func same(t *testing.T, got, want []string) {
	t.Helper()
	w := slices.Clone(want)
	slices.Sort(w)
	eq(t, got, w)
}

func status(t *testing.T, dir string) []string {
	t.Helper()
	var out []string
	for _, l := range strings.Split(run(t, dir, "status", "--porcelain=v1", "--untracked-files=all"), "\n") {
		if l != "" {
			out = append(out, l)
		}
	}
	slices.Sort(out)
	return out
}

func eq(t *testing.T, got, want []string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Fatalf("got  %q\nwant %q", got, want)
	}
}

type buf struct {
	t       *testing.T
	s       *filer.Session
	n       int
	lines   []string
	visible []int
}

var idRe = regexp.MustCompile(`/\d+ `)

func open(t *testing.T, s *filer.Session, n int, spec string) *buf {
	t.Helper()
	if _, err := s.Open(ctx, n, spec); err != nil {
		t.Fatal(err)
	}
	b := &buf{t: t, s: s, n: n}
	b.render()
	return b
}

func (b *buf) render() {
	b.t.Helper()
	ls, err := b.s.Render(ctx, b.n, filer.State{Hidden: true})
	if err != nil {
		b.t.Fatal(err)
	}
	b.lines, b.visible = nil, nil
	for _, l := range ls {
		b.lines = append(b.lines, l.Text)
		b.visible = append(b.visible, l.ID)
	}
}

func (b *buf) shown() []string {
	var out []string
	for _, l := range b.lines {
		out = append(out, idRe.ReplaceAllString(l, ""))
	}
	return out
}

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

// take removes the line name and returns it (with its ID), for a paste.
func (b *buf) take(name string) string {
	i := b.find(name)
	l := b.lines[i]
	b.lines = slices.Delete(b.lines, i, i+1)
	return l
}

func (b *buf) del(name string) { b.take(name) }

func newSession() *filer.Session {
	return filer.NewSession(filer.Options{
		Backends: map[string]backend.Opener{"git": gitstatus.Opener()},
		Trashes:  []plugins.Trash{trash.New()},
	})
}

func plan(t *testing.T, s *filer.Session, bufs ...*buf) *filer.Plan {
	t.Helper()
	var edits []filer.Edit
	for _, b := range bufs {
		edits = append(edits, filer.Edit{Buf: b.n, Lines: b.lines, Visible: b.visible})
	}
	p, err := s.Plan(ctx, edits)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func save(t *testing.T, s *filer.Session, bufs ...*buf) *filer.Result {
	t.Helper()
	p := plan(t, s, bufs...)
	r, err := s.Apply(ctx, p.ID)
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

func failSave(t *testing.T, s *filer.Session, bufs ...*buf) {
	t.Helper()
	var edits []filer.Edit
	for _, b := range bufs {
		edits = append(edits, filer.Edit{Buf: b.n, Lines: b.lines, Visible: b.visible})
	}
	p, err := s.Plan(ctx, edits)
	if err != nil {
		return
	}
	r, err := s.Apply(ctx, p.ID)
	if err == nil && r.OK {
		for _, op := range r.Ops {
			t.Logf("%s %s -> %s: %s", op.Kind, op.Src, op.Dst, op.Status)
		}
		t.Fatal("saved, want an error")
	}
}

func TestList(t *testing.T) {
	dir := repo(t)
	s := newSession()
	root := open(t, s, 1, "git:"+dir)
	eq(t, root.shown(), []string{"staged/", "unstaged/", "untracked/"})
	eq(t, open(t, s, 2, "git:"+dir+":staged").shown(), []string{"sub/", "a.txt"})
	eq(t, open(t, s, 3, "git:"+dir+":staged/sub").shown(), []string{"c.txt"})
	eq(t, open(t, s, 4, "git:"+dir+":unstaged").shown(), []string{"sub/", "b.txt"})
	eq(t, open(t, s, 5, "git:"+dir+":unstaged/sub").shown(), []string{"c.txt", "d.txt"})
	eq(t, open(t, s, 6, "git:"+dir+":untracked").shown(), []string{"dir/", "new.txt"})

	// A directory in the work tree opens the whole work tree.
	if _, err := s.Open(ctx, 7, "git:"+filepath.Join(dir, "sub")); err != nil {
		t.Fatal(err)
	}
	r, err := s.RootInfo(7)
	if err != nil {
		t.Fatal(err)
	}
	if want := "git:" + filepath.ToSlash(dir) + ":"; r["spec"] != want {
		t.Fatalf("spec %q, want %q", r["spec"], want)
	}
}

func TestOpenAndLocalPath(t *testing.T) {
	dir := repo(t)
	b := gitstatus.New(dir)
	read := func(p string) string {
		t.Helper()
		rc, err := b.Open(ctx, p)
		if err != nil {
			t.Fatal(err)
		}
		defer rc.Close()
		var sb strings.Builder
		buf := make([]byte, 64)
		for {
			n, err := rc.Read(buf)
			sb.Write(buf[:n])
			if err != nil {
				break
			}
		}
		return sb.String()
	}
	if got := read("staged/sub/c.txt"); got != "c2\n" {
		t.Fatalf("staged c.txt %q", got)
	}
	if got := read("unstaged/sub/c.txt"); got != "c3\n" {
		t.Fatalf("unstaged c.txt %q", got)
	}
	if got := read("unstaged/sub/d.txt"); got != "sub/d.txt\n" {
		t.Fatalf("deleted d.txt %q", got)
	}
	if p, ok := b.LocalPath("unstaged/b.txt"); !ok || p != filepath.Join(dir, "b.txt") {
		t.Fatalf("local path %q %v", p, ok)
	}
	if _, ok := b.LocalPath("unstaged/sub/d.txt"); ok {
		t.Fatal("a deleted file has a local path")
	}
	if _, ok := b.LocalPath("staged/sub"); ok {
		t.Fatal("a directory has a local path")
	}
}

func TestStageAndUnstage(t *testing.T) {
	dir := repo(t)
	s := newSession()
	unstaged := open(t, s, 1, "git:"+dir+":unstaged")
	staged := open(t, s, 2, "git:"+dir+":staged")
	untracked := open(t, s, 3, "git:"+dir+":untracked")

	// Stage b.txt and new.txt, unstage a.txt.
	staged.lines = append(staged.lines, unstaged.take("b.txt"), untracked.take("new.txt"))
	unstaged.lines = append(unstaged.lines, staged.take("a.txt"))
	p := plan(t, s, unstaged, staged, untracked)
	for _, op := range p.Ops {
		if op.Kind != "move" {
			t.Fatalf("op %s %s -> %s", op.Kind, op.Src, op.Dst)
		}
	}
	save(t, s, unstaged, staged, untracked)
	same(t, status(t, dir), []string{" M a.txt", "?? dir/n.txt", "A  new.txt", "M  b.txt", "MM sub/c.txt", " D sub/d.txt"})

	// A whole directory: stage the deletion and the change in sub/.
	unstaged.render()
	staged.render()
	i := unstaged.find("sub/")
	line := unstaged.lines[i]
	unstaged.lines = slices.Delete(unstaged.lines, i, i+1)
	staged.del("sub/") // the staged sub/c.txt is replaced by the work tree's
	staged.lines = append(staged.lines, line)
	save(t, s, unstaged, staged)
	same(t, status(t, dir), []string{" M a.txt", "?? dir/n.txt", "A  new.txt", "D  sub/d.txt", "M  b.txt", "M  sub/c.txt"})
}

func TestMoveIntoNewDirectory(t *testing.T) {
	dir := repo(t)
	s := newSession()
	unstaged := open(t, s, 1, "git:"+dir+":unstaged/sub")
	staged := open(t, s, 2, "git:"+dir+":staged")
	l := unstaged.take("d.txt")
	// Into staged/sub/, written with its directory.
	staged.lines = append(staged.lines, strings.Replace(l, "d.txt", "sub/d.txt", 1))
	save(t, s, unstaged, staged)
	same(t, status(t, dir), []string{" M b.txt", "?? dir/n.txt", "?? new.txt", "D  sub/d.txt", "M  a.txt", "MM sub/c.txt"})
}

func TestDeleteUnstagesDiscardsRemoves(t *testing.T) {
	dir := repo(t)
	s := newSession()
	staged := open(t, s, 1, "git:"+dir+":staged")
	unstaged := open(t, s, 2, "git:"+dir+":unstaged")
	untracked := open(t, s, 3, "git:"+dir+":untracked")
	staged.del("a.txt")
	unstaged.del("b.txt")
	unstaged.del("sub/")
	untracked.del("dir/")
	p := plan(t, s, staged, unstaged, untracked)
	if p.Simple {
		t.Fatal("deletes saved without asking")
	}
	for _, op := range p.Ops {
		if op.Kind != "delete" {
			t.Fatalf("op %s %s", op.Kind, op.Src)
		}
	}
	save(t, s, staged, unstaged, untracked)
	same(t, status(t, dir), []string{" M a.txt", "?? new.txt", "M  sub/c.txt"})
	if _, err := os.Stat(filepath.Join(dir, "dir")); !os.IsNotExist(err) {
		t.Fatal("the untracked directory is still there")
	}
	if got, _ := os.ReadFile(filepath.Join(dir, "b.txt")); string(got) != "b.txt\n" {
		t.Fatalf("b.txt %q", got)
	}
	if got, _ := os.ReadFile(filepath.Join(dir, "sub/d.txt")); string(got) != "sub/d.txt\n" {
		t.Fatalf("sub/d.txt %q", got)
	}
}

func TestUntrackedFileGoesToTrash(t *testing.T) {
	dir := repo(t)
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	s := newSession()
	untracked := open(t, s, 1, "git:"+dir+":untracked")
	untracked.del("new.txt")
	p := plan(t, s, untracked)
	if len(p.Ops) != 1 || p.Ops[0].Kind != "trash" {
		t.Fatalf("ops %+v", p.Ops)
	}
}

func TestRefused(t *testing.T) {
	dir := repo(t)
	s := newSession()

	// A rename.
	staged := open(t, s, 1, "git:"+dir+":staged")
	i := staged.find("a.txt")
	staged.lines[i] = strings.Replace(staged.lines[i], "a.txt", "z.txt", 1)
	failSave(t, s, staged)

	// A copy, a new file, between unstaged and untracked, a group.
	for _, edit := range []func(u, n, r *buf){
		func(u, n, r *buf) { u.lines = append(u.lines, strings.Replace(u.lines[u.find("b.txt")], "b.txt", "b2.txt", 1)) },
		func(u, n, r *buf) { u.lines = append(u.lines, "x.txt") },
		func(u, n, r *buf) { n.lines = append(n.lines, u.take("b.txt")) },
		func(u, n, r *buf) { r.del("staged/") },
	} {
		s := newSession()
		u := open(t, s, 1, "git:"+dir+":unstaged")
		n := open(t, s, 2, "git:"+dir+":untracked")
		r := open(t, s, 3, "git:"+dir)
		edit(u, n, r)
		failSave(t, s, u, n, r)
	}
	same(t, status(t, dir), []string{" D sub/d.txt", " M b.txt", "?? dir/n.txt", "?? new.txt", "M  a.txt", "MM sub/c.txt"})
}

func TestConflict(t *testing.T) {
	dir := t.TempDir()
	run(t, dir, "init", "-q", "-b", "main")
	write(t, dir, "f.txt", "base\n")
	run(t, dir, "add", ".")
	run(t, dir, "commit", "-qm", "base")
	run(t, dir, "checkout", "-qb", "other")
	write(t, dir, "f.txt", "other\n")
	run(t, dir, "commit", "-qam", "other")
	run(t, dir, "checkout", "-q", "main")
	write(t, dir, "f.txt", "main\n")
	run(t, dir, "commit", "-qam", "main")
	exec.Command("git", "-C", dir, "merge", "-q", "other").Run()
	s := newSession()
	root := open(t, s, 1, "git:"+dir)
	eq(t, root.shown(), []string{"staged/", "unmerged/", "unstaged/", "untracked/"})
	m := open(t, s, 2, "git:"+dir+":unmerged")
	marks, _ := gitstatus.Marker().Marks(ctx, gitstatus.New(dir), "unmerged", []string{"f.txt"})
	if marks["f.txt"].Text != "UU" {
		t.Fatalf("mark %+v", marks)
	}
	// Deleting a conflict is refused; staging it resolves it.
	m.del("f.txt")
	failSave(t, s, m)
	m.render()
	st := open(t, s, 3, "git:"+dir+":staged")
	write(t, dir, "f.txt", "resolved\n")
	st.lines = append(st.lines, m.take("f.txt"))
	save(t, s, m, st)
	same(t, status(t, dir), []string{"M  f.txt"})
}

func TestNoCommitYet(t *testing.T) {
	dir := t.TempDir()
	run(t, dir, "init", "-q")
	write(t, dir, "a.txt", "a\n")
	run(t, dir, "add", ".")
	s := newSession()
	staged := open(t, s, 1, "git:"+dir+":staged")
	untracked := open(t, s, 2, "git:"+dir+":untracked")
	untracked.lines = append(untracked.lines, staged.take("a.txt"))
	save(t, s, staged, untracked)
	same(t, status(t, dir), []string{"?? a.txt"})
}

func TestMarker(t *testing.T) {
	dir := repo(t)
	b := gitstatus.New(dir)
	m := gitstatus.Marker()
	got, _ := m.Marks(ctx, b, "unstaged/sub", []string{"c.txt", "d.txt"})
	if got["c.txt"].Text != "M" || got["d.txt"].Text != "D" {
		t.Fatalf("marks %+v", got)
	}
	got, _ = m.Marks(ctx, b, "", []string{"staged", "unstaged", "untracked"})
	if got["staged"].Text != "2" || got["unstaged"].Text != "3" || got["untracked"].Text != "2" {
		t.Fatalf("marks %+v", got)
	}
	if got, _ := m.Marks(ctx, nil, "", []string{"x"}); got != nil {
		t.Fatalf("marks of another backend %+v", got)
	}
}
