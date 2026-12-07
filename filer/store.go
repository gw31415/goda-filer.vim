// Package filer is the core of goda-filer.vim: the entries shown in the
// buffers (with an ID each, one table for every buffer), the rendering of a
// buffer, and the plan and the execution of the edits of the buffers.
//
// A buffer shows one root (a directory of a backend). Its lines are
//
//	{indent}/{id} {name}      an entry (a directory ends with "/")
//	{indent}{name}            a new entry
//
// and saving compares the lines of every modified buffer with what they
// showed: an ID that is gone is deleted, an ID in a new place is moved, an
// ID in two places is copied, a line without an ID is created.
package filer

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"regexp"
	"sort"
	"strings"
	"sync"

	"github.com/gw31415/goda-filer.vim/backend"
	"github.com/gw31415/goda-filer.vim/plugins"
)

// Node is an entry with an ID. Its ID stays while it moves.
type Node struct {
	ID   int
	Key  string // the backend
	Path string
	Type backend.Type
	// LinkDir: a symbolic link to a directory (expandable).
	LinkDir bool
}

func (n *Node) isDir() bool { return n.Type == backend.Dir || n.LinkDir }

// View is what a buffer shows. The editor keeps how it is shown (which
// directories are open, the dot files) for each state of its undo since the
// buffer last read the disk, and sends it with each rendering (State).
type View struct {
	Buf        int
	Spec       string // as the user gave it
	Key        string
	Root       int // the node of the root directory
	ShowHidden bool
	Expanded   map[int]bool // directories shown open
	// Closed: its buffer is gone, but the tree has edits not saved, which
	// may be under it alone. Kept for saving until the edits are saved or
	// dropped: a buffer only shows the edits, they are not its to drop.
	Closed bool
}

// State is how a buffer is shown.
type State struct {
	Hidden   bool  `json:"hidden"`
	Expanded []int `json:"expanded"`
}

func (v *View) set(st State) {
	v.ShowHidden = st.Hidden
	v.Expanded = map[int]bool{}
	for _, id := range st.Expanded {
		v.Expanded[id] = true
	}
}

// Options of a Session.
type Options struct {
	// Backends open the specs "domain:path", by domain. A domain is lower
	// case letters, digits, "-" and "_", from a letter.
	Backends map[string]backend.Opener
	// Trashes: a delete goes to the first that takes it, else it is for good.
	Trashes []plugins.Trash
	// Markers mark the entries; for an entry two mark, the first wins.
	Markers []plugins.Marker
}

var domainRe = regexp.MustCompile(`^[a-z][a-z0-9_-]*$`)

// check is the first mistake in the options, for every open to report.
func (o Options) check() error {
	for _, d := range o.domainNames() {
		if !domainRe.MatchString(d) {
			return fmt.Errorf("bad domain %q: lower case letters, digits, - and _, from a letter", d)
		}
		if o.Backends[d] == nil {
			return fmt.Errorf("domain %q has no backend", d)
		}
	}
	return nil
}

func (o Options) domainNames() []string {
	names := make([]string, 0, len(o.Backends))
	for d := range o.Backends {
		names = append(names, d)
	}
	sort.Strings(names)
	return names
}

// Session holds the nodes and the views of one editor.
type Session struct {
	mu       sync.Mutex
	opts     Options
	optsErr  error
	backends map[string]backend.Backend
	nodes    map[int]*Node
	byPath   map[string]int // key + "\x00" + path
	nextID   int
	views    map[int]*View
	plans    map[int]*Plan
	nextPlan int

	// The edits not saved yet (virtual.go).
	vt       map[int]*vnode
	diskKids map[int][]int // disk node -> what is in it, as read
	entries  map[int]diskEntry
}

// NewSession makes a session.
func NewSession(opts Options) *Session {
	s := &Session{
		opts:     opts,
		optsErr:  opts.check(),
		backends: map[string]backend.Backend{},
		nodes:    map[int]*Node{},
		byPath:   map[string]int{},
		nextID:   1,
		views:    map[int]*View{},
		plans:    map[int]*Plan{},
		nextPlan: 1,
	}
	s.resetVT()
	return s
}

func pathKey(key, p string) string { return key + "\x00" + p }

// node returns the node of (key, p), made if there is none.
func (s *Session) node(key, p string, t backend.Type, linkDir bool) *Node {
	if id, ok := s.byPath[pathKey(key, p)]; ok {
		n := s.nodes[id]
		n.Type, n.LinkDir = t, linkDir
		return n
	}
	n := &Node{ID: s.nextID, Key: key, Path: p, Type: t, LinkDir: linkDir}
	s.nextID++
	s.nodes[n.ID] = n
	s.byPath[pathKey(key, p)] = n.ID
	return n
}

func (s *Session) lookup(key, p string) *Node {
	if id, ok := s.byPath[pathKey(key, p)]; ok {
		return s.nodes[id]
	}
	return nil
}

// moved records that (key, from) is now (key2, to), with what is in it.
func (s *Session) moved(key, from, key2, to string) {
	var ns []*Node
	for _, n := range s.nodes {
		if n.Key == key && backend.Within(n.Path, from) {
			ns = append(ns, n)
		}
	}
	for _, n := range ns {
		delete(s.byPath, pathKey(n.Key, n.Path))
	}
	for _, n := range ns {
		n.Key = key2
		n.Path = to + n.Path[len(from):]
		if old, ok := s.byPath[pathKey(n.Key, n.Path)]; ok && old != n.ID {
			delete(s.nodes, old) // a stale node of a path that was replaced
		}
		s.byPath[pathKey(n.Key, n.Path)] = n.ID
	}
}

// removed forgets (key, p) and what is in it.
func (s *Session) removed(key, p string) {
	for id, n := range s.nodes {
		if n.Key == key && backend.Within(n.Path, p) {
			delete(s.byPath, pathKey(n.Key, n.Path))
			delete(s.nodes, id)
		}
	}
}

// parentID is the ID of the directory that holds n, or 0.
func (s *Session) parentID(n *Node) int {
	if n.Path == "" {
		return 0
	}
	if p := s.lookup(n.Key, backend.Parent(n.Path)); p != nil {
		return p.ID
	}
	return 0
}

// openRoot opens a spec "domain:path" with the backend of domain. The key of the root is "domain:" and the key the backend gives.
func (s *Session) openRoot(ctx context.Context, spec string) (backend.Root, error) {
	if s.optsErr != nil {
		return backend.Root{}, fmt.Errorf("goda-filer options: %w", s.optsErr)
	}
	domain, path, ok := strings.Cut(spec, ":")
	if !ok || domain == "" {
		return backend.Root{}, fmt.Errorf("%q has no backend: write it as backend:path (%s)", spec, s.domains())
	}
	o, ok := s.opts.Backends[domain]
	if !ok {
		return backend.Root{}, fmt.Errorf("%q: no backend %q (%s)", spec, domain, s.domains())
	}
	r, err := o.OpenRoot(ctx, path)
	if err != nil {
		return backend.Root{}, fmt.Errorf("%s: %w", spec, err)
	}
	r.Key = domain + ":" + r.Key
	return r, nil
}

// domains lists the domains, for an error.
func (s *Session) domains() string {
	if len(s.opts.Backends) == 0 {
		return "none is given"
	}
	return "given: " + strings.Join(s.opts.domainNames(), ", ")
}

// Resolve is the spec of the root that spec opens, written the one way
// ("local:~/src" -> "local:/home/me/src"), for the name of its buffer.
func (s *Session) Resolve(ctx context.Context, spec string) (string, error) {
	r, err := s.openRoot(ctx, spec)
	if err != nil {
		return "", err
	}
	return Display(r.Key, r.Dir), nil
}

// Display is the spec of (key, p): "local:/home/me", "rclone:drive:photos".
func Display(key, p string) string { return key + p }

func (s *Session) display(key, p string) string { return Display(key, p) }

// Open makes (or remakes) the view of buf for spec.
func (s *Session) Open(ctx context.Context, buf int, spec string) (*View, error) {
	r, err := s.openRoot(ctx, spec)
	if err != nil {
		return nil, err
	}
	e, err := r.B.Stat(ctx, r.Dir)
	if err != nil {
		return nil, err
	}
	if e.Type != backend.Dir && !e.LinkDir {
		return nil, fmt.Errorf("%s: not a directory", spec)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.backends[r.Key] = r.B
	root := s.node(r.Key, r.Dir, backend.Dir, e.LinkDir)
	v := &View{Buf: buf, Spec: spec, Key: r.Key, Root: root.ID, Expanded: map[int]bool{}}
	s.views[buf] = v
	return v, nil
}

// Close forgets the view of buf, or keeps it for saving while the tree
// has edits not saved.
func (s *Session) Close(buf int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if v, ok := s.views[buf]; ok && s.dirty() {
		v.Closed = true
		return
	}
	delete(s.views, buf)
}

func (s *Session) view(buf int) (*View, error) {
	v, ok := s.views[buf]
	if !ok {
		return nil, fmt.Errorf("buffer %d is not a filer buffer", buf)
	}
	return v, nil
}

// Line is a rendered line.
type Line struct {
	Text     string       `json:"text"`
	ID       int          `json:"id"`
	Depth    int          `json:"depth"`
	Name     string       `json:"name"`
	Type     string       `json:"type"` // file, dir, link, other
	LinkDir  bool         `json:"linkdir,omitempty"`
	Target   string       `json:"target,omitempty"`
	Expanded bool         `json:"expanded,omitempty"`
	Exec     bool         `json:"exec,omitempty"`
	Mark     plugins.Mark `json:"mark"`
	// State is what saving does to it: "new", "copy", "moved" (or
	// renamed), or "".
	State string `json:"state,omitempty"`
}

// LineText is the text of a line of an entry.
func LineText(depth, id int, name string, dir bool) string {
	t := strings.Repeat("  ", depth) + fmt.Sprintf("/%d ", id) + name
	if dir {
		t += "/"
	}
	return t
}

// marks asks every Marker plugin for the marks of the entries es of dir;
// for an entry two mark, the first in order wins.
func (s *Session) marks(ctx context.Context, b backend.Backend, dir string, es []backend.Entry) map[string]plugins.Mark {
	var names []string
	var out map[string]plugins.Mark
	for _, mk := range s.opts.Markers {
		if names == nil {
			names = make([]string, len(es))
			for i, e := range es {
				names[i] = e.Name
			}
		}
		ms, err := mk.Marks(ctx, b, dir, names)
		if err != nil {
			continue
		}
		for name, m := range ms {
			if _, ok := out[name]; !ok {
				if out == nil {
					out = map[string]plugins.Mark{}
				}
				out[name] = m
			}
		}
	}
	return out
}

// Render renders the whole view of buf as st says, from the edits not
// saved (the disk read again when there are none). A directory that cannot
// be read is shown closed.
func (s *Session) Render(ctx context.Context, buf int, st State) ([]Line, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, err := s.view(buf)
	if err != nil {
		return nil, err
	}
	v.set(st)
	if !s.dirty() {
		s.resetVT()
	}
	return s.renderView(ctx, v)
}

// Expand shows the directory id of buf at depth: the lines to insert
// under it (and under the directories in it that st has open).
func (s *Session) Expand(ctx context.Context, buf, id, depth int, st State) ([]Line, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, err := s.view(buf)
	if err != nil {
		return nil, err
	}
	v.set(st)
	x := s.vt[id]
	if x == nil {
		x = s.identNode(id)
	}
	if x == nil {
		return nil, fmt.Errorf("unknown entry %d", id)
	}
	if !x.Dir {
		return nil, fmt.Errorf("%s is not a directory", x.Name)
	}
	v.Expanded[id] = true
	lines := []Line{}
	if err := s.vrender(ctx, v, x, depth, &lines); err != nil {
		delete(v.Expanded, id)
		return nil, err
	}
	return lines, nil
}

// EntryInfo is what the editor needs to open an entry.
type EntryInfo struct {
	ID        int    `json:"id"`
	Spec      string `json:"spec"` // spec of the entry (for a sub root)
	LocalPath string `json:"local_path,omitempty"`
	Dir       bool   `json:"dir"`
	Name      string `json:"name"`
}

// Entry describes the entry id.
func (s *Session) Entry(id int) (EntryInfo, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if x := s.vt[id]; x != nil && !x.ident() {
		return EntryInfo{}, fmt.Errorf("%s is not saved yet: save first", x.Name)
	}
	n, ok := s.nodes[id]
	if !ok {
		return EntryInfo{}, fmt.Errorf("unknown entry %d", id)
	}
	info := EntryInfo{ID: id, Spec: s.display(n.Key, n.Path), Dir: n.isDir(), Name: backend.Base(n.Path)}
	if l, ok := s.backends[n.Key].(backend.Localizer); ok {
		if p, ok := l.LocalPath(n.Path); ok {
			info.LocalPath = p
		}
	}
	return info, nil
}

// RootInfo describes the root of buf: its spec and that of its parent.
func (s *Session) RootInfo(buf int) (map[string]any, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, err := s.view(buf)
	if err != nil {
		return nil, err
	}
	n := s.nodes[v.Root]
	b := s.backends[v.Key]
	info := map[string]any{
		"spec":      s.display(n.Key, n.Path),
		"name":      s.display(n.Key, n.Path),
		"backend":   b.Info().Name,
		"read_only": b.Info().ReadOnly,
	}
	if n.Path != "" {
		info["parent"] = s.display(n.Key, backend.Parent(n.Path))
	}
	if l, ok := b.(backend.Localizer); ok {
		if p, ok := l.LocalPath(n.Path); ok {
			info["local_path"] = p
		}
	}
	return info, nil
}

func isNotExist(err error) bool { return errors.Is(err, fs.ErrNotExist) }

// File is the text of a file of a backend without a local path, and
// whether it can be written back.
type File struct {
	Text     string `json:"text"`
	ReadOnly bool   `json:"read_only"`
}

// Read reads the file of spec (an entry of a backend without a local path).
func (s *Session) Read(ctx context.Context, spec string) (File, error) {
	r, err := s.openRoot(ctx, spec)
	if err != nil {
		return File{}, err
	}
	rc, err := r.B.Open(ctx, r.Dir)
	if err != nil {
		return File{}, err
	}
	defer rc.Close()
	var b strings.Builder
	if _, err := io.Copy(&b, rc); err != nil {
		return File{}, err
	}
	return File{Text: b.String(), ReadOnly: r.B.Info().ReadOnly}, nil
}

// Write writes text to the file of spec, replacing it.
func (s *Session) Write(ctx context.Context, spec, text string) error {
	r, err := s.openRoot(ctx, spec)
	if err != nil {
		return err
	}
	if r.B.Info().ReadOnly {
		return fmt.Errorf("%s: %w", spec, backend.ErrReadOnly)
	}
	_, err = r.B.Put(ctx, r.Dir, strings.NewReader(text), backend.PutHint{Size: int64(len(text)), Overwrite: true})
	return err
}
