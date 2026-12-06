package local

import (
	"bytes"
	"context"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/gw31415/goda-filer.vim/backend"
)

// gitDecorate marks the entries of dir with their Git status (git status
// --porcelain). A directory gets the mark of the first changed entry in it.
// Outside a work tree, or without git, there are no marks.
func gitDecorate(ctx context.Context, dir string, names []string) (map[string]backend.Mark, error) {
	top, err := exec.CommandContext(ctx, "git", "-C", dir, "rev-parse", "--show-toplevel").Output()
	if err != nil {
		return nil, nil
	}
	root := strings.TrimSpace(string(top))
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
	marks := map[string]backend.Mark{}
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

func gitMark(xy string) backend.Mark {
	switch {
	case xy == "??":
		return backend.Mark{Text: "?", Group: "GodaFilerGitUntracked"}
	case xy == "!!":
		return backend.Mark{Text: "!", Group: "GodaFilerGitIgnored"}
	case strings.ContainsAny(xy, "U") || xy == "AA" || xy == "DD":
		return backend.Mark{Text: "!", Group: "GodaFilerGitConflict"}
	case xy[1] == 'D' || xy[0] == 'D':
		return backend.Mark{Text: "D", Group: "GodaFilerGitDeleted"}
	case xy[0] != ' ' && xy[1] == ' ':
		// Staged only.
		return backend.Mark{Text: string(xy[0]), Group: "GodaFilerGitStaged"}
	case xy[0] == 'A':
		return backend.Mark{Text: "A", Group: "GodaFilerGitAdded"}
	}
	return backend.Mark{Text: "M", Group: "GodaFilerGitModified"}
}
