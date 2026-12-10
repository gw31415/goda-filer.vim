// Package gitstatus is the built-in plugin "gitstatus" of goda-filer.vim: a
// backend that shows the changes of a Git work tree, as `git status` does,
// so that the filer edits the index the way it edits files.
//
// Register it as a domain in godafiler.Options.Backends ("gitstatus" below), and
// open the spec "gitstatus:/path/to/repo" (or "gitstatus:~/src/proj"). The buffer is
// the tree of the changed files, one line each. The label of a file (the
// text of its line) is its status, the two letters of `git status --short`
// with "." for none: the index, then the work tree. The name is shown
// beside it, not text (Info.Labeled).
//
//	M.  a.txt      changed, staged
//	.M  b.txt      changed, not staged
//	??  c.txt      untracked
//
// Saving an edit of the letters runs Git (the backend is a
// backend.Editor); lines never move, and none is added:
//
//	the index letter from . to a letter (.M → M., ?? → A.)   git add (stage)
//	the index letter from a letter to . (M. → .M, A. → ??)   git restore --staged (unstage)
//	the work tree letter to . (.M → .., MM → M.)             git restore --worktree (discard)
//	a deleted line                                           back to HEAD (git restore
//	                                                         --source=HEAD); an untracked
//	                                                         file is deleted (to the trash,
//	                                                         when there is one)
//
// A conflict is marked resolved with an index letter (UU → M.). A discard
// and a delete cannot be undone, so the filer always asks first; a stage
// or an unstage alone makes a simple plan (g:goda_filer_confirm decides).
// A file in the work tree has its local path, so the editor opens the file
// itself; a deleted one is read (read-only) from the index or HEAD.
//
// The backend colours the letters by status, and gives a directory the
// number of files in it (backend.SelfMarker); it completes the letters and
// says what they mean (backend.Guide).
//
// It nests nothing (backend.Nester) and leads nowhere (backend.Neighbor):
// a line is a file of the work tree itself, opened as that file (its local
// path), not the root of another backend; and the work tree (local:) is the
// same place seen whole, not what an entry of the status holds, so going
// between the two is the user's configuration, as between the tree and the
// changes of a commit (gitlog).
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
)

// ttl is how long a `git status` is reused: the filer asks for many
// entries at once. A change made here forgets it at once.
const ttl = 500 * time.Millisecond

// Opener opens "/path/to/repo", "~/src/proj" (any directory in the work
// tree: the root is its top), and the directories of the list
// ("/path/to/repo:sub"). One backend serves every root of a work tree.
func Opener() backend.Opener {
	return backend.OpenerFunc(func(ctx context.Context, p string) (backend.Root, error) {
		repo, dir := p, ""
		if full, err := expand(p); err != nil || !isDir(full) {
			if i := strings.LastIndexByte(p, ':'); i >= 0 {
				repo, dir = p[:i], p[i+1:]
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

func isDir(p string) bool {
	fi, err := os.Stat(p)
	return err == nil && fi.IsDir()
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

	mu   sync.Mutex
	snap *snapshot
	at   time.Time
}

// New returns the backend of the work tree whose top is top.
func New(top string) *Backend { return &Backend{Top: top} }

// item is one path of `git status`.
type item struct {
	path string // in the work tree
	orig string // the source of a rename or a copy
	x, y byte   // the index and the work tree status, '.' for none
}

func (it item) label() string { return string([]byte{it.x, it.y}) }

func (it item) untracked() bool { return it.x == '?' }

func (it item) conflict() bool {
	return it.x == 'U' || it.y == 'U' || (it.x == 'A' && it.y == 'A') || (it.x == 'D' && it.y == 'D')
}

// inHead: the path is in HEAD (a restore to HEAD keeps the file).
func (it item) inHead() bool { return it.x != 'A' && it.x != '?' && it.x != 'R' && it.x != 'C' }

// snapshot is a `git status` as a tree: the files and the directories by
// their path in the work tree.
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
	fields := bytes.Split(out, []byte{0})
	for i := 0; i < len(fields); i++ {
		f := string(fields[i])
		if len(f) < 4 {
			continue
		}
		it := item{x: dot(f[0]), y: dot(f[1]), path: f[3:]}
		if strings.ContainsAny(f[:2], "RC") && i+1 < len(fields) {
			i++
			it.orig = string(fields[i])
		}
		if it.x == '!' {
			continue
		}
		s.add(it)
	}
	b.snap, b.at = s, time.Now()
	return s, nil
}

func dot(c byte) byte {
	if c == ' ' {
		return '.'
	}
	return c
}

// cached is the last status read, or a new one.
func (b *Backend) cached() *snapshot {
	b.mu.Lock()
	s := b.snap
	b.mu.Unlock()
	if s == nil {
		s, _ = b.status(context.Background())
	}
	return s
}

// forget drops the status after a change: the next call reads it again.
func (b *Backend) forget() {
	b.mu.Lock()
	b.snap = nil
	b.mu.Unlock()
}

func (s *snapshot) add(it item) {
	s.files[it.path] = it
	p := it.path
	for p != "" {
		d := backend.Parent(p)
		if s.dirs[d] == nil {
			s.dirs[d] = map[string]bool{}
		}
		s.dirs[d][backend.Base(p)] = true
		p = d
	}
}

// under is every item at p (a file or a directory), sorted.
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

func (b *Backend) Info() backend.Info {
	// Cheap: a stage or an unstage may be saved without the confirm window
	// when the configuration allows it; a discard or a delete always asks.
	return backend.Info{Name: "git status", Cheap: true, Labeled: true}
}

func (b *Backend) entry(s *snapshot, p string) (backend.Entry, error) {
	name := backend.Base(p)
	if _, ok := s.dirs[p]; ok || p == "" {
		return backend.Entry{Name: name, Type: backend.Dir, Size: -1}, nil
	}
	it, ok := s.files[p]
	if !ok {
		return backend.Entry{}, fmt.Errorf("%s: %w", p, fs.ErrNotExist)
	}
	// A file deleted in the work tree is read from the index or HEAD.
	e := backend.Entry{Name: name, Type: backend.File, Size: -1, Label: it.label(), ReadOnly: it.x == 'D' || it.y == 'D'}
	full := filepath.Join(b.Top, filepath.FromSlash(it.path))
	if fi, err := os.Lstat(full); err == nil {
		e.ModTime, e.Mode = fi.ModTime(), fi.Mode()
		switch {
		case fi.Mode()&fs.ModeSymlink != 0:
			e.Type = backend.Symlink
			e.Target, _ = os.Readlink(full)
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

// Open reads the file p: the work tree file, or for one deleted there, the
// index (or HEAD, when the index has it deleted too).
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
	var obj string
	switch {
	case it.x == 'D':
		obj = "HEAD:" + it.path
	case it.y == 'D':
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
	s := b.cached()
	if s == nil {
		return "", false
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

var errEdit = errors.New("git status: only the status letters are edited, and lines deleted")

// change is what a change of the letters of a file does.
type change struct {
	add, unstage, discard bool
}

func letter(c byte) bool { return c != '.' && c != '?' && c != ' ' }

// letters checks the change of the label of it from old to new.
func letters(it item, old, new string) (change, error) {
	var c change
	if old != it.label() {
		return c, fmt.Errorf("%s is %s now, not %s: read the list again", it.path, it.label(), old)
	}
	if len(new) != 2 {
		return c, fmt.Errorf("two letters: the index, then the work tree (. for none)")
	}
	ox, oy, nx, ny := it.x, it.y, new[0], new[1]
	switch {
	case it.conflict():
		if !letter(nx) || nx == 'U' || ny != '.' {
			return c, fmt.Errorf("a conflict: resolve it in the file, then mark it resolved with a letter (M.)")
		}
		c.add = true
	case it.untracked():
		if !letter(nx) {
			return c, fmt.Errorf("an untracked file: A. adds it (delete the line to delete the file)")
		}
		c.add = true
	case ox == '.' && letter(nx):
		c.add = true
	case ox == 'A' && oy != 'D' && nx == '?' && ny == '?':
		// A new file unstaged is untracked again: ?? says so, as the list
		// will show it (.. and .M say the same).
		c.unstage = true
		return c, nil
	case letter(ox) && nx == ox && oy != '.' && ny == '.':
		// Partly staged (MM → M.): staging it gives the same letters as
		// discarding the work tree, and staging is what can be undone.
		c.add = true
	default:
		if nx != ox {
			if nx != '.' {
				return c, fmt.Errorf("the index letter is %c: . unstages it", ox)
			}
			c.unstage = true
		}
		switch {
		case ny == oy:
		case ny == '.':
			c.discard = true
		case !c.unstage && oy == '.':
			return c, fmt.Errorf("no change in the work tree: the second letter stays .")
		case !c.unstage:
			// (Unstaging may show a work tree letter: M. → .M.)
			return c, fmt.Errorf("the work tree letter is %c: . discards the change", oy)
		}
		if c.unstage && c.discard && !it.inHead() {
			return c, fmt.Errorf("a new file: unstage it (.%c), or delete the line to delete it", oy)
		}
	}
	if c.add && ny != '.' && ny != oy {
		return c, fmt.Errorf("staging leaves the work tree letter .")
	}
	return c, nil
}

func (b *Backend) item(ctx context.Context, p string) (item, error) {
	s, err := b.status(ctx)
	if err != nil {
		return item{}, err
	}
	it, ok := s.files[p]
	if !ok {
		if _, dir := s.dirs[p]; dir {
			return item{}, fmt.Errorf("a directory has no status: delete its line to put what is in it back to HEAD")
		}
		return item{}, fmt.Errorf("%s: %w", p, fs.ErrNotExist)
	}
	return it, nil
}

// edit is what saving an Edit does: the files to stage, to unstage and to
// discard, the entries to put back to HEAD, and the changes and problems
// to tell.
type edit struct {
	add, unstage, discard []item
	restore               []string
	changes               []backend.Change
	problems              []backend.Problem
}

func (ed *edit) refuse(i int, format string, args ...any) {
	ed.problems = append(ed.problems, backend.Problem{Item: i, Msg: fmt.Sprintf(format, args...)})
}

// analyze reads an Edit against the status s.
func (b *Backend) analyze(s *snapshot, e backend.Edit) *edit {
	ed := &edit{}
	seen := map[string]bool{}
	for i, x := range e.Items {
		switch {
		case x.Path == "":
			ed.refuse(i, "lines cannot be added here: edit the letters, or delete lines")
			continue
		case seen[x.Path]:
			ed.refuse(i, "lines cannot be copied here: delete this one")
			continue
		case x.At != x.Path:
			ed.refuse(i, "lines do not move here: put it back in %s/", backend.Parent(x.Path))
			continue
		}
		seen[x.Path] = true
		if x.Label == x.Old {
			continue
		}
		it, ok := s.files[x.Path]
		if !ok {
			if x.Dir {
				ed.refuse(i, "a directory has no status: delete its line to put what is in it back to HEAD")
			} else {
				ed.refuse(i, "%s is not changed any more: read the list again", x.Path)
			}
			continue
		}
		c, err := letters(it, x.Old, x.Label)
		if err != nil {
			ed.refuse(i, "%v", err)
			continue
		}
		var what string
		undoable := true
		switch {
		case c.add:
			what = "stage"
			ed.add = append(ed.add, it)
		case c.unstage && c.discard:
			what, undoable = "unstage and discard the change of", false
		case c.unstage:
			what = "unstage"
		case c.discard:
			what, undoable = "discard the change in the work tree of", false
		default:
			continue
		}
		if c.unstage {
			ed.unstage = append(ed.unstage, it)
		}
		if c.discard {
			ed.discard = append(ed.discard, it)
		}
		ed.changes = append(ed.changes, backend.Change{Item: i, What: what + " " + x.Path, Undoable: undoable})
	}
	// A line gone puts its entry back to HEAD (the top one of a tree gone
	// takes the rest).
	gone := map[string]bool{}
	for _, p := range e.Gone {
		gone[p] = true
	}
	for _, p := range e.Gone {
		top := true
		for q := backend.Parent(p); q != ""; q = backend.Parent(q) {
			if gone[q] {
				top = false
			}
		}
		if !top {
			continue
		}
		its := s.under(p)
		if len(its) == 0 {
			ed.refuse(-1, "%s is not changed any more: read the list again", p)
			continue
		}
		ed.restore = append(ed.restore, p)
		ed.changes = append(ed.changes, backend.Change{Item: -1, What: restoreNote(p, its, e.Trash)})
	}
	return ed
}

// restoreNote says what putting p (with the items its) back to HEAD does.
func restoreNote(p string, its []item, trash backend.EditTrash) string {
	if len(its) == 1 && its[0].path == p {
		it := its[0]
		switch {
		case it.untracked() && trash != nil && trash.Takes(p):
			return "trash the untracked file " + p
		case it.untracked():
			return "delete the untracked file " + p
		case !it.inHead():
			return "put " + p + " back to HEAD: delete the new file"
		}
		return "put " + p + " back to HEAD"
	}
	n := 0
	for _, it := range its {
		if !it.inHead() {
			n++
		}
	}
	if n > 0 {
		return fmt.Sprintf("put %s/ back to HEAD, deleting %d new or untracked files", p, n)
	}
	return "put " + p + "/ back to HEAD"
}

// Check says what saving the letters and the lines gone does
// (backend.Editor). It is quick either way.
func (b *Backend) Check(ctx context.Context, e backend.Edit, quick bool) ([]backend.Change, []backend.Problem) {
	s, err := b.status(ctx)
	if err != nil {
		return nil, []backend.Problem{{Item: -1, Msg: err.Error()}}
	}
	ed := b.analyze(s, e)
	return ed.changes, ed.problems
}

// Apply stages, unstages and discards as the letters say, and puts the
// entries of the lines gone back to HEAD.
func (b *Backend) Apply(ctx context.Context, e backend.Edit) error {
	b.forget()
	s, err := b.status(ctx)
	if err != nil {
		return err
	}
	defer b.forget()
	ed := b.analyze(s, e)
	if len(ed.problems) > 0 {
		return fmt.Errorf("%s", ed.problems[0].Msg)
	}
	if len(ed.add) > 0 {
		if err := b.add(ctx, ed.add); err != nil {
			return err
		}
	}
	if len(ed.unstage) > 0 {
		if err := b.unstage(ctx, ed.unstage); err != nil {
			return err
		}
	}
	if len(ed.discard) > 0 {
		if err := b.discard(ctx, ed.discard); err != nil {
			return err
		}
	}
	for _, p := range ed.restore {
		if err := b.restore(ctx, s.under(p), e.Trash); err != nil {
			return err
		}
	}
	return nil
}

// restore puts its back to HEAD: their changes in the index and the work
// tree undone, and a file not in HEAD (new or untracked) deleted (an
// untracked one to the trash, when it takes it).
func (b *Backend) restore(ctx context.Context, its []item, trash backend.EditTrash) error {
	var tracked, untracked []item
	for _, it := range its {
		if it.untracked() {
			untracked = append(untracked, it)
		} else {
			tracked = append(tracked, it)
		}
	}
	if len(tracked) > 0 {
		if err := b.restoreHead(ctx, tracked); err != nil {
			return err
		}
	}
	var gone []item
	for _, it := range untracked {
		if trash != nil && trash.Takes(it.path) {
			if err := trash.Trash(ctx, it.path); err != nil {
				return err
			}
			continue
		}
		gone = append(gone, it)
	}
	return b.removeFiles(gone)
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

func (b *Backend) hasHead(ctx context.Context) bool {
	_, err := b.git(ctx, nil, "rev-parse", "--verify", "-q", "HEAD")
	return err == nil
}

func (b *Backend) add(ctx context.Context, its []item) error {
	_, err := b.git(ctx, pathspec(its, false), append([]string{"add", "-A"}, specArgs...)...)
	return err
}

func (b *Backend) unstage(ctx context.Context, its []item) error {
	ps := pathspec(its, true)
	if !b.hasHead(ctx) {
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

// restoreHead puts tracked files back to HEAD, in the index and the work
// tree (a file not in HEAD is deleted from both).
func (b *Backend) restoreHead(ctx context.Context, its []item) error {
	ps := pathspec(its, true)
	if !b.hasHead(ctx) {
		if _, err := b.git(ctx, ps, append([]string{"rm", "--cached", "-r", "-q"}, specArgs...)...); err != nil {
			return err
		}
		return b.removeFiles(its)
	}
	_, err := b.git(ctx, ps, append([]string{"restore", "--source=HEAD", "--staged", "--worktree"}, specArgs...)...)
	return err
}

// removeFiles removes the files of its (and not what else is in their
// directories), then the directories they leave empty.
func (b *Backend) removeFiles(its []item) error {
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

// Marks colour the letters of the files by their status, and give a
// directory the number of files in it (backend.SelfMarker).
func (b *Backend) Marks(ctx context.Context, dir string, names []string) (map[string]backend.Mark, error) {
	s, err := b.status(ctx)
	if err != nil {
		return nil, err
	}
	marks := map[string]backend.Mark{}
	for _, n := range names {
		p := backend.Join(dir, n)
		if it, ok := s.files[p]; ok {
			marks[n] = backend.Mark{Spans: []backend.Span{{Col: 0, End: 2, Group: group(it)}}}
		} else if c := len(s.under(p)); c > 0 {
			marks[n] = backend.Mark{Text: fmt.Sprint(c), Group: "Comment"}
		} else {
			marks[n] = backend.Mark{}
		}
	}
	return marks, nil
}

func group(it item) string {
	switch {
	case it.conflict():
		return "GodaFilerGitConflict"
	case it.untracked():
		return "GodaFilerGitUntracked"
	case it.y == 'D':
		return "GodaFilerGitDeleted"
	case it.y != '.':
		return "GodaFilerGitModified"
	}
	return "GodaFilerGitStaged"
}

// The Backend is of these capabilities.
var (
	_ backend.Editor     = (*Backend)(nil)
	_ backend.SelfMarker = (*Backend)(nil)
	_ backend.Guide      = (*Backend)(nil)
	_ backend.Localizer  = (*Backend)(nil)
)
