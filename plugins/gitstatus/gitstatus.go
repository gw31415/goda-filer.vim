// Package gitstatus is the built-in plugin "gitstatus" of goda-filer.vim: a
// backend that shows the changes of a Git work tree, as `git status` does,
// so that the filer edits the index the way it edits files.
//
// Register it as a domain in godafiler.Options.Backends ("git" below), and
// open the spec "git:/path/to/repo" (or "git:~/src/proj"). The root lists
// the groups, each a tree of the changed paths only:
//
//	staged/     changes in the index (git diff --cached)
//	unstaged/   changes in the work tree (git diff)
//	untracked/  files Git does not know
//	unmerged/   conflicts (only while there are some)
//
// An edit of the buffer becomes a Git command when it is saved:
//
//	move unstaged/x, untracked/x or unmerged/x to staged/x   git add (stage, mark resolved)
//	move staged/x to unstaged/x or untracked/x               git restore --staged (unstage)
//	delete staged/x                                          git restore --staged (unstage)
//	delete unstaged/x                                        git restore --worktree (discard the change)
//	delete untracked/x                                       remove the file (to the trash, if one takes it)
//
// A move keeps the path: only the group changes. Any other edit (a rename,
// a copy, a new file) is refused. Directories move and delete with what is
// in them. A file in the work tree has its local path, so the editor opens
// the file itself; a deleted file is read from the index or HEAD.
//
// Marker marks the entries of this backend with their status letters; list
// it in godafiler.Options.Markers.
package gitstatus

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/gw31415/goda-filer.vim/backend"
	"github.com/gw31415/goda-filer.vim/plugins"
)

// The groups, in the order of the root.
const (
	Staged    = "staged"
	Unstaged  = "unstaged"
	Untracked = "untracked"
	Unmerged  = "unmerged"
)

var groups = []string{Staged, Unstaged, Untracked, Unmerged}

func isGroup(s string) bool {
	for _, g := range groups {
		if s == g {
			return true
		}
	}
	return false
}

// ttl is how long a `git status` is reused: the filer asks for many
// entries at once. A change made here forgets it at once.
const ttl = 500 * time.Millisecond

// Opener opens "/path/to/repo", "~/src/proj" (any directory in the work
// tree: the root is its top), and the directories in it
// ("/path/to/repo:staged/sub"). One backend serves every root of a work tree.
func Opener() backend.Opener {
	return backend.OpenerFunc(func(ctx context.Context, p string) (backend.Root, error) {
		repo, dir := p, ""
		if i := strings.LastIndexByte(p, ':'); i >= 0 {
			if rest := p[i+1:]; rest == "" || isGroup(strings.SplitN(rest, "/", 2)[0]) {
				repo, dir = p[:i], rest
			}
		}
		full, err := expand(repo)
		if err != nil {
			return backend.Root{}, err
		}
		out, err := exec.CommandContext(ctx, "git", "-C", full, "rev-parse", "--show-toplevel").Output()
		if err != nil {
			return backend.Root{}, fmt.Errorf("%s is not in a Git work tree", repo)
		}
		top := filepath.Clean(strings.TrimSpace(string(out)))
		return backend.Root{B: shared(top), Key: filepath.ToSlash(top) + ":", Dir: backend.Clean(dir)}, nil
	})
}

func expand(p string) (string, error) {
	switch {
	case p == "~" || strings.HasPrefix(p, "~/"):
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		return filepath.Join(home, p[1:]), nil
	case filepath.IsAbs(p):
		return filepath.Clean(p), nil
	}
	return "", fmt.Errorf("%q is not an absolute path", p)
}

var (
	sharedMu sync.Mutex
	backends = map[string]*Backend{}
)

func shared(top string) *Backend {
	sharedMu.Lock()
	defer sharedMu.Unlock()
	b := backends[top]
	if b == nil {
		b = New(top)
		backends[top] = b
	}
	return b
}

// Backend is the status of the work tree whose top is Top.
type Backend struct {
	Top string

	mu      sync.Mutex
	snap    *snapshot
	at      time.Time
	virtual map[string]bool // directories made by Mkdir, until the next change
}

// New returns the backend of the work tree whose top is top.
func New(top string) *Backend { return &Backend{Top: top, virtual: map[string]bool{}} }

// item is one path of `git status`.
type item struct {
	path string // in the work tree
	orig string // the source of a rename or a copy
	x, y byte   // the index and the work tree status
}

// snapshot is a `git status` as trees: the files and the directories by
// their backend path ("staged/sub/a.txt").
type snapshot struct {
	files map[string]item
	dirs  map[string]map[string]bool // dir -> names in it
}

func (b *Backend) git(ctx context.Context, stdin []byte, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", b.Top}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_LITERAL_PATHSPECS=1", "GIT_OPTIONAL_LOCKS=0")
	if stdin != nil {
		cmd.Stdin = bytes.NewReader(stdin)
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return out, fmt.Errorf("git %s: %s", args[0], msg)
	}
	return out, nil
}

// status reads `git status` (or reuses the last one).
func (b *Backend) status(ctx context.Context) (*snapshot, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.snap != nil && time.Since(b.at) < ttl {
		return b.snap, nil
	}
	out, err := b.git(ctx, nil, "status", "--porcelain=v1", "-z", "--untracked-files=all")
	if err != nil {
		return nil, err
	}
	s := &snapshot{files: map[string]item{}, dirs: map[string]map[string]bool{"": {}}}
	for _, g := range []string{Staged, Unstaged, Untracked} {
		s.addDir(g)
	}
	fields := bytes.Split(out, []byte{0})
	for i := 0; i < len(fields); i++ {
		f := string(fields[i])
		if len(f) < 4 {
			continue
		}
		it := item{x: f[0], y: f[1], path: f[3:]}
		if strings.ContainsAny(f[:2], "RC") && i+1 < len(fields) {
			i++
			it.orig = string(fields[i])
		}
		for _, g := range it.groups() {
			s.addFile(backend.Join(g, it.path), it)
		}
	}
	for d := range b.virtual {
		if _, ok := s.files[d]; !ok {
			s.addDir(d)
		}
	}
	b.snap, b.at = s, time.Now()
	return s, nil
}

// forget drops the status after a change: the next call reads it again.
func (b *Backend) forget() {
	b.mu.Lock()
	b.snap = nil
	b.virtual = map[string]bool{}
	b.mu.Unlock()
}

func conflict(x, y byte) bool {
	return x == 'U' || y == 'U' || (x == 'A' && y == 'A') || (x == 'D' && y == 'D')
}

// groups are the groups the item is in.
func (it item) groups() []string {
	switch {
	case it.x == '?':
		return []string{Untracked}
	case it.x == '!':
		return nil
	case conflict(it.x, it.y):
		return []string{Unmerged}
	}
	var gs []string
	if it.x != ' ' {
		gs = append(gs, Staged)
	}
	if it.y != ' ' {
		gs = append(gs, Unstaged)
	}
	return gs
}

func (s *snapshot) addDir(d string) {
	for d != "" {
		if s.dirs[d] == nil {
			s.dirs[d] = map[string]bool{}
		}
		p := backend.Parent(d)
		if s.dirs[p] == nil {
			s.dirs[p] = map[string]bool{}
		}
		s.dirs[p][backend.Base(d)] = true
		d = p
	}
}

func (s *snapshot) addFile(p string, it item) {
	s.files[p] = it
	s.addDir(backend.Parent(p))
	s.dirs[backend.Parent(p)][backend.Base(p)] = true
}

// under is every item of the group path p (a file or a directory), by its
// work tree path.
func (s *snapshot) under(p string) []item {
	var out []item
	for k, it := range s.files {
		if backend.Within(k, p) {
			out = append(out, it)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].path < out[j].path })
	return out
}

// split splits a backend path into its group and the path in the work tree.
func split(p string) (group, rel string) {
	group, rel, _ = strings.Cut(p, "/")
	return group, rel
}

func (b *Backend) Info() backend.Info {
	// Local: a small edit (one stage or unstage) may be saved without the
	// confirm window when the configuration allows it; a delete (an
	// unstage, a discard) always asks.
	return backend.Info{Name: "git status", ModTimePrecision: time.Nanosecond, Local: true}
}

func (b *Backend) entry(s *snapshot, p string) (backend.Entry, error) {
	name := backend.Base(p)
	if p == "" {
		return backend.Entry{Name: name, Type: backend.Dir, Size: -1}, nil
	}
	if _, ok := s.dirs[p]; ok {
		return backend.Entry{Name: name, Type: backend.Dir, Size: -1}, nil
	}
	it, ok := s.files[p]
	if !ok {
		return backend.Entry{}, fmt.Errorf("%s: %w", p, fs.ErrNotExist)
	}
	e := backend.Entry{Name: name, Type: backend.File, Size: -1}
	if fi, err := os.Lstat(filepath.Join(b.Top, filepath.FromSlash(it.path))); err == nil {
		e.ModTime, e.Mode = fi.ModTime(), fi.Mode()
		switch {
		case fi.Mode()&fs.ModeSymlink != 0:
			e.Type = backend.Symlink
			e.Target, _ = os.Readlink(filepath.Join(b.Top, filepath.FromSlash(it.path)))
		case fi.Mode().IsRegular():
			e.Size = fi.Size()
		}
	}
	return e, nil
}

func (b *Backend) Stat(ctx context.Context, p string) (backend.Entry, error) {
	s, err := b.status(ctx)
	if err != nil {
		return backend.Entry{}, err
	}
	return b.entry(s, p)
}

func (b *Backend) List(ctx context.Context, dir string) ([]backend.Entry, error) {
	s, err := b.status(ctx)
	if err != nil {
		return nil, err
	}
	names, ok := s.dirs[dir]
	if !ok {
		if _, file := s.files[dir]; file {
			return nil, fmt.Errorf("%s is not a directory", dir)
		}
		return nil, fmt.Errorf("%s: %w", dir, fs.ErrNotExist)
	}
	var es []backend.Entry
	for n := range names {
		e, err := b.entry(s, backend.Join(dir, n))
		if err != nil {
			return nil, err
		}
		es = append(es, e)
	}
	return es, nil
}

// Open reads the file p: the work tree file, or for a change that removed
// it, the index (unstaged) or HEAD (staged).
func (b *Backend) Open(ctx context.Context, p string) (io.ReadCloser, error) {
	s, err := b.status(ctx)
	if err != nil {
		return nil, err
	}
	it, ok := s.files[p]
	if !ok {
		if _, dir := s.dirs[p]; dir {
			return nil, fmt.Errorf("%s is a directory", p)
		}
		return nil, fmt.Errorf("%s: %w", p, fs.ErrNotExist)
	}
	group, _ := split(p)
	var obj string
	switch {
	case group == Staged && it.x == 'D':
		obj = "HEAD:" + it.path
	case group == Staged:
		obj = ":" + it.path
	case group == Unstaged && it.y == 'D':
		obj = ":" + it.path
	}
	if obj == "" {
		return os.Open(filepath.Join(b.Top, filepath.FromSlash(it.path)))
	}
	out, err := b.git(ctx, nil, "show", obj)
	if err != nil {
		return nil, err
	}
	return io.NopCloser(bytes.NewReader(out)), nil
}

// LocalPath is the work tree file of p, when there is one: the editor opens
// the file itself. Directories have none.
func (b *Backend) LocalPath(p string) (string, bool) {
	b.mu.Lock()
	s := b.snap
	b.mu.Unlock()
	if s == nil {
		var err error
		if s, err = b.status(context.Background()); err != nil {
			return "", false
		}
	}
	it, ok := s.files[p]
	if !ok {
		return "", false
	}
	full := filepath.Join(b.Top, filepath.FromSlash(it.path))
	if fi, err := os.Lstat(full); err != nil || fi.IsDir() {
		return "", false
	}
	return full, true
}

// NoTrash keeps everything but an untracked file out of the trash: a delete
// there is an unstage or a discard, not a delete of the file
// (plugins/trash).
func (b *Backend) NoTrash(p string) bool {
	group, _ := split(p)
	return group != Untracked
}

var errEdit = errors.New("git status: only moves between the groups (stage, unstage) and deletes are saved")

func (b *Backend) Put(ctx context.Context, p string, r io.Reader, h backend.PutHint) (backend.Entry, error) {
	return backend.Entry{}, fmt.Errorf("%s: %w", p, errEdit)
}

// Copy refuses (and so the filer does not copy through Open and Put).
func (b *Backend) Copy(ctx context.Context, src, dst string) error {
	return fmt.Errorf("%s: %w", dst, errEdit)
}

// Mkdir makes a directory that lasts until the next change: a move into a
// new directory of a group makes its parents first.
func (b *Backend) Mkdir(ctx context.Context, dir string) error {
	group, rel := split(dir)
	if !isGroup(group) || rel == "" {
		return fmt.Errorf("%s: %w", dir, errEdit)
	}
	b.mu.Lock()
	b.virtual[dir] = true
	b.snap = nil
	b.mu.Unlock()
	return nil
}

// Move stages or unstages: src and dst are the same path in two groups.
func (b *Backend) Move(ctx context.Context, src, dst string) error {
	g1, r1 := split(src)
	g2, r2 := split(dst)
	if r1 == "" || r1 != r2 || g1 == g2 {
		return fmt.Errorf("%s -> %s: %w", src, dst, errEdit)
	}
	s, err := b.status(ctx)
	if err != nil {
		return err
	}
	its := s.under(src)
	if len(its) == 0 {
		return fmt.Errorf("%s: %w", src, fs.ErrNotExist)
	}
	defer b.forget()
	switch {
	case g2 == Staged && (g1 == Unstaged || g1 == Untracked || g1 == Unmerged):
		return b.add(ctx, its)
	case g1 == Staged && (g2 == Unstaged || g2 == Untracked):
		return b.unstage(ctx, its)
	}
	return fmt.Errorf("%s -> %s: %w", src, dst, errEdit)
}

func (b *Backend) Remove(ctx context.Context, p string) error {
	s, err := b.status(ctx)
	if err != nil {
		return err
	}
	if _, ok := s.dirs[p]; ok {
		if len(s.dirs[p]) > 0 {
			return fmt.Errorf("%s: %w", p, backend.ErrNotEmpty)
		}
		b.mu.Lock()
		delete(b.virtual, p)
		b.snap = nil
		b.mu.Unlock()
		return nil
	}
	return b.RemoveAll(ctx, p)
}

// RemoveAll unstages (staged), discards (unstaged) or removes (untracked)
// the file or directory p with what is in it.
func (b *Backend) RemoveAll(ctx context.Context, p string) error {
	group, rel := split(p)
	if !isGroup(group) || rel == "" {
		return fmt.Errorf("%s: a group cannot be deleted", p)
	}
	s, err := b.status(ctx)
	if err != nil {
		return err
	}
	its := s.under(p)
	if len(its) == 0 {
		if _, ok := s.dirs[p]; ok {
			b.forget()
			return nil
		}
		return fmt.Errorf("%s: %w", p, fs.ErrNotExist)
	}
	defer b.forget()
	switch group {
	case Staged:
		return b.unstage(ctx, its)
	case Unstaged:
		return b.discard(ctx, its)
	case Untracked:
		return b.removeUntracked(its)
	}
	return fmt.Errorf("%s: a conflict is resolved by staging it (move it to %s/)", p, Staged)
}

func pathspec(its []item, origs bool) []byte {
	var buf bytes.Buffer
	for _, it := range its {
		buf.WriteString(it.path)
		buf.WriteByte(0)
		if origs && it.orig != "" {
			buf.WriteString(it.orig)
			buf.WriteByte(0)
		}
	}
	return buf.Bytes()
}

var specArgs = []string{"--pathspec-from-file=-", "--pathspec-file-nul"}

func (b *Backend) add(ctx context.Context, its []item) error {
	_, err := b.git(ctx, pathspec(its, false), append([]string{"add", "-A"}, specArgs...)...)
	return err
}

func (b *Backend) unstage(ctx context.Context, its []item) error {
	ps := pathspec(its, true)
	if _, err := b.git(ctx, nil, "rev-parse", "--verify", "-q", "HEAD"); err != nil {
		// No commit yet: take the paths out of the index.
		_, err := b.git(ctx, ps, append([]string{"rm", "--cached", "-r", "-q"}, specArgs...)...)
		return err
	}
	_, err := b.git(ctx, ps, append([]string{"restore", "--staged"}, specArgs...)...)
	return err
}

func (b *Backend) discard(ctx context.Context, its []item) error {
	_, err := b.git(ctx, pathspec(its, false), append([]string{"restore", "--worktree"}, specArgs...)...)
	return err
}

// removeUntracked removes the untracked files (and not what else is in
// their directories), then the directories they leave empty.
func (b *Backend) removeUntracked(its []item) error {
	dirs := map[string]bool{}
	for _, it := range its {
		full := filepath.Join(b.Top, filepath.FromSlash(it.path))
		if err := os.Remove(full); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		for d := filepath.Dir(full); d != b.Top && strings.HasPrefix(d, b.Top); d = filepath.Dir(d) {
			dirs[d] = true
		}
	}
	ds := make([]string, 0, len(dirs))
	for d := range dirs {
		ds = append(ds, d)
	}
	sort.Slice(ds, func(i, j int) bool { return len(ds[i]) > len(ds[j]) })
	for _, d := range ds {
		os.Remove(d) // only when empty
	}
	return nil
}

// Marker marks the entries of this backend: a file with its status in its
// group ("M", "A", "D", "R", "?", the two letters of a conflict), a
// directory with the number of files in it. Other backends get no marks.
func Marker() plugins.Marker {
	return plugins.MarkerFunc(func(ctx context.Context, bb backend.Backend, dir string, names []string) (map[string]plugins.Mark, error) {
		b, ok := bb.(*Backend)
		if !ok {
			return nil, nil
		}
		s, err := b.status(ctx)
		if err != nil {
			return nil, nil
		}
		marks := map[string]plugins.Mark{}
		for _, n := range names {
			p := backend.Join(dir, n)
			group, _ := split(p)
			if it, ok := s.files[p]; ok {
				marks[n] = mark(group, it)
			} else if _, ok := s.dirs[p]; ok {
				if c := len(s.under(p)); c > 0 {
					marks[n] = plugins.Mark{Text: fmt.Sprint(c), Group: "Comment"}
				}
			}
		}
		return marks, nil
	})
}

func mark(group string, it item) plugins.Mark {
	switch group {
	case Staged:
		return plugins.Mark{Text: string(it.x), Group: "GodaFilerGitStaged"}
	case Unstaged:
		if it.y == 'D' {
			return plugins.Mark{Text: "D", Group: "GodaFilerGitDeleted"}
		}
		return plugins.Mark{Text: string(it.y), Group: "GodaFilerGitModified"}
	case Untracked:
		return plugins.Mark{Text: "?", Group: "GodaFilerGitUntracked"}
	}
	return plugins.Mark{Text: string([]byte{it.x, it.y}), Group: "GodaFilerGitConflict"}
}
