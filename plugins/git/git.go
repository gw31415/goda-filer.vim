// Package git is the built-in plugin "git" of goda-filer.vim, with the
// capability Marker: the entries of a local directory in a Git work tree
// are marked with their status (git status --porcelain). It runs git, which
// can take a while on a busy machine, so it is a late marker
// (plugins.Late): a listing does not wait long for it.
package git

import (
	"bytes"
	"context"
	"os/exec"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/gw31415/goda-filer.vim/backend"
	"github.com/gw31415/goda-filer.vim/plugins"
)

// New returns the marker: list it in godafiler.Options.Markers.
func New() plugins.Marker { return &marker{} }

type marker struct {
	tops sync.Map // dir -> the top of its work tree
}

func (*marker) Late() bool { return true }

func (m *marker) Marks(ctx context.Context, b backend.Backend, dir string, names []string) (map[string]plugins.Mark, error) {
	full, ok := plugins.LocalPath(b, dir)
	if !ok {
		return nil, nil
	}
	root, ok := m.top(ctx, full)
	if !ok {
		return nil, nil
	}
	return gitDecorate(ctx, root, full, names)
}

// top is the top of the work tree of dir, remembered (one git less for
// each listing) while it still holds .git.
func (m *marker) top(ctx context.Context, dir string) (string, bool) {
	if v, ok := m.tops.Load(dir); ok {
		root := v.(string)
		if _, err := os.Lstat(filepath.Join(root, ".git")); err == nil {
			return root, true
		}
		m.tops.Delete(dir)
	}
	out, err := exec.CommandContext(ctx, "git", "-C", dir, "rev-parse", "--show-toplevel").Output()
	if err != nil {
		return "", false
	}
	root := strings.TrimSpace(string(out))
	m.tops.Store(dir, root)
	return root, true
}

// gitDecorate marks the entries of dir, in the work tree of root, with
// their Git status (git status --porcelain). A directory gets the mark of
// the first changed entry in it. Without git, there are no marks.
func gitDecorate(ctx context.Context, root, dir string, names []string) (map[string]plugins.Mark, error) {
	out, err := exec.CommandContext(ctx, "git", "-C", dir, "status", "--porcelain=v1", "-z",
		"--untracked-files=all", "--", ".").Output()
	if err != nil {
		return nil, nil
	}
	rel, err := filepath.Rel(root, dir)
	if err != nil {
		return nil, nil
	}
	prefix := ""
	if rel != "." {
		prefix = filepath.ToSlash(rel) + "/"
	}
	want := make(map[string]bool, len(names))
	for _, n := range names {
		want[n] = true
	}
	marks := map[string]plugins.Mark{}
	fields := bytes.Split(out, []byte{0})
	for i := 0; i < len(fields); i++ {
		f := string(fields[i])
		if len(f) < 4 {
			continue
		}
		xy, p := f[:2], f[3:]
		if xy[0] == 'R' || xy[0] == 'C' {
			i++ // the source path follows
		}
		if !strings.HasPrefix(p, prefix) {
			continue
		}
		name, _, _ := strings.Cut(p[len(prefix):], "/")
		if !want[name] {
			continue
		}
		if _, ok := marks[name]; ok {
			continue
		}
		marks[name] = gitMark(xy)
	}
	return marks, nil
}

func gitMark(xy string) plugins.Mark {
	switch {
	case xy == "??":
		return plugins.Mark{Text: "?", Group: "GodaFilerGitUntracked"}
	case xy == "!!":
		return plugins.Mark{Text: "!", Group: "GodaFilerGitIgnored"}
	case strings.ContainsAny(xy, "U") || xy == "AA" || xy == "DD":
		return plugins.Mark{Text: "!", Group: "GodaFilerGitConflict"}
	case xy[1] == 'D' || xy[0] == 'D':
		return plugins.Mark{Text: "D", Group: "GodaFilerGitDeleted"}
	case xy[0] != ' ' && xy[1] == ' ':
		// Staged only.
		return plugins.Mark{Text: string(xy[0]), Group: "GodaFilerGitStaged"}
	case xy[0] == 'A':
		return plugins.Mark{Text: "A", Group: "GodaFilerGitAdded"}
	}
	return plugins.Mark{Text: "M", Group: "GodaFilerGitModified"}
}
