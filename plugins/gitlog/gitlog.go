// Package gitlog is the built-in plugin "gitlog" of goda-filer.vim: three
// backends that show the history of a Git repository, so that the filer
// browses it the way it browses files. The tree and the changes are
// read-only; the log is edited to rewrite the history (rewrite.go).
//
//	the log       the commits of HEAD, newest first: "gitlog:/path/to/repo"
//	the tree      the whole tree of a commit: "gittree:/path/to/repo:a1b2c3d"
//	the changes   the files a commit changed: "gitdiff:/path/to/repo:a1b2c3d"
//
// Register them as domains in godafiler.Options.Backends with Domains, which
// names each domain once and tells the log and the commits the names of
// each other:
//
//	backends := map[string]backend.Opener{"local": local.Opener()}
//	maps.Copy(backends, gitlog.Domains{Log: "gitlog", Tree: "gittree", Changes: "gitdiff"}.Openers())
//
// A line of the log is a commit: its label is its message (the line shows
// the first line, the subject), and its name, the short hash, is shown
// beside it (Info.Labeled), with its date before it and its refs after it
// (backend.SelfMarker). It is a directory of the files it changed. Entering it
// opens its tree (backend.Neighbor), whose parent is the log again (so is
// the parent of the changes). Going between the tree and the changes of a
// commit is the user's: their specs differ only in the domain. Both show a
// file the commit deleted too, as it was in the parent; a file reads as it
// is in the commit. The files that a commit changed are marked with the
// letter of the change (A, M, D, R, C, T), in the log, the tree and the
// changes.
//
// The revision of the tree or the changes may be any that names a commit
// ("main", "v1.0", "HEAD~2"): it is read as the commit it names when opened.
// A spec is "repo:rev:dir" (the path of the repository has no ":").
package gitlog

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gw31415/goda-filer.vim/backend"
)

// DefaultMax is how many commits the log lists when Domains.Max is 0.
const DefaultMax = 1000

// ttl is how long a `git log` is reused: the filer asks for many entries at
// once. What a commit has never changes, and is kept.
const ttl = 500 * time.Millisecond

// Domains are the domains the log, the tree and the changes are
// registered with (Openers), so that a commit of the log opens its tree,
// and the parent of a commit is the log. A domain left "" is not
// registered, and not led to.
type Domains struct {
	Log     string // the log of HEAD
	Tree    string // the whole tree of a commit
	Changes string // the files a commit changed
	// Max is how many commits the log lists: DefaultMax when 0, all of
	// them when negative.
	Max int
	// Pushed is what a rewrite of commits already pushed (in a
	// remote-tracking branch) does: PushedWarn (the default) warns in the
	// diagnostics while the log is edited, PushedAllow does not, and
	// PushedRefuse refuses it (an error there, and on saving). Saving
	// asks with a warning but for PushedRefuse.
	Pushed Pushed
}

// Pushed is what a rewrite of commits already pushed does (Domains.Pushed).
type Pushed int

const (
	PushedWarn   Pushed = iota // a warning in the diagnostics
	PushedRefuse               // an error: refused before it is saved
	PushedAllow                // no diagnostic
)

func (d Domains) max() int {
	switch {
	case d.Max == 0:
		return DefaultMax
	case d.Max < 0:
		return 0
	}
	return d.Max
}

// Openers are the openers of the domains that are not "", by domain, for
// godafiler.Options.Backends.
func (d Domains) Openers() map[string]backend.Opener {
	out := map[string]backend.Opener{}
	if d.Log != "" {
		out[d.Log] = d.LogOpener()
	}
	if d.Tree != "" {
		out[d.Tree] = d.TreeOpener()
	}
	if d.Changes != "" {
		out[d.Changes] = d.ChangesOpener()
	}
	return out
}

// LogOpener opens the log of HEAD of a repository: "/path/to/repo" or
// "~/src/proj" (any directory in its work tree).
func (d Domains) LogOpener() backend.Opener {
	return backend.OpenerFunc(func(ctx context.Context, p string) (backend.Root, error) {
		repo, dir, _ := strings.Cut(p, ":")
		r, err := openRepo(ctx, repo)
		if err != nil {
			return backend.Root{}, err
		}
		return backend.Root{B: r.log(d), Key: filepath.ToSlash(r.top) + ":", Dir: backend.Clean(dir)}, nil
	})
}

// TreeOpener opens the tree of a commit: "/path/to/repo:rev" and the
// directories in it ("/path/to/repo:rev:sub").
func (d Domains) TreeOpener() backend.Opener { return d.commitOpener(false) }

// ChangesOpener opens the files a commit changed: "/path/to/repo:rev", and
// the directories ("/path/to/repo:rev:sub").
func (d Domains) ChangesOpener() backend.Opener { return d.commitOpener(true) }

func (d Domains) commitOpener(changes bool) backend.Opener {
	return backend.OpenerFunc(func(ctx context.Context, p string) (backend.Root, error) {
		repo, rest, ok := strings.Cut(p, ":")
		if !ok {
			return backend.Root{}, fmt.Errorf("%q: write it as /path/to/repo:revision", p)
		}
		rev, dir, _ := strings.Cut(rest, ":")
		r, err := openRepo(ctx, repo)
		if err != nil {
			return backend.Root{}, err
		}
		c, err := r.commit(ctx, rev)
		if err != nil {
			return backend.Root{}, err
		}
		key := filepath.ToSlash(r.top) + ":" + c.short + ":"
		cv := commitView{r: r, d: d, c: c}
		var b backend.Backend = &Tree{cv}
		if changes {
			b = &Changes{cv}
		}
		return backend.Root{B: b, Key: key, Dir: backend.Clean(dir)}, nil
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

// repo is a repository, shared by the backends of its log and its commits.
type repo struct {
	top string

	mu      sync.Mutex
	hist    map[int]*history // by max
	commits map[string]*commit
	changes map[string]*tree           // by the hash of a commit
	dirs    map[string][]backend.Entry // the tree of a commit: by hash + "\x00" + dir
	msgs    map[string]string          // the message of a commit, as it is in it, by hash
}

var (
	reposMu sync.Mutex
	repos   = map[string]*repo{}
)

func openRepo(ctx context.Context, p string) (*repo, error) {
	full, err := expand(p)
	if err != nil {
		return nil, err
	}
	out, err := exec.CommandContext(ctx, "git", "-C", full, "rev-parse", "--show-toplevel").Output()
	if err != nil {
		return nil, fmt.Errorf("%s is not in a Git work tree", p)
	}
	top := filepath.Clean(strings.TrimSpace(string(out)))
	reposMu.Lock()
	defer reposMu.Unlock()
	r := repos[top]
	if r == nil {
		r = &repo{top: top, hist: map[int]*history{}, commits: map[string]*commit{},
			changes: map[string]*tree{}, dirs: map[string][]backend.Entry{}, msgs: map[string]string{}}
		repos[top] = r
	}
	return r, nil
}

func (r *repo) git(ctx context.Context, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", r.top}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_OPTIONAL_LOCKS=0")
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

// commit is one commit.
type commit struct {
	hash, short string
	parent      string // the first parent ("" for a root commit)
	parents     int
	date        time.Time
	subject     string
	author      string
	refs        string // the refs that point at it ("HEAD -> main, tag: v1")
	// message is the whole message, byte for byte (read for the commits of
	// the log only).
	message string
}

// The fields of a commit in the `git log` format, and their separators.
const logFormat = "%H%x1f%h%x1f%P%x1f%at%x1f%an%x1f%D%x1f%s%x1e"

func parseCommit(rec string) *commit {
	f := strings.SplitN(strings.Trim(rec, "\n"), "\x1f", 7)
	if len(f) < 7 {
		return nil
	}
	c := &commit{hash: f[0], short: f[1], author: f[4], refs: f[5], subject: f[6]}
	if ps := strings.Fields(f[2]); len(ps) > 0 {
		c.parent, c.parents = ps[0], len(ps)
	}
	if sec, err := strconv.ParseInt(f[3], 10, 64); err == nil {
		c.date = time.Unix(sec, 0)
	}
	return c
}

// history is a `git log`: the commits, newest first, and by short hash.
type history struct {
	at      time.Time
	commits []*commit
	byName  map[string]*commit
}

// history reads `git log` of the latest max commits (or reuses the last
// one).
func (r *repo) history(ctx context.Context, max int) (*history, error) {
	r.mu.Lock()
	h := r.hist[max]
	r.mu.Unlock()
	if h != nil && time.Since(h.at) < ttl {
		return h, nil
	}
	h = &history{at: time.Now(), byName: map[string]*commit{}}
	if _, err := r.git(ctx, "rev-parse", "--verify", "-q", "HEAD"); err == nil {
		args := []string{"log", "--no-color", "--decorate=short", "--format=" + logFormat}
		if max > 0 {
			args = append(args, "-n", strconv.Itoa(max))
		}
		out, err := r.git(ctx, append(args, "HEAD", "--")...)
		if err != nil {
			return nil, err
		}
		for _, rec := range strings.Split(string(out), "\x1e") {
			if c := parseCommit(rec); c != nil {
				h.commits = append(h.commits, c)
				h.byName[c.short] = c
			}
		}
		if err := r.messages(ctx, h.commits); err != nil {
			return nil, err
		}
	}
	r.mu.Lock()
	r.hist[max] = h
	r.mu.Unlock()
	return h, nil
}

// messages reads the messages of cs as they are in the commits (git log
// gives them with a newline of its own), those not read before at once.
func (r *repo) messages(ctx context.Context, cs []*commit) error {
	var want []string
	r.mu.Lock()
	for _, c := range cs {
		if _, ok := r.msgs[c.hash]; !ok {
			want = append(want, c.hash)
		}
	}
	r.mu.Unlock()
	if len(want) > 0 {
		out, err := r.gitIn(ctx, strings.Join(want, "\n")+"\n", nil, "cat-file", "--batch")
		if err != nil {
			return err
		}
		raw := []byte(out + "\n") // (gitIn trims the last newline)
		got := map[string]string{}
		for len(raw) > 0 {
			// "<hash> commit <size>\n<the commit>\n"
			nl := bytes.IndexByte(raw, '\n')
			if nl < 0 {
				break
			}
			f := strings.Fields(string(raw[:nl]))
			raw = raw[nl+1:]
			if len(f) < 3 {
				break
			}
			n, err := strconv.Atoi(f[2])
			if err != nil || n > len(raw) {
				break
			}
			_, msg, _ := strings.Cut(string(raw[:n]), "\n\n")
			got[f[0]] = msg
			raw = raw[min(n+1, len(raw)):]
		}
		r.mu.Lock()
		for h, m := range got {
			r.msgs[h] = m
		}
		r.mu.Unlock()
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, c := range cs {
		m, ok := r.msgs[c.hash]
		if !ok {
			return fmt.Errorf("git cat-file: no message of %s", c.short)
		}
		c.message = m
	}
	return nil
}

// commit is the commit rev names (kept by its short hash and by rev, when
// rev is a hash: a branch moves).
func (r *repo) commit(ctx context.Context, rev string) (*commit, error) {
	r.mu.Lock()
	c := r.commits[rev]
	r.mu.Unlock()
	if c != nil {
		return c, nil
	}
	if rev == "" || strings.HasPrefix(rev, "-") {
		return nil, fmt.Errorf("%q: %w", rev, fs.ErrNotExist)
	}
	out, err := r.git(ctx, "log", "-1", "--no-color", "--decorate=short", "--format="+logFormat, rev+"^{commit}", "--")
	if err != nil {
		return nil, fmt.Errorf("%s: no such commit: %w", rev, fs.ErrNotExist)
	}
	c = parseCommit(strings.TrimRight(string(out), "\x1e\n"))
	if c == nil {
		return nil, fmt.Errorf("%s: %w", rev, fs.ErrNotExist)
	}
	r.mu.Lock()
	if old := r.commits[c.short]; old != nil {
		c = old
	}
	r.commits[c.short] = c
	if strings.HasPrefix(c.hash, rev) {
		r.commits[rev] = c
	}
	r.mu.Unlock()
	return c, nil
}

// change is a file a commit changed.
type change struct {
	path    string
	orig    string // the source of a rename or a copy
	status  byte   // A, M, D, R, C, T
	mode    string // the mode in the commit (in the parent, for D)
	blob    string // the blob in the commit (in the parent, for D)
	similar string // the similarity of a rename or a copy ("100")
}

// tree is the changes of a commit as a tree, by path.
type tree struct {
	files map[string]*change
	dirs  map[string]map[string]bool // dir -> names in it
}

func (t *tree) add(ch *change) {
	t.files[ch.path] = ch
	p := ch.path
	for p != "" {
		d := backend.Parent(p)
		if t.dirs[d] == nil {
			t.dirs[d] = map[string]bool{}
		}
		t.dirs[d][backend.Base(p)] = true
		p = d
	}
}

// changes reads the files c changed against its first parent.
func (r *repo) diff(ctx context.Context, c *commit) (*tree, error) {
	r.mu.Lock()
	t := r.changes[c.hash]
	r.mu.Unlock()
	if t != nil {
		return t, nil
	}
	args := []string{"diff-tree", "-r", "-z", "--raw", "-M", "--no-commit-id", "--no-color"}
	if c.parent == "" {
		args = append(args, "--root", c.hash)
	} else {
		args = append(args, c.parent, c.hash)
	}
	out, err := r.git(ctx, append(args, "--")...)
	if err != nil {
		return nil, err
	}
	t = &tree{files: map[string]*change{}, dirs: map[string]map[string]bool{"": {}}}
	fields := strings.Split(string(out), "\x00")
	for i := 0; i < len(fields); i++ {
		// ":oldmode newmode oldblob newblob status", then the path (two for
		// a rename or a copy: the source, then the path).
		meta := strings.Fields(strings.TrimPrefix(fields[i], ":"))
		if len(meta) < 5 || i+1 >= len(fields) {
			continue
		}
		ch := &change{status: meta[4][0], similar: meta[4][1:], mode: meta[1], blob: meta[3]}
		if ch.status == 'D' {
			ch.mode, ch.blob = meta[0], meta[2]
		}
		i++
		ch.path = fields[i]
		if (ch.status == 'R' || ch.status == 'C') && i+1 < len(fields) {
			ch.orig = ch.path
			i++
			ch.path = fields[i]
		}
		t.add(ch)
	}
	r.mu.Lock()
	r.changes[c.hash] = t
	r.mu.Unlock()
	return t, nil
}

// typeOf is the type of an entry of the mode of Git.
func typeOf(mode string) (backend.Type, fs.FileMode) {
	switch mode {
	case "040000":
		return backend.Dir, fs.ModeDir | 0o755
	case "120000":
		return backend.Symlink, fs.ModeSymlink | 0o777
	case "160000":
		return backend.Other, 0 // a submodule
	case "100755":
		return backend.File, 0o755
	}
	return backend.File, 0o644
}

// list is the directory dir of the tree of c (`git ls-tree`), without the
// files c deleted. ok is false when there is no such directory.
func (r *repo) list(ctx context.Context, c *commit, dir string) (es []backend.Entry, ok bool, err error) {
	k := c.hash + "\x00" + dir
	r.mu.Lock()
	es, ok = r.dirs[k]
	r.mu.Unlock()
	if ok {
		return es, es != nil, nil
	}
	obj := c.hash + "^{tree}"
	if dir != "" {
		obj = c.hash + ":" + dir
	}
	out, err := r.git(ctx, "ls-tree", "-z", "--long", obj, "--")
	if err != nil {
		if _, verr := r.git(ctx, "cat-file", "-e", obj); verr != nil {
			// No such directory in the commit: remembered as nil.
			r.mu.Lock()
			r.dirs[k] = nil
			r.mu.Unlock()
			return nil, false, nil
		}
		return nil, false, err
	}
	es = []backend.Entry{}
	for _, rec := range strings.Split(string(out), "\x00") {
		// "mode type object size\tname"
		meta, name, found := strings.Cut(rec, "\t")
		f := strings.Fields(meta)
		if !found || len(f) < 4 {
			continue
		}
		t, mode := typeOf(f[0])
		size, err := strconv.ParseInt(f[3], 10, 64)
		if err != nil {
			size = -1
		}
		es = append(es, backend.Entry{Name: name, Type: t, Size: size, ModTime: c.date, Mode: mode})
	}
	r.mu.Lock()
	r.dirs[k] = es
	r.mu.Unlock()
	return es, true, nil
}

// blob reads an object.
func (r *repo) blob(ctx context.Context, obj string) ([]byte, error) {
	return r.git(ctx, "cat-file", "blob", obj)
}

// spec writes the spec of domain for path ("" when domain is "").
func spec(domain string, parts ...string) string {
	if domain == "" {
		return ""
	}
	return domain + ":" + strings.Join(parts, ":")
}

// Log is the log of HEAD: a commit at each line, newest first.
type Log struct {
	r *repo
	d Domains
}

func (r *repo) log(d Domains) *Log { return &Log{r: r, d: d} }

// Info: the commits are listed newest first (Ordered), each line its
// message (Labeled).
func (b *Log) Info() backend.Info {
	return backend.Info{Name: "git log", Labeled: true, Ordered: true}
}

func commitEntry(c *commit) backend.Entry {
	return backend.Entry{Name: c.short, Type: backend.Dir, Size: -1, ModTime: c.date, Label: c.message}
}

// changes is the changes of the commit of the first element of p, and the
// rest of p (the path in them).
func (b *Log) changes(ctx context.Context, p string) (*Changes, string, error) {
	name, rest, _ := strings.Cut(p, "/")
	h, err := b.r.history(ctx, b.d.max())
	if err != nil {
		return nil, "", err
	}
	c, ok := h.byName[name]
	if !ok {
		return nil, "", fmt.Errorf("%s: %w", name, fs.ErrNotExist)
	}
	return &Changes{commitView{r: b.r, d: b.d, c: c}}, rest, nil
}

func (b *Log) Stat(ctx context.Context, p string) (backend.Entry, error) {
	if p == "" {
		return backend.Entry{Type: backend.Dir, Size: -1}, nil
	}
	ch, rest, err := b.changes(ctx, p)
	if err != nil {
		return backend.Entry{}, err
	}
	if rest == "" {
		return commitEntry(ch.c), nil
	}
	return ch.Stat(ctx, rest)
}

// List lists the commits, or the files a commit changed (as the changes
// do, sorted).
func (b *Log) List(ctx context.Context, dir string) ([]backend.Entry, error) {
	if dir != "" {
		ch, rest, err := b.changes(ctx, dir)
		if err != nil {
			return nil, err
		}
		es, err := ch.List(ctx, rest)
		backend.Sort(es)
		return es, err
	}
	h, err := b.r.history(ctx, b.d.max())
	if err != nil {
		return nil, err
	}
	es := make([]backend.Entry, 0, len(h.commits))
	for _, c := range h.commits {
		es = append(es, commitEntry(c))
	}
	return es, nil
}

// Open reads a file a commit changed, as it is in the commit.
func (b *Log) Open(ctx context.Context, p string) (io.ReadCloser, error) {
	ch, rest, err := b.changes(ctx, p)
	if err != nil {
		return nil, err
	}
	if rest == "" {
		return nil, fmt.Errorf("%s is a commit", p)
	}
	return ch.Open(ctx, rest)
}

func (b *Log) Readlink(ctx context.Context, p string) (string, error) {
	ch, rest, err := b.changes(ctx, p)
	if err != nil {
		return "", err
	}
	return ch.Readlink(ctx, rest)
}

// Enter: a commit, entered, opens its tree.
//
// A jump, not a nest (backend.Nester): what a commit holds in the log is
// the files it changed, its own entries, which editing the log moves
// between commits and drops (rewrite.go); nested, the changes (gitdiff) or
// the tree (gittree), which are read-only, would take their place and the
// rewrite with them. The whole tree is another view of the commit, not
// what it holds: entered in place of the log, whose parent it is.
func (b *Log) Enter(p string) (string, bool) {
	if p == "" || strings.Contains(p, "/") || b.d.Tree == "" {
		return "", false
	}
	return spec(b.d.Tree, b.r.top, p), true
}

func (b *Log) Parent() (string, string, bool) { return "", "", false }

// Choices: none (backend.Guide).
func (b *Log) Choices(ctx context.Context, p string) ([]backend.Choice, error) { return nil, nil }

// Describe: a commit in full, with its hash, author and date.
func (b *Log) Describe(ctx context.Context, p, text string) (string, error) {
	if p == "" || strings.Contains(p, "/") {
		return "", nil
	}
	out, err := b.r.git(ctx, "show", "-s", "--no-color", "--format=%H%n%an <%ae>%n%ad%n%n%B", p, "--")
	if err != nil {
		return "", err
	}
	return "```\n" + strings.TrimSpace(string(out)) + "\n```", nil
}

// commitView is what the tree and the changes of a commit share.
type commitView struct {
	r *repo
	d Domains
	c *commit
}

func (b *commitView) Parent() (string, string, bool) {
	if b.d.Log == "" {
		return "", "", false
	}
	return spec(b.d.Log, b.r.top), b.c.short, true
}

func (b *commitView) Enter(p string) (string, bool) { return "", false }

// change is the change of the file p, if c changed it.
func (b *commitView) change(ctx context.Context, p string) (*change, *tree, error) {
	t, err := b.r.diff(ctx, b.c)
	if err != nil {
		return nil, nil, err
	}
	return t.files[p], t, nil
}

// deleted is the entry of a file c deleted.
func (b *commitView) deleted(ch *change) backend.Entry {
	t, mode := typeOf(ch.mode)
	return backend.Entry{Name: backend.Base(ch.path), Type: t, Size: -1, ModTime: b.c.date, Mode: mode, ReadOnly: true}
}

// open reads the file p of the commit (as it was in the parent, when the
// commit deleted it).
func (b *commitView) open(ctx context.Context, p string) (io.ReadCloser, error) {
	ch, _, err := b.change(ctx, p)
	if err != nil {
		return nil, err
	}
	obj := b.c.hash + ":" + p
	if ch != nil {
		if ch.mode == "160000" {
			return nil, fmt.Errorf("%s is a submodule", p)
		}
		obj = ch.blob
	}
	out, err := b.r.blob(ctx, obj)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", p, fs.ErrNotExist)
	}
	return io.NopCloser(bytes.NewReader(out)), nil
}

func (b *commitView) Readlink(ctx context.Context, p string) (string, error) {
	rc, err := b.open(ctx, p)
	if err != nil {
		return "", err
	}
	defer rc.Close()
	out, err := io.ReadAll(rc)
	return string(out), err
}

// Tree is the whole tree of a commit, and the files it deleted.
type Tree struct {
	commitView
}

func (b *Tree) Info() backend.Info {
	return backend.Info{Name: "git tree " + b.c.short, ReadOnly: true}
}

func (b *Tree) List(ctx context.Context, dir string) ([]backend.Entry, error) {
	es, ok, err := b.r.list(ctx, b.c, dir)
	if err != nil {
		return nil, err
	}
	_, t, err := b.change(ctx, dir)
	if err != nil {
		return nil, err
	}
	// The files the commit deleted (and the directories it emptied).
	_, changed := t.dirs[dir]
	if !ok && !changed {
		return nil, fmt.Errorf("%s: %w", dir, fs.ErrNotExist)
	}
	out := append([]backend.Entry{}, es...)
	have := map[string]bool{}
	for _, e := range es {
		have[e.Name] = true
	}
	for n := range t.dirs[dir] {
		if have[n] {
			continue
		}
		p := backend.Join(dir, n)
		if ch, ok := t.files[p]; ok {
			out = append(out, b.deleted(ch))
		} else {
			out = append(out, backend.Entry{Name: n, Type: backend.Dir, Size: -1, ModTime: b.c.date})
		}
	}
	return out, nil
}

func (b *Tree) Stat(ctx context.Context, p string) (backend.Entry, error) {
	if p == "" {
		return backend.Entry{Type: backend.Dir, Size: -1, ModTime: b.c.date}, nil
	}
	es, err := b.List(ctx, backend.Parent(p))
	if err != nil {
		return backend.Entry{}, err
	}
	for _, e := range es {
		if e.Name == backend.Base(p) {
			return e, nil
		}
	}
	return backend.Entry{}, fmt.Errorf("%s: %w", p, fs.ErrNotExist)
}

func (b *Tree) Open(ctx context.Context, p string) (io.ReadCloser, error) { return b.open(ctx, p) }

// Changes is the files a commit changed, as a tree.
type Changes struct {
	commitView
}

func (b *Changes) Info() backend.Info {
	return backend.Info{Name: "git diff " + b.c.short, ReadOnly: true}
}

func (b *Changes) entry(t *tree, p string) (backend.Entry, error) {
	if _, ok := t.dirs[p]; ok {
		return backend.Entry{Name: backend.Base(p), Type: backend.Dir, Size: -1, ModTime: b.c.date}, nil
	}
	ch, ok := t.files[p]
	if !ok {
		return backend.Entry{}, fmt.Errorf("%s: %w", p, fs.ErrNotExist)
	}
	// The type and the mode of the file, in the commit (in the parent,
	// for one it deleted).
	return b.deleted(ch), nil
}

func (b *Changes) Stat(ctx context.Context, p string) (backend.Entry, error) {
	_, t, err := b.change(ctx, p)
	if err != nil {
		return backend.Entry{}, err
	}
	return b.entry(t, p)
}

func (b *Changes) List(ctx context.Context, dir string) ([]backend.Entry, error) {
	_, t, err := b.change(ctx, dir)
	if err != nil {
		return nil, err
	}
	names, ok := t.dirs[dir]
	if !ok {
		if _, file := t.files[dir]; file {
			return nil, fmt.Errorf("%s is not a directory", dir)
		}
		return nil, fmt.Errorf("%s: %w", dir, fs.ErrNotExist)
	}
	es := make([]backend.Entry, 0, len(names))
	for n := range names {
		e, err := b.entry(t, backend.Join(dir, n))
		if err != nil {
			return nil, err
		}
		es = append(es, e)
	}
	return es, nil
}

func (b *Changes) Open(ctx context.Context, p string) (io.ReadCloser, error) { return b.open(ctx, p) }

// Marks: the date and the refs of a commit, its kind ("commit", for the
// icon plugins), and the scope of its subject (backend.SelfMarker); in a
// commit, the files it changed with the letter of the change.
func (b *Log) Marks(ctx context.Context, dir string, names []string) (map[string]backend.Mark, error) {
	if dir != "" {
		ch, rest, err := b.changes(ctx, dir)
		if err != nil {
			return nil, err
		}
		return ch.commitView.marks(ctx, rest, names)
	}
	h, err := b.r.history(ctx, b.d.max())
	if err != nil {
		return nil, err
	}
	marks := map[string]backend.Mark{}
	for _, n := range names {
		c, ok := h.byName[n]
		if !ok {
			continue
		}
		m := backend.Mark{
			Prefix: c.date.Format("2006-01-02") + " ", PrefixGroup: "GodaFilerGitDate",
			Spans:     labelSpans(c),
			NameGroup: "GodaFilerGitHash",
			Kind:      "commit",
		}
		if c.refs != "" {
			m.Text, m.Group = "("+c.refs+")", "GodaFilerGitRefs"
		}
		marks[n] = m
	}
	return marks, nil
}

// Marks: the files the commit changed, with the letter of the change.
func (b *Tree) Marks(ctx context.Context, dir string, names []string) (map[string]backend.Mark, error) {
	return b.marks(ctx, dir, names)
}

// Marks: the letter of the change of each file.
func (b *Changes) Marks(ctx context.Context, dir string, names []string) (map[string]backend.Mark, error) {
	return b.marks(ctx, dir, names)
}

func (b *commitView) marks(ctx context.Context, dir string, names []string) (map[string]backend.Mark, error) {
	t, err := b.r.diff(ctx, b.c)
	if err != nil {
		return nil, err
	}
	marks := map[string]backend.Mark{}
	for _, n := range names {
		if ch, ok := t.files[backend.Join(dir, n)]; ok {
			marks[n] = mark(ch)
		}
	}
	return marks, nil
}

// scopeRe is the scope before the subject of a commit ("nvim:",
// "feat(ui)!:", "Revert").
var scopeRe = regexp.MustCompile(`^(?:[\w./-]+(?:\([^)]*\))?!?:|Revert\b)`)

// labelSpans colour the scope of the subject of a commit, on its line.
func labelSpans(c *commit) []backend.Span {
	if m := scopeRe.FindStringIndex(backend.FirstLine(c.message)); m != nil {
		return []backend.Span{{Col: m[0], End: m[1], Group: "GodaFilerGitScope"}}
	}
	return nil
}

func mark(ch *change) backend.Mark {
	text := string(ch.status)
	if ch.orig != "" {
		text += " ← " + ch.orig
	}
	switch ch.status {
	case 'A', 'C':
		return backend.Mark{Text: text, Group: "GodaFilerGitAdded"}
	case 'D':
		return backend.Mark{Text: text, Group: "GodaFilerGitDeleted"}
	}
	return backend.Mark{Text: text, Group: "GodaFilerGitModified"}
}

// The backends are of these capabilities.
var (
	_ backend.Editor     = (*Log)(nil)
	_ backend.SelfMarker = (*Log)(nil)
	_ backend.Guide      = (*Log)(nil)
	_ backend.Linker     = (*Log)(nil)
	_ backend.Neighbor   = (*Log)(nil)
	_ backend.Neighbor   = (*Tree)(nil)
	_ backend.Neighbor   = (*Changes)(nil)
	_ backend.SelfMarker = (*Tree)(nil)
	_ backend.SelfMarker = (*Changes)(nil)
	_ backend.Linker     = (*Tree)(nil)
	_ backend.Linker     = (*Changes)(nil)
)
