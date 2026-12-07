package filer

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/gw31415/goda-filer.vim/backend"
	"github.com/gw31415/goda-filer.vim/plugins"
)

// Edit is the text of a modified buffer, and the IDs that its base (what
// the buffer read of the disk, shown with the directories that are open)
// holds: an ID of the base that is on no line is deleted. An entry the
// buffer did not read (made since, by something else) is never deleted.
type Edit struct {
	Buf     int      `json:"buf"`
	Lines   []string `json:"lines"`
	Visible []int    `json:"visible"`
}

// Op is one change of a plan, for the user to confirm.
type Op struct {
	Kind   string `json:"kind"` // create, move, copy, trash, delete
	Src    string `json:"src,omitempty"`
	Dst    string `json:"dst,omitempty"`
	Dir    bool   `json:"dir"`
	Status string `json:"status,omitempty"` // done, failed, not_run
	Error  string `json:"error,omitempty"`

	pl    *pline
	node  *Node         // the source (move, copy, delete)
	trash plugins.Trash // the trash of a trash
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
	return s.plan(edits)
}

// analysis is what the lines of the edits are: each line's kind, the
// entries deleted.
type analysis struct {
	lines   []*pline
	ident   map[int]*pline
	deletes []*Node // the top one of each deleted tree
	gone    map[int]*Node
	bufs    []int
}

// analyze reads the edits against s.nodes.
func (s *Session) analyze(edits []Edit) (*analysis, error) {
	a := &analysis{}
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
		a.bufs = append(a.bufs, e.Buf)
		pls, err := s.parseBuffer(v, e.Lines)
		if err != nil {
			return nil, fmt.Errorf("%s: %v", v.Spec, err)
		}
		root := s.nodes[v.Root]
		if root == nil {
			return nil, fmt.Errorf("%s is gone", v.Spec)
		}
		for _, pl := range pls {
			parent := root.Path
			if pl.parent != nil {
				parent = pl.parent.final
			}
			pl.final = backend.Join(parent, pl.name)
		}
		a.lines = append(a.lines, pls...)
	}

	shown := map[int]bool{}
	for _, vis := range visible {
		for id := range vis {
			shown[id] = true
		}
	}
	ident := s.identities(a.lines, shown)
	a.ident = ident
	real := func(pl *pline) bool {
		if pl.id == 0 {
			return false
		}
		i := ident[pl.id]
		return i != nil && i.view.Key == pl.view.Key && i.final == pl.final
	}
	for _, pl := range a.lines {
		switch {
		case pl.id == 0:
			pl.kind = kNew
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
				if n, ok := s.nodes[id]; ok {
					gone[id] = n
				}
			}
		}
	}
	a.gone = gone
	// A new line, or a copy with nothing under it, that names such an entry
	// (the same place, a directory or not alike) is that entry: a line typed
	// again, not a delete and a create.
	for _, pl := range a.lines {
		if pl.kind != kNew && pl.kind != kCopy {
			continue
		}
		if pl.kind == kCopy && hasChild(a.lines, pl) {
			continue
		}
		match := func(id int, n *Node) bool {
			return n.Key == pl.view.Key && n.Path == pl.final && n.isDir() == pl.dir
		}
		for id, n := range gone {
			if match(id, n) {
				pl.id, pl.kind = id, kStay
				ident[id] = pl
				delete(gone, id)
				break
			}
		}
	}

	if err := s.checkViews(a.lines, visible); err != nil {
		return nil, err
	}
	if err := s.checkFinals(a.lines); err != nil {
		return nil, err
	}

	// Deletes: only the top one of a deleted tree.
	for _, n := range gone {
		top := true
		for _, m := range gone {
			if m != n && m.Key == n.Key && backend.Within(n.Path, m.Path) {
				top = false
				break
			}
		}
		if top {
			a.deletes = append(a.deletes, n)
		}
	}
	sort.Slice(a.deletes, func(i, j int) bool {
		if a.deletes[i].Key != a.deletes[j].Key {
			return a.deletes[i].Key < a.deletes[j].Key
		}
		return a.deletes[i].Path < a.deletes[j].Path
	})

	if err := s.checkInside(a.lines); err != nil {
		return nil, err
	}
	return a, nil
}

func (s *Session) plan(edits []Edit) (*Plan, error) {
	a, err := s.analyze(edits)
	if err != nil {
		return nil, err
	}
	p := &Plan{lines: a.lines, Bufs: a.bufs}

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
		case kCopy:
			op.Kind = "copy"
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
		if err := s.writable(pl.view.Key, op.Dst); err != nil {
			return nil, err
		}
		if !s.backends[pl.view.Key].Info().Local || (op.node != nil && !s.backends[op.node.Key].Info().Local) {
			simple = false
		}
		counts[op.Kind]++
		p.Ops = append(p.Ops, op)
	}
	for _, n := range a.deletes {
		if err := s.writable(n.Key, s.display(n.Key, n.Path)); err != nil {
			return nil, err
		}
		op := &Op{Kind: "delete", Src: s.display(n.Key, n.Path), Dir: n.isDir(), node: n}
		for _, t := range s.opts.Trashes {
			if t.Takes(s.backends[n.Key], n.Path) {
				op.Kind, op.trash = "trash", t
				break
			}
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

// checkInside refuses to move a directory into itself or below it: the
// move would never end. It is fine when another line takes the
// directory's place, as the directory is then moved out of the way first.
func (s *Session) checkInside(lines []*pline) error {
	taken := map[loc]bool{}
	for _, pl := range lines {
		taken[loc{pl.view.Key, pl.final}] = true
	}
	for _, pl := range lines {
		if pl.kind != kMove {
			continue
		}
		n := s.nodes[pl.id]
		if n == nil || !n.isDir() || n.Path == "" || n.Key != pl.view.Key {
			continue
		}
		if pl.final != n.Path && backend.Within(pl.final, n.Path) && !taken[loc{n.Key, n.Path}] {
			return fmt.Errorf("cannot move %s into itself (%s)", s.display(n.Key, n.Path), s.display(n.Key, pl.final))
		}
	}
	return nil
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
//
// A line away from the entry's place can be the entry (a move) only when a
// saved buffer showed the entry (shown): else the entry is still where it
// was, in a buffer that is not saved or in none, and the line is a copy.
func (s *Session) identities(lines []*pline, shown map[int]bool) map[int]*pline {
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
			if pl.id == 0 || ident[pl.id] != nil || s.carried(pl) || !shown[pl.id] {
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
		if !ok {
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

// BufStates is what saving does to each line of a buffer.
type BufStates struct {
	Buf    int      `json:"buf"`
	States []string `json:"states"`
}

// States says what saving the edits does to each of their lines: "new",
// "copy", "moved" (moved or renamed) or "" (in place, or carried with its
// directory). Nothing when the edits cannot be saved as they are. It
// changes nothing.
func (s *Session) States(edits []Edit) []BufStates {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []BufStates{}
	a, err := s.analyze(edits)
	if err != nil {
		return out
	}
	by := map[int][]string{}
	for _, e := range edits {
		if by[e.Buf] == nil {
			by[e.Buf] = make([]string, len(e.Lines))
			out = append(out, BufStates{Buf: e.Buf})
		}
	}
	for _, pl := range a.lines {
		st := ""
		switch pl.kind {
		case kNew:
			st = "new"
		case kMove:
			st = "moved"
		case kCopy, kCarriedCopy:
			st = "copy"
		}
		if ss := by[pl.buf]; pl.lnum >= 1 && pl.lnum <= len(ss) {
			ss[pl.lnum-1] = st
		}
	}
	for i := range out {
		out[i].States = by[out[i].Buf]
	}
	return out
}
