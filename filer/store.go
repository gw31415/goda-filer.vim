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
	"sort"
	"strings"
	"sync"

	"github.com/gw31415/goda-filer.vim/backend"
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

// View is what a buffer shows.
type View struct {
	Buf        int
	Spec       string // as the user gave it
	Key        string
	Root       int // the node of the root directory
	ShowHidden bool
	Expanded   map[int]bool // directories shown open
	Visible    map[int]bool // the IDs in the lines as rendered
}

// Options of a Session.
type Options struct {
	Openers []backend.Opener
	// Trash: delete to the trash when the backend has one (default true
	// through the editor's option).
	Trash bool
}

// Session holds the nodes and the views of one editor.
type Session struct {
	mu       sync.Mutex
	opts     Options
	backends map[string]backend.Backend
	nodes    map[int]*Node
	byPath   map[string]int // key + "\x00" + path
	nextID   int
	views    map[int]*View
	plans    map[int]*Plan
	nextPlan int
}

// NewSession makes a session.
func NewSession(opts Options) *Session {
	return &Session{
		opts:     opts,
		backends: map[string]backend.Backend{},
		nodes:    map[int]*Node{},
		byPath:   map[string]int{},
		nextID:   1,
		views:    map[int]*View{},
		plans:    map[int]*Plan{},
		nextPlan: 1,
	}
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

// openRoot opens a spec with the openers.
func (s *Session) openRoot(ctx context.Context, spec string) (backend.Root, error) {
	for _, o := range s.opts.Openers {
		r, ok, err := o.OpenRoot(ctx, spec)
		if !ok {
			continue
		}
		if err != nil {
			return backend.Root{}, err
		}
		return r, nil
	}
	return backend.Root{}, fmt.Errorf("no backend for %q", spec)
}

// Display is the spec-like text of (key, p) for the user.
func Display(key, p string) string {
	switch {
	case key == "local":
		return "/" + p
	case strings.HasPrefix(key, "rclone:"):
		k := strings.TrimPrefix(key, "rclone:")
		if strings.HasSuffix(k, "/") {
			return k + p
		}
		return k + p
	}
	return key + ":" + p
}

func (s *Session) display(key, p string) string { return Display(key, p) }

// Open makes (or remakes) the view of buf for spec.
func (s *Session) Open(ctx context.Context, buf int, spec string, showHidden bool) (*View, error) {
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
	v := &View{Buf: buf, Spec: spec, Key: r.Key, Root: root.ID, ShowHidden: showHidden,
		Expanded: map[int]bool{}, Visible: map[int]bool{}}
	if old, ok := s.views[buf]; ok && old.Key == v.Key && old.Root == v.Root {
		v.Expanded = old.Expanded
		v.ShowHidden = old.ShowHidden
	}
	s.views[buf] = v
	return v, nil
}

// Close forgets the view of buf.
func (s *Session) Close(buf int) {
	s.mu.Lock()
	defer s.mu.Unlock()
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
	Mark     backend.Mark `json:"mark"`
}

// LineText is the text of a line of an entry.
func LineText(depth, id int, name string, dir bool) string {
	t := strings.Repeat("  ", depth) + fmt.Sprintf("/%d ", id) + name
	if dir {
		t += "/"
	}
	return t
}

func sortEntries(es []backend.Entry) {
	sort.SliceStable(es, func(i, j int) bool {
		di := es[i].Type == backend.Dir || es[i].LinkDir
		dj := es[j].Type == backend.Dir || es[j].LinkDir
		if di != dj {
			return di
		}
		a, b := strings.ToLower(es[i].Name), strings.ToLower(es[j].Name)
		if a != b {
			return a < b
		}
		return es[i].Name < es[j].Name
	})
}

// render lists dir (a node) at depth, and the expanded directories in it.
// Called with s.mu held; it unlocks around the backend calls.
func (s *Session) render(ctx context.Context, v *View, dir *Node, depth int, out *[]Line) error {
	b := s.backends[dir.Key]
	key, p := dir.Key, dir.Path
	s.mu.Unlock()
	es, err := b.List(ctx, p)
	var marks map[string]backend.Mark
	if err == nil {
		if d, ok := b.(backend.Decorator); ok {
			names := make([]string, len(es))
			for i, e := range es {
				names[i] = e.Name
			}
			marks, _ = d.Decorate(ctx, p, names)
		}
	}
	s.mu.Lock()
	if err != nil {
		return err
	}
	sortEntries(es)
	for _, e := range es {
		if !v.ShowHidden && strings.HasPrefix(e.Name, ".") {
			continue
		}
		n := s.node(key, backend.Join(p, e.Name), e.Type, e.LinkDir)
		v.Visible[n.ID] = true
		l := Line{
			Text: LineText(depth, n.ID, e.Name, n.isDir()), ID: n.ID, Depth: depth,
			Name: e.Name, Type: e.Type.String(), LinkDir: e.LinkDir, Target: e.Target,
			Exec: e.Type == backend.File && e.Mode&0o111 != 0, Mark: marks[e.Name],
		}
		if e.Type == backend.Symlink {
			l.Type = "link"
		}
		open := n.isDir() && v.Expanded[n.ID]
		l.Expanded = open
		*out = append(*out, l)
		if open {
			if err := s.render(ctx, v, n, depth+1, out); err != nil {
				// A directory that cannot be read is shown closed.
				delete(v.Expanded, n.ID)
				(*out)[len(*out)-1].Expanded = false
			}
		}
	}
	return nil
}

// Render renders the whole view of buf, and resets what it shows.
func (s *Session) Render(ctx context.Context, buf int) ([]Line, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, err := s.view(buf)
	if err != nil {
		return nil, err
	}
	root, ok := s.nodes[v.Root]
	if !ok {
		return nil, fmt.Errorf("%s is gone", v.Spec)
	}
	v.Visible = map[int]bool{}
	lines := []Line{}
	if err := s.render(ctx, v, root, 0, &lines); err != nil {
		return nil, err
	}
	return lines, nil
}

// Expand shows the directory id of buf at depth: the lines to insert
// under it.
func (s *Session) Expand(ctx context.Context, buf, id, depth int) ([]Line, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, err := s.view(buf)
	if err != nil {
		return nil, err
	}
	n, ok := s.nodes[id]
	if !ok || n.Key != v.Key {
		return nil, fmt.Errorf("unknown entry %d", id)
	}
	if !n.isDir() {
		return nil, fmt.Errorf("%s is not a directory", s.display(n.Key, n.Path))
	}
	v.Expanded[id] = true
	lines := []Line{}
	if err := s.render(ctx, v, n, depth, &lines); err != nil {
		delete(v.Expanded, id)
		return nil, err
	}
	return lines, nil
}

// Collapse closes the directory id of buf, whose lines removed held ids.
// An ID from elsewhere in those lines (moved there by the user) would be
// lost, so it is an error.
func (s *Session) Collapse(buf, id int, ids []int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, err := s.view(buf)
	if err != nil {
		return err
	}
	n, ok := s.nodes[id]
	if !ok {
		return fmt.Errorf("unknown entry %d", id)
	}
	for _, c := range ids {
		cn, ok := s.nodes[c]
		if !ok || cn.Key != n.Key || !backend.Within(cn.Path, n.Path) || cn.ID == n.ID {
			return errors.New("the lines under this directory hold entries moved from elsewhere: save or undo first")
		}
	}
	for _, c := range ids {
		delete(v.Visible, c)
		delete(v.Expanded, c)
	}
	delete(v.Expanded, id)
	return nil
}

// ToggleHidden flips whether buf shows dot files.
func (s *Session) ToggleHidden(buf int) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, err := s.view(buf)
	if err != nil {
		return false, err
	}
	v.ShowHidden = !v.ShowHidden
	return v.ShowHidden, nil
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

// Read reads the file of spec (an entry of a backend without a local path).
func (s *Session) Read(ctx context.Context, spec string) (string, error) {
	r, err := s.openRoot(ctx, spec)
	if err != nil {
		return "", err
	}
	rc, err := r.B.Open(ctx, r.Dir)
	if err != nil {
		return "", err
	}
	defer rc.Close()
	var b strings.Builder
	if _, err := io.Copy(&b, rc); err != nil {
		return "", err
	}
	return b.String(), nil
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

// SetTrash sets whether deletes go to the trash.
func (s *Session) SetTrash(on bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.opts.Trash = on
}
