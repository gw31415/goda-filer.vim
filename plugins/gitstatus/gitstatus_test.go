package gitstatus_test

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/gw31415/goda-filer.vim/backend"
	"github.com/gw31415/goda-filer.vim/internal/filer"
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
	// Git names a work tree by its real path (on macOS /var is a link).
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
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
	names   map[int]string // id -> indent + name (+ "/")
	open    []int
	all     bool // every directory open (when first seen)
	seen    map[int]bool
}

var idRe = regexp.MustCompile(`^(\s*)/(\d+) `)

func open(t *testing.T, s *filer.Session, n int, spec string) *buf {
	t.Helper()
	if _, err := s.Open(ctx, n, spec); err != nil {
		t.Fatal(err)
	}
	b := &buf{t: t, s: s, n: n, all: true}
	b.render()
	return b
}

// render reads the view again, with the directories open as they were.
func (b *buf) render() {
	b.t.Helper()
	ls, err := b.s.Render(ctx, b.n, filer.State{Hidden: true, Expanded: b.open})
	if err != nil {
		b.t.Fatal(err)
	}
	if b.all {
		if b.seen == nil {
			b.seen = map[int]bool{}
		}
		more := false
		for _, l := range ls {
			if l.Type == "dir" && !l.Expanded && !b.seen[l.ID] {
				b.open = append(b.open, l.ID)
				more = true
			}
			b.seen[l.ID] = true
		}
		if more {
			b.render()
			return
		}
	}
	b.lines, b.visible, b.open, b.names = nil, nil, nil, map[int]string{}
	for _, l := range ls {
		b.lines = append(b.lines, l.Text)
		b.visible = append(b.visible, l.ID)
		name := strings.Repeat("  ", l.Depth) + l.Name
		if l.Type == "dir" {
			name += "/"
		}
		b.names[l.ID] = name
		if l.Expanded {
			b.open = append(b.open, l.ID)
		}
	}
}

// shown is the buffer as it looks: the label, then the name.
func (b *buf) shown() []string {
	var out []string
	for _, l := range b.lines {
		m := idRe.FindStringSubmatch(l)
		id, _ := strconv.Atoi(m[2])
		name := strings.TrimLeft(b.names[id], " ")
		label := l[len(m[0]):]
		if label != "" {
			name = label + " " + name
		}
		out = append(out, m[1]+name)
	}
	return out
}

// at is the line of the entry whose path (from the root) is p.
func (b *buf) at(p string) int {
	b.t.Helper()
	var stack []string
	for i, l := range b.lines {
		m := idRe.FindStringSubmatch(l)
		id, _ := strconv.Atoi(m[2])
		depth := len(m[1]) / 2
		stack = append(stack[:depth], strings.TrimSuffix(strings.TrimLeft(b.names[id], " "), "/"))
		if strings.Join(stack, "/") == p {
			return i
		}
	}
	b.t.Fatalf("no %s in %q", p, b.shown())
	return -1
}

// relabel sets the label of p.
func (b *buf) relabel(p, label string) {
	i := b.at(p)
	m := idRe.FindStringSubmatch(b.lines[i])
	b.lines[i] = m[0] + label
}

func (b *buf) del(p string) {
	i := b.at(p)
	b.lines = slices.Delete(b.lines, i, i+1)
}

func newSession() *filer.Session {
	return filer.NewSession(filer.Options{
		Backends: map[string]backend.Opener{"gitstatus": gitstatus.Opener()},
		Trashes:  []plugins.Trash{trash.New()},
	})
}

func edits(bufs []*buf) []filer.Edit {
	var out []filer.Edit
	for _, b := range bufs {
		out = append(out, filer.Edit{Buf: b.n, Lines: b.lines, Visible: b.visible})
	}
	return out
}

func plan(t *testing.T, s *filer.Session, bufs ...*buf) *filer.Plan {
	t.Helper()
	p, err := s.Plan(ctx, edits(bufs))
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func save(t *testing.T, s *filer.Session, bufs ...*buf) *filer.Plan {
	t.Helper()
	p := plan(t, s, bufs...)
	r, err := s.Apply(ctx, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !r.OK {
		for _, op := range r.Ops {
			t.Logf("%s %s: %s %s", op.Kind, op.Src, op.Status, op.Error)
		}
		t.Fatal("apply failed")
	}
	for _, b := range bufs {
		b.render()
	}
	return p
}

// refused: the plan of the edits has a problem of code.
func refused(t *testing.T, s *filer.Session, code string, bufs ...*buf) {
	t.Helper()
	_, err := s.Plan(ctx, edits(bufs))
	var pe *filer.ProblemsError
	if !errors.As(err, &pe) {
		t.Fatalf("not refused: %v", err)
	}
	has := func(ps []filer.Problem) bool {
		return slices.ContainsFunc(ps, func(p filer.Problem) bool { return p.Code == code })
	}
	if !has(pe.Problems) {
		t.Fatalf("refused, but not as %s: %+v", code, pe.Problems)
	}
	// It stays shown while the buffers are as they are.
	if c := s.Check(edits(bufs)); !has(c.Problems) {
		t.Fatalf("%s is not shown after the save: %+v", code, c.Problems)
	}
}

func TestList(t *testing.T) {
	dir := repo(t)
	s := newSession()
	b := open(t, s, 1, "gitstatus:"+dir)
	eq(t, b.shown(), []string{
		"dir/",
		"  ?? n.txt",
		"sub/",
		"  MM c.txt",
		"  .D d.txt",
		"M. a.txt",
		".M b.txt",
		"?? new.txt",
	})
	// A directory closed stays closed.
	b.open = slices.DeleteFunc(b.open, func(id int) bool { return b.names[id] == "sub/" })
	b.render()
	eq(t, b.shown(), []string{"dir/", "  ?? n.txt", "sub/", "M. a.txt", ".M b.txt", "?? new.txt"})
	// A directory of the list as the root.
	sub := open(t, s, 2, "gitstatus:"+dir+":sub")
	eq(t, sub.shown(), []string{"MM c.txt", ".D d.txt"})
	info, err := s.RootInfo(2)
	if err != nil || info["labeled"] != true || info["parent"] != "gitstatus:"+filepath.ToSlash(dir)+":" {
		t.Fatalf("root info %v %v", info, err)
	}
}

func TestOpenAndLocalPath(t *testing.T) {
	dir := repo(t)
	b := gitstatus.New(dir)
	read := func(p string) string {
		r, err := b.Open(ctx, p)
		if err != nil {
			t.Fatal(err)
		}
		defer r.Close()
		var sb strings.Builder
		buf := make([]byte, 64)
		for {
			n, err := r.Read(buf)
			sb.Write(buf[:n])
			if err != nil {
				break
			}
		}
		return sb.String()
	}
	if got := read("sub/c.txt"); got != "c3\n" {
		t.Fatalf("c.txt %q", got)
	}
	if got := read("sub/d.txt"); got != "sub/d.txt\n" {
		t.Fatalf("d.txt (deleted) %q", got)
	}
	if lp, ok := b.LocalPath("a.txt"); !ok || lp != filepath.Join(dir, "a.txt") {
		t.Fatalf("local path %q %v", lp, ok)
	}
	if _, ok := b.LocalPath("sub/d.txt"); ok {
		t.Fatal("a deleted file has a local path")
	}
}

func TestStageUnstageDiscard(t *testing.T) {
	dir := repo(t)
	s := newSession()
	b := open(t, s, 1, "gitstatus:"+dir)
	before := slices.Clone(b.shown())

	// Stage and unstage: undoable, so simple; the lines stay where they are.
	b.relabel("b.txt", "M.")
	b.relabel("a.txt", ".M")
	b.relabel("new.txt", "A.")
	b.relabel("sub/d.txt", "D.")
	p := save(t, s, b)
	if !p.Simple {
		t.Fatal("stage and unstage are not simple")
	}
	for _, op := range p.Ops {
		if op.Kind != "edit" {
			t.Fatalf("op %+v", op)
		}
	}
	same(t, status(t, dir), []string{" M a.txt", "?? dir/n.txt", "A  new.txt", "D  sub/d.txt", "M  b.txt", "MM sub/c.txt"})
	eq(t, b.shown(), []string{
		"dir/", "  ?? n.txt", "sub/", "  MM c.txt", "  D. d.txt", ".M a.txt", "M. b.txt", "A. new.txt",
	})
	if len(b.lines) != len(before) {
		t.Fatalf("lines moved: %q -> %q", before, b.shown())
	}

	// Unstage a new file: untracked again.
	b.relabel("new.txt", "..")
	save(t, s, b)
	if !slices.Contains(status(t, dir), "?? new.txt") {
		t.Fatal(status(t, dir))
	}
	// ...and back: stage it, then ?? unstages it, as the list shows it.
	b.relabel("new.txt", "A.")
	save(t, s, b)
	b.relabel("new.txt", "??")
	if p := save(t, s, b); !p.Simple || p.Ops[0].Note != "unstage new.txt" {
		t.Fatalf("plan %+v", p)
	}
	if !slices.Contains(status(t, dir), "?? new.txt") {
		t.Fatal(status(t, dir))
	}
	if l := b.lines[b.at("new.txt")]; !strings.HasSuffix(l, " ??") {
		t.Fatalf("new.txt shown as %q", l)
	}

	// A partly staged file: MM to M. stages the rest (simple).
	b.relabel("sub/c.txt", "M.")
	p = save(t, s, b)
	if !p.Simple || p.Ops[0].Note != "stage sub/c.txt" {
		t.Fatalf("plan %+v %+v", p, p.Ops[0])
	}
	same(t, status(t, dir), []string{" M a.txt", "?? dir/n.txt", "?? new.txt", "D  sub/d.txt", "M  b.txt", "M  sub/c.txt"})
	if got, _ := os.ReadFile(filepath.Join(dir, "sub/c.txt")); string(got) == "c2\n" {
		t.Fatalf("c.txt %q: the work tree change is gone", got)
	}

	// Discard: not undoable, so it asks.
	b.relabel("a.txt", "..")
	p = save(t, s, b)
	if p.Simple {
		t.Fatalf("a discard is simple: %+v %q", p.Ops[0], b.shown())
	}
	same(t, status(t, dir), []string{"?? dir/n.txt", "?? new.txt", "D  sub/d.txt", "M  b.txt", "M  sub/c.txt"})
}

func TestUnstageAndDiscard(t *testing.T) {
	dir := repo(t)
	s := newSession()
	b := open(t, s, 1, "gitstatus:"+dir)
	b.relabel("sub/c.txt", "..")
	p := save(t, s, b)
	if p.Simple || p.Ops[0].Note != "unstage and discard the change of sub/c.txt" {
		t.Fatalf("plan %+v %+v", p, p.Ops[0])
	}
	if got, _ := os.ReadFile(filepath.Join(dir, "sub/c.txt")); string(got) != "sub/c.txt\n" {
		t.Fatalf("c.txt %q", got)
	}
}

func TestDeleteIsBackToHead(t *testing.T) {
	dir := repo(t)
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	s := newSession()
	b := open(t, s, 1, "gitstatus:"+dir)
	b.del("a.txt")
	b.del("sub/c.txt")
	b.del("sub/d.txt")
	b.del("new.txt")
	p := plan(t, s, b)
	var notes []string
	for _, op := range p.Ops {
		notes = append(notes, op.Kind+" "+op.Note)
	}
	slices.Sort(notes)
	eq(t, notes, []string{"edit put a.txt back to HEAD", "edit put sub/c.txt back to HEAD",
		"edit put sub/d.txt back to HEAD", "edit trash the untracked file new.txt"})
	if p.Simple {
		t.Fatal("a delete is simple")
	}
	r, err := s.Apply(ctx, p.ID)
	if err != nil || !r.OK {
		t.Fatalf("apply %v %+v", err, r)
	}
	same(t, status(t, dir), []string{" M b.txt", "?? dir/n.txt"})
	if got, _ := os.ReadFile(filepath.Join(dir, "a.txt")); string(got) != "a.txt\n" {
		t.Fatalf("a.txt %q", got)
	}
	if _, err := os.Stat(filepath.Join(dir, "sub/d.txt")); err != nil {
		t.Fatal("d.txt not back")
	}

	// A directory: what is in it, untracked files deleted.
	b.render()
	b.del("dir/n.txt")
	b.del("dir")
	p = plan(t, s, b)
	if len(p.Ops) != 1 || p.Ops[0].Note != "put dir/ back to HEAD, deleting 1 new or untracked files" {
		t.Fatalf("ops %+v", p.Ops[0])
	}
	save(t, s, b)
	same(t, status(t, dir), []string{" M b.txt"})
}

func TestRefused(t *testing.T) {
	dir := repo(t)
	s := newSession()
	b := open(t, s, 1, "gitstatus:"+dir)
	for _, c := range []struct {
		code string
		edit func(b *buf)
	}{
		{"bad-edit", func(b *buf) { b.relabel("a.txt", "X.") }},           // another index letter
		{"bad-edit", func(b *buf) { b.relabel("b.txt", ".A") }},           // another work tree letter
		{"bad-edit", func(b *buf) { b.relabel("b.txt", "M") }},            // one letter
		{"bad-edit", func(b *buf) { b.relabel("new.txt", "..") }},         // untracked to nothing
		{"bad-edit", func(b *buf) { b.relabel("sub", "M.") }},             // a directory
		{"bad-edit", func(b *buf) { b.lines = append(b.lines, "x.txt") }}, // a new line
		{"bad-edit", func(b *buf) { b.lines = append(b.lines, b.lines[b.at("a.txt")]) }},
	} {
		b.render()
		c.edit(b)
		refused(t, s, c.code, b)
	}
	// A line moved under another directory.
	b.render()
	i := b.at("b.txt")
	line := b.lines[i]
	b.lines = slices.Delete(b.lines, i, i+1)
	b.lines = slices.Insert(b.lines, b.at("sub/c.txt"), "  "+line)
	refused(t, s, "bad-edit", b)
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
	b := open(t, s, 1, "gitstatus:"+dir)
	eq(t, b.shown(), []string{"UU f.txt"})
	b.relabel("f.txt", "..")
	refused(t, s, "bad-edit", b)
	write(t, dir, "f.txt", "resolved\n")
	b.render()
	b.relabel("f.txt", "M.")
	save(t, s, b)
	same(t, status(t, dir), []string{"M  f.txt"})
}

func TestNoCommitYet(t *testing.T) {
	dir := t.TempDir()
	run(t, dir, "init", "-q")
	write(t, dir, "a.txt", "a\n")
	write(t, dir, "b.txt", "b\n")
	run(t, dir, "add", ".")
	s := newSession()
	b := open(t, s, 1, "gitstatus:"+dir)
	b.relabel("a.txt", "..")
	b.del("b.txt")
	save(t, s, b)
	same(t, status(t, dir), []string{"?? a.txt"})
}

func TestEmpty(t *testing.T) {
	dir := t.TempDir()
	run(t, dir, "init", "-q")
	b := open(t, newSession(), 1, "gitstatus:"+dir)
	if len(b.lines) != 0 {
		t.Fatalf("lines %q", b.lines)
	}
}

func TestMarker(t *testing.T) {
	dir := repo(t)
	b := gitstatus.New(dir)
	group := func(m backend.Mark) string {
		if len(m.Spans) != 1 || m.Spans[0].Col != 0 || m.Spans[0].End != 2 {
			t.Fatalf("spans %+v", m)
		}
		return m.Spans[0].Group
	}
	got, _ := b.Marks(ctx, "sub", []string{"c.txt", "d.txt"})
	if group(got["c.txt"]) != "GodaFilerGitModified" || group(got["d.txt"]) != "GodaFilerGitDeleted" || got["c.txt"].Text != "" {
		t.Fatalf("marks %+v", got)
	}
	got, _ = b.Marks(ctx, "", []string{"a.txt", "sub", "new.txt"})
	if group(got["a.txt"]) != "GodaFilerGitStaged" || got["sub"].Text != "2" || group(got["new.txt"]) != "GodaFilerGitUntracked" {
		t.Fatalf("marks %+v", got)
	}
}

// The choices of each file (the Session's lsp.Lines), and that each is
// saved without a problem.
func TestLabelChoices(t *testing.T) {
	dir := repo(t)
	write(t, dir, "added.txt", "x\n")
	run(t, dir, "add", "added.txt")
	s := newSession()
	b := open(t, s, 1, "gitstatus:"+dir)
	choices := func(p string) string {
		t.Helper()
		cs, col, end, ok := s.Choices(ctx, b.lines[b.at(p)])
		if !ok || b.lines[b.at(p)][col:end] != idRe.ReplaceAllString(b.lines[b.at(p)], "") {
			t.Fatalf("%s: ok %v [%d, %d)", p, ok, col, end)
		}
		var out []string
		for _, c := range cs {
			if c.Action == "" || (c.Meaning == "" && c.Label != "??") {
				t.Errorf("%s: %+v", p, c)
			}
			out = append(out, c.Label)
		}
		return strings.Join(out, " ")
	}
	for p, want := range map[string]string{
		"a.txt":     ".M M.",       // unstage, as it is
		"b.txt":     "M. .. .M",    // stage, discard
		"sub/c.txt": "M. .M .. MM", // stage the rest, unstage, both
		"sub/d.txt": "D. .. .D",
		"new.txt":   "A. ??",
		"added.txt": "?? A.",
	} {
		if got := choices(p); got != want {
			t.Errorf("%s: %q, want %q", p, got, want)
		}
	}
	// No choices for a directory; no line of an entry: not ok.
	if cs, _, _, ok := s.Choices(ctx, b.lines[b.at("sub")]); !ok || len(cs) != 0 {
		t.Errorf("sub: %v %v", cs, ok)
	}
	if _, _, _, ok := s.Choices(ctx, "  new"); ok {
		t.Error("a line with no ID")
	}
	// Each choice is taken.
	for _, p := range []string{"a.txt", "b.txt", "sub/c.txt", "sub/d.txt", "new.txt", "added.txt"} {
		cs, _, _, _ := s.Choices(ctx, b.lines[b.at(p)])
		for _, c := range cs {
			saved := slices.Clone(b.lines)
			b.relabel(p, c.Label)
			if c := s.Check(edits([]*buf{b})); len(c.Problems) > 0 {
				t.Errorf("%s → %s: %v", p, b.lines[b.at(p)], c.Problems)
			}
			b.lines = saved
		}
	}
	// The meaning of the label as written now.
	b.relabel("b.txt", "M.")
	for line, want := range map[string]string{
		b.lines[b.at("b.txt")]:   "`M.` index: modified, work tree: unmodified",
		b.lines[b.at("new.txt")]: "`??` untracked",
	} {
		if got, _, _, ok := s.Describe(line); !ok || got != want {
			t.Errorf("%q: %q %v", line, got, ok)
		}
	}
	if got, _, _, _ := s.Describe(b.lines[b.at("sub")]); got != "" {
		t.Errorf("meaning of a directory: %q", got)
	}
}
