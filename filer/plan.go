package filer

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/gw31415/goda-filer.vim/backend"
)

// Edit is the text of a modified buffer, and the IDs that its base (what
// the buffer would show of the disk now, as it is shown at this state of its
// undo) holds: an ID of the base that is on no line is deleted.
type Edit struct {
	Buf     int      `json:"buf"`
	Lines   []string `json:"lines"`
	Visible []int    `json:"visible"`
}

// Op is one change of a plan, for the user to confirm.
type Op struct {
	// create, move, copy, trash, delete; restore (from the trash, the line
	// of a deleted entry back by an undo); lost (the same, of an entry
	// deleted for good: not run).
	Kind   string `json:"kind"`
	Src    string `json:"src,omitempty"`
	Dst    string `json:"dst,omitempty"`
	Dir    bool   `json:"dir"`
	Status string `json:"status,omitempty"` // done, failed, not_run, skipped
	Error  string `json:"error,omitempty"`

	pl   *pline
	node *Node // the source (move, copy, delete)
}

// Plan is the changes that saving the buffers makes.
type Plan struct {
	ID     int   `json:"id"`
	Ops    []*Op `json:"ops"`
	Simple bool  `json:"simple"` // small, local and with no delete
	Bufs   []int `json:"bufs"`

	lines   []*pline
	deletes []*Op
}

// Plan compares the modified buffers with what they showed. It changes
// nothing; Apply does.
func (s *Session) Plan(ctx context.Context, edits []Edit) (*Plan, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := &Plan{}
	views := map[int]*View{}
	visible := map[int]map[int]bool{} // buf -> IDs of its base
	for _, e := range edits {
		v, err := s.view(e.Buf)
		if err != nil {
			return nil, err
		}
		if _, dup := views[e.Buf]; dup {
			continue
		}
		views[e.Buf] = v
		visible[e.Buf] = map[int]bool{}
		for _, id := range e.Visible {
			visible[e.Buf][id] = true
		}
		p.Bufs = append(p.Bufs, e.Buf)
		pls, err := s.parseBuffer(v, e.Lines)
		if err != nil {
			return nil, fmt.Errorf("%s: %v", v.Spec, err)
		}
		root := s.nodes[v.Root]
		if root == nil || root.Gone {
			return nil, fmt.Errorf("%s is gone", v.Spec)
		}
		for _, pl := range pls {
			parent := root.Path
			if pl.parent != nil {
				parent = pl.parent.final
			}
			pl.final = backend.Join(parent, pl.name)
		}
		p.lines = append(p.lines, pls...)
	}

	ident := s.identities(p.lines)
	real := func(pl *pline) bool {
		if pl.id == 0 {
			return false
		}
		i := ident[pl.id]
		return i != nil && i.view.Key == pl.view.Key && i.final == pl.final
	}
	for _, pl := range p.lines {
		n := s.nodes[pl.id]
		switch {
		case pl.id == 0:
			pl.kind = kNew
		case n.Gone && ident[pl.id] != pl:
			return nil, fmt.Errorf("line %d: %s is deleted: it can come back on one line only", pl.lnum, s.display(n.Key, n.Path))
		case n.Gone && n.GoneRoot == n.ID:
			// Back by an undo: from the trash, where the line is.
			pl.kind = kMove
			if n.Trash == "" || n.Key != pl.view.Key {
				pl.kind = kLost
			}
		case n.Gone:
			// In a deleted directory: it comes back (or not) with it, in it.
			pl.kind = kLost
			if s.carried(pl) {
				pl.kind = kStay
			}
		case real(pl):
			if ident[pl.id] == pl && !s.carried(pl) {
				pl.kind = kMove
			} else {
				pl.kind = kStay
			}
		case s.carried(pl):
			pl.kind = kCarriedCopy
		default:
			pl.kind = kCopy
		}
	}

	// The entries of the bases that are on no line.
	gone := map[int]*Node{}
	for _, vis := range visible {
		for id := range vis {
			if ident[id] == nil {
				if n, ok := s.nodes[id]; ok && !n.Gone {
					gone[id] = n
				}
			}
		}
	}
	// A new line, or a copy with nothing under it, that names such an entry
	// (the same place, a directory or not alike) is that entry: a line typed
	// again, or one of before a save that made it, back by an undo.
	for _, pl := range p.lines {
		if pl.kind != kNew && pl.kind != kCopy {
			continue
		}
		if pl.kind == kCopy && hasChild(p.lines, pl) {
			continue
		}
		for id, n := range gone {
			if n.Key == pl.view.Key && n.Path == pl.final && n.isDir() == pl.dir {
				pl.id, pl.kind = id, kStay
				ident[id] = pl
				delete(gone, id)
				break
			}
		}
	}

	if err := s.checkViews(p.lines, visible); err != nil {
		return nil, err
	}
	if err := s.checkFinals(p.lines); err != nil {
		return nil, err
	}

	// Deletes: only the top one of a deleted tree.
	var deletes []*Node
	for _, n := range gone {
		top := true
		for _, m := range gone {
			if m != n && m.Key == n.Key && backend.Within(n.Path, m.Path) {
				top = false
				break
			}
		}
		if top {
			deletes = append(deletes, n)
		}
	}
	sort.Slice(deletes, func(i, j int) bool {
		if deletes[i].Key != deletes[j].Key {
			return deletes[i].Key < deletes[j].Key
		}
		return deletes[i].Path < deletes[j].Path
	})

	// The ops, in the order of the lines, then the deletes.
	counts := map[string]int{}
	simple := true
	for _, pl := range p.lines {
		op := &Op{pl: pl, Dir: pl.dir, Dst: s.display(pl.view.Key, pl.final)}
		switch pl.kind {
		case kNew:
			op.Kind = "create"
		case kMove:
			op.Kind = "move"
			if s.nodes[pl.id].Gone {
				op.Kind = "restore"
			}
		case kCopy:
			op.Kind = "copy"
		case kLost:
			op.Kind = "lost"
		default:
			continue
		}
		if pl.id != 0 {
			op.node = s.nodes[pl.id]
			op.Src = s.display(op.node.Key, op.node.Path)
			if op.Kind == "move" {
				if err := s.writable(op.node.Key, op.Src); err != nil {
					return nil, err
				}
			}
		}
		if op.Kind == "lost" {
			simple = false
			p.Ops = append(p.Ops, op)
			continue
		}
		if err := s.writable(pl.view.Key, op.Dst); err != nil {
			return nil, err
		}
		if op.Kind == "restore" {
			simple = false
		}
		if !s.backends[pl.view.Key].Info().Local || (op.node != nil && !s.backends[op.node.Key].Info().Local) {
			simple = false
		}
		counts[op.Kind]++
		p.Ops = append(p.Ops, op)
	}
	for _, n := range deletes {
		if err := s.writable(n.Key, s.display(n.Key, n.Path)); err != nil {
			return nil, err
		}
		op := &Op{Kind: "delete", Src: s.display(n.Key, n.Path), Dir: n.isDir(), node: n}
		if _, ok := s.backends[n.Key].(backend.Trasher); ok && s.opts.Trash {
			op.Kind = "trash"
		}
		simple = false
		p.Ops = append(p.Ops, op)
		p.deletes = append(p.deletes, op)
	}
	p.Simple = simple && counts["create"] <= 5 && counts["move"] <= 1 && counts["copy"] <= 1
	if p.Ops == nil {
		p.Ops = []*Op{}
	}
	p.ID = s.nextPlan
	s.nextPlan++
	s.plans[p.ID] = p
	return p, nil
}

// carried: the line is where the entry was, relative to its parent line
// (the same parent entry and the same name). It goes where its parent
// line's entry goes.
func (s *Session) carried(pl *pline) bool {
	if pl.id == 0 {
		return false
	}
	n := s.nodes[pl.id]
	if n.Key != pl.view.Key || pl.name != backend.Base(n.Path) {
		return false
	}
	parent := pl.view.Root
	if pl.parent != nil {
		parent = pl.parent.id
	}
	return parent != 0 && s.parentID(n) == parent
}

// identities picks, for each ID in the lines, the line that is the entry
// itself (the others are copies): a carried line whose parent is the
// entry itself, else, an ID with none, its first line that is not carried.
// Shallow entries are decided first, so that a moved directory takes what
// is under it.
func (s *Session) identities(lines []*pline) map[int]*pline {
	ident := map[int]*pline{}
	real := func(pl *pline) bool {
		if pl == nil {
			return true // the root of the view
		}
		i := ident[pl.id]
		return pl.id != 0 && i != nil && i.view.Key == pl.view.Key && i.final == pl.final
	}
	for {
		changed := false
		for _, pl := range lines {
			if pl.id != 0 && ident[pl.id] == nil && s.carried(pl) && real(pl.parent) {
				ident[pl.id] = pl
				changed = true
			}
		}
		if changed {
			continue
		}
		var best *pline
		bestDepth := 0
		for _, pl := range lines {
			if pl.id == 0 || ident[pl.id] != nil || s.carried(pl) {
				continue
			}
			d := strings.Count(s.nodes[pl.id].Path, "/")
			if best == nil || d < bestDepth {
				best, bestDepth = pl, d
			}
		}
		if best == nil {
			return ident
		}
		ident[best.id] = best
	}
}

func hasChild(lines []*pline, pl *pline) bool {
	for _, c := range lines {
		if c.parent == pl {
			return true
		}
	}
	return false
}

// checkViews: an entry shown in two saved buffers must be changed the same
// way in both, else what to do is not clear.
func (s *Session) checkViews(lines []*pline, visible map[int]map[int]bool) error {
	if len(visible) < 2 {
		return nil
	}
	inPlace := map[int]map[int]bool{} // id -> buf -> stays
	for _, pl := range lines {
		if pl.id == 0 || !visible[pl.buf][pl.id] {
			continue
		}
		if inPlace[pl.id] == nil {
			inPlace[pl.id] = map[int]bool{}
		}
		if pl.kind == kStay && pl.final == s.nodes[pl.id].Path {
			inPlace[pl.id][pl.buf] = true
		}
	}
	ids := map[int]bool{}
	for _, vis := range visible {
		for id := range vis {
			ids[id] = true
		}
	}
	for id := range ids {
		n, ok := s.nodes[id]
		if !ok || n.Gone {
			continue
		}
		var seen []bool
		for buf, vis := range visible {
			if vis[id] {
				seen = append(seen, inPlace[id][buf])
			}
		}
		for _, x := range seen[1:] {
			if x != seen[0] {
				return fmt.Errorf("%s is changed in one buffer but not in another: make the change in one buffer", s.display(n.Key, n.Path))
			}
		}
	}
	return nil
}

// checkFinals: two lines cannot end at one path.
func (s *Session) checkFinals(lines []*pline) error {
	at := map[string]*pline{}
	for _, pl := range lines {
		k := pathKey(pl.view.Key, pl.final)
		if o, ok := at[k]; ok {
			if o.id != 0 && o.id == pl.id {
				continue // the same entry in two buffers
			}
			return fmt.Errorf("two lines are %s (line %d and line %d)", s.display(pl.view.Key, pl.final), o.lnum, pl.lnum)
		}
		at[k] = pl
	}
	return nil
}

func (s *Session) writable(key, what string) error {
	if s.backends[key].Info().ReadOnly {
		return fmt.Errorf("%s: %w", what, backend.ErrReadOnly)
	}
	return nil
}

// Discard forgets a plan that is not applied.
func (s *Session) Discard(id int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.plans, id)
}
