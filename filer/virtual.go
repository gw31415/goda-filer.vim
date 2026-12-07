package filer

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/gw31415/goda-filer.vim/backend"
	"github.com/gw31415/goda-filer.vim/plugins"
)

// The edits not saved yet are one tree for every buffer (the virtual tree,
// s.vt), so that an edit in one buffer shows at once in every buffer that
// shows the same entries. Each buffer sends its edits as it makes them
// (Sync); the others are rendered again from the tree. Saving (PlanAll)
// writes the tree out as the lines of the buffers and plans them against
// the disk as before.
//
// A vnode is an entry of the tree. One with the ID of a disk node is that
// entry itself (Origin == ID); a copy has an ID of its own and the disk
// node it copies as its Origin; a new entry has none (Origin 0). The IDs
// on the lines of the buffers are those of the vnodes.

type vnode struct {
	ID     int
	Origin int // the disk node it is or copies; 0: new
	// Parent is the vnode it is in; 0 for one at its place on the disk
	// under no vnode yet (the root of a view).
	Parent  int
	Name    string
	Dir     bool
	Kids    []int // nil: not read yet
	Deleted bool
	// Implicit: a directory made for a name with "/" in it; it goes when
	// nothing is left in it.
	Implicit bool
}

func (x *vnode) ident() bool { return x.Origin != 0 && x.ID == x.Origin }

type diskEntry struct {
	e    backend.Entry
	mark plugins.Mark
}

func (s *Session) resetVT() {
	for b, v := range s.views {
		if v.Closed {
			delete(s.views, b)
		}
	}
	s.vt = map[int]*vnode{}
	s.diskKids = map[int][]int{}
	s.entries = map[int]diskEntry{}
}

// identNode is the vnode of the disk node id, made (at its place) if there
// is none.
func (s *Session) identNode(id int) *vnode {
	if x := s.vt[id]; x != nil {
		return x
	}
	n := s.nodes[id]
	if n == nil {
		return nil
	}
	x := &vnode{ID: id, Origin: id, Name: backend.Base(n.Path), Dir: n.isDir()}
	s.vt[id] = x
	return x
}

func removeID(ids []int, id int) []int {
	out := ids[:0]
	for _, k := range ids {
		if k != id {
			out = append(out, k)
		}
	}
	return out
}

func (s *Session) undelete(x *vnode) {
	x.Deleted = false
	if p := s.vt[x.Parent]; p != nil && x.Parent != 0 && p.Kids != nil {
		p.Kids = append(removeID(p.Kids, x.ID), x.ID)
	}
}

func (s *Session) attach(x *vnode, parent int) {
	if p := s.vt[x.Parent]; p != nil && x.Parent != 0 {
		p.Kids = removeID(p.Kids, x.ID)
	}
	x.Parent = parent
	if p := s.vt[parent]; p != nil {
		p.Kids = append(removeID(p.Kids, x.ID), x.ID)
	}
}

// vloc is where x is in the tree: its key and path, and whether it is
// there (not deleted, nor in something deleted).
func (s *Session) vloc(x *vnode) (key, p string, live bool) {
	if x.Parent != 0 {
		par := s.vt[x.Parent]
		if par == nil {
			return "", "", false
		}
		k, pp, l := s.vloc(par)
		return k, backend.Join(pp, x.Name), l && !x.Deleted
	}
	n := s.nodes[x.Origin]
	if n == nil {
		return "", "", false
	}
	// Under the nearest directory above it that is in the tree (which has
	// not read what is in it, else x would be in it).
	for q := n.Path; q != ""; {
		q = backend.Parent(q)
		if m := s.lookup(n.Key, q); m != nil {
			if a := s.vt[m.ID]; a != nil && a != x {
				k, ap, l := s.vloc(a)
				rel := n.Path
				if q != "" {
					rel = n.Path[len(q)+1:]
				}
				return k, backend.Join(ap, rel), l && !x.Deleted
			}
		}
	}
	return n.Key, n.Path, !x.Deleted
}

func (s *Session) vlive(x *vnode) bool {
	_, _, l := s.vloc(x)
	return l
}

// vmoved: x is a disk entry away from its place (moved or renamed).
func (s *Session) vmoved(x *vnode) bool {
	if !x.ident() || x.Parent == 0 {
		return false
	}
	n := s.nodes[x.ID]
	return n == nil || x.Parent != s.parentID(n) || x.Name != backend.Base(n.Path)
}

// state is how saving changes x: "new", "copy", "moved" or "".
func (s *Session) state(x *vnode) string {
	switch {
	case x.Origin == 0:
		return "new"
	case !x.ident():
		return "copy"
	case s.vmoved(x):
		return "moved"
	}
	return ""
}

// dirty: the tree is not the disk.
func (s *Session) dirty() bool {
	for _, x := range s.vt {
		if x.ident() {
			if x.Deleted || (s.vmoved(x) && s.vlive(x)) {
				return true
			}
		} else if s.vlive(x) {
			return true
		}
	}
	return false
}

// list lists dir of b with the marks. Called with s.mu held; it unlocks
// around the backend calls.
func (s *Session) list(ctx context.Context, b backend.Backend, dir string) ([]backend.Entry, map[string]plugins.Mark, error) {
	s.mu.Unlock()
	defer s.mu.Lock()
	es, err := b.List(ctx, dir)
	if err != nil {
		return nil, nil, err
	}
	return es, s.marks(ctx, b, dir, es), nil
}

// materialize reads what is in the directory x (from the disk entry it is
// or copies). Called with s.mu held; it unlocks around the backend calls.
func (s *Session) materialize(ctx context.Context, x *vnode) error {
	if x.Kids != nil {
		return nil
	}
	if x.Origin == 0 {
		x.Kids = []int{}
		return nil
	}
	n := s.nodes[x.Origin]
	if n == nil {
		return fmt.Errorf("unknown entry %d", x.Origin)
	}
	b := s.backends[n.Key]
	key, p, origin := n.Key, n.Path, n.ID
	es, marks, err := s.list(ctx, b, p)
	if err != nil {
		return err
	}
	if x.Kids != nil || s.vt[x.ID] != x {
		return nil // read meanwhile, or the tree was dropped
	}
	var kids []int
	for _, e := range es {
		c := s.node(key, backend.Join(p, e.Name), e.Type, e.LinkDir)
		s.entries[c.ID] = diskEntry{e: e, mark: marks[e.Name]}
		kids = append(kids, c.ID)
	}
	s.diskKids[origin] = kids
	x.Kids = []int{}
	for _, cid := range kids {
		c := s.nodes[cid]
		if x.ident() {
			k := s.vt[cid]
			if k == nil {
				k = s.identNode(cid)
			} else if k.Parent != 0 {
				continue // moved elsewhere
			}
			k.Parent = x.ID
			if !k.Deleted {
				x.Kids = append(x.Kids, k.ID)
			}
			continue
		}
		k := &vnode{ID: s.nextID, Origin: cid, Parent: x.ID, Name: backend.Base(c.Path), Dir: c.isDir()}
		s.nextID++
		s.vt[k.ID] = k
		x.Kids = append(x.Kids, k.ID)
	}
	return nil
}

// liveKids are the kids of x that are there, sorted as shown.
func (s *Session) liveKids(x *vnode) []*vnode {
	var out []*vnode
	for _, id := range x.Kids {
		if k := s.vt[id]; k != nil && !k.Deleted && k.Parent == x.ID {
			out = append(out, k)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Dir != out[j].Dir {
			return out[i].Dir
		}
		a, b := strings.ToLower(out[i].Name), strings.ToLower(out[j].Name)
		if a != b {
			return a < b
		}
		return out[i].Name < out[j].Name
	})
	return out
}

// vline is the line of x at depth.
func (s *Session) vline(x *vnode, depth int) Line {
	l := Line{Text: LineText(depth, x.ID, x.Name, x.Dir), ID: x.ID, Depth: depth, Name: x.Name, State: s.state(x)}
	l.Type = "file"
	if x.Dir {
		l.Type = "dir"
	}
	if de, ok := s.entries[x.Origin]; ok && x.Origin != 0 {
		e := de.e
		l.Type = e.Type.String()
		if e.Type == backend.Symlink {
			l.Type = "link"
		}
		l.LinkDir, l.Target = e.LinkDir, e.Target
		l.Exec = e.Type == backend.File && e.Mode&0o111 != 0
		if l.State == "" {
			l.Mark = de.mark
		}
	} else if n := s.nodes[x.Origin]; n != nil && x.Origin != 0 {
		l.Type = n.Type.String()
		l.LinkDir = n.LinkDir
	}
	return l
}

// vrender lists the kids of dir at depth, and the open directories in
// them. Called with s.mu held; it unlocks around the backend calls.
func (s *Session) vrender(ctx context.Context, v *View, dir *vnode, depth int, out *[]Line) error {
	if err := s.materialize(ctx, dir); err != nil {
		return err
	}
	for _, k := range s.liveKids(dir) {
		if !v.ShowHidden && strings.HasPrefix(k.Name, ".") {
			continue
		}
		l := s.vline(k, depth)
		open := k.Dir && v.Expanded[k.ID]
		l.Expanded = open
		*out = append(*out, l)
		if open {
			if err := s.vrender(ctx, v, k, depth+1, out); err != nil {
				// A directory that cannot be read is shown closed.
				delete(v.Expanded, k.ID)
				(*out)[len(*out)-1].Expanded = false
			}
		}
	}
	return nil
}

// rootOf is the vnode of the root of v.
func (s *Session) rootOf(v *View) (*vnode, error) {
	x := s.identNode(v.Root)
	if x == nil || !s.vlive(x) {
		return nil, fmt.Errorf("%s is gone", v.Spec)
	}
	return x, nil
}

func (s *Session) renderView(ctx context.Context, v *View) ([]Line, error) {
	root, err := s.rootOf(v)
	if err != nil {
		return nil, err
	}
	lines := []Line{}
	if err := s.vrender(ctx, v, root, 0, &lines); err != nil {
		return nil, err
	}
	return lines, nil
}

// Reset drops the edits not saved.
func (s *Session) Reset() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.resetVT()
}

// BufState is how another buffer is shown, to render it again.
type BufState struct {
	Buf   int   `json:"buf"`
	State State `json:"state"`
}

// SyncResult is what Sync made of the lines of a buffer.
type SyncResult struct {
	// IDs: the ID of each line (0 for a blank one), for the buffer to take.
	IDs []int `json:"ids"`
	// Lines: the line of each ID on the lines.
	Lines []Line `json:"lines"`
	// Views: the other buffers, rendered again.
	Views []ViewLines `json:"views"`
	Dirty bool        `json:"dirty"`
	// Error: the lines cannot be read now (they are kept as they are).
	Error string `json:"error,omitempty"`
}

// ViewLines are the lines of a buffer.
type ViewLines struct {
	Buf   int    `json:"buf"`
	Lines []Line `json:"lines"`
}

// Sync takes the lines of buf (that showed the IDs visible) into the tree,
// and renders the buffers of others again.
func (s *Session) Sync(ctx context.Context, buf int, lines []string, visible []int, others []BufState) (*SyncResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, err := s.view(buf)
	if err != nil {
		return nil, err
	}
	res := &SyncResult{IDs: []int{}, Lines: []Line{}, Views: []ViewLines{}}
	if err := s.syncLines(ctx, v, lines, visible, res); err != nil {
		res.Error = err.Error()
	}
	for _, o := range others {
		ov, err := s.view(o.Buf)
		if err != nil {
			continue
		}
		ov.set(o.State)
		ls, err := s.renderView(ctx, ov)
		if err != nil {
			continue
		}
		res.Views = append(res.Views, ViewLines{Buf: o.Buf, Lines: ls})
	}
	res.Dirty = s.dirty()
	return res, nil
}

func (s *Session) syncLines(ctx context.Context, v *View, lines []string, visible []int, res *SyncResult) error {
	if _, err := s.rootOf(v); err != nil {
		return err
	}
	// The entries the buffer showed, in the tree (it reads the disk again
	// when it has no edits).
	for _, id := range visible {
		if s.vt[id] == nil {
			s.identNode(id)
		}
	}
	// IDs the tree does not know (of edits it dropped): the lines are new.
	lines = append([]string(nil), lines...)
	revived := map[int]bool{}
	for i, t := range lines {
		indent, id, name, dir := parseLine(t)
		if id == 0 {
			continue
		}
		x := s.vt[id]
		if x == nil {
			if s.nodes[id] == nil {
				suffix := ""
				if dir {
					suffix = "/"
				}
				lines[i] = strings.Repeat(" ", indent) + name + suffix
				continue
			}
			x = s.identNode(id)
		}
		if !s.vlive(x) {
			revived[id] = true
		}
	}
	// A line back from a delete (an undo, a put): the entry again.
	for id := range revived {
		x := s.vt[id]
		if x.Deleted {
			s.undelete(x)
		}
	}

	// The lines against the tree: the tree as the nodes, for analyze.
	retype := map[int]*Node{}
	tmp, byPath := map[int]*Node{}, map[string]int{}
	for id, x := range s.vt {
		key, p, live := s.vloc(x)
		if key == "" {
			continue
		}
		n := &Node{ID: id, Key: key, Path: p, Type: backend.File}
		if x.Dir {
			n.Type = backend.Dir
		}
		if de, ok := s.entries[x.Origin]; ok && x.Origin != 0 && de.e.LinkDir {
			n.Type, n.LinkDir = de.e.Type, true
		}
		tmp[id] = n
		if live {
			byPath[pathKey(key, p)] = id
		} else if x.Deleted && x.ident() {
			if par := s.vt[x.Parent]; par != nil && x.Parent != 0 && s.vlive(par) {
				retype[id] = n
			}
		}
	}
	nodes, paths := s.nodes, s.byPath
	s.nodes, s.byPath = tmp, byPath
	a, err := s.analyze([]Edit{{Buf: v.Buf, Lines: lines, Visible: visible}}, revived, retype)
	s.nodes, s.byPath = nodes, paths
	if err != nil {
		return err
	}
	ids, err := s.vapply(ctx, v, a)
	if err != nil {
		return err
	}
	res.IDs = make([]int, len(lines))
	for _, pl := range a.lines {
		id := ids[pl]
		res.IDs[pl.lnum-1] = id
		if x := s.vt[id]; x != nil {
			res.Lines = append(res.Lines, s.vline(x, 0))
		}
	}
	return nil
}

// vapply changes the tree as the lines of a say. It returns the vnode of
// each line. On an error the tree is as it was.
func (s *Session) vapply(ctx context.Context, v *View, a *analysis) (map[*pline]int, error) {
	saved := map[int]vnode{}
	for id, x := range s.vt {
		c := *x
		c.Kids = append([]int(nil), x.Kids...)
		if x.Kids == nil {
			c.Kids = nil
		}
		saved[id] = c
	}
	nextID := s.nextID
	ids, err := s.vapply1(ctx, v, a)
	if err != nil {
		s.vt = map[int]*vnode{}
		for id, c := range saved {
			c := c
			s.vt[id] = &c
		}
		s.nextID = nextID
		return nil, err
	}
	return ids, nil
}

// Called with s.mu held; it unlocks to read a directory.
func (s *Session) vapply1(ctx context.Context, v *View, a *analysis) (map[*pline]int, error) {
	// Deleted: every entry of the base that is on no line.
	for id := range a.gone {
		if x := s.vt[id]; x != nil {
			x.Deleted = true
			if p := s.vt[x.Parent]; p != nil && x.Parent != 0 {
				p.Kids = removeID(p.Kids, id)
			}
		}
	}
	ids := map[*pline]int{}
	copies := map[*pline]map[int]int{} // a copy line -> source vnode -> its copy
	claimed := map[*pline]map[int]bool{}
	parentOf := func(pl *pline) (*vnode, error) {
		id := v.Root
		if pl.parent != nil {
			id = ids[pl.parent]
		}
		p := s.vt[id]
		if p == nil || !p.Dir {
			return nil, fmt.Errorf("line %d: no directory to be in", pl.lnum)
		}
		return p, s.materialize(ctx, p)
	}
	for _, pl := range a.lines {
		parent, err := parentOf(pl)
		if err != nil {
			return nil, err
		}
		switch pl.kind {
		case kNew:
			dir, name, err := s.dirsFor(ctx, parent, pl.name)
			if err != nil {
				return nil, err
			}
			x := &vnode{ID: s.nextID, Parent: dir.ID, Name: name, Dir: pl.dir}
			if pl.dir {
				x.Kids = []int{}
			}
			s.nextID++
			s.vt[x.ID] = x
			dir.Kids = append(dir.Kids, x.ID)
			ids[pl] = x.ID
		case kStay:
			x := s.vt[pl.id]
			if x == nil {
				return nil, fmt.Errorf("line %d: unknown entry /%d", pl.lnum, pl.id)
			}
			if x.Deleted {
				s.undelete(x)
			}
			ids[pl] = x.ID
		case kMove:
			x := s.vt[pl.id]
			if x == nil {
				return nil, fmt.Errorf("line %d: unknown entry /%d", pl.lnum, pl.id)
			}
			x.Deleted = false
			dir, name, err := s.dirsFor(ctx, parent, pl.name)
			if err != nil {
				return nil, err
			}
			x.Name = name
			s.attach(x, dir.ID)
			ids[pl] = x.ID
		case kCopy:
			src := s.vt[pl.id]
			if src == nil {
				return nil, fmt.Errorf("line %d: unknown entry /%d", pl.lnum, pl.id)
			}
			dir, name, err := s.dirsFor(ctx, parent, pl.name)
			if err != nil {
				return nil, err
			}
			if hasChild(a.lines, pl) {
				// Its lines are what of it is copied.
				if err := s.materialize(ctx, src); err != nil {
					return nil, err
				}
			}
			m := map[int]int{}
			x := s.vcopy(src, dir, name, m)
			copies[pl] = m
			ids[pl] = x.ID
		case kCarriedCopy:
			// Under a copy line: the copy of the entry in that copy.
			id := 0
			for q := pl.parent; q != nil; q = q.parent {
				if m, ok := copies[q]; ok {
					id = m[pl.id]
					if id != 0 {
						if claimed[q] == nil {
							claimed[q] = map[int]bool{}
						}
						claimed[q][id] = true
					}
					break
				}
			}
			x := s.vt[id]
			if x == nil || x.Parent != parent.ID {
				src := s.vt[pl.id]
				if src == nil {
					return nil, fmt.Errorf("line %d: unknown entry /%d", pl.lnum, pl.id)
				}
				dir, name, err := s.dirsFor(ctx, parent, pl.name)
				if err != nil {
					return nil, err
				}
				x = s.vcopy(src, dir, name, map[int]int{})
			} else {
				x.Name = pl.name
			}
			ids[pl] = x.ID
		}
	}
	// A copy line with lines of what is in it: what has no line is not
	// copied.
	for pl, cl := range claimed {
		for _, c := range s.vt[ids[pl]].subtree(s) {
			if c.Parent != 0 && !cl[c.ID] && c.ID != ids[pl] && s.vt[c.Parent] != nil && claimedTree(s, c, cl, ids[pl]) {
				c.Deleted = true
				s.vt[c.Parent].Kids = removeID(s.vt[c.Parent].Kids, c.ID)
			}
		}
	}
	s.prune()
	return ids, nil
}

// claimedTree: c is under a directory with lines under it (the copy root,
// or a claimed directory that has a claimed kid).
func claimedTree(s *Session, c *vnode, cl map[int]bool, root int) bool {
	p := c.Parent
	if p == root {
		return true
	}
	if !cl[p] {
		return false
	}
	for _, k := range s.vt[p].Kids {
		if cl[k] {
			return true
		}
	}
	return false
}

// subtree is x and what is in it, read so far.
func (x *vnode) subtree(s *Session) []*vnode {
	out := []*vnode{x}
	for _, id := range x.Kids {
		if k := s.vt[id]; k != nil && k.Parent == x.ID {
			out = append(out, k.subtree(s)...)
		}
	}
	return out
}

// dirsFor: a name with "/" in it ("a/b/c") is c in the directories a and b
// in parent (made when not there). It returns the directory and the last
// name.
func (s *Session) dirsFor(ctx context.Context, parent *vnode, name string) (*vnode, string, error) {
	parts := strings.Split(name, "/")
	for _, part := range parts[:len(parts)-1] {
		if err := s.materialize(ctx, parent); err != nil {
			return nil, "", err
		}
		var next *vnode
		for _, k := range s.liveKids(parent) {
			if k.Name == part && k.Dir {
				next = k
				break
			}
		}
		if next == nil {
			next = &vnode{ID: s.nextID, Parent: parent.ID, Name: part, Dir: true, Kids: []int{}, Implicit: true}
			s.nextID++
			s.vt[next.ID] = next
			parent.Kids = append(parent.Kids, next.ID)
		}
		parent = next
	}
	return parent, parts[len(parts)-1], s.materialize(ctx, parent)
}

// vcopy copies src into dir as name: what is in it is copied when read,
// else read from the disk when needed (from the same Origin). m maps each
// vnode copied to its copy.
func (s *Session) vcopy(src, dir *vnode, name string, m map[int]int) *vnode {
	x := &vnode{ID: s.nextID, Origin: src.Origin, Parent: dir.ID, Name: name, Dir: src.Dir}
	s.nextID++
	s.vt[x.ID] = x
	dir.Kids = append(dir.Kids, x.ID)
	m[src.ID] = x.ID
	if src.Kids != nil || src.Origin == 0 {
		if src.Dir {
			x.Kids = []int{}
		}
		for _, k := range s.liveKids(src) {
			s.vcopy(k, x, k.Name, m)
		}
	}
	return x
}

// prune drops the directories made for a name with "/" that have nothing
// in them.
func (s *Session) prune() {
	for {
		changed := false
		for _, x := range s.vt {
			if x.Implicit && !x.Deleted && len(s.liveKids(x)) == 0 {
				x.Deleted = true
				if p := s.vt[x.Parent]; p != nil {
					p.Kids = removeID(p.Kids, x.ID)
				}
				changed = true
			}
		}
		if !changed {
			return
		}
	}
}

// PlanAll plans the tree against the disk: the root of each buffer (not in
// that of another) written out as its lines.
func (s *Session) PlanAll(ctx context.Context) (*Plan, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var bufs []int
	for b := range s.views {
		bufs = append(bufs, b)
	}
	sort.Ints(bufs)
	roots := map[int]bool{}
	for _, b := range bufs {
		if x := s.vt[s.views[b].Root]; x != nil {
			roots[x.ID] = true
		}
	}
	var edits []Edit
	seen := map[int]bool{}
	for _, b := range bufs {
		v := s.views[b]
		x := s.vt[v.Root]
		if x == nil || seen[x.ID] || !s.vlive(x) || s.under(x, roots) {
			continue
		}
		seen[x.ID] = true
		e := Edit{Buf: b, Lines: []string{}, Visible: []int{}}
		s.writeOut(x, 0, &e)
		edits = append(edits, e)
	}
	return s.plan(edits)
}

// under: an ancestor of x in the tree is in roots.
func (s *Session) under(x *vnode, roots map[int]bool) bool {
	for {
		var p *vnode
		if x.Parent != 0 {
			p = s.vt[x.Parent]
		} else if n := s.nodes[x.Origin]; n != nil {
			for q := n.Path; q != "" && p == nil; {
				q = backend.Parent(q)
				if m := s.lookup(n.Key, q); m != nil {
					p = s.vt[m.ID]
				}
			}
		}
		if p == nil {
			return false
		}
		if roots[p.ID] {
			return true
		}
		x = p
	}
}

// writeOut writes the kids of dir (read) as lines against the disk: the
// disk entry itself with its ID, a copy with that of what it copies (and
// nothing in it, as all of it is copied, unless what is in it was
// changed), a new entry with none. Visible: what the disk has in the disk
// entries read.
func (s *Session) writeOut(dir *vnode, depth int, e *Edit) {
	if dir.Kids == nil {
		return
	}
	kids := s.liveKids(dir)
	// An entry left as it is, at a name another takes (a dot file not
	// shown, made the name of another): left out, so that the plan has the
	// other take its place, which Apply refuses to do, as it never
	// replaces.
	names := map[string]int{}
	for _, k := range kids {
		names[k.Name]++
	}
	skip := map[int]bool{}
	for _, k := range kids {
		if names[k.Name] > 1 && k.ident() && !s.vmoved(k) && s.clean(k) {
			skip[k.ID] = true
		}
	}
	if dir.ident() {
		for _, id := range s.diskKids[dir.ID] {
			if !skip[id] {
				e.Visible = append(e.Visible, id)
			}
		}
	}
	for _, k := range kids {
		if skip[k.ID] {
			continue
		}
		name := k.Name
		if k.Dir {
			name += "/"
		}
		ind := strings.Repeat("  ", depth)
		switch {
		case k.Origin == 0:
			e.Lines = append(e.Lines, ind+name)
			s.writeOut(k, depth+1, e)
		case k.ident():
			e.Lines = append(e.Lines, fmt.Sprintf("%s/%d %s", ind, k.ID, name))
			s.writeOut(k, depth+1, e)
		case s.pure(k):
			e.Lines = append(e.Lines, fmt.Sprintf("%s/%d %s", ind, k.Origin, name))
		default:
			// A copy changed inside: a new directory with the copies in it.
			e.Lines = append(e.Lines, ind+name)
			s.writeOut(k, depth+1, e)
		}
	}
}

// clean: nothing in the disk entry x was changed.
func (s *Session) clean(x *vnode) bool {
	if x.Kids == nil {
		return true
	}
	kids := s.liveKids(x)
	if len(kids) != len(s.diskKids[x.ID]) {
		return false
	}
	for _, k := range kids {
		if !k.ident() || s.vmoved(k) || !s.clean(k) {
			return false
		}
	}
	return true
}

// pure: the copy x is all of what it copies, unchanged inside.
func (s *Session) pure(x *vnode) bool {
	if x.Kids == nil {
		return true
	}
	if !x.Dir {
		return true
	}
	disk := s.diskKids[x.Origin]
	kids := s.liveKids(x)
	if len(kids) != len(disk) {
		return false
	}
	want := map[int]bool{}
	for _, id := range disk {
		want[id] = true
	}
	for _, k := range kids {
		n := s.nodes[k.Origin]
		if k.Origin == 0 || k.ident() || !want[k.Origin] || n == nil || k.Name != backend.Base(n.Path) || !s.pure(k) {
			return false
		}
		delete(want, k.Origin)
	}
	return true
}
