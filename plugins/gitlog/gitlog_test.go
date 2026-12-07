package gitlog_test

import (
	"context"
	"errors"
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
	"github.com/gw31415/goda-filer.vim/plugins/gitlog"
)

var ctx = context.Background()

func run(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t",
		"GIT_AUTHOR_DATE=2026-12-01T00:00:00", "GIT_COMMITTER_DATE=2026-12-01T00:00:00")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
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

// repo makes a repository of two commits: "init" (a.txt, b.txt, sub/c.txt,
// old/d.txt), then "change" (a.txt changed, b.txt renamed to sub/b.txt,
// old/d.txt deleted, new.txt added), tagged v1.
func repo(t *testing.T) (dir, first, second string) {
	t.Helper()
	dir = t.TempDir()
	run(t, dir, "init", "-q", "-b", "main")
	for _, p := range []string{"a.txt", "b.txt", "sub/c.txt", "old/d.txt"} {
		write(t, dir, p, p+"\n")
	}
	run(t, dir, "add", ".")
	run(t, dir, "commit", "-qm", "init")
	write(t, dir, "a.txt", "a2\n")
	run(t, dir, "mv", "b.txt", "sub/b.txt")
	run(t, dir, "rm", "-q", "old/d.txt")
	write(t, dir, "new.txt", "new\n")
	run(t, dir, "add", ".")
	run(t, dir, "commit", "-qm", "change")
	run(t, dir, "tag", "v1")
	return dir, run(t, dir, "rev-parse", "--short", "HEAD~1"), run(t, dir, "rev-parse", "--short", "HEAD")
}

var git = gitlog.Domains{Log: "gitlog", Tree: "gittree"}

func newSession() *filer.Session {
	return filer.NewSession(filer.Options{
		Backends: map[string]backend.Opener{
			git.Log: git.LogOpener(), git.Tree: git.TreeOpener(), "gitdiff": git.ChangesOpener(),
		},
		Markers: []plugins.Marker{gitlog.Marker()},
	})
}

var idRe = regexp.MustCompile(`^(\s*)/(\d+) `)

// view is a buffer of the session, every directory open.
type view struct {
	lines []filer.Line
	edit  filer.Edit
}

func open(t *testing.T, s *filer.Session, buf int, spec string) *view {
	t.Helper()
	if _, err := s.Open(ctx, buf, spec); err != nil {
		t.Fatal(err)
	}
	var open []int
	var ls []filer.Line
	for {
		var err error
		ls, err = s.Render(ctx, buf, filer.State{Hidden: true, Expanded: open})
		if err != nil {
			t.Fatal(err)
		}
		more := false
		for _, l := range ls {
			if l.Type == "dir" && !slices.Contains(open, l.ID) {
				open, more = append(open, l.ID), true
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

// shown is the buffer as it looks: the label (if any), the name, the mark.
func (v *view) shown() []string {
	var out []string
	for _, l := range v.lines {
		s := strings.Repeat("  ", l.Depth)
		if l.Label != "" {
			s += l.Label + " | "
		}
		s += l.Name
		if l.Type == "dir" {
			s += "/"
		}
		if l.Mark.Text != "" {
			s += " " + l.Mark.Text
		}
		out = append(out, s)
	}
	return out
}

func (v *view) id(name string) int {
	for _, l := range v.lines {
		if l.Name == name {
			return l.ID
		}
	}
	return 0
}

func eq(t *testing.T, got, want []string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Fatalf("got  %q\nwant %q", got, want)
	}
}

func TestLog(t *testing.T) {
	dir, first, second := repo(t)
	top := filepath.ToSlash(dir)
	s := newSession()
	// Newest first, as git log lists them (not by name), closed.
	if _, err := s.Open(ctx, 1, "gitlog:"+dir); err != nil {
		t.Fatal(err)
	}
	ls, err := s.Render(ctx, 1, filer.State{Hidden: true})
	if err != nil {
		t.Fatal(err)
	}
	closed := &view{lines: ls}
	eq(t, closed.shown(), []string{
		"2026-12-01 change | " + second + "/ (HEAD -> main, tag: v1)",
		"2026-12-01 init | " + first + "/",
	})
	if ls[0].Expanded || ls[0].Mark.NameGroup != "GodaFilerGitHash" || len(ls[0].Mark.Spans) != 1 {
		t.Fatalf("line %+v", ls[0])
	}
	// Opened, a commit shows the files it changed.
	v := open(t, s, 1, "gitlog:"+dir)
	eq(t, v.shown(), []string{
		"2026-12-01 change | " + second + "/ (HEAD -> main, tag: v1)",
		"  old/",
		"    d.txt D",
		"  sub/",
		"    b.txt R ← b.txt",
		"  a.txt M",
		"  new.txt A",
		"2026-12-01 init | " + first + "/",
		"  old/",
		"    d.txt A",
		"  sub/",
		"    c.txt A",
		"  a.txt A",
		"  b.txt A",
	})
	info, err := s.RootInfo(1)
	if err != nil || info["labeled"] != true || info["read_only"] != true || info["parent"] != nil {
		t.Fatalf("root info %v %v", info, err)
	}
	// A commit opens its tree.
	e, err := s.Entry(v.id(second))
	if err != nil || e.Link != "gittree:"+top+":"+second || !e.Dir {
		t.Fatalf("entry %+v %v", e, err)
	}
	// A file in it reads as it is in the commit; one it deleted, as it was.
	for p, want := range map[string]string{"/a.txt": "a2\n", "/old/d.txt": "old/d.txt\n"} {
		f, err := s.Read(ctx, e.Spec+p)
		if err != nil || f.Text != want || !f.ReadOnly {
			t.Fatalf("read %s: %+v %v", p, f, err)
		}
	}
}

func TestTreeAndChanges(t *testing.T) {
	dir, _, second := repo(t)
	top := filepath.ToSlash(dir)
	s := newSession()
	// Any revision that names the commit.
	tv := open(t, s, 1, "gittree:"+dir+":main")
	eq(t, tv.shown(), []string{
		"old/",
		"  d.txt D",
		"sub/",
		"  b.txt R ← b.txt",
		"  c.txt",
		"a.txt M",
		"new.txt A",
	})
	info, err := s.RootInfo(1)
	if err != nil || info["spec"] != "gittree:"+top+":"+second+":" || info["parent"] != "gitlog:"+top || info["parent_name"] != second ||
		info["read_only"] != true || info["alternate"] != nil {
		t.Fatalf("root info %v %v", info, err)
	}
	dv := open(t, s, 2, "gitdiff:"+dir+":"+second)
	eq(t, dv.shown(), []string{
		"old/",
		"  d.txt D",
		"sub/",
		"  b.txt R ← b.txt",
		"a.txt M",
		"new.txt A",
	})
	info, err = s.RootInfo(2)
	if err != nil || info["parent"] != "gitlog:"+top || info["parent_name"] != second {
		t.Fatalf("root info %v %v", info, err)
	}
	// A directory in it: its parent is the directory above.
	open(t, s, 3, "gittree:"+dir+":"+second+":sub")
	if info, _ := s.RootInfo(3); info["parent"] != "gittree:"+top+":"+second+":" {
		t.Fatalf("root info %v", info)
	}
	// The first commit: everything added.
	fv := open(t, s, 4, "gitdiff:"+dir+":HEAD~1")
	eq(t, fv.shown(), []string{"old/", "  d.txt A", "sub/", "  c.txt A", "a.txt A", "b.txt A"})
}

func TestRead(t *testing.T) {
	dir, first, second := repo(t)
	s := newSession()
	read := func(spec, want string) {
		t.Helper()
		f, err := s.Read(ctx, spec)
		if err != nil || f.Text != want || !f.ReadOnly {
			t.Fatalf("%s: %+v %v", spec, f, err)
		}
	}
	read("gittree:"+dir+":"+second+":a.txt", "a2\n")
	read("gittree:"+dir+":"+first+":a.txt", "a.txt\n")
	read("gitdiff:"+dir+":"+second+":sub/b.txt", "b.txt\n")
	// A deleted file, as it was in the parent.
	read("gittree:"+dir+":"+second+":old/d.txt", "old/d.txt\n")
	read("gitdiff:"+dir+":"+second+":old/d.txt", "old/d.txt\n")
	if err := s.Write(ctx, "gittree:"+dir+":"+second+":a.txt", "x"); !errors.Is(err, backend.ErrReadOnly) {
		t.Fatalf("write: %v", err)
	}
	if _, err := s.Open(ctx, 9, "gittree:"+dir+":nosuch"); err == nil {
		t.Fatal("opened a revision that is not there")
	}
}

// refused: the edit of v cannot be saved, as the backend is read-only.
func refused(t *testing.T, s *filer.Session, e filer.Edit) {
	t.Helper()
	_, err := s.Plan(ctx, []filer.Edit{e})
	var pe *filer.ProblemsError
	if !errors.As(err, &pe) && !errors.Is(err, backend.ErrReadOnly) {
		t.Fatalf("not refused: %v", err)
	}
	if pe != nil && !slices.ContainsFunc(pe.Problems, func(p filer.Problem) bool { return p.Code == "read-only" }) {
		t.Fatalf("refused, but not as read-only: %+v", pe.Problems)
	}
}

func TestReadOnly(t *testing.T) {
	dir, _, second := repo(t)
	s := newSession()
	lv := open(t, s, 1, "gitlog:"+dir)
	e := lv.edit
	e.Lines = slices.Clone(e.Lines)
	m := idRe.FindString(e.Lines[0])
	e.Lines[0] = m + "2026-12-01 other"
	refused(t, s, e)

	for _, spec := range []string{"gittree:" + dir + ":" + second, "gitdiff:" + dir + ":" + second} {
		v := open(t, s, 2, spec)
		last := len(v.edit.Lines) - 1
		// A rename.
		e := v.edit
		e.Lines = slices.Clone(e.Lines)
		e.Lines[last] = idRe.FindString(e.Lines[last]) + "renamed.txt"
		refused(t, s, e)
		// A new line.
		e = v.edit
		e.Lines = append(slices.Clone(e.Lines), "added.txt")
		e.Visible = slices.Clone(e.Visible)
		refused(t, s, e)
		// A delete.
		e = v.edit
		e.Lines = slices.Clone(e.Lines[:last])
		e.Visible = slices.Clone(e.Visible)
		refused(t, s, e)
	}
}
