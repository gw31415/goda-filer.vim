package gitlog_test

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/gw31415/goda-filer.vim/backend"
	"github.com/gw31415/goda-filer.vim/internal/filer"
	"github.com/gw31415/goda-filer.vim/plugins/gitlog"
)

func sessionOf(d gitlog.Domains) *filer.Session {
	return filer.NewSession(filer.Options{
		Backends: map[string]backend.Opener{d.Log: d.LogOpener(), d.Tree: d.TreeOpener()},
	})
}

// history makes a repository of four commits, newest last:
//
//	one    a.txt, b.txt
//	two    a.txt changed, d.txt added (with a body)
//	three  c/x.txt added
//	four   b.txt changed
func history(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	run(t, dir, "init", "-q", "-b", "main")
	write(t, dir, "a.txt", "a1\n")
	write(t, dir, "b.txt", "b1\n")
	run(t, dir, "add", ".")
	run(t, dir, "commit", "-qm", "one")
	write(t, dir, "a.txt", "a2\n")
	write(t, dir, "d.txt", "d\n")
	run(t, dir, "add", ".")
	run(t, dir, "commit", "-qm", "two", "-m", "the body of two")
	write(t, dir, "c/x.txt", "x\n")
	run(t, dir, "add", ".")
	run(t, dir, "commit", "-qm", "three")
	write(t, dir, "b.txt", "b2\n")
	run(t, dir, "commit", "-qam", "four")
	return dir
}

// logView opens the log in buf, the commits whose subjects are given open.
func logView(t *testing.T, s *filer.Session, buf int, dir string, open ...string) *view {
	t.Helper()
	if _, err := s.Open(ctx, buf, "gitlog:"+dir); err != nil {
		t.Fatal(err)
	}
	ls, err := s.Render(ctx, buf, filer.State{})
	if err != nil {
		t.Fatal(err)
	}
	var exp []int
	for _, l := range ls {
		for _, o := range open {
			if backend.FirstLine(l.Label) == o {
				exp = append(exp, l.ID)
			}
		}
	}
	for {
		ls, err = s.Render(ctx, buf, filer.State{Expanded: exp})
		if err != nil {
			t.Fatal(err)
		}
		more := false
		for _, l := range ls {
			if l.Depth > 0 && l.Type == "dir" && !slices.Contains(exp, l.ID) {
				exp, more = append(exp, l.ID), true
			}
		}
		if !more {
			break
		}
	}
	v := &view{lines: ls, edit: filer.Edit{Buf: buf}}
	for _, l := range ls {
		v.edit.Lines = append(v.edit.Lines, l.Text)
		v.edit.Visible = append(v.edit.Visible, l.ID)
	}
	return v
}

// at is the index of the line whose subject (the first line of its label)
// is s, or whose name is s.
func (v *view) at(t *testing.T, s string) int {
	t.Helper()
	for i, l := range v.lines {
		if (l.Label != "" && backend.FirstLine(l.Label) == s) || (l.Label == "" && l.Name == s) {
			return i
		}
	}
	t.Fatalf("no line %q", s)
	return -1
}

// edited is the edit of v with its lines as given.
func (v *view) edited(lines []string) filer.Edit {
	e := v.edit
	e.Lines = lines
	e.Visible = slices.Clone(v.edit.Visible)
	return e
}

func lines(v *view) []string { return slices.Clone(v.edit.Lines) }

// save plans and applies e, which must be saved.
func save(t *testing.T, s *filer.Session, e filer.Edit) *filer.Plan {
	t.Helper()
	p, err := s.Plan(ctx, []filer.Edit{e})
	if err != nil {
		t.Fatalf("plan: %v", err)
	}
	res, err := s.Apply(ctx, p.ID)
	if err != nil || !res.OK {
		for _, op := range res.Ops {
			t.Logf("%s %s %s %s", op.Kind, op.Note, op.Status, op.Error)
		}
		t.Fatalf("apply: %v", err)
	}
	return p
}

// refusedAs: e cannot be saved, for a problem whose message has want.
func refusedAs(t *testing.T, s *filer.Session, e filer.Edit, want string) {
	t.Helper()
	_, err := s.Plan(ctx, []filer.Edit{e})
	var pe *filer.ProblemsError
	if !errors.As(err, &pe) {
		t.Fatalf("not refused: %v", err)
	}
	for _, p := range pe.Problems {
		if strings.Contains(p.Message, want) {
			return
		}
	}
	t.Fatalf("refused, but not for %q: %+v", want, pe.Problems)
}

func subjects(t *testing.T, dir string) []string {
	return strings.Split(run(t, dir, "log", "--format=%s"), "\n")
}

func notes(p *filer.Plan) []string {
	var out []string
	for _, op := range p.Ops {
		out = append(out, op.Note)
	}
	return out
}

func TestRewriteOrder(t *testing.T) {
	dir := history(t)
	head := run(t, dir, "rev-parse", "HEAD")
	tree := run(t, dir, "rev-parse", "HEAD^{tree}")
	// Changes of the work tree of their own stay.
	write(t, dir, "a.txt", "local\n")
	s := newSession()
	v := logView(t, s, 1, dir)
	ls := lines(v)
	ls[0], ls[1] = ls[1], ls[0] // four and three
	p := save(t, s, v.edited(ls))
	if n := notes(p); !slices.Contains(n, "put the commits in the new order") {
		t.Fatalf("notes %q", n)
	}
	eq(t, subjects(t, dir), []string{"three", "four", "two", "one"})
	if got := run(t, dir, "rev-parse", "HEAD^{tree}"); got != tree {
		t.Fatal("the tree changed")
	}
	if got := run(t, dir, "rev-parse", "ORIG_HEAD"); got != head {
		t.Fatal("ORIG_HEAD is not the old HEAD")
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "a.txt")); string(b) != "local\n" {
		t.Fatalf("the work tree changed: %q", b)
	}
	// The commits below are the same.
	if run(t, dir, "rev-parse", "HEAD~2") != run(t, dir, "rev-parse", "ORIG_HEAD~2") {
		t.Fatal("two was made anew")
	}
	// The log shows the new history.
	v = logView(t, s, 1, dir)
	if backend.FirstLine(v.lines[0].Label) != "three" {
		t.Fatalf("log %q", v.shown())
	}
}

func TestRewriteReword(t *testing.T) {
	dir := history(t)
	s := newSession()
	v := logView(t, s, 1, dir)
	ls := lines(v)
	i := v.at(t, "two")
	ls[i] = strings.TrimSuffix(ls[i], "two") + "deux"
	p := save(t, s, v.edited(ls))
	if n := notes(p); !slices.Contains(n, "reword "+v.lines[i].Name+": two → deux") {
		t.Fatalf("notes %q", n)
	}
	eq(t, subjects(t, dir), []string{"four", "three", "deux", "one"})
	if got := run(t, dir, "log", "-1", "--format=%B", "HEAD~2"); got != "deux\n\nthe body of two" {
		t.Fatalf("message %q", got)
	}
	if got := run(t, dir, "log", "-1", "--format=%an %ad", "--date=iso", "HEAD~2"); !strings.HasPrefix(got, "t 2026-12-01") {
		t.Fatalf("author %q", got)
	}
	// The subject is not left empty.
	v = logView(t, s, 1, dir)
	ls = lines(v)
	ls[0] = strings.TrimSuffix(ls[0], "four")
	refusedAs(t, s, v.edited(ls), "subject is empty")
}

func TestRewriteFixup(t *testing.T) {
	dir := history(t)
	tree := run(t, dir, "rev-parse", "HEAD^{tree}")
	s := newSession()
	v := logView(t, s, 1, dir)
	ls := lines(v)
	// four, right under two.
	four := ls[0]
	ls = slices.Delete(ls, 0, 1)
	i := slices.Index(ls, v.edit.Lines[v.at(t, "two")])
	ls = slices.Insert(ls, i+1, "  "+strings.TrimSpace(four))
	p := save(t, s, v.edited(ls))
	if n := notes(p); !slices.ContainsFunc(n, func(s string) bool { return strings.HasPrefix(s, "fixup ") && strings.Contains(s, "four into") }) {
		t.Fatalf("notes %q", n)
	}
	eq(t, subjects(t, dir), []string{"three", "two", "one"})
	eq(t, strings.Split(run(t, dir, "show", "--format=", "--name-only", "HEAD~1"), "\n"), []string{"a.txt", "b.txt", "d.txt"})
	if run(t, dir, "rev-parse", "HEAD^{tree}") != tree {
		t.Fatal("the tree changed")
	}
}

func TestRewriteMoveChange(t *testing.T) {
	dir := history(t)
	s := newSession()
	v := logView(t, s, 1, dir, "two")
	ls := lines(v)
	// d.txt of two, into one (right under its line).
	d := v.at(t, "d.txt")
	line := ls[d]
	ls = slices.Delete(ls, d, d+1)
	one := slices.Index(ls, v.edit.Lines[v.at(t, "one")])
	ls = slices.Insert(ls, one+1, line)
	p := save(t, s, v.edited(ls))
	if n := notes(p); !slices.ContainsFunc(n, func(s string) bool { return strings.HasPrefix(s, "move d.txt from ") }) {
		t.Fatalf("notes %q", n)
	}
	eq(t, strings.Split(run(t, dir, "show", "--format=", "--name-only", "HEAD~2"), "\n"), []string{"a.txt"})
	eq(t, strings.Split(run(t, dir, "show", "--format=", "--name-only", "HEAD~3"), "\n"), []string{"a.txt", "b.txt", "d.txt"})

	// The path of a change does not change: a directory of its own.
	v = logView(t, s, 1, dir, "three")
	ls = lines(v)
	x := v.at(t, "x.txt")
	ls[x] = "  " + strings.TrimLeft(ls[x], " ") // out of c/
	refusedAs(t, s, v.edited(ls), "path of a change")
	// A file at the top.
	ls = lines(v)
	ls[x] = strings.TrimLeft(ls[x], " ")
	refusedAs(t, s, v.edited(ls), "goes under a commit")
	// A commit with no change left.
	ls = lines(v)
	c := v.at(t, "c")
	ls = slices.Delete(ls, c, c+2)
	ls = append(ls, "  c/", "    "+strings.TrimLeft(v.edit.Lines[x], " "))
	refusedAs(t, s, v.edited(ls), "no change left")
}

func TestRewriteDrop(t *testing.T) {
	dir := history(t)
	s := newSession()
	v := logView(t, s, 1, dir, "two")
	ls := lines(v)
	// three, and d.txt of two.
	ls = slices.DeleteFunc(ls, func(l string) bool {
		return l == v.edit.Lines[v.at(t, "three")] || l == v.edit.Lines[v.at(t, "d.txt")]
	})
	p := save(t, s, v.edited(ls))
	n := notes(p)
	if !slices.ContainsFunc(n, func(s string) bool { return strings.HasPrefix(s, "drop ") && strings.HasSuffix(s, " three") }) ||
		!slices.ContainsFunc(n, func(s string) bool { return strings.HasPrefix(s, "drop d.txt of ") }) {
		t.Fatalf("notes %q", n)
	}
	eq(t, subjects(t, dir), []string{"four", "two", "one"})
	for _, f := range []string{"c/x.txt", "d.txt"} {
		if _, err := os.Stat(filepath.Join(dir, f)); err == nil {
			t.Fatalf("%s is still in the work tree", f)
		}
	}
	if st := run(t, dir, "status", "--porcelain"); st != "" {
		t.Fatalf("status %q", st)
	}
}

// A drop keeps what is staged staged (#10), and refuses when a staged
// change does not apply over the new history.
func TestRewriteDropKeepsStaged(t *testing.T) {
	dir := history(t)
	write(t, dir, "b.txt", "b3\n")
	write(t, dir, "e.txt", "e\n")
	run(t, dir, "add", "b.txt", "e.txt")
	write(t, dir, "a.txt", "a3\n") // not staged
	s := newSession()
	v := logView(t, s, 1, dir)
	ls := slices.DeleteFunc(lines(v), func(l string) bool { return l == v.edit.Lines[v.at(t, "three")] })
	p := save(t, s, v.edited(ls))
	if !slices.ContainsFunc(notes(p), func(s string) bool { return strings.Contains(s, "the staged changes stay staged") }) {
		t.Fatalf("notes %q", notes(p))
	}
	eq(t, subjects(t, dir), []string{"four", "two", "one"})
	eq(t, strings.Split(run(t, dir, "status", "--porcelain"), "\n"), []string{"M a.txt", "M  b.txt", "A  e.txt"}) // " M a.txt", trimmed

	// A staged change of the file the dropped commit adds.
	dir = history(t)
	write(t, dir, "c/x.txt", "x2\n")
	run(t, dir, "add", "c/x.txt")
	s = newSession()
	v = logView(t, s, 1, dir)
	ls = slices.DeleteFunc(lines(v), func(l string) bool { return l == v.edit.Lines[v.at(t, "three")] })
	refusedAs(t, s, v.edited(ls), "do not apply over the new history")
	eq(t, subjects(t, dir), []string{"four", "three", "two", "one"})
}

func TestRewriteRefused(t *testing.T) {
	dir := history(t)
	s := newSession()
	v := logView(t, s, 1, dir)
	// A conflict: two before one (a.txt is made in one).
	ls := lines(v)
	n := len(ls)
	ls[n-1], ls[n-2] = ls[n-2], ls[n-1]
	refusedAs(t, s, v.edited(ls), "conflict")
	// A new commit, a copy.
	refusedAs(t, s, v.edited(append(lines(v), "2026-12-01 new")), "cannot be made here")
	refusedAs(t, s, v.edited(append(lines(v), v.edit.Lines[0])), "copied")
	// Pushed: two is in origin/main. Refused when the domains say so.
	run(t, dir, "update-ref", "refs/remotes/origin/main", "HEAD~2")
	strict := sessionOf(gitlog.Domains{Log: "gitlog", Tree: "gittree", Pushed: gitlog.PushedRefuse})
	sv := logView(t, strict, 1, dir)
	ls = lines(sv)
	i := sv.at(t, "two")
	ls[i] = strings.TrimSuffix(ls[i], "two") + "deux"
	refusedAs(t, strict, sv.edited(ls), "pushed")
	// What is above it is not.
	ls = lines(sv)
	ls[0], ls[1] = ls[1], ls[0]
	save(t, strict, sv.edited(ls))
	// Saving asks with a warning, whatever the setting; the setting says
	// whether the diagnostics warn while it is edited.
	for _, c := range []struct {
		p    gitlog.Pushed
		diag int // the severity of the diagnostic, 0 for none
	}{{gitlog.PushedWarn, filer.SeverityWarning}, {gitlog.PushedAllow, 0}, {gitlog.PushedRefuse, filer.SeverityError}} {
		ws := sessionOf(gitlog.Domains{Log: "gitlog", Tree: "gittree", Pushed: c.p})
		wv := logView(t, ws, 1, dir)
		ls = lines(wv)
		i = wv.at(t, "two")
		ls[i] = strings.TrimSuffix(ls[i], "two") + "deux"
		ck := ws.Check([]filer.Edit{wv.edited(ls)})
		diag := 0
		for _, p := range ck.Problems {
			if strings.Contains(p.Message, "pushed") {
				diag = p.Severity
				if p.Line != i {
					t.Fatalf("pushed %v: the diagnostic is at line %d", c.p, p.Line)
				}
			}
		}
		if diag != c.diag {
			t.Fatalf("pushed %v: diagnostics %+v", c.p, ck.Problems)
		}
		if c.p == gitlog.PushedRefuse {
			continue
		}
		if len(ck.States) == 0 {
			t.Fatalf("pushed %v: no states", c.p)
		}
		p, err := ws.Plan(ctx, []filer.Edit{wv.edited(ls)})
		if err != nil {
			t.Fatalf("pushed %v: %v", c.p, err)
		}
		if !slices.ContainsFunc(p.Ops, func(op *filer.Op) bool { return op.Kind == "warning" && strings.Contains(op.Note, "pushed") }) {
			t.Fatalf("pushed %v: notes %q", c.p, notes(p))
		}
		ws.Discard(p.ID)
	}
	// A merge.
	run(t, dir, "update-ref", "-d", "refs/remotes/origin/main")
	run(t, dir, "checkout", "-qb", "side", "HEAD~1")
	write(t, dir, "e.txt", "e\n")
	run(t, dir, "add", ".")
	run(t, dir, "commit", "-qm", "side")
	run(t, dir, "checkout", "-q", "main")
	run(t, dir, "merge", "-q", "--no-ff", "-m", "merge", "side")
	v = logView(t, s, 1, dir)
	ls = lines(v)
	i = v.at(t, "two")
	ls[i] = strings.TrimSuffix(ls[i], "two") + "deux"
	refusedAs(t, s, v.edited(ls), "merge")
}

func TestRewriteRootAndNewDir(t *testing.T) {
	dir := history(t)
	tree := run(t, dir, "rev-parse", "HEAD^{tree}")
	s := newSession()
	v := logView(t, s, 1, dir, "three")
	ls := lines(v)
	// The first commit reworded, and c/x.txt of three into it, in a
	// directory line typed for it.
	one := v.at(t, "one")
	x := v.at(t, "x.txt")
	ls[one] = strings.TrimSuffix(ls[one], "one") + "first"
	// three keeps nothing: drop its line (and the directory left).
	ls = slices.DeleteFunc(ls, func(l string) bool {
		return l == v.edit.Lines[v.at(t, "three")] || l == v.edit.Lines[v.at(t, "c")] || l == v.edit.Lines[x]
	})
	ls = append(ls, "  c/", "    "+strings.TrimLeft(v.edit.Lines[x], " "))
	save(t, s, v.edited(ls))
	eq(t, subjects(t, dir), []string{"four", "two", "first"})
	eq(t, strings.Split(run(t, dir, "show", "--format=", "--name-only", "HEAD~2"), "\n"), []string{"a.txt", "b.txt", "c/x.txt"})
	if run(t, dir, "rev-parse", "HEAD^{tree}") != tree {
		t.Fatal("the tree changed")
	}
}

// An open commit whose line alone is moved leaves its files to the commit
// above: refused, as it has no change left.
func TestRewriteOpenLineAlone(t *testing.T) {
	dir := history(t)
	s := newSession()
	v := logView(t, s, 1, dir, "three")
	ls := lines(v)
	three := v.at(t, "three")
	line := ls[three]
	ls = slices.Delete(ls, three, three+1)
	ls = append(ls, line)
	refusedAs(t, s, v.edited(ls), "no change left")
}

// The message of a commit made anew is kept byte for byte (a subject of
// two lines, an indented body, a trailer, no newline added); a line edited
// replaces the first line of the message only.
func TestRewriteMessage(t *testing.T) {
	dir := history(t)
	msg := "subject of\ntwo lines\n\nbody\n\n    indented\n# not a comment\n\nSigned-off-by: t <t@t>\n"
	write(t, dir, "e.txt", "e\n")
	run(t, dir, "add", ".")
	run(t, dir, "commit", "-q", "--cleanup=verbatim", "-m", msg)
	write(t, dir, "f.txt", "f\n")
	run(t, dir, "add", ".")
	run(t, dir, "commit", "-qm", "last")
	raw := func(rev string) string {
		_, m, _ := strings.Cut(run(t, dir, "cat-file", "commit", rev)+"\n", "\n\n")
		return m
	}
	s := newSession()
	v := logView(t, s, 1, dir)
	ls := lines(v)
	ls[0], ls[1] = ls[1], ls[0]
	save(t, s, v.edited(ls))
	if got := raw("HEAD"); got != msg {
		t.Fatalf("message %q", got)
	}
	v = logView(t, s, 1, dir)
	ls = lines(v)
	i := v.at(t, "subject of")
	ls[i] = strings.TrimSuffix(ls[i], "subject of") + "the subject of"
	save(t, s, v.edited(ls))
	if got, want := raw("HEAD"), "the "+msg; got != want {
		t.Fatalf("reworded %q, want %q", got, want)
	}
	if got := run(t, dir, "log", "-1", "--format=%an <%ae> %ad", "--date=raw", "HEAD"); got != run(t, dir, "log", "-1", "--format=%an <%ae> %ad", "--date=raw", "ORIG_HEAD") {
		t.Fatalf("author %q", got)
	}
}

// The whole message, set apart from the line (Edit.Labels), is saved with
// the line: its first line as the line says.
func TestRewriteWholeMessage(t *testing.T) {
	dir := history(t)
	s := newSession()
	v := logView(t, s, 1, dir)
	i := v.at(t, "two")
	id := v.lines[i].ID
	if v.lines[i].Label != "two\n\nthe body of two\n" {
		t.Fatalf("label %q", v.lines[i].Label)
	}
	msg := "deux,\nen deux lignes\n\nun corps\nde deux lignes\n\nCo-authored-by: x <x@x>\n"
	// The line edited too: the first line of the message.
	ls := lines(v)
	ls[i] = strings.TrimSuffix(ls[i], "two") + "trois,"
	e := v.edited(ls)
	e.Labels = []filer.LabelEdit{{ID: id, Text: msg}}
	save(t, s, e)
	_, raw, _ := strings.Cut(run(t, dir, "cat-file", "commit", "HEAD~2")+"\n", "\n\n")
	if want := "trois," + msg[len("deux,"):]; raw != want {
		t.Fatalf("message %q, want %q", raw, want)
	}
	// The line as the message says: the message as it is.
	v = logView(t, s, 1, dir)
	i = v.at(t, "trois,")
	ls = lines(v)
	ls[i] = strings.TrimSuffix(ls[i], "trois,") + "deux,"
	e = v.edited(ls)
	e.Labels = []filer.LabelEdit{{ID: v.lines[i].ID, Text: msg}}
	p := save(t, s, e)
	if !slices.Contains(notes(p), "reword "+v.lines[i].Name+": trois, → deux,") {
		t.Fatalf("notes %q", notes(p))
	}
	_, raw, _ = strings.Cut(run(t, dir, "cat-file", "commit", "HEAD~2")+"\n", "\n\n")
	if raw != msg {
		t.Fatalf("message %q", raw)
	}
	eq(t, subjects(t, dir), []string{"four", "three", "deux, en deux lignes", "one"})
	// The body alone.
	v = logView(t, s, 1, dir)
	i = v.at(t, "deux,")
	e = v.edited(lines(v))
	e.Labels = []filer.LabelEdit{{ID: v.lines[i].ID, Text: "deux,\n\nautre corps\n"}}
	p = save(t, s, e)
	if !slices.Contains(notes(p), "reword "+v.lines[i].Name+": the message after the subject") {
		t.Fatalf("notes %q", notes(p))
	}
	eq(t, subjects(t, dir), []string{"four", "three", "deux,", "one"})
}
