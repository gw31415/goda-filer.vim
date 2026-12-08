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
	"reflect"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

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
	// Label: of a backend.Labeler, as last read.
	Label string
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
	// Labeled: the backend is a backend.Labeler, whose labels are not the
	// names. Its directories are shown open when first seen (but those a
	// backend.Folded keeps closed).
	Labeled bool
	// Arranged: the backend is a backend.Arranger, whose lines move too.
	Arranged bool
	seen     map[int]bool
	// hiddenIn: by directory listed last, how many of its entries are dot
	// files not shown.
	hiddenIn map[int]int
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
	// Reporters are told the problems that keep the edits from being saved.
	Reporters []plugins.Reporter
	// MarksLater is told the marks that a late marker (plugins.Late) gave
	// after the listing it was asked for: the marks of the entries of one
	// directory, the other markers' with them, by entry. Without it, a
	// listing waits for every marker.
	MarksLater func([]MarkUpdate)
	// LateWait is how long a listing waits for the late markers before it
	// shows their last marks (DefaultLateWait when 0).
	LateWait time.Duration
}

// DefaultLateWait is how long a listing waits for a late marker by default:
// on a machine that is not busy, git answers well within it.
const DefaultLateWait = 50 * time.Millisecond

// MarkUpdate is the mark of an entry (none: Text and Group empty), given
// after its listing.
type MarkUpdate struct {
	ID   int          `json:"id"`
	Mark plugins.Mark `json:"mark"`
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
	found    map[int]found  // buf -> the problems only a plan finds
	told     map[int]string // buf -> name: told the reporters, with problems
	// The marks of each marker (by its index) for each directory listed
	// (pathKey): the last it gave, and those shown.
	markCache map[string][]map[string]plugins.Mark
	markShown map[string][]map[string]plugins.Mark
	late      map[lateKey]*lateRun // the late markers at work
}

type lateKey struct {
	marker int
	dir    string // pathKey
}

// lateRun is a late marker at work on a directory. done is closed once
// marks is set; again asks for one more run (the directory was listed
// again meanwhile).
type lateRun struct {
	done  chan struct{}
	marks map[string]plugins.Mark
	again bool
}

// found are the problems only a plan finds (something not shown is
// already there, a backend is read-only), of the lines of a buffer: they
// stay while its lines are these.
type found struct {
	lines    []string
	problems []Problem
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
		found:    map[int]found{},
		told:     map[int]string{},
		nextPlan: 1,

		markCache: map[string][]map[string]plugins.Mark{},
		markShown: map[string][]map[string]plugins.Mark{},
		late:      map[lateKey]*lateRun{},
	}
	var users []any
	for _, t := range opts.Trashes {
		users = append(users, t)
	}
	for _, m := range opts.Markers {
		users = append(users, m)
	}
	for _, r := range opts.Reporters {
		users = append(users, r)
	}
	for _, u := range users {
		if u, ok := u.(plugins.LabelsUser); ok {
			u.UseLabels(s)
		}
	}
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
	if _, ok := r.B.(backend.Labeler); ok {
		v.Labeled, v.seen = true, map[int]bool{}
	}
	if _, ok := r.B.(backend.Arranger); ok {
		v.Arranged = true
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
	Text     string `json:"text"`
	ID       int    `json:"id"`
	Depth    int    `json:"depth"`
	Name     string `json:"name"`
	Type     string `json:"type"` // file, dir, link, other
	LinkDir  bool   `json:"linkdir,omitempty"`
	Target   string `json:"target,omitempty"`
	Expanded bool   `json:"expanded,omitempty"`
	// Hidden: of an open directory, how many of its entries are dot files
	// not shown (so that one with only those does not look empty).
	Hidden int          `json:"hidden,omitempty"`
	Exec   bool         `json:"exec,omitempty"`
	Mark   plugins.Mark `json:"mark"`
	Label  string       `json:"label,omitempty"`
}

// LineText is the text of a line of an entry.
func LineText(depth, id int, name string, dir bool) string {
	t := strings.Repeat("  ", depth) + fmt.Sprintf("/%d ", id) + name
	if dir {
		t += "/"
	}
	return t
}

// LabelText is the text of a line of an entry of a labeled view: its
// label (of a backend.Labeler), the name not in it.
func LabelText(depth, id int, label string) string {
	return strings.Repeat("  ", depth) + fmt.Sprintf("/%d ", id) + label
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

// marks asks every Marker plugin for the marks of the entries es of dir
// (of the backend of key); for an entry two mark, the first in order wins.
// A late marker (plugins.Late) is waited for until deadline: past it, its
// last marks for dir are used, and MarksLater gets the new ones. Called
// without s.mu.
func (s *Session) marks(ctx context.Context, b backend.Backend, key, dir string, es []backend.Entry, deadline time.Time) map[string]plugins.Mark {
	if len(s.opts.Markers) == 0 {
		return nil
	}
	names := make([]string, len(es))
	for i, e := range es {
		names[i] = e.Name
	}
	dk := pathKey(key, dir)
	slots := make([]map[string]plugins.Mark, len(s.opts.Markers))
	runs := map[int]*lateRun{}
	for i, mk := range s.opts.Markers {
		if l, ok := mk.(plugins.Late); ok && l.Late() && s.opts.MarksLater != nil {
			runs[i] = s.startLate(i, mk, b, key, dir, names)
		}
	}
	for i, mk := range s.opts.Markers {
		if runs[i] != nil {
			continue
		}
		if ms, err := mk.Marks(ctx, b, dir, names); err == nil {
			slots[i] = ms
		}
	}
	var timer <-chan time.Time
	expired := false
	for i, r := range runs {
		select {
		case <-r.done:
			slots[i] = r.marks
			continue
		default:
		}
		if !expired {
			if timer == nil {
				timer = time.After(time.Until(deadline))
			}
			select {
			case <-r.done:
				slots[i] = r.marks
				continue
			case <-timer:
				expired = true
			case <-ctx.Done():
				expired = true
			}
		}
		s.mu.Lock()
		if c := s.markCache[dk]; c != nil {
			slots[i] = c[i]
		}
		s.mu.Unlock()
	}
	s.mu.Lock()
	c := s.slots(s.markCache, dk)
	shown := s.slots(s.markShown, dk)
	for i := range slots {
		if runs[i] == nil {
			c[i] = slots[i]
		}
		shown[i] = slots[i]
	}
	s.mu.Unlock()
	return mergeMarks(slots)
}

func (s *Session) slots(m map[string][]map[string]plugins.Mark, dk string) []map[string]plugins.Mark {
	if m[dk] == nil {
		m[dk] = make([]map[string]plugins.Mark, len(s.opts.Markers))
	}
	return m[dk]
}

// mergeMarks: for an entry two mark, the first wins.
func mergeMarks(slots []map[string]plugins.Mark) map[string]plugins.Mark {
	var out map[string]plugins.Mark
	for _, ms := range slots {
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

// lateTimeout bounds a late marker that does not answer.
const lateTimeout = 30 * time.Second

// startLate starts the late marker i on dir, or asks the one at work on it
// for one more run (what it is listing may be older than this listing).
func (s *Session) startLate(i int, mk plugins.Marker, b backend.Backend, key, dir string, names []string) *lateRun {
	k := lateKey{i, pathKey(key, dir)}
	s.mu.Lock()
	defer s.mu.Unlock()
	if r := s.late[k]; r != nil {
		r.again = true
		return r
	}
	r := &lateRun{done: make(chan struct{})}
	s.late[k] = r
	go s.runLate(k, r, mk, b, key, dir, names)
	return r
}

func (s *Session) runLate(k lateKey, r *lateRun, mk plugins.Marker, b backend.Backend, key, dir string, names []string) {
	for {
		ctx, cancel := context.WithTimeout(context.Background(), lateTimeout)
		ms, err := mk.Marks(ctx, b, dir, names)
		cancel()
		if err != nil {
			ms = nil
		}
		s.mu.Lock()
		r.marks = ms
		close(r.done)
		s.slots(s.markCache, k.dir)[k.marker] = ms
		var updates []MarkUpdate
		shown := s.markShown[k.dir]
		if shown != nil && !sameMarks(shown[k.marker], ms) {
			shown[k.marker] = ms
			merged := mergeMarks(s.markCache[k.dir])
			for _, name := range names {
				if id, ok := s.byPath[pathKey(key, backend.Join(dir, name))]; ok {
					updates = append(updates, MarkUpdate{ID: id, Mark: merged[name]})
				}
			}
		}
		again := r.again
		if again {
			r = &lateRun{done: make(chan struct{})}
			s.late[k] = r
		} else {
			delete(s.late, k)
		}
		s.mu.Unlock()
		if len(updates) > 0 {
			s.opts.MarksLater(updates)
		}
		if !again {
			return
		}
	}
}

func sameMarks(a, b map[string]plugins.Mark) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if w, ok := b[k]; !ok || !reflect.DeepEqual(w, v) {
			return false
		}
	}
	return true
}

// render lists dir (a node) at depth, and the expanded directories in it.
// Called with s.mu held; it unlocks around the backend calls.
func (s *Session) render(ctx context.Context, v *View, dir *Node, depth int, out *[]Line, deadline time.Time) error {
	b := s.backends[dir.Key]
	key, p := dir.Key, dir.Path
	s.mu.Unlock()
	es, err := b.List(ctx, p)
	var marks map[string]plugins.Mark
	if err == nil {
		marks = s.marks(ctx, b, key, p, es, deadline)
	}
	s.mu.Lock()
	if err != nil {
		return err
	}
	if o, ok := b.(backend.Ordered); !ok || !o.InOrder(p) {
		sortEntries(es)
	}
	folded, _ := b.(backend.Folded)
	if v.hiddenIn == nil {
		v.hiddenIn = map[int]int{}
	}
	hidden := 0
	defer func() { v.hiddenIn[dir.ID] = hidden }()
	for _, e := range es {
		if !v.ShowHidden && strings.HasPrefix(e.Name, ".") {
			hidden++
			continue
		}
		n := s.node(key, backend.Join(p, e.Name), e.Type, e.LinkDir)
		n.Label = e.Label
		text := LineText(depth, n.ID, e.Name, n.isDir())
		if v.Labeled {
			text = LabelText(depth, n.ID, e.Label)
			if n.isDir() && !v.seen[n.ID] {
				v.seen[n.ID] = true
				if folded == nil || !folded.Folded(n.Path) {
					v.Expanded[n.ID] = true
				}
			}
		}
		l := Line{
			Text: text, ID: n.ID, Depth: depth, Label: e.Label,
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
			at := len(*out) - 1
			if err := s.render(ctx, v, n, depth+1, out, deadline); err != nil {
				// A directory that cannot be read is shown closed.
				delete(v.Expanded, n.ID)
				(*out)[at].Expanded = false
			} else {
				(*out)[at].Hidden = v.hiddenIn[n.ID]
			}
		}
	}
	return nil
}

// lateDeadline: until when a listing that starts now waits for the late
// markers, all its directories together.
func (s *Session) lateDeadline() time.Time {
	w := s.opts.LateWait
	if w == 0 {
		w = DefaultLateWait
	}
	return time.Now().Add(w)
}

// Render renders the whole view of buf as st says. A directory that cannot
// be read is shown closed (its line says so).
func (s *Session) Render(ctx context.Context, buf int, st State) ([]Line, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, err := s.view(buf)
	if err != nil {
		return nil, err
	}
	v.set(st)
	root, ok := s.nodes[v.Root]
	if !ok {
		return nil, fmt.Errorf("%s is gone", v.Spec)
	}
	lines := []Line{}
	if err := s.render(ctx, v, root, 0, &lines, s.lateDeadline()); err != nil {
		return nil, err
	}
	return lines, nil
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
	n, ok := s.nodes[id]
	if !ok || n.Key != v.Key {
		return nil, fmt.Errorf("unknown entry %d", id)
	}
	if !n.isDir() {
		return nil, fmt.Errorf("%s is not a directory", s.display(n.Key, n.Path))
	}
	v.Expanded[id] = true
	lines := []Line{}
	if err := s.render(ctx, v, n, depth, &lines, s.lateDeadline()); err != nil {
		delete(v.Expanded, id)
		return nil, err
	}
	return lines, nil
}

// HiddenIn is how many entries of the directory id, as buf listed it
// last, are dot files not shown.
func (s *Session) HiddenIn(buf, id int) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, err := s.view(buf)
	if err != nil {
		return 0
	}
	return v.hiddenIn[id]
}

// EntryInfo is what the editor needs to open an entry.
type EntryInfo struct {
	ID        int    `json:"id"`
	Spec      string `json:"spec"` // spec of the entry (for a sub root)
	LocalPath string `json:"local_path,omitempty"`
	Dir       bool   `json:"dir"`
	Name      string `json:"name"`
	// Link: the spec the entry opens in place of itself (backend.Neighbor).
	Link string `json:"link,omitempty"`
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
	if nb, ok := s.backends[n.Key].(backend.Neighbor); ok {
		info.Link = nb.Link(n.Path)
	}
	if l, ok := s.backends[n.Key].(backend.Localizer); ok {
		if p, ok := l.LocalPath(n.Path); ok {
			info.LocalPath = p
		}
	}
	return info, nil
}

// LongLabel is the whole label of the entry id, as read, to edit in a
// buffer of its own (backend.LongLabeler).
type LongLabel struct {
	Text     string `json:"text"`
	Filetype string `json:"filetype"`
	// Line is its label on the line.
	Line string `json:"line"`
}

// LongLabel reads the whole label of the entry id.
func (s *Session) LongLabel(ctx context.Context, id int) (LongLabel, error) {
	s.mu.Lock()
	n, ok := s.nodes[id]
	var ll backend.LongLabeler
	if ok {
		ll, _ = s.backends[n.Key].(backend.LongLabeler)
	}
	s.mu.Unlock()
	if !ok {
		return LongLabel{}, fmt.Errorf("unknown entry %d", id)
	}
	if ll == nil {
		return LongLabel{}, fmt.Errorf("%s has no label to edit in a buffer", s.display(n.Key, n.Path))
	}
	text, ft, ok, err := ll.LongLabel(ctx, n.Path)
	if err != nil {
		return LongLabel{}, err
	}
	if !ok {
		return LongLabel{}, fmt.Errorf("%s has no label to edit in a buffer", s.display(n.Key, n.Path))
	}
	line, err := ll.LineLabel(n.Path, text)
	if err != nil {
		return LongLabel{}, err
	}
	return LongLabel{Text: text, Filetype: ft, Line: line}, nil
}

// LineLabel is the label of the line of the entry id whose whole label is
// text (backend.LongLabeler).
func (s *Session) LineLabel(id int, text string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	n, ok := s.nodes[id]
	if !ok {
		return "", fmt.Errorf("unknown entry %d", id)
	}
	ll, ok := s.backends[n.Key].(backend.LongLabeler)
	if !ok {
		return "", fmt.Errorf("%s has no label to edit in a buffer", s.display(n.Key, n.Path))
	}
	return ll.LineLabel(n.Path, text)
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
		"spec":    s.display(n.Key, n.Path),
		"name":    s.display(n.Key, n.Path),
		"backend": b.Info().Name,
		// How many entries of the root are dot files not shown.
		"hidden":    v.hiddenIn[v.Root],
		"read_only": b.Info().ReadOnly,
		"labeled":   v.Labeled,
	}
	if n.Path != "" {
		info["parent"] = s.display(n.Key, backend.Parent(n.Path))
		// The name of the root in its parent, for the cursor there.
		info["parent_name"] = backend.Base(n.Path)
	}
	if nb, ok := b.(backend.Neighbor); ok {
		if n.Path == "" {
			if spec, name := nb.Up(); spec != "" {
				info["parent"], info["parent_name"] = spec, name
			}
		}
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
	// Path is the path of the file in its backend ("sub/main.go"), for
	// its filetype.
	Path string `json:"path"`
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
	return File{Text: b.String(), ReadOnly: fileReadOnly(r.B), Path: r.Dir}, nil
}

// fileReadOnly: the files of b are not written. Those of a Labeler are
// not (its lines are labels: what it opens is to read).
func fileReadOnly(b backend.Backend) bool {
	_, labeler := b.(backend.Labeler)
	return b.Info().ReadOnly || labeler
}

// Write writes text to the file of spec, replacing it.
func (s *Session) Write(ctx context.Context, spec, text string) error {
	r, err := s.openRoot(ctx, spec)
	if err != nil {
		return err
	}
	if fileReadOnly(r.B) {
		return fmt.Errorf("%s: %w", spec, backend.ErrReadOnly)
	}
	_, err = r.B.Put(ctx, r.Dir, strings.NewReader(text), backend.PutHint{Size: int64(len(text)), Overwrite: true})
	return err
}
