//go:build unix

package mount

import (
	"context"
	"errors"
	"fmt"
	"io"
	iofs "io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/gw31415/goda-filer.vim/backend"
	"github.com/gw31415/goda-filer.vim/internal/userdir"
)

// Base is the directory of the state directories of the mounts (one for
// each root): the same as lua/goda_filer/mount.lua makes them in.
func Base() string {
	return filepath.Join(userdir.Path(), "mnt")
}

// ListOpener opens the list of the mounts (of every Neovim), as a filer
// buffer: a line is a mount, its text the root spec. Deleting a line and
// saving unmounts it (open files or not); a line cannot be added or
// changed (mount with the Lua side). A line holds the root spec that was
// mounted (backend.Nester): opened in place, its entries are those of the
// spec itself (what was mounted, not the mounted directory), edited and
// saved as in a buffer of their own; entered, it is that root, whose parent
// is the list again. The spec of the list is "<domain>:", with nothing
// after it; "<domain>:<name>" is the mount of the line name (entered: what
// it holds).
func ListOpener() backend.Opener {
	return backend.OpenerFunc(func(_ context.Context, p string) (backend.Root, error) {
		if p == "" {
			return backend.Root{B: &list{}}, nil
		}
		if _, ok := find(p); !ok || strings.Contains(p, "/") {
			return backend.Root{}, fmt.Errorf("%q: no such mount in the list of the mounts", p)
		}
		return backend.Root{B: &list{}, Dir: p}, nil
	})
}

type list struct{}

// a mount of the list.
type mounted struct {
	name, state, root string
	pid               int
	busy              bool
	failed            int // writes that could not be saved
	holds             []string
}

// mounts are the live mounts, by root.
func mounts() []mounted {
	// Not in a directory that someone else made.
	if _, err := os.Lstat(userdir.Path()); err == nil {
		if _, err := userdir.Make(); err != nil {
			return nil
		}
	}
	es, err := os.ReadDir(Base())
	if err != nil {
		return nil
	}
	var out []mounted
	for _, e := range es {
		state := filepath.Join(Base(), e.Name())
		pid, ok := readPid(state)
		if !e.IsDir() || !ok || !serving(state) {
			continue
		}
		if _, err := os.Stat(filepath.Join(state, readyFile)); err != nil {
			continue
		}
		root, err := os.ReadFile(filepath.Join(state, rootFile))
		if err != nil {
			continue
		}
		m := mounted{name: e.Name(), state: state, root: string(root), pid: pid}
		if s, err := os.ReadFile(filepath.Join(state, statusFile)); err == nil {
			m.busy = strings.HasPrefix(string(s), "busy 1")
		}
		if b, err := os.ReadFile(filepath.Join(state, failedFile)); err == nil {
			m.failed = strings.Count(string(b), "\n")
		}
		if hs, err := os.ReadDir(filepath.Join(state, holdsDir)); err == nil {
			for _, h := range hs {
				m.holds = append(m.holds, h.Name())
			}
		}
		out = append(out, m)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].root < out[j].root })
	return out
}

func find(name string) (mounted, bool) {
	for _, m := range mounts() {
		if m.name == name {
			return m, true
		}
	}
	return mounted{}, false
}

func (l *list) Info() backend.Info {
	return backend.Info{Name: "mounts", Labeled: true, Ordered: true}
}

func (l *list) Stat(_ context.Context, p string) (backend.Entry, error) {
	if p == "" {
		return backend.Entry{Type: backend.Dir, Size: -1}, nil
	}
	m, ok := find(p)
	if !ok {
		return backend.Entry{}, fmt.Errorf("%s: %w", p, iofs.ErrNotExist)
	}
	return m.entry(), nil
}

func (m mounted) entry() backend.Entry {
	e := backend.Entry{Name: m.name, Type: backend.Dir, Size: -1, Label: m.root}
	if info, err := os.Stat(filepath.Join(m.state, readyFile)); err == nil {
		e.ModTime = info.ModTime()
	}
	return e
}

func (l *list) List(_ context.Context, dir string) ([]backend.Entry, error) {
	if dir != "" {
		// A mount holds its root (Nest): nothing of its own.
		return nil, nil
	}
	ms := mounts()
	out := make([]backend.Entry, 0, len(ms))
	for _, m := range ms {
		out = append(out, m.entry())
	}
	return out, nil
}

func (l *list) Open(context.Context, string) (io.ReadCloser, error) {
	return nil, backend.ErrNotSupported
}

// Marks: how long each mount stays (its holds), and whether it is in use.
func (l *list) Marks(_ context.Context, dir string, names []string) (map[string]backend.Mark, error) {
	if dir != "" {
		return nil, nil
	}
	out := map[string]backend.Mark{}
	for _, m := range mounts() {
		var keeps []string
		for _, h := range m.holds {
			switch {
			case strings.HasPrefix(h, "nvim-"):
				keeps = append(keeps, "nvim "+strings.TrimPrefix(h, "nvim-"))
			case strings.HasPrefix(h, "idle-"):
				secs, _ := strconv.Atoi(strings.TrimPrefix(h, "idle-"))
				keeps = append(keeps, (time.Duration(secs) * time.Second).String())
			default:
				keeps = append(keeps, h)
			}
		}
		text := strings.Join(keeps, " ")
		if m.busy {
			text = "in use " + text
		}
		group := "Comment"
		if m.failed > 0 {
			text = fmt.Sprintf("%d not saved (see %s) %s", m.failed, filepath.Join(m.state, failedFile), text)
			group = "DiagnosticError"
		}
		out[m.name] = backend.Mark{Text: text, Group: group}
	}
	return out, nil
}

// Nest: a mount holds the root spec that was mounted, in place (not a
// jump: it is what is in the mount).
func (l *list) Nest(p string) (string, bool) {
	if p == "" || strings.Contains(p, "/") {
		return "", false
	}
	m, ok := find(p)
	if !ok {
		return "", false
	}
	return m.root, true
}

// Check: a line gone is an unmount; nothing else can be saved.
func (l *list) Check(_ context.Context, e backend.Edit, _ bool) ([]backend.Change, []backend.Problem) {
	var changes []backend.Change
	var problems []backend.Problem
	refuse := func(i int, msg string) {
		problems = append(problems, backend.Problem{Item: i, Msg: msg})
	}
	seen := map[string]bool{}
	for i, x := range e.Items {
		switch {
		case x.Path == "":
			refuse(i, "a mount cannot be added here: mount with require('goda_filer.mount')")
		case seen[x.Path]:
			refuse(i, "a mount cannot be copied: delete this line")
		case x.Parent != -1:
			refuse(i, "a mount does not move: put it back at the top")
		case x.Label != x.Old:
			refuse(i, "the root of a mount cannot be changed: delete the line to unmount it")
		}
		seen[x.Path] = true
	}
	for _, p := range e.Gone {
		if backend.Parent(p) != "" {
			continue
		}
		m, ok := find(p)
		if !ok {
			continue // unmounted already
		}
		what := "unmount " + m.root
		if m.busy {
			what += " (in use)"
		}
		changes = append(changes, backend.Change{Item: -1, What: what})
	}
	return changes, problems
}

// Apply unmounts the mounts of the lines gone, and waits for them to end.
func (l *list) Apply(ctx context.Context, e backend.Edit) error {
	var errs []error
	for _, p := range e.Gone {
		if backend.Parent(p) != "" {
			continue
		}
		m, ok := find(p)
		if !ok {
			continue
		}
		if !serving(m.state) {
			continue // its process is gone (the pid may be another's)
		}
		if err := syscall.Kill(m.pid, syscall.SIGTERM); err != nil && !errors.Is(err, syscall.ESRCH) {
			errs = append(errs, fmt.Errorf("unmount %s: %w", m.root, err))
			continue
		}
		if !waitGone(m.state, m.pid, 30*time.Second) {
			errs = append(errs, fmt.Errorf("unmount %s: it does not end", m.root))
		}
	}
	return errors.Join(errs...)
}

// waitGone waits for the mount of state to end: its state removed, or its
// process gone.
func waitGone(state string, pid int, d time.Duration) bool {
	end := time.Now().Add(d)
	for time.Now().Before(end) {
		if _, err := os.Stat(filepath.Join(state, pidFile)); errors.Is(err, os.ErrNotExist) || !serving(state) {
			return true
		}
		time.Sleep(100 * time.Millisecond)
	}
	return false
}

var (
	_ backend.Editor     = (*list)(nil)
	_ backend.SelfMarker = (*list)(nil)
	_ backend.Nester     = (*list)(nil)
)
