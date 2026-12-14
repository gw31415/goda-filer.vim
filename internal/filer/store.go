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
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math/rand/v2"
	"reflect"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/gw31415/goda-filer.vim/backend"
	"github.com/gw31415/goda-filer.vim/plugins"
)

// Node is an entry with an ID. Its ID stays while it moves.
type Node struct {
	ID   int
	Key  string // the backend
	Path string
	// Name is the name of the entry: the last element of Path, but where
	// that is its Ref (backend.Entry.Ref, an entry of a repeated name).
	Name string
	// EntryID is the ID of the entry (backend.Entry.ID), as last read;
	// "" for none.
	EntryID string
	// IdentityPending marks a handle moved away from the backend that identified it.
	IdentityPending bool
	// Fixed: the entry itself cannot be renamed, moved or deleted
	// (backend.Entry.Fixed), as last read.
	Fixed bool
	Type  backend.Type
	// LinkDir: a symbolic link to a directory (expandable).
	LinkDir bool
	// Label: the whole label (backend.Entry.Label), as last read.
	Label string
}

func (n *Node) isDir() bool { return n.Type == backend.Dir || n.LinkDir }

// View is what a buffer shows. The editor keeps how it is shown (which
// directories are open, the dot files) for each state of its undo since the
// buffer last read the disk, and sends it with each rendering (State).
type View struct {
	Buf        int
	Spec       string // as the user gave it (the nested root's, given a host)
	Key        string
	Root       int // the node of the root directory
	ShowHidden bool
	Expanded   map[int]bool // directories shown open
	// Labeled: the lines are the labels of the entries (Info.Labeled).
	Labeled bool
	// Edited: the backend is a backend.Editor, which saves the buffer.
	Edited bool
	// hiddenIn: by directory listed last, how many of its entries are
	// hidden ones not shown.
	hiddenIn map[int]int
	// badNames: by directory listed last, how many of its entries are not
	// shown for their names: not UTF-8, or given to two entries that the
	// backend gives no paths of their own (a line could not name them).
	badNames map[int]int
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
	// Markers mark the entries, after the backend's own marks
	// (backend.SelfMarker); for an entry two mark, the first wins.
	Markers []plugins.Marker
	// Diagnostics is told the problems of the buffers each time the edits
	// are checked (to send them to the editor's LSP client): those of each
	// buffer with edits, and an empty list for a buffer told before that
	// has none any more.
	Diagnostics func([]BufProblems)
	// MarksLater is told the marks that a late marker (plugins.Late) gave
	// after the listing it was asked for: the marks of the entries of one
	// directory, the other markers' with them, by entry. Without it, a
	// listing waits for every marker.
	MarksLater func([]MarkUpdate)
	// LateWait is how long a listing waits for the late markers before it
	// shows their last marks (DefaultLateWait when 0).
	LateWait time.Duration
	// Progress is told, as a plan is applied, how many of its ops are
	// done, of how many, and the one done last.
	Progress func(plan, done, total int, op *Op)
}

// DefaultLateWait is how long a listing waits for a late marker by default:
// on a machine that is not busy, git answers well within it.
const DefaultLateWait = 50 * time.Millisecond

// MarkUpdate is the mark of an entry (none: Text and Group empty), given
// after its listing.
type MarkUpdate struct {
	ID   int          `json:"id"`
	Mark backend.Mark `json:"mark"`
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
	byPath   map[string]int      // key + "\x00" + path
	badges   map[badgeKey]string // display only, from complete sibling listings
	nextID   int
	views    map[int]*View
	plans    map[int]*Plan
	nextPlan int
	found    map[int]found  // buf -> the problems only a plan finds
	told     map[int]string // buf -> URI: told Diagnostics, with problems
	docs     map[string]int // the document of a buffer (SetDoc) -> buf
	docOf    map[int]string // buf -> its document
	// The marks of each marker (by its index) for each directory listed
	// (pathKey): the last it gave, and those shown.
	markCache map[string][]map[string]backend.Mark
	markShown map[string][]map[string]backend.Mark
	ownMarks  map[string]map[string]backend.Mark // the backend's own, by directory
	late      map[lateKey]*lateRun               // the late markers at work
	// listed is the last listing of each directory (pathKey), for a
	// rendering that may show what was read before (ListOpts.Kept). A save
	// forgets them all.
	listed map[string][]backend.Entry
	// The roots nested in the hosts that hold them (backend.Nester), by
	// host, and the host of each root (nest.go).
	nests  map[int]nest
	nestOf map[int]int
}

// maxListed bounds Session.listed: past it, the listings are forgotten.
const maxListed = 1024

type lateKey struct {
	marker int
	dir    string // pathKey
}

// lateRun is a late marker at work on a directory. done is closed once
// marks is set; again asks for one more run (the directory was listed
// again meanwhile).
type lateRun struct {
	done  chan struct{}
	marks map[string]backend.Mark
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
		badges:   map[badgeKey]string{},
		// A random start: a line yanked in another Neovim (a register kept
		// in ShaDa, the clipboard) and put here names no entry of this
		// session, and is a new line, not a copy of whatever has its ID.
		nextID:   1 + rand.IntN(1<<30),
		views:    map[int]*View{},
		plans:    map[int]*Plan{},
		found:    map[int]found{},
		told:     map[int]string{},
		docs:     map[string]int{},
		docOf:    map[int]string{},
		nextPlan: 1,

		markCache: map[string][]map[string]backend.Mark{},
		markShown: map[string][]map[string]backend.Mark{},
		ownMarks:  map[string]map[string]backend.Mark{},
		late:      map[lateKey]*lateRun{},
		listed:    map[string][]backend.Entry{},
		nests:     map[int]nest{},
		nestOf:    map[int]int{},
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
	n := &Node{ID: s.nextID, Key: key, Path: p, Name: backend.Base(p), Type: t, LinkDir: linkDir}
	s.nextID++
	s.nodes[n.ID] = n
	s.byPath[pathKey(key, p)] = n.ID
	return n
}

// named gives n the name of e, its entry as the backend gave it (none:
// n keeps its own), and its ID.
func (n *Node) named(e backend.Entry) {
	if e.Name != "" {
		n.Name = e.Name
	}
	n.EntryID, n.Fixed = e.ID, e.Fixed
}

func (s *Session) lookup(key, p string) *Node {
	if id, ok := s.byPath[pathKey(key, p)]; ok {
		return s.nodes[id]
	}
	return nil
}

// follow: the entry at (key, from) moves to (key2, to); the views shown
// from it by another path, its Ref where it is now of a name of its own
// (or its name, where a Ref is its path now: backend.Entry.Ref), are of
// the same entry, by its ID (Node.EntryID): they go with it. (The nodes of
// that other path are left: a listing makes them again.) Locked.
func (s *Session) follow(key, from, key2, to string) {
	m := s.lookup(key, from)
	if m == nil {
		return
	}
	alias := s.aliases(m)
	for _, v := range s.views {
		r := s.nodes[v.Root]
		if r == nil || r.Key != key {
			continue
		}
		for _, a := range alias {
			if !backend.Within(r.Path, a) {
				continue
			}
			p := backend.Join(from, strings.TrimPrefix(r.Path[len(a):], "/"))
			t := s.node(key, p, r.Type, r.LinkDir)
			t.EntryID = r.EntryID
			v.Root = t.ID
			break
		}
	}
}

// aliases are the other paths of the entry of m that the session knows,
// by its ID (Node.EntryID): its Ref where it is of a name of its own now,
// or its name where a Ref is its path now (backend.Entry.Ref). Not a path
// that is another entry's now (a node that is no more the node of its
// path, line), nor one in m. Sorted. Locked.
func (s *Session) aliases(m *Node) []string {
	if m.EntryID == "" {
		return nil
	}
	var out []string
	for _, n := range s.nodes {
		if n != m && n.Key == m.Key && n.EntryID == m.EntryID && !backend.Within(n.Path, m.Path) &&
			s.byPath[pathKey(n.Key, n.Path)] == n.ID {
			out = append(out, n.Path)
		}
	}
	sort.Strings(out)
	return out
}

// moved records that (key, from) is now (key2, to), with what is in it.
// A node of an entry that was at a path before another (line), no more
// the node of its path, stays: it is not of what moved. Moved to another
// backend, the entries are others there (a copy): their IDs are not
// known until they are read.
func (s *Session) moved(key, from, key2, to string) {
	s.follow(key, from, key2, to)
	var ns []*Node
	for _, n := range s.nodes {
		if n.Key == key && backend.Within(n.Path, from) && s.byPath[pathKey(n.Key, n.Path)] == n.ID {
			ns = append(ns, n)
		}
	}
	for _, n := range ns {
		delete(s.byPath, pathKey(n.Key, n.Path))
	}
	for _, n := range ns {
		oldBadge := n.badgeKey()
		label := s.badges[oldBadge]
		delete(s.badges, oldBadge)
		migrateBadge := n.Path != from && key == key2 && label != ""
		if n.Path == from {
			n.Name = backend.Base(to) // to is of the name, not of a Ref
		}
		if key != key2 {
			n.IdentityPending = n.IdentityPending || n.EntryID != ""
			n.EntryID = ""
		}
		n.Key = key2
		n.Path = to + n.Path[len(from):]
		if migrateBadge {
			s.badges[n.badgeKey()] = label
		}
		if old, ok := s.byPath[pathKey(n.Key, n.Path)]; ok && old != n.ID {
			delete(s.nodes, old) // a stale node of a path that was replaced
			s.forgetNests(old)
		}
		s.byPath[pathKey(n.Key, n.Path)] = n.ID
	}
	if key != key2 {
		// An entry that held a root, in another backend now, holds it
		// no more: what it held is there as its contents.
		for _, n := range ns {
			if _, ok := s.nests[n.ID]; ok {
				s.forgetNests(n.ID)
			}
		}
	}
	// The views of a directory moved show it where it is now (in another
	// backend, perhaps).
	for _, v := range s.views {
		if n, ok := s.nodes[v.Root]; ok && slices.Contains(ns, n) {
			v.Spec = s.display(n.Key, n.Path)
			if v.Key != key2 {
				if b, ok := s.backends[key2]; ok {
					v.Key = key2
					v.Labeled = b.Info().Labeled
					_, v.Edited = backend.As[backend.Editor](b)
				}
			}
		}
	}
}

// removed forgets (key, p) and what is in it.
func (s *Session) removed(key, p string) {
	for id, n := range s.nodes {
		if n.Key == key && backend.Within(n.Path, p) {
			delete(s.byPath, pathKey(n.Key, n.Path))
			delete(s.nodes, id)
			s.forgetNests(id)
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

// Resolved is a spec written the one way, and what it names.
type Resolved struct {
	Spec      string `json:"spec"`
	Dir       bool   `json:"dir"`
	Exists    bool   `json:"exists"`
	LocalPath string `json:"local_path,omitempty"`
	// Nest: the spec of the root that the entry holds itself
	// (backend.Nester, backend.LocalNester), as its backend gives it: the
	// entry opens as that root (Open), so a buffer of it shows the entry
	// already. Only the first: when that root holds another in turn, the
	// entry opens as the last (unnest), which only the open names
	// (RootInfo). Not opened here: Resolve stays quick.
	Nest string `json:"nest,omitempty"`
}

// Resolve is the spec written the one way ("local:~/src" ->
// "local:/home/me/src"), for the name of its buffer, and whether it is a
// directory (a spec that does not exist is a file, to be written). An
// entry that holds the root of another backend is a directory, whatever
// it is itself, and gives the spec of that root (Nest).
func (s *Session) Resolve(ctx context.Context, spec string) (Resolved, error) {
	r, err := s.openRoot(ctx, spec)
	if err != nil {
		return Resolved{}, err
	}
	out := Resolved{Spec: Display(r.Key, r.Dir)}
	if e, err := r.B.Stat(ctx, r.Dir); err == nil {
		out.Dir = e.Type == backend.Dir || e.LinkDir
		out.Exists = true
		if nest, ok, err := s.holds(r.B, r.Dir); ok {
			// (One that cannot be opened is still a directory: Open says
			// why.)
			out.Dir = true
			if err == nil {
				out.Nest = nest
			}
		}
	} else if !isNotExist(err) {
		return Resolved{}, fmt.Errorf("%s: %w", spec, err)
	}
	if l, ok := backend.As[backend.Localizer](r.B); ok {
		if p, ok := l.LocalPath(r.Dir); ok {
			out.LocalPath = p
		}
	}
	return out, nil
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
	dir := e.Type == backend.Dir || e.LinkDir
	_, holds, _ := s.holds(r.B, r.Dir)
	if !dir && !holds {
		return nil, fmt.Errorf("%s: not a directory", spec)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.backends[r.Key] = r.B
	// An entry that holds the root of another backend opens as that root:
	// the view is of the root, by its own spec (RootInfo), and its parent
	// is the parent of the entry (parentOf).
	typ := e.Type
	if dir {
		typ = backend.Dir
	}
	host := s.node(r.Key, r.Dir, typ, e.LinkDir)
	host.named(e)
	root, err := s.unnest(ctx, host)
	if err != nil {
		return nil, err
	}
	if root != host {
		spec = s.display(root.Key, root.Path)
	}
	b := s.backends[root.Key]
	v := &View{Buf: buf, Spec: spec, Key: root.Key, Root: root.ID, Expanded: map[int]bool{}, Labeled: b.Info().Labeled}
	_, v.Edited = backend.As[backend.Editor](b)
	s.views[buf] = v
	return v, nil
}

// Close forgets the view of buf.
func (s *Session) Close(buf int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.views, buf)
	s.forgetDoc(buf)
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
	Parent   string `json:"parent,omitempty"`
	Text     string `json:"text"`
	ID       int    `json:"id"`
	Depth    int    `json:"depth"`
	Name     string `json:"name"`
	Key      string `json:"key,omitempty"`
	EntryID  string `json:"entry_id,omitempty"`
	Badge    string `json:"badge,omitempty"` // display only, for siblings of one name
	Type     string `json:"type"`            // file, dir, symlink, other
	LinkDir  bool   `json:"linkdir,omitempty"`
	Target   string `json:"target,omitempty"`
	Expanded bool   `json:"expanded,omitempty"`
	// Hidden: of an open directory, how many of its entries are dot files
	// not shown (so that one with only those does not look empty).
	Hidden int `json:"hidden,omitempty"`
	// Bad: of an open directory, how many of its entries are not shown
	// for their names (badNames), so that one with only those does not
	// look empty either.
	Bad  int          `json:"bad,omitempty"`
	Exec bool         `json:"exec,omitempty"`
	Mark backend.Mark `json:"mark"`
	// Label: the whole label of the entry, in a labeled view (its line
	// shows the first line).
	Label string `json:"label,omitempty"`
	// Labeled: the text of the line is the label of the entry (its
	// backend's Info.Labeled), else its name. The lines of a view are all
	// alike but those under a nest, which are of the backend nested.
	Labeled bool `json:"labeled"`
	// Nest: the entry holds the root of another backend (backend.Nester),
	// whose entries are the lines under it.
	Nest bool `json:"nest,omitempty"`
}

// LineText is the text of a line of an entry.
func LineText(depth, id int, name string, dir bool) string {
	t := strings.Repeat("  ", depth) + fmt.Sprintf("/%d ", id) + name
	if dir {
		t += "/"
	}
	return t
}

// LabelText is the text of a line of an entry of a labeled view: the first
// line of its label, the name not in it.
func LabelText(depth, id int, label string) string {
	return strings.Repeat("  ", depth) + fmt.Sprintf("/%d ", id) + backend.FirstLine(label)
}

// marks gives the marks of the entries es of dir (of the backend b of
// key): the backend's own (backend.SelfMarker), then those of every Marker
// plugin; for an entry two mark, the first in order wins.
// A late marker (plugins.Late) is waited for until deadline: past it, its
// last marks for dir are used, and MarksLater gets the new ones. Called
// without s.mu.
func (s *Session) marks(ctx context.Context, b backend.Backend, key, dir string, es []backend.Entry, deadline time.Time) map[string]backend.Mark {
	names := make([]string, len(es))
	elems := make([]string, len(es))
	for i, e := range es {
		names[i], elems[i] = e.Name, e.Elem()
	}
	var own map[string]backend.Mark
	if m, ok := backend.As[backend.SelfMarker](b); ok {
		own, _ = m.Marks(ctx, dir, names)
	}
	if len(s.opts.Markers) == 0 {
		return own
	}
	dk := pathKey(key, dir)
	s.mu.Lock()
	s.ownMarks[dk] = own
	s.mu.Unlock()
	slots := make([]map[string]backend.Mark, len(s.opts.Markers))
	runs := map[int]*lateRun{}
	for i, mk := range s.opts.Markers {
		if _, ok := mk.(plugins.LateMarker); ok && s.opts.MarksLater != nil {
			runs[i] = s.startLate(i, mk, b, key, dir, names, elems)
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
	return mergeMarks(append([]map[string]backend.Mark{own}, slots...))
}

func (s *Session) slots(m map[string][]map[string]backend.Mark, dk string) []map[string]backend.Mark {
	if m[dk] == nil {
		m[dk] = make([]map[string]backend.Mark, len(s.opts.Markers))
	}
	return m[dk]
}

// mergeMarks: for an entry two mark, the first wins.
func mergeMarks(slots []map[string]backend.Mark) map[string]backend.Mark {
	var out map[string]backend.Mark
	for _, ms := range slots {
		for name, m := range ms {
			if _, ok := out[name]; !ok {
				if out == nil {
					out = map[string]backend.Mark{}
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
// names are the names of the entries, elems the elements of their paths
// (backend.Entry.Elem).
func (s *Session) startLate(i int, mk plugins.Marker, b backend.Backend, key, dir string, names, elems []string) *lateRun {
	k := lateKey{i, pathKey(key, dir)}
	s.mu.Lock()
	defer s.mu.Unlock()
	if r := s.late[k]; r != nil {
		r.again = true
		return r
	}
	r := &lateRun{done: make(chan struct{})}
	s.late[k] = r
	go s.runLate(k, r, mk, b, key, dir, names, elems)
	return r
}

func (s *Session) runLate(k lateKey, r *lateRun, mk plugins.Marker, b backend.Backend, key, dir string, names, elems []string) {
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
			merged := mergeMarks(append([]map[string]backend.Mark{s.ownMarks[k.dir]}, s.markCache[k.dir]...))
			for i, name := range names {
				if id, ok := s.byPath[pathKey(key, backend.Join(dir, elems[i]))]; ok {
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

func sameMarks(a, b map[string]backend.Mark) bool {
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

// ListOpts says how a rendering reads the directories it lists.
type ListOpts struct {
	// Complete receives fresh parents with no omitted entries, never parts.
	Complete func(key, path string)
	// HiddenBadges reports identity and display metadata, never editable rows.
	HiddenBadges func(Line)
	// Kept: a directory listed before shows what was read then, with no
	// call of its backend (the rendering says whether one did: a listing
	// to read again).
	Kept bool
	// Fresh: the backends are asked with backend.Fresh (the user reads the
	// directory again).
	Fresh bool
	// Part, when set, is given the lines of the first directory listed
	// (the root rendered, the directory expanded) a part at a time, as a
	// backend with a backend.Pager lists it, before the rendering is
	// done: lines with no mark and none open, sorted within the part.
	// ordered: they are in the backend's order (Info.Ordered), else in
	// the filer's (backend.Sort). A listing kept, or of a backend without
	// a Pager, has no parts.
	Part func(lines []Line, ordered bool)
}

// listing is a rendering on its way: its options, and whether it showed
// a listing kept.
type listing struct {
	ListOpts
	deadline time.Time
	deep     bool
	kept     bool
	partDir  int // the node whose listing goes to Part
}

// render lists dir (a node) at depth, and the expanded directories in it
// (every directory in it, deep). above are the directories it is in, on the
// way from the root of the view (the roots nested among them): a nested
// root shown among them already is not opened again. Called with s.mu
// held; it unlocks around the backend calls.
func (s *Session) render(ctx context.Context, v *View, dir *Node, depth int, out *[]Line, l *listing, above []*Node) error {
	// Interrupted (<C-c>): stop going deeper.
	if err := ctx.Err(); err != nil {
		return err
	}
	b := s.backends[dir.Key]
	key, p := dir.Key, dir.Path
	dk := pathKey(key, p)
	es, kept := s.listed[dk]
	if kept && l.Kept {
		l.kept = true
		es = slices.Clone(es)
	} else {
		kept = false
	}
	s.mu.Unlock()
	var err error
	if !kept {
		lctx := ctx
		if l.Fresh {
			lctx = backend.Fresh(ctx)
		}
		if l.Part != nil && dir.ID == l.partDir {
			ordered := b.Info().Ordered
			// The paths of the entries shown in the parts before: one seen
			// already is not shown again, and one that its part does not
			// tell apart from another (pathless) waits for the whole
			// listing (below), which shows the entries of a repeated name
			// each by its Ref (one that came in an earlier part without
			// it, by its name, is replaced then), or leaves them out.
			seen := map[string]bool{}
			es, err = backend.ListPages(lctx, b, p, func(part []backend.Entry) error {
				if !ordered {
					backend.Sort(part)
				}
				s.mu.Lock()
				lines := make([]Line, 0, len(part))
				out := pathless(part)
				for i, e := range part {
					if seen[e.Elem()] || out[i] {
						continue
					}
					seen[e.Elem()] = true
					if line, ok := s.line(v, key, p, depth, e); ok {
						lines = append(lines, line)
					}
				}
				s.mu.Unlock()
				if len(lines) > 0 {
					l.Part(lines, ordered)
				}
				return ctx.Err()
			})
		} else {
			es, err = b.List(lctx, p)
		}
	}
	var marks map[string]backend.Mark
	if err == nil {
		marks = s.marks(ctx, b, key, p, es, l.deadline)
	}
	s.mu.Lock()
	if err != nil {
		return err
	}
	info := b.Info()
	if !info.Ordered {
		backend.Sort(es)
	}
	if !kept {
		if len(s.listed) >= maxListed {
			s.listed = map[string][]backend.Entry{}
		}
		s.listed[dk] = slices.Clone(es)
	}
	if v.hiddenIn == nil {
		v.hiddenIn = map[int]int{}
	}
	if v.badNames == nil {
		v.badNames = map[int]int{}
	}
	above = append(slices.Clip(above), dir)
	hidden, bad := 0, 0
	defer func() { v.hiddenIn[dir.ID], v.badNames[dir.ID] = hidden, bad }()
	out2 := pathless(es)
	var updates []int
	type sibling struct{ id, row int }
	siblings := map[string][]sibling{}
	var hiddenBadges []Line
	for i, e := range es {
		// An entry that a path cannot tell apart from another entry of the
		// directory (two entries of one name, as Google Drive allows, that
		// the backend gives no Refs of their own): left out, as is one a
		// line cannot hold. Every edit is of a path, and would reach
		// either of the two.
		if out2[i] {
			bad++
			continue
		}
		line, ok := s.line(v, key, p, depth, e)
		if !ok {
			if e.Hidden && !v.ShowHidden && goodName(e.Name) {
				hidden++
				if e.Ref != "" || e.ID != "" {
					n := s.lineNode(key, p, e)
					hiddenBadges = append(hiddenBadges, Line{ID: n.ID, Key: key, Parent: p, Name: e.Name, EntryID: e.ID})
					if e.Ref != "" {
						siblings[e.Name] = append(siblings[e.Name], sibling{n.ID, -len(hiddenBadges)})
					}
				}
			} else {
				bad++
			}
			continue
		}
		n := s.nodes[line.ID]
		// Only a complete listing can establish or remove membership.
		// A singleton may no longer have a Ref (and thus has a new line ID).
		if e.ID != "" {
			line.Key, line.EntryID = key, e.ID
		}
		nests := line.Nest
		// A deep expand opens directories, not links to them (a link can
		// lead back up: a cycle), nor the roots of other backends nested.
		if l.deep && n.Type == backend.Dir && !nests {
			v.Expanded[n.ID] = true
		}
		// Only entries with Refs can share a name after pathless.
		if e.Ref != "" {
			siblings[e.Name] = append(siblings[e.Name], sibling{n.ID, len(*out)})
		}
		if !kept && (e.Ref != "" || s.badges[n.badgeKey()] != "") {
			updates = append(updates, len(*out))
		}
		line.Mark = marks[e.Name]
		open := (n.isDir() || nests) && v.Expanded[n.ID]
		line.Expanded = open
		*out = append(*out, line)
		if !open {
			continue
		}
		at := len(*out) - 1
		in := n
		if nests {
			t, err := s.openNest(ctx, n, true)
			if err == nil && cycle(t, above) {
				err = fmt.Errorf("%s: %w", s.display(t.Key, t.Path), errCycle)
			}
			if err != nil {
				// Said on its line; the rest is shown.
				delete(v.Expanded, n.ID)
				(*out)[at].Expanded = false
				(*out)[at].Mark = nestMark(err)
				continue
			}
			in = t
		}
		if err := s.render(ctx, v, in, depth+1, out, l, append(slices.Clip(above), n)); err != nil {
			// A directory that cannot be read is shown closed.
			delete(v.Expanded, n.ID)
			(*out)[at].Expanded = false
			if nests {
				(*out)[at].Mark = nestMark(err)
			}
		} else {
			v.hiddenIn[n.ID] = v.hiddenIn[in.ID]
			v.badIn(n.ID, in.ID)
			(*out)[at].Hidden = v.hiddenIn[n.ID]
			(*out)[at].Bad = v.badNames[n.ID]
		}
	}
	// Wait for the whole directory, including entries from different
	// pages. Order each group by hidden ID even if the listing changed
	// order. The indices refer only to this directory, never its children.
	lines := *out
	for _, rows := range siblings {
		if len(rows) < 2 {
			continue
		}
		sort.Slice(rows, func(i, j int) bool { return rows[i].id < rows[j].id })
		for i, member := range rows {
			label := badge(i + 1)
			if member.row >= 0 {
				lines[member.row].Badge = label
			} else {
				hiddenBadges[-member.row-1].Badge = label
			}
		}
	}
	// A fresh listing that accounted for every entry proves which badges are gone, even
	// for an empty directory. A kept listing or a page cannot do this.
	if l.Fresh && !kept && hidden == len(hiddenBadges) && bad == 0 {
		if l.Complete != nil {
			l.Complete(key, p)
		}
		for k := range s.badges {
			if k.key == key && k.parent == p {
				delete(s.badges, k)
			}
		}
	}
	// Publish the directory together, after recursive listings have finished
	// releasing the lock. Cached pages are revalidated separately.
	if !kept {
		for _, line := range hiddenBadges {
			if n := s.nodes[line.ID]; n != nil {
				if line.Badge == "" {
					delete(s.badges, n.badgeKey())
				} else {
					s.badges[n.badgeKey()] = line.Badge
				}
				if l.HiddenBadges != nil {
					l.HiddenBadges(line)
				}
			}
		}
	}
	for _, row := range updates {
		line := &lines[row]
		if n := s.nodes[line.ID]; n != nil {
			if line.Badge == "" {
				delete(s.badges, n.badgeKey())
			} else {
				s.badges[n.badgeKey()] = line.Badge
				line.Key, line.Parent = key, p
			}
		}
	}
	return nil
}

// A backend ID survives a change between a name and a Ref. Without one,
// only the same session node can be matched.
type badgeKey struct {
	key, entry, name, parent string
	node                     int
}

func (n *Node) badgeKey() badgeKey {
	k := badgeKey{key: n.Key, entry: n.EntryID, name: n.Name, parent: backend.Parent(n.Path)}
	if n.EntryID == "" {
		k.node = n.ID
	}
	return k
}

// badge numbers entries A, B, ..., Z, AA, AB, ...
func badge(n int) string {
	var label string
	for n > 0 {
		n--
		label = string(rune('A'+n%26)) + label
		n /= 26
	}
	return label
}

// goodName: a name a line can hold (UTF-8, no newline).
func goodName(name string) bool {
	return utf8.ValidString(name) && !strings.ContainsAny(name, "\n\r\x00")
}

// line is the line of the entry e of the directory p (of the backend key)
// at depth, as v shows it (no mark, not open; a nest as a directory, the
// text a label when the backend's are); ok false when v does not
// show it: a dot file hidden, or a name a line cannot hold. Called with
// s.mu held.
func (s *Session) line(v *View, key, p string, depth int, e backend.Entry) (Line, bool) {
	if !goodName(e.Name) || !v.ShowHidden && e.Hidden {
		return Line{}, false
	}
	n := s.lineNode(key, p, e)
	_, nests := s.nestSpec(n)
	labeled := s.backends[key].Info().Labeled
	text := LineText(depth, n.ID, e.Name, n.isDir() || nests)
	if labeled {
		text = LabelText(depth, n.ID, e.Label)
	}
	l := Line{
		Text: text, ID: n.ID, Depth: depth, Label: e.Label, Labeled: labeled, Nest: nests,
		Name: e.Name, Type: e.Type.String(), LinkDir: e.LinkDir, Target: e.Target,
		Exec: e.Type == backend.File && e.Mode&0o111 != 0,
	}
	if nests {
		l.Type = "dir"
	}
	return l, true
}

// lineNode retains the identity of a distinguishable entry even when hidden.
func (s *Session) lineNode(key, p string, e backend.Entry) *Node {
	at := backend.Join(p, e.Elem())
	if old := s.lookup(key, at); old != nil && (old.EntryID != "" && old.EntryID != e.ID || old.IdentityPending && e.ID == "") {
		// Another entry at the path (the one read gone, another of its
		// name come): a node of its own. The lines of the old one, in
		// the buffers that still show them, stay of the entry they
		// showed (its ID), and a save of them is refused (sameEntry)
		// rather than done to this one.
		delete(s.byPath, pathKey(key, at))
	}
	n := s.node(key, at, e.Type, e.LinkDir)
	n.Label, n.Name, n.EntryID, n.Fixed = e.Label, e.Name, e.ID, e.Fixed
	n.IdentityPending = false
	return n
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
	lines, _, err := s.RenderWith(ctx, buf, st, ListOpts{})
	return lines, err
}

// RenderWith is Render, reading the directories as o says; kept: a
// listing kept was shown (to be read again).
func (s *Session) RenderWith(ctx context.Context, buf int, st State, o ListOpts) (lines []Line, kept bool, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, err := s.view(buf)
	if err != nil {
		return nil, false, err
	}
	v.set(st)
	root, ok := s.nodes[v.Root]
	if !ok {
		return nil, false, fmt.Errorf("%s is gone", v.Spec)
	}
	// Counted again for what is listed now (a directory closed since is
	// not). New maps, never nil: a listing of the buffer still under way
	// (it unlocks around the backend calls) writes its counts too.
	v.hiddenIn, v.badNames = map[int]int{}, map[int]int{}
	lines = []Line{}
	l := &listing{ListOpts: o, deadline: s.lateDeadline(), partDir: root.ID}
	if err := s.render(ctx, v, root, 0, &lines, l, s.aboveRoot(v)); err != nil {
		return nil, false, err
	}
	return lines, l.kept, nil
}

// Expand shows the directory id of buf at depth: the lines to insert
// under it, and under the directories in it that st has open (every one,
// deep). The entry must be of the buffer's tree (inView).
func (s *Session) Expand(ctx context.Context, buf, id, depth int, st State, deep bool) ([]Line, error) {
	lines, _, err := s.ExpandWith(ctx, buf, id, depth, st, deep, ListOpts{})
	return lines, err
}

// ExpandWith is Expand, reading the directories as o says; kept: a
// listing kept was shown.
func (s *Session) ExpandWith(ctx context.Context, buf, id, depth int, st State, deep bool, o ListOpts) (lines []Line, kept bool, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, err := s.view(buf)
	if err != nil {
		return nil, false, err
	}
	v.set(st)
	n, ok := s.nodes[id]
	if !ok || !s.inView(v, n) {
		return nil, false, fmt.Errorf("unknown entry %d", id)
	}
	_, nests := s.nestSpec(n)
	if !n.isDir() && !nests {
		return nil, false, fmt.Errorf("%s is not a directory", s.display(n.Key, n.Path))
	}
	in := n
	if nests {
		// The root it holds, opened now (the first time; in the
		// background, as the listing is).
		t, err := s.openNest(ctx, n, true)
		if err == nil && cycle(t, s.containers(v, n)) {
			err = fmt.Errorf("%s: %w", s.display(t.Key, t.Path), errCycle)
		}
		if err != nil {
			delete(v.Expanded, id)
			return nil, false, err
		}
		in = t
	}
	v.Expanded[id] = true
	lines = []Line{}
	l := &listing{ListOpts: o, deadline: s.lateDeadline(), deep: deep, partDir: in.ID}
	if err := s.render(ctx, v, in, depth, &lines, l, s.containers(v, n)); err != nil {
		delete(v.Expanded, id)
		return nil, false, err
	}
	v.hiddenIn[id] = v.hiddenIn[in.ID]
	v.badIn(id, in.ID)
	return lines, l.kept, nil
}

// badIn: the count of the names not shown of the root nested in (listed
// last) given to the line id that holds it, and taken from in, so that
// badCount counts it once. Locked.
func (v *View) badIn(id, in int) {
	if id == in {
		return
	}
	v.badNames[id] = v.badNames[in]
	delete(v.badNames, in)
}

// aboveRoot: the root of v, for the cycles of the nests (render). Locked.
func (s *Session) aboveRoot(v *View) []*Node {
	var out []*Node
	if r, ok := s.nodes[v.Root]; ok {
		out = append(out, r)
	}
	return out
}

// holder is the entry that holds n, as the buffers show it: the host of
// the root n is (nested), else the directory of its path; nil for the
// root of a backend that is not nested. Locked.
func (s *Session) holder(n *Node) *Node {
	if h := s.hostOf(n.ID); h != nil {
		return h
	}
	if n.Path == "" {
		return nil
	}
	return s.lookup(n.Key, backend.Parent(n.Path))
}

// containers: the root of v and the directories that n is in below it, as
// the view shows them (a nested root in the entry that holds it), with n.
// Locked.
func (s *Session) containers(v *View, n *Node) []*Node {
	out := s.aboveRoot(v)
	seen := map[int]bool{}
	for c := n; c != nil && c.ID != v.Root && !seen[c.ID]; c = s.holder(c) {
		seen[c.ID] = true
		out = append(out, c)
	}
	return out
}

// inView: n is in the tree of the view v, as its buffer shows it: the
// root, or under it (in a directory, or in a root nested in an entry of
// it). An entry known to the session but of another buffer is not.
// Locked.
func (s *Session) inView(v *View, n *Node) bool {
	for seen := map[int]bool{}; n != nil && !seen[n.ID]; n = s.holder(n) {
		if n.ID == v.Root {
			return true
		}
		seen[n.ID] = true
	}
	return false
}

// HiddenIn is how many entries of the directory id, as buf listed it
// last, are not shown: dot files (hidden), and those of names a line or
// a path cannot hold (bad, as badNames).
func (s *Session) HiddenIn(buf, id int) (hidden, bad int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, err := s.view(buf)
	if err != nil {
		return 0, 0
	}
	return v.hiddenIn[id], v.badNames[id]
}

// EntryInfo is what the editor needs to open an entry.
type EntryInfo struct {
	IdentityPending bool   `json:"identity_pending,omitempty"`
	EntryID         string `json:"entry_id,omitempty"`
	ID              int    `json:"id"`
	Spec            string `json:"spec"` // spec of the entry (for a sub root)
	// Domain, Key and Path are the parts of Spec: "domain:" + Key + Path.
	Domain    string `json:"domain"`
	Key       string `json:"key"`
	Path      string `json:"path"`
	LocalPath string `json:"local_path,omitempty"`
	Dir       bool   `json:"dir"`
	Type      string `json:"type"` // "file", "dir", "symlink", "other"
	Name      string `json:"name"`
	// Label is the whole label, in a labeled backend (Info.Labeled).
	Label string `json:"label,omitempty"`
	// Enter: the spec the entry opens, entered, in place of itself
	// (backend.Neighbor).
	Enter string `json:"enter,omitempty"`
	// Nest: the spec of the root the entry holds, shown under it
	// (backend.Nester). The entry is a directory; its Spec, opened, is
	// that root.
	Nest string `json:"nest,omitempty"`
}

// splitKey splits the key of a root ("domain:" + the backend's key).
func splitKey(key string) (domain, rest string) {
	domain, rest, _ = strings.Cut(key, ":")
	return domain, rest
}

// Entry describes the entry id.
func (s *Session) Entry(id int) (EntryInfo, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.entry(id)
}

// Entries describes the entries ids (one that is gone is left out).
func (s *Session) Entries(ids []int) []EntryInfo {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]EntryInfo, 0, len(ids))
	for _, id := range ids {
		if e, err := s.entry(id); err == nil {
			out = append(out, e)
		}
	}
	return out
}

func (s *Session) entry(id int) (EntryInfo, error) {
	n, ok := s.nodes[id]
	if !ok {
		return EntryInfo{}, fmt.Errorf("unknown entry %d", id)
	}
	domain, key := splitKey(n.Key)
	info := EntryInfo{
		ID: id, EntryID: n.EntryID, Spec: s.display(n.Key, n.Path), Domain: domain, Key: key, Path: n.Path,
		IdentityPending: n.IdentityPending,
		Dir:             n.isDir(), Type: n.Type.String(), Name: n.Name,
	}
	b := s.backends[n.Key]
	if b.Info().Labeled {
		info.Label = n.Label
	}
	if nb, ok := backend.As[backend.Neighbor](b); ok {
		if spec, ok := nb.Enter(n.Path); ok {
			info.Enter = spec
		}
	}
	if spec, ok := s.nestSpec(n); ok {
		info.Nest, info.Dir = spec, true
		if info.Type != "dir" {
			info.Type = "dir"
		}
	}
	if l, ok := backend.As[backend.Localizer](b); ok {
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
	n, ok := s.nodes[v.Root]
	if !ok {
		return nil, fmt.Errorf("%s is gone", v.Spec)
	}
	b := s.backends[v.Key]
	bi := b.Info()
	domain, key := splitKey(n.Key)
	spec := s.display(n.Key, n.Path)
	info := map[string]any{
		"spec":    spec,
		"domain":  domain,
		"key":     key,
		"path":    n.Path,
		"backend": bi.Name,
		// How many entries of the root are hidden ones not shown.
		"hidden_count": v.hiddenIn[v.Root],
		// How many entries of the root cannot be shown for their names.
		"bad_count": v.badNames[v.Root],
		// How many entries of the directories listed cannot be shown for
		// their names: not UTF-8, or given to two entries with no paths
		// of their own.
		"bad_names": v.badCount(),
		// The lines of a labeled view are edited only through an Editor.
		"read_only": !s.canWrite(v.Key) || (v.Labeled && !v.Edited),
		"labeled":   v.Labeled,
	}
	// The parent, and the name of the root in it, for the cursor there:
	// for a root nested in an entry (opened through it, or seen nested),
	// the parent of the entry.
	if spec, name, id, ok := s.parentOf(n); ok {
		info["parent"], info["parent_name"] = spec, name
		if id != 0 {
			// Its line there: the name alone does not tell two entries of
			// one name apart.
			info["parent_id"] = id
		}
	}
	if l, ok := backend.As[backend.Localizer](b); ok {
		if p, ok := l.LocalPath(n.Path); ok {
			info["local_path"] = p
		}
	}
	return info, nil
}

func isNotExist(err error) bool { return errors.Is(err, fs.ErrNotExist) }

// sameEntry checks that the entry at the path of n is the entry n was
// read as, by its ID (Node.EntryID; nothing is checked for a node without
// one): another entry there now (the one read gone, another of its name
// come) is not the line's to rename, move or delete, and is refused with
// an error wrapping ErrChanged. An entry not found is left to the step.
func (s *Session) sameEntry(ctx context.Context, n *Node) error {
	if n.EntryID == "" {
		return nil
	}
	b, ok := s.backends[n.Key]
	if !ok {
		return nil
	}
	e, err := b.Stat(ctx, n.Path)
	switch {
	case isNotExist(err):
		return nil
	case errors.Is(err, fs.ErrExist):
		return fmt.Errorf("%s: %w (its name is two entries' now: read the buffer again, :edit!)", s.display(n.Key, n.Path), ErrChanged)
	case err != nil:
		// Not known which entry is there: the step is not taken on a guess.
		return fmt.Errorf("%s: %w", s.display(n.Key, n.Path), err)
	case e.ID == "" || e.ID == n.EntryID:
		return nil
	}
	return fmt.Errorf("%s: %w (another entry has its path now: read the buffer again, :edit!)", s.display(n.Key, n.Path), ErrChanged)
}

// ErrChanged: the entry at the path of a buffer is not the one the buffer
// read (Write).
var ErrChanged = errors.New("the entry is not the one read: it was renamed, moved or deleted since, or its path is another entry's now")

// File is the content of a file of a backend without a local path, and
// whether it can be written back. Data is the bytes as they are (in JSON,
// base64: the editor decodes them as it decodes a file, by
// 'fileencodings').
type File struct {
	Parent string `json:"parent,omitempty"`
	// Display only, when a completed listing distinguished this entry.
	NodeID      int    `json:"node_id,omitempty"` // session identity when the backend has no ID
	DisplayName string `json:"display_name,omitempty"`
	Badge       string `json:"badge,omitempty"`
	Data        []byte `json:"data"`
	ReadOnly    bool   `json:"read_only"`
	// Path is the path of the file in its backend ("sub/main.go"), for
	// its filetype: ending with its name, not its Ref
	// (backend.Entry.Ref).
	Path string `json:"path"`
	// ID is the ID of the entry (backend.Entry.ID), for Write: omitted
	// when the backend gives none.
	ID string `json:"id,omitempty"`
	// Key is the key of the backend of the entry (Written.Key).
	Key string `json:"key"`
}

// Read reads the file of spec (an entry of a backend without a local path).
func (s *Session) Read(ctx context.Context, spec string) (File, error) {
	return s.ReadEntry(ctx, spec, "", "")
}

// ReadEntry is guarded only for a row with a stable identity. Do not
// unwrap a backend to obtain an operation its wrapper didn't expose.
func (s *Session) ReadEntry(ctx context.Context, spec, key, id string) (File, error) {
	r, err := s.openRoot(ctx, spec)
	if err != nil {
		return File{}, err
	}
	var rc io.ReadCloser
	var e backend.Entry
	guarded := key != "" || id != ""
	if guarded {
		b, ok := r.B.(backend.IDOpener)
		if r.Key != key || id == "" || !ok {
			return File{}, fmt.Errorf("%s: cannot verify entry: %w", spec, ErrChanged)
		}
		rc, e, err = b.OpenID(ctx, r.Dir, id)
		if err != nil {
			return File{}, fmt.Errorf("%s: %w: %w", spec, ErrChanged, err)
		}
	} else {
		rc, err = r.B.Open(ctx, r.Dir)
	}
	if err != nil {
		return File{}, err
	}
	defer rc.Close()
	if guarded && e.ID != id {
		return File{}, ErrChanged
	}
	data, err := io.ReadAll(rc)
	if err != nil {
		return File{}, err
	}
	f := File{Data: data, Path: r.Dir, Key: r.Key}
	_, writable := backend.Writable(r.B)
	if !guarded {
		e, err = r.B.Stat(ctx, r.Dir)
	}
	if err == nil {
		f.ReadOnly = !writable || e.ReadOnly
		f.ID = e.ID
		if e.Name != "" {
			// Of its name, not of its Ref (backend.Entry.Ref).
			f.Path = backend.Join(backend.Parent(r.Dir), e.Name)
			s.mu.Lock()
			if e.ID == "" {
				if n := s.lookup(r.Key, r.Dir); n != nil && n.EntryID == "" && n.Name == e.Name {
					f.NodeID = n.ID
				}
			}
			if b := s.badges[badgeKey{key: r.Key, entry: e.ID, name: e.Name, node: f.NodeID, parent: backend.Parent(r.Dir)}]; b != "" {
				f.DisplayName, f.Badge, f.Parent = e.Name, b, backend.Parent(r.Dir)
			}
			s.mu.Unlock()
		}
	} else {
		f.ReadOnly = !writable
	}
	return f, nil
}

// WriteOpts are what Write checks.
type WriteOpts struct {
	// ExpectedKey requires an exact update of ID, only for a selected row.
	ExpectedKey string
	// ID, when not "", is the ID of the entry the buffer read (File.ID):
	// the file is written only over that entry.
	ID string
	// Name is the name of the entry read (the last element of File.Path):
	// the last element of spec is that name, not a Ref (name@ID), when
	// the two are one.
	Name string
	// Anew (:write!): the entry read gone from spec (deleted, or moved
	// away, and nothing there now), a file is made there anew, when spec
	// ends with its Name: a Ref would be made as a name.
	Anew bool
}

// Written is the entry Write wrote: its ID (backend.Entry.ID; "" for
// none), the key of its backend (that of Op.SrcKey, for a buffer to
// tell its entry from an entry of another backend with the ID), and its
// name.
type Written struct {
	ID   string `json:"id,omitempty"`
	Key  string `json:"key"`
	Name string `json:"name"`
}

// Write writes data to the file of spec, replacing it. With o.ID, the
// file is written only over the entry the buffer read, the backend asked
// now (backend.Fresh): another entry at spec (the entry read renamed or
// moved away and another of its name there), its name now of two
// entries, or none (the entry read gone) is refused with an error
// wrapping ErrChanged, which says what the user can do, as the editor
// refuses to write over a file changed since it was read. For none,
// o.Anew makes the file anew where spec ends with the entry's name.
func (s *Session) Write(ctx context.Context, spec string, data []byte, o WriteOpts) (Written, error) {
	r, err := s.openRoot(ctx, spec)
	if err != nil {
		return Written{}, err
	}
	w, ok := backend.Writable(r.B)
	if !ok {
		return Written{}, fmt.Errorf("%s: %w", spec, backend.ErrReadOnly)
	}
	if o.ExpectedKey != "" {
		b, ok := r.B.(backend.IDUpdater)
		if !ok || o.ExpectedKey != r.Key || o.ID == "" {
			return Written{}, ErrChanged
		}
		e, err := r.B.Stat(backend.Fresh(ctx), r.Dir)
		if err != nil || e.ID != o.ID {
			return Written{}, ErrChanged
		}
		if e.ReadOnly {
			return Written{}, backend.ErrReadOnly
		}
		e, err = b.UpdateID(ctx, r.Dir, o.ID, bytes.NewReader(data), backend.PutHint{Size: int64(len(data)), Overwrite: true})
		s.mu.Lock()
		s.listed = map[string][]backend.Entry{}
		s.mu.Unlock()
		if err != nil {
			return Written{}, fmt.Errorf("%s: %w: %w", spec, ErrChanged, err)
		}
		if e.ID != o.ID {
			return Written{}, ErrChanged
		}
		return Written{ID: e.ID, Key: r.Key, Name: e.Name}, nil
	}
	sctx := ctx
	if o.ID != "" {
		// The entry there now, not as a listing kept has it (one read a
		// moment ago may be gone, another of its name there). The Put
		// after it uses the listing this Stat keeps.
		sctx = backend.Fresh(ctx)
	}
	named := o.Name != "" && backend.Base(r.Dir) == o.Name // not by a Ref
	over := true
	e, err := r.B.Stat(sctx, r.Dir)
	switch {
	case err == nil && e.ReadOnly:
		return Written{}, fmt.Errorf("%s: %w", spec, backend.ErrReadOnly)
	case o.ID == "":
	case err != nil && !isNotExist(err) && !errors.Is(err, fs.ErrExist):
		// Not known which entry is there: nothing is written on a guess.
		return Written{}, fmt.Errorf("%s: %w", spec, err)
	case err == nil && e.ID != "" && e.ID != o.ID:
		return Written{}, fmt.Errorf("%s: %w (another entry is there now: :edit! reads it; :saveas {name} writes this one elsewhere)", spec, ErrChanged)
	case errors.Is(err, fs.ErrExist):
		return Written{}, fmt.Errorf("%s: %w (its name is two entries' now: open the one meant from the filer, by its line; :saveas {name} writes this one elsewhere)", spec, ErrChanged)
	case isNotExist(err) && named && o.Anew:
		over = false // made anew, over nothing come meanwhile
	case isNotExist(err) && named:
		return Written{}, fmt.Errorf("%s: %w (it is gone: :write! writes it anew; :saveas {name} writes it elsewhere)", spec, ErrChanged)
	case isNotExist(err):
		return Written{}, fmt.Errorf("%s: %w (it is gone, and the path it was read by, its Ref, names it alone: :saveas {name} writes it elsewhere)", spec, ErrChanged)
	}
	e, err = w.Put(ctx, r.Dir, bytes.NewReader(data), backend.PutHint{Size: int64(len(data)), Overwrite: over})
	s.mu.Lock()
	s.listed = map[string][]backend.Entry{}
	s.mu.Unlock()
	if err != nil {
		return Written{}, err
	}
	if e.ID == "" && o.ID != "" || e.Name == "" {
		// (A Put that does not tell it: the ID the next write is checked
		// with, which an update may have changed.)
		if e2, err := r.B.Stat(ctx, r.Dir); err == nil {
			e = e2
		}
	}
	out := Written{ID: e.ID, Key: r.Key, Name: e.Name}
	if out.Name == "" {
		out.Name = backend.Base(r.Dir)
	}
	return out, nil
}

// pathless: the entries of es (by index) that a path does not name alone:
// of a name that two entries or more have, not each with a Ref
// (backend.Entry.Ref), and of an element of the path that another entry
// has too.
func pathless(es []backend.Entry) map[int]bool {
	elems := make(map[string]int, len(es))
	for _, e := range es {
		elems[e.Elem()]++
	}
	twice := repeated(es)
	var out map[int]bool
	for i, e := range es {
		if elems[e.Elem()] > 1 || twice[e.Name] && e.Ref == "" {
			if out == nil {
				out = map[int]bool{}
			}
			out[i] = true
		}
	}
	// A name of which one entry is left out is left out whole: the others
	// would be edited as if theirs were the only one.
	for i, e := range es {
		if out[i] {
			for j, f := range es {
				if f.Name == e.Name {
					out[j] = true
				}
			}
		}
	}
	return out
}

// repeated: the names that two entries or more of es have.
func repeated(es []backend.Entry) map[string]bool {
	seen := make(map[string]bool, len(es))
	var twice map[string]bool
	for _, e := range es {
		if seen[e.Name] {
			if twice == nil {
				twice = map[string]bool{}
			}
			twice[e.Name] = true
		}
		seen[e.Name] = true
	}
	return twice
}

// badCount: how many entries of the directories listed last are not shown
// for their names.
func (v *View) badCount() int {
	n := 0
	for _, c := range v.badNames {
		n += c
	}
	return n
}
