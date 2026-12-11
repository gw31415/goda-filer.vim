package filer

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"slices"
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
	Buf int `json:"buf"`
	// URI is the URI of the document of the buffer, as the editor's LSP
	// client names it, for the diagnostics.
	URI     string   `json:"uri"`
	Lines   []string `json:"lines"`
	Visible []int    `json:"visible"`
	// Labels are whole labels set apart (in place of those read, see
	// parseEdited), by entry.
	Labels []LabelEdit `json:"labels,omitempty"`
}

// LabelEdit is the whole label of an entry, set apart from its line.
type LabelEdit struct {
	ID   int    `json:"id"`
	Text string `json:"text"`
}

// Op is one change of a plan, for the user to confirm.
type Op struct {
	Kind string `json:"kind"` // create, move, copy, edit, warning, trash, delete
	Src  string `json:"src,omitempty"`
	Dst  string `json:"dst,omitempty"`
	// SrcID is the ID of the entry of Src (backend.Entry.ID), when its
	// backend gives one: what a buffer of the file (one read by another
	// path of it, a Ref or its name) follows a move by.
	SrcID string `json:"src_id,omitempty"`
	// SrcKey and DstKey are the keys of the backends of Src and Dst
	// (File.Key): an ID is of the entry in its backend alone.
	SrcKey string `json:"src_key,omitempty"`
	DstKey string `json:"dst_key,omitempty"`
	// DstID is the ID of the entry at Dst once a move is done, when its
	// backend gives one: SrcID's, or another when the move was a copy
	// and a remove (into another backend), for a buffer that follows the
	// move to write over.
	DstID string `json:"dst_id,omitempty"`
	// SrcAlso are the other specs that the session knows the entry of a
	// move by (its Ref, where its name was of two entries when it was
	// read; its name, where it is of two now): a buffer of a file in it,
	// read by one of them, follows it too.
	SrcAlso []string `json:"src_also,omitempty"`
	Dir     bool     `json:"dir"`
	// Note: what an edit does, as its backend.Editor says it; a warning.
	Note string `json:"note,omitempty"`
	// Undoable: an edit that can be undone.
	Undoable bool   `json:"undoable,omitempty"`
	Status   string `json:"status,omitempty"` // done, failed, not_run
	Error    string `json:"error,omitempty"`
	// SrcLocal and DstLocal are the paths of Src and Dst in the local file
	// system, when they have one (to rename the buffers of a file moved).
	SrcLocal string `json:"src_local,omitempty"`
	DstLocal string `json:"dst_local,omitempty"`

	pl    *pline
	node  *Node         // the source (move, copy, delete)
	trash plugins.Trash // the trash of a trash
	// edit: the edit of a backend.Editor an "edit" (or a "warning") is of.
	edit *editJob
}

// Plan is the changes that saving the buffers makes.
type Plan struct {
	ID  int   `json:"id"`
	Ops []*Op `json:"ops"`
	// Simple: no delete, and every op on a Cheap backend (an edit, one
	// that can be undone). Whether it is saved without asking is the
	// user's (g:goda_filer_confirm).
	Simple bool `json:"simple"`
	// Counts are how many ops there are of each kind.
	Counts map[string]int `json:"counts"`
	Bufs   []int          `json:"bufs"`

	lines   []*pline
	deletes []*Op
	gone    []goneRoot
}

// Plan compares the modified buffers with what they showed. It changes
// nothing; Apply does.
func (s *Session) Plan(ctx context.Context, edits []Edit) (*Plan, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, err := s.plan(ctx, edits)
	var pe *ProblemsError
	if errors.As(err, &pe) {
		// What only a plan finds stays shown while the buffer is as it is
		// (of the nests, what the reading of the edits does not find).
		_, aps := s.analyze(edits)
		by := map[int][]Problem{}
		for _, pr := range pe.Problems {
			nest := (pr.Code == "nest-gone" || pr.Code == "nest") && !slices.ContainsFunc(aps, func(q Problem) bool {
				return q.Buf == pr.Buf && q.Line == pr.Line && q.Code == pr.Code && q.Message == pr.Message
			})
			if pr.Code == "exists" || pr.Code == "read-only" || pr.Code == "changed" || pr.Code == "bad-edit" || nest {
				by[pr.Buf] = append(by[pr.Buf], pr)
			}
		}
		for _, e := range edits {
			if len(by[e.Buf]) > 0 {
				s.found[e.Buf] = found{lines: slices.Clone(e.Lines), problems: by[e.Buf]}
			}
		}
		s.check(edits)
	}
	return p, err
}

// analysis is what the lines of the edits are: each line's kind, the
// entries deleted.
type analysis struct {
	lines   []*pline
	ident   map[int]*pline
	deletes []*Node // the top one of each deleted tree
	// delBuf: a buffer that showed each of deletes (by node ID), for a
	// problem found when the plan is made.
	delBuf map[int]int
	gone   map[int]*Node
	bufs   []int
	// edited: the lines of each view of a backend.Editor (by buffer),
	// which the backend checks as a whole, and the entries of its base on
	// no line.
	edited []*editedView
}

type editedView struct {
	view  *View
	lines []*pline
	gone  []*Node
}

// analyze reads the edits against s.nodes. It goes on past a problem, so
// that it finds them all (and the rest is coloured): a plan is made only of
// an analysis with none.
func (s *Session) analyze(edits []Edit) (*analysis, problems) {
	a := &analysis{}
	var ps problems
	var frozen []*pline
	atPlace := map[int]bool{}         // the entries on a line at their place, in any buffer
	shownIn := map[int]map[int]bool{} // buf -> the entries it showed
	views := map[int]*View{}
	visible := map[int]map[int]bool{} // buf -> IDs of its base
	for _, e := range edits {
		v, err := s.view(e.Buf)
		if err != nil {
			ps.atBuf(e.Buf, "gone", err.Error())
			continue
		}
		if _, dup := views[e.Buf]; dup {
			continue
		}
		views[e.Buf] = v
		visible[e.Buf] = map[int]bool{}
		shownIn[e.Buf] = map[int]bool{}
		for _, id := range e.Visible {
			visible[e.Buf][id] = true
			shownIn[e.Buf][id] = true
		}
		a.bufs = append(a.bufs, e.Buf)
		root := s.nodes[v.Root]
		if root == nil {
			ps.atBuf(e.Buf, "gone", v.Spec+" is gone")
			continue
		}
		if v.Labeled && !v.Edited {
			// Its lines are labels, which only an Editor saves.
			ps.atBuf(e.Buf, "read-only", v.Spec+": "+backend.ErrReadOnly.Error())
			delete(visible, e.Buf)
			continue
		}
		labels := map[int]string{}
		for _, l := range e.Labels {
			labels[l.ID] = l.Text
		}
		pls := s.parseLines(v, e.Lines, labels, &ps)
		on := map[int]bool{}
		var own []*pline
		for _, pl := range pls {
			on[pl.id] = true
			if n, ok := s.nodes[pl.id]; pl.id != 0 && ok && pl.key == n.Key && pl.final == n.Path {
				atPlace[pl.id] = true
			}
			switch {
			case pl.edited:
				own = append(own, pl)
			case pl.frozen:
				frozen = append(frozen, pl)
			default:
				a.lines = append(a.lines, pl)
			}
		}
		ids := slices.Clone(e.Visible)
		sort.Ints(ids)
		if v.Edited {
			ev := &editedView{view: v, lines: own}
			for _, o := range a.edited {
				if o.view.Key == v.Key {
					ps.atBuf(e.Buf, "views-differ", v.Spec+" is changed in two buffers: save one of them")
				}
			}
			for _, id := range ids {
				if n, ok := s.nodes[id]; ok && !on[id] && n.Key == v.Key {
					ev.gone = append(ev.gone, n)
				}
			}
			a.edited = append(a.edited, ev)
		}
		// The entries the view's Editor saves, and those nested from a
		// backend that is not saved line by line, are not seen line by
		// line: the second kind stays.
		for _, id := range ids {
			n, ok := s.nodes[id]
			if !ok {
				continue
			}
			b := s.backends[n.Key]
			switch {
			case v.Edited && n.Key == v.Key:
				delete(visible[e.Buf], id)
			case n.Key != v.Key && (b.Info().Labeled || isEditor(b)):
				delete(visible[e.Buf], id)
				if !on[id] {
					ps.atBuf(e.Buf, "read-only", fmt.Sprintf("%s is %s here: it is deleted in a buffer of its own, not where it is nested", s.display(n.Key, n.Path), backend.ErrReadOnly))
				}
			}
		}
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
		return i != nil && i.key == pl.key && i.final == pl.final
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
	// What is nested in an entry that left its place goes with it: the
	// entry's backend says what deleting it does (the root it holds is
	// not its own). But an entry renamed or moved in its own backend, with
	// a line under it deleted, is refused: whether the deletion is of the
	// root before the entry moves or after cannot be told, and dropping it
	// would leave what the user deleted. (Put in a buffer of another
	// backend, its line brings the directory: cut with the lines under it
	// or with some deleted first, the buffers are the same.)
	elsewhere := map[int]*pline{}
	away := func(pls []*pline) {
		for _, pl := range pls {
			if n, ok := s.nodes[pl.id]; pl.id != 0 && ok && pl.key == n.Key && pl.final != n.Path && elsewhere[pl.id] == nil {
				elsewhere[pl.id] = pl
			}
		}
	}
	away(a.lines)
	for _, ev := range a.edited {
		away(ev.lines)
	}
	refused := map[int]bool{}
	for id, n := range gone {
		h := s.leftHost(n, shownIn, atPlace, func(h int) bool { return elsewhere[h] != nil })
		if h == nil {
			continue
		}
		if pl := elsewhere[h.ID]; pl != nil {
			if !refused[h.ID] {
				refused[h.ID] = true
				ps.at(pl, "nest-moved", fmt.Sprintf("%s is renamed or moved, and a line under it is deleted (%s): save the deletion apart, then the move", s.display(h.Key, h.Path), s.display(n.Key, n.Path)))
			}
			continue
		}
		delete(gone, id)
	}
	a.gone = gone
	// A new line that names such an entry (the same place, a directory or
	// not alike) is that entry: a line typed again, not a delete and a
	// create. A copy put there is a copy over it (a delete, then the copy).
	for _, pl := range a.lines {
		if pl.kind != kNew {
			continue
		}
		match := func(id int, n *Node) bool {
			return n.Key == pl.key && n.Path == pl.final && n.isDir() == pl.dir
		}
		// Of an entry of a repeated name, by its own path (a Ref): the
		// name typed again, if it is one entry's alone of those gone.
		var twin *Node
		for id, n := range gone {
			if match(id, n) {
				twin = nil
				pl.id, pl.kind = id, kStay
				ident[id] = pl
				delete(gone, id)
				break
			}
			if n.Key == pl.key && n.Path != pl.final && backend.Parent(n.Path) == backend.Parent(pl.final) &&
				n.Name == pl.real && n.isDir() == pl.dir {
				if twin == nil {
					twin = n
				} else {
					twin = &Node{} // two: which one is not told
				}
			}
		}
		// (Not with lines under it: they are where the name is.)
		if twin != nil && twin.ID != 0 && !hasChild(a.lines, pl) {
			pl.id, pl.kind, pl.final = twin.ID, kStay, twin.Path
			ident[twin.ID] = pl
			delete(gone, twin.ID)
		}
	}

	s.checkViews(a.lines, visible, &ps)
	s.checkFinals(a.lines, &ps)
	s.checkRefNames(a.lines, &ps)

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

	s.checkFixed(a, visible, &ps)
	a.delBuf = map[int]int{}
	for _, n := range a.deletes {
		for _, buf := range a.bufs {
			if visible[buf][n.ID] {
				a.delBuf[n.ID] = buf
				break
			}
		}
	}
	s.checkInside(a.lines, &ps)
	s.checkRoots(views, a, &ps)
	s.checkGoneNests(a, &ps)

	// The lines of the Editors are checked by their backends; here they
	// only get their kinds, for their colours.
	for _, ev := range a.edited {
		for _, pl := range ev.lines {
			switch {
			case pl.id == 0:
				pl.kind = kNew
			case pl.final != s.nodes[pl.id].Path:
				pl.kind = kMove
			default:
				pl.kind = kStay
			}
		}
		a.lines = append(a.lines, ev.lines...)
	}
	// The lines only shown here stay where they are.
	for _, pl := range frozen {
		if pl.id != 0 {
			pl.kind = kStay
		}
		a.lines = append(a.lines, pl)
	}
	return a, ps
}

// checkRefNames: a line made, moved or copied to a name that is the Ref of
// another entry of the directory (backend.Entry.Ref: "a.txt@ID" of one of
// two a.txt), which the backend takes for that entry, not for a name.
// (Typed again where that entry was, it is that entry: a line that
// stays.)
func (s *Session) checkRefNames(lines []*pline, ps *problems) {
	for _, pl := range lines {
		if pl.kind != kNew && pl.kind != kMove && pl.kind != kCopy {
			continue
		}
		n := s.lookup(pl.key, pl.final)
		if n == nil || n.ID == pl.id || n.Name == backend.Base(n.Path) {
			continue
		}
		ps.at(pl, "bad-name", fmt.Sprintf("%q is the path of another entry (one of the entries named %q): give it another name", backend.Base(pl.final), n.Name))
	}
}

// checkFixed: an entry that the backend cannot rename, move nor delete
// itself (backend.Entry.Fixed) is not, here rather than in the middle of
// a save: a move (into another backend too, a copy and a delete, whose
// delete would fail after the copy) at its line, a delete in the buffer
// that showed it. What it holds is edited as any; a copy of it is made.
func (s *Session) checkFixed(a *analysis, visible map[int]map[int]bool, ps *problems) {
	msg := func(n *Node, what string) string {
		return fmt.Sprintf("%s cannot be %s: the backend cannot rename, move or delete this entry itself (what is in it can be changed)", s.display(n.Key, n.Path), what)
	}
	for _, pl := range a.lines {
		if n := s.nodes[pl.id]; pl.kind == kMove && n != nil && n.Fixed {
			what := "renamed"
			if pl.key != n.Key || backend.Parent(pl.final) != backend.Parent(n.Path) {
				what = "moved"
			}
			ps.at(pl, "fixed", msg(n, what))
		}
	}
	for _, n := range a.deletes {
		if !n.Fixed {
			continue
		}
		for _, buf := range a.bufs {
			if visible[buf][n.ID] {
				ps.atBuf(buf, "fixed", msg(n, "deleted"))
				break
			}
		}
	}
}

// leftHost is the entry, if any, that holds the root nested that n is
// in, that a saved buffer showed with n under it and that left its place
// (deleted, or put elsewhere): the lines that were under it are not there
// to be deleted one by one, they go with it, and the entry's backend says
// what deleting it does. The root is the one the entry was opened with,
// whether its spec is the same still or not: a mount that ended meanwhile
// is not a reason to delete the files of the root that was mounted. A
// line of n deleted in a buffer that did not show the entry is a deletion
// of its own (checkGoneRoots refuses it when the root goes). Of two such
// entries, one moved in its own backend (moved) comes first, as the
// deletion is then refused, then the first by ID. shownIn: the entries
// each buffer showed; atPlace: the entries on a line where they are.
func (s *Session) leftHost(n *Node, shownIn map[int]map[int]bool, atPlace map[int]bool, moved func(int) bool) *Node {
	var hosts []int
	for h, ns := range s.nests {
		host, t := s.nodes[h], s.nodes[ns.root]
		if host == nil || t == nil || t.Key != n.Key || !backend.Within(n.Path, t.Path) || atPlace[h] {
			continue
		}
		for _, shown := range shownIn {
			if shown[h] && shown[n.ID] {
				hosts = append(hosts, h)
				break
			}
		}
	}
	if len(hosts) == 0 {
		return nil
	}
	slices.Sort(hosts)
	for _, h := range hosts {
		if moved(h) {
			return s.nodes[h]
		}
	}
	return s.nodes[hosts[0]]
}

func (s *Session) plan(ctx context.Context, edits []Edit) (*Plan, error) {
	a, ps := s.analyze(edits)
	if err := ps.err(); err != nil {
		return nil, err
	}
	p := &Plan{lines: a.lines, Bufs: a.bufs, gone: s.goneRoots(ctx, a)}
	s.checkGoneRoots(edits, a, p.gone, &ps)

	// The ops, in the order of the lines, then the deletes.
	simple := true
	for _, ev := range a.edited {
		ops := s.editOps(ctx, ev, &ps)
		for _, op := range ops {
			if op.Kind != "edit" || !op.Undoable || !s.backends[ev.view.Key].Info().Cheap {
				simple = false
			}
		}
		p.Ops = append(p.Ops, ops...)
	}
	for _, pl := range p.lines {
		if pl.edited || pl.frozen {
			continue
		}
		op := &Op{pl: pl, Dir: pl.dir, Dst: s.display(pl.key, pl.final), DstKey: pl.key}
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
			op.Src, op.SrcID, op.SrcKey = s.display(op.node.Key, op.node.Path), op.node.EntryID, op.node.Key
			if op.Kind == "move" {
				for _, a := range s.aliases(op.node) {
					op.SrcAlso = append(op.SrcAlso, s.display(op.node.Key, a))
				}
				if err := s.dirWritable(ctx, op.node.Key, backend.Parent(op.node.Path), op.Src); err != nil {
					ps.at(pl, "read-only", err.Error())
				}
				if err := s.sameEntry(ctx, op.node); errors.Is(err, ErrChanged) {
					ps.at(pl, "changed", err.Error())
				} else if err != nil {
					return nil, err
				}
			}
			if _, nests := s.nestSpec(op.node); nests {
				// What it holds is what is copied: opened now, if it
				// was not.
				if _, err := s.openNest(ctx, op.node, false); err != nil {
					ps.at(pl, "nest", err.Error())
				}
			} else if ns, opened := s.nests[op.node.ID]; opened {
				// Opened once, it holds its root no more (a mount
				// that ended): what the buffer still shows under
				// the line is not there to be copied.
				ps.at(pl, "nest", fmt.Sprintf("%s holds %s no more: read the buffer again", s.display(op.node.Key, op.node.Path), ns.spec))
			}
		}
		op.DstLocal = s.localPath(pl.key, pl.final)
		if op.node != nil {
			op.SrcLocal = s.localPath(op.node.Key, op.node.Path)
		}
		if err := s.dirWritable(ctx, pl.key, backend.Parent(pl.final), op.Dst); err != nil {
			ps.at(pl, "read-only", err.Error())
		} else if s.taken(ctx, a, pl, op.node) {
			ps.at(pl, "exists", op.Dst+" already exists (not shown in the buffers)")
		}
		if !s.backends[pl.key].Info().Cheap || (op.node != nil && !s.backends[op.node.Key].Info().Cheap) {
			simple = false
		}
		p.Ops = append(p.Ops, op)
	}
	for _, n := range a.deletes {
		src := s.display(n.Key, n.Path)
		if err := s.dirWritable(ctx, n.Key, backend.Parent(n.Path), src); err != nil {
			return nil, err
		}
		if err := s.sameEntry(ctx, n); err != nil {
			buf, shown := a.delBuf[n.ID]
			if !errors.Is(err, ErrChanged) || !shown {
				return nil, err
			}
			ps.atBuf(buf, "changed", err.Error())
			continue
		}
		if n.isDir() {
			// What is in a read-only directory is not deleted with it.
			b := s.backends[n.Key]
			if e, err := b.Stat(ctx, n.Path); err == nil && e.ReadOnly {
				if es, err := b.List(ctx, n.Path); err == nil && len(es) > 0 {
					return nil, fmt.Errorf("%s: %w: what is in it cannot be deleted", src, backend.ErrReadOnly)
				}
			}
		}
		op := &Op{Kind: "delete", Src: s.display(n.Key, n.Path), SrcID: n.EntryID, SrcKey: n.Key, Dir: n.isDir(), node: n, SrcLocal: s.localPath(n.Key, n.Path)}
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
	if err := ps.err(); err != nil {
		return nil, err
	}
	if p.Ops == nil {
		p.Ops = []*Op{}
	}
	p.Simple = simple && len(p.Ops) > 0
	p.Counts = map[string]int{}
	for _, op := range p.Ops {
		p.Counts[op.Kind]++
	}
	p.ID = s.nextPlan
	s.nextPlan++
	s.plans[p.ID] = p
	return p, nil
}

// editOps asks the backend of ev what saving its lines does: an op for
// each change (all of them sharing the one edit, made at once), with the
// warnings first, or the problems at the lines.
func (s *Session) editOps(ctx context.Context, ev *editedView, ps *problems) []*Op {
	v := ev.view
	root := s.nodes[v.Root]
	src := s.display(v.Key, root.Path)
	if err := s.writable(v.Key, src); err != nil {
		ps.atBuf(v.Buf, "read-only", err.Error())
		return nil
	}
	if slices.ContainsFunc(ev.lines, func(pl *pline) bool { return pl.bad }) {
		return nil // told already
	}
	e := s.editOf(ev)
	changes, probs := editorOf(s.backends[v.Key]).Check(ctx, e, false)
	job := &editJob{key: v.Key, edit: e}
	var ops []*Op
	refused := false
	for _, p := range probs {
		if p.Warning {
			op := &Op{Kind: "warning", Src: src, Dir: true, Note: p.Msg, edit: job}
			if pl := ev.at(p.Item); pl != nil {
				op.pl, op.Src, op.Dir = pl, s.display(v.Key, pl.final), pl.dir
			}
			ops = append(ops, op)
			continue
		}
		refused = true
		ev.problem(p, "bad-edit", SeverityError, ps)
	}
	if refused || len(changes) == 0 {
		return nil
	}
	for _, c := range changes {
		op := &Op{Kind: "edit", Src: src, Dir: true, Note: c.What, Undoable: c.Undoable, edit: job}
		if pl := ev.at(c.Item); pl != nil {
			op.pl, op.Src, op.Dir = pl, s.display(v.Key, pl.final), pl.dir
		}
		ops = append(ops, op)
	}
	return ops
}

// at is the line of the item i of the edit of ev (nil for none).
func (ev *editedView) at(i int) *pline {
	if i >= 0 && i < len(ev.lines) {
		return ev.lines[i]
	}
	return nil
}

// problem adds the problem p of the backend at its line (or the buffer).
func (ev *editedView) problem(p backend.Problem, code string, severity int, ps *problems) {
	pr := Problem{Buf: ev.view.Buf, Severity: severity, Code: code, Message: p.Msg}
	if pl := ev.at(p.Item); pl != nil {
		pr.Line, pr.Col, pr.EndCol = pl.lnum-1, pl.col, pl.endCol
	}
	if !slices.ContainsFunc(*ps, func(q Problem) bool {
		return q.Buf == pr.Buf && q.Line == pr.Line && q.Message == pr.Message
	}) {
		*ps = append(*ps, pr)
	}
}

// editOf is the backend.Edit of the lines of ev.
func (s *Session) editOf(ev *editedView) backend.Edit {
	root := s.nodes[ev.view.Root]
	e := backend.Edit{Root: root.Path, Items: make([]backend.Item, len(ev.lines))}
	index := map[*pline]int{}
	for i, pl := range ev.lines {
		index[pl] = i
	}
	for i, pl := range ev.lines {
		it := backend.Item{At: pl.final, Parent: -1, Label: pl.label, Old: pl.old, Dir: pl.dir}
		if pl.id != 0 {
			it.Path = s.nodes[pl.id].Path
		}
		if pl.parent != nil {
			it.Parent = index[pl.parent]
		}
		e.Items[i] = it
	}
	for _, n := range ev.gone {
		e.Gone = append(e.Gone, n.Path)
	}
	if len(s.opts.Trashes) > 0 {
		e.Trash = editTrash{s: s, b: s.backends[ev.view.Key]}
	}
	return e
}

// editTrash is the backend.Trash of an Edit: the first of the trashes
// that takes an entry.
type editTrash struct {
	s *Session
	b backend.Backend
}

func (t editTrash) Takes(p string) bool {
	return slices.ContainsFunc(t.s.opts.Trashes, func(tr plugins.Trash) bool { return tr.Takes(t.b, p) })
}

func (t editTrash) Trash(ctx context.Context, p string) error {
	for _, tr := range t.s.opts.Trashes {
		if tr.Takes(t.b, p) {
			return tr.Trash(ctx, t.b, p)
		}
	}
	return fmt.Errorf("%s: no trash takes it", p)
}

// diagnoseEdited asks the Editors what they say of the lines of a as they
// are edited (quick): the problems and the warnings, with the rest.
func (s *Session) diagnoseEdited(ctx context.Context, a *analysis, ps *problems) {
	for _, ev := range a.edited {
		if slices.ContainsFunc(ev.lines, func(pl *pline) bool { return pl.bad }) {
			continue
		}
		_, probs := editorOf(s.backends[ev.view.Key]).Check(ctx, s.editOf(ev), true)
		for _, p := range probs {
			if p.Warning {
				ev.problem(p, "edit-warning", SeverityWarning, ps)
			} else {
				ev.problem(p, "bad-edit", SeverityError, ps)
			}
		}
	}
}

// editJob is an edit to save (backend.Editor), shared by its ops.
type editJob struct {
	key  string
	edit backend.Edit
	done bool
}

// checkInside refuses to move a directory into itself or below it: the
// move would never end. It is fine when another line takes the
// directory's place, as the directory is then moved out of the way first.
func (s *Session) checkInside(lines []*pline, ps *problems) {
	taken := map[loc]bool{}
	for _, pl := range lines {
		taken[loc{pl.key, pl.final}] = true
	}
	for _, pl := range lines {
		if (pl.kind != kMove && pl.kind != kCopy) || pl.bad {
			continue
		}
		n := s.nodes[pl.id]
		if n == nil {
			continue
		}
		// The entry of a nest, put in the root it holds: copied (or moved)
		// into itself, as a directory would be.
		if t := s.nested(n.ID); t != nil && t.Key == pl.key && backend.Within(pl.final, t.Path) {
			verb := "move"
			if pl.kind == kCopy {
				verb = "copy"
			}
			ps.at(pl, "into-itself", fmt.Sprintf("cannot %s %s into itself (%s, in %s, which it holds)", verb, s.display(n.Key, n.Path), s.display(pl.key, pl.final), s.display(t.Key, t.Path)))
			continue
		}
		if pl.kind != kMove || !n.isDir() || n.Path == "" || n.Key != pl.key {
			continue
		}
		if pl.final != n.Path && backend.Within(pl.final, n.Path) && !taken[loc{n.Key, n.Path}] {
			ps.at(pl, "into-itself", fmt.Sprintf("cannot move %s into itself (%s)", s.display(n.Key, n.Path), s.display(n.Key, pl.final)))
		}
	}
}

// carried: the line is where the entry was, relative to its parent line
// (the same parent entry and the same name). It goes where its parent
// line's entry goes.
func (s *Session) carried(pl *pline) bool {
	if pl.id == 0 {
		return false
	}
	n := s.nodes[pl.id]
	if n == nil || n.Key != pl.key || pl.name != n.Name {
		return false
	}
	parent := pl.cnode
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
		if pl == nil || pl.host {
			return true // the root of the view, or a root nested
		}
		i := ident[pl.id]
		return pl.id != 0 && i != nil && i.key == pl.key && i.final == pl.final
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
// way in both, else what to do is not clear. The problem is on each line of
// the entry, or at the top of a buffer that has none (deleted there).
func (s *Session) checkViews(lines []*pline, visible map[int]map[int]bool, ps *problems) {
	if len(visible) < 2 {
		return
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
	sorted := make([]int, 0, len(ids))
	for id := range ids {
		sorted = append(sorted, id)
	}
	sort.Ints(sorted)
	for _, id := range sorted {
		n, ok := s.nodes[id]
		if !ok {
			continue
		}
		var seen []bool
		var bufs []int
		for buf, vis := range visible {
			if vis[id] {
				seen = append(seen, inPlace[id][buf])
				bufs = append(bufs, buf)
			}
		}
		differ := false
		for _, x := range seen[1:] {
			if x != seen[0] {
				differ = true
			}
		}
		if !differ {
			continue
		}
		msg := fmt.Sprintf("%s is changed in one buffer but not in another: make the change in one buffer", s.display(n.Key, n.Path))
		on := map[int]bool{}
		for _, pl := range lines {
			if pl.id == id && visible[pl.buf][id] {
				ps.at(pl, "views-differ", msg)
				on[pl.buf] = true
			}
		}
		sort.Ints(bufs)
		for _, b := range bufs {
			if !on[b] {
				ps.atBuf(b, "views-differ", msg)
			}
		}
	}
}

// checkFinals: two lines cannot end at one path, nor with one name in one
// directory: but two entries of one name that stay where they are, each
// by its own path (a Ref, backend.Entry.Ref), as the backend lets them.
// Each of them gets the problem, with the others as related lines; the
// lines under them, which would clash as well, are left out.
func (s *Session) checkFinals(lines []*pline, ps *problems) {
	// kept: the line ends at its entry's own path, which is not its name.
	kept := func(pl *pline) bool { return backend.Base(pl.final) != pl.real }
	clash := func(a, b *pline) bool { return a.final == b.final || !kept(a) || !kept(b) }
	named := func(pl *pline) string { return backend.Join(backend.Parent(pl.final), pl.real) }
	group := func(ls []*pline) ([]string, map[string][]*pline) {
		at := map[string][]*pline{}
		var keys []string
		for _, pl := range ls {
			k := pathKey(pl.key, named(pl))
			same := false
			for _, o := range at[k] {
				if o.id != 0 && o.id == pl.id && o.buf != pl.buf {
					same = true // the same entry in two buffers
				}
			}
			if same {
				continue
			}
			if at[k] == nil {
				keys = append(keys, k)
			}
			at[k] = append(at[k], pl)
		}
		return keys, at
	}
	var ok []*pline
	for _, pl := range lines {
		if !pl.bad {
			ok = append(ok, pl)
		}
	}
	// others: the lines of g that pl clashes with.
	others := func(g []*pline, pl *pline) []*pline {
		var out []*pline
		for _, o := range g {
			if o != pl && clash(o, pl) {
				out = append(out, o)
			}
		}
		return out
	}
	keys, at := group(ok)
	dup := map[*pline]bool{}
	for _, k := range keys {
		for _, pl := range at[k] {
			if len(others(at[k], pl)) > 0 {
				dup[pl] = true
			}
		}
	}
	under := func(pl *pline) bool {
		for q := pl.parent; q != nil; q = q.parent {
			if dup[q] {
				return true
			}
		}
		return false
	}
	var top []*pline
	for _, pl := range ok {
		if !under(pl) {
			top = append(top, pl)
		}
	}
	keys, at = group(top)
	for _, k := range keys {
		g := at[k]
		for _, pl := range g {
			os := others(g, pl)
			if len(os) == 0 {
				continue
			}
			p := ps.at(pl, "duplicate", fmt.Sprintf("two lines are %s: this one and %s", s.display(pl.key, named(pl)), joinWhere(os, pl)))
			for _, o := range os {
				p.Related = append(p.Related, relatedOf(o, "the same path"))
			}
		}
	}
	for _, pl := range lines {
		if under(pl) {
			pl.bad = true
		}
	}
}

// taken: something the buffers do not show is already where pl goes (in a
// directory not open, hidden, or made since), and does not leave it in the
// save. self is the entry moved or copied there. It asks the backend.
func (s *Session) taken(ctx context.Context, a *analysis, pl *pline, self *Node) bool {
	key, p := pl.key, pl.final
	leaves := func(n *Node) bool {
		if i := a.ident[n.ID]; i != nil {
			return i.key != n.Key || i.final != n.Path
		}
		return a.gone[n.ID] != nil
	}
	// A directory above that moves or goes takes what is in it along.
	for q := p; q != ""; {
		q = backend.Parent(q)
		if n := s.lookup(key, q); n != nil && leaves(n) {
			return false
		}
	}
	if n := s.lookup(key, p); n != nil {
		if self != nil && n.ID == self.ID {
			return false
		}
		if a.ident[n.ID] != nil || a.gone[n.ID] != nil {
			// Shown: a line of its own says where it goes (a duplicate
			// is checkFinals').
			return false
		}
	}
	if self != nil && self.Key == key && strings.EqualFold(self.Path, p) {
		return false // a rename of the case
	}
	ns, there, known := s.occupants(ctx, key, p)
	if !there {
		return false
	}
	if !known {
		return true
	}
	// Two entries of one name or more, each of a node: taken unless each
	// is shown (its lines say where they go) or is self.
	for _, n := range ns {
		if (self == nil || n.ID != self.ID) && a.ident[n.ID] == nil && a.gone[n.ID] == nil {
			return true
		}
	}
	return false
}

// occupants are the entries at (key, p) as the backend has them now:
// there, something is (the backend's Stat finds it, or says that its name
// is two entries', fs.ErrExist); ns are their nodes (the one at p, or
// those of the name in the listing of its directory, by their paths,
// backend.Entry.Ref), known false when one has none (it was never shown)
// or the listing fails.
func (s *Session) occupants(ctx context.Context, key, p string) (ns []*Node, there, known bool) {
	b := s.backends[key]
	_, err := b.Stat(ctx, p)
	switch {
	case err == nil:
		n := s.lookup(key, p)
		if n == nil {
			return nil, true, false
		}
		return []*Node{n}, true, true
	case !errors.Is(err, fs.ErrExist):
		return nil, false, false
	}
	dir := backend.Parent(p)
	es, err := b.List(ctx, dir)
	if err != nil {
		return nil, true, false
	}
	for _, e := range es {
		if e.Name != backend.Base(p) {
			continue
		}
		n := s.lookup(key, backend.Join(dir, e.Elem()))
		if n == nil {
			return nil, true, false
		}
		ns = append(ns, n)
	}
	return ns, true, len(ns) > 0
}

// dirWritable: the entries of the directory dir of key can be added,
// removed and renamed: the backend can be changed, and dir is not a
// read-only directory (backend.Entry.ReadOnly). A directory that does not
// exist yet (made by the same save) can.
func (s *Session) dirWritable(ctx context.Context, key, dir, what string) error {
	if err := s.writable(key, what); err != nil {
		return err
	}
	e, err := s.backends[key].Stat(ctx, dir)
	if err == nil && e.ReadOnly && (e.Type == backend.Dir || e.LinkDir) {
		return fmt.Errorf("%s: %w (in %s)", what, backend.ErrReadOnly, s.display(key, dir))
	}
	return nil
}

func (s *Session) writable(key, what string) error {
	if !s.canWrite(key) {
		return fmt.Errorf("%s: %w", what, backend.ErrReadOnly)
	}
	return nil
}

// localPath is the path of (key, p) in the local file system, or "".
func (s *Session) localPath(key, p string) string {
	if l, ok := backend.As[backend.Localizer](s.backends[key]); ok {
		if lp, ok := l.LocalPath(p); ok {
			return lp
		}
	}
	return ""
}

// localPaths are the paths of (key, p) in the local file system: each
// that a backend.MultiLocalizer gives, or localPath.
func (s *Session) localPaths(key, p string) []string {
	if l, ok := backend.As[backend.MultiLocalizer](s.backends[key]); ok {
		if lps := l.LocalPaths(p); len(lps) > 0 {
			return lps
		}
	}
	if lp := s.localPath(key, p); lp != "" {
		return []string{lp}
	}
	return nil
}

// canWrite: the backend of key can be changed (it has a Writer, or is an
// Editor, and is not Info.ReadOnly).
func (s *Session) canWrite(key string) bool {
	b := s.backends[key]
	if b.Info().ReadOnly {
		return false
	}
	_, w := backend.As[backend.Writer](b)
	_, e := backend.As[backend.Editor](b)
	return w || e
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

// Check is what saving the edits would do, without asking the backends
// (but the quick check of an Editor):
// for each line, its state ("new", "copy", "moved" (moved or renamed) or ""
// (in place, or carried with its directory), "" too on a line with a
// problem), and the problems that keep the edits from being saved (and
// the warnings, which do not). Plan
// finds more, as it asks the backends ("exists", "read-only",
// "bad-edit"). It changes nothing.
type Check struct {
	States   []BufStates `json:"states"`
	Problems []Problem   `json:"problems"`
}

func (s *Session) Check(edits []Edit) Check {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.check(edits)
}

// check is Check: the problems of the edits, with those a plan found while
// their buffer is as it was (s.found), told Diagnostics.
func (s *Session) check(edits []Edit) Check {
	a, ps := s.analyze(edits)
	if ps == nil {
		ps = problems{}
	}
	names := map[int]string{}
	for _, e := range edits {
		names[e.Buf] = e.URI
		if f, ok := s.found[e.Buf]; ok {
			if slices.Equal(f.lines, e.Lines) {
				ps = append(ps, f.problems...)
			} else {
				delete(s.found, e.Buf)
			}
		}
	}
	for buf := range s.found {
		if _, ok := names[buf]; !ok {
			delete(s.found, buf)
		}
	}
	s.diagnoseEdited(context.Background(), a, &ps)
	for i := range ps {
		for j := range ps[i].Related {
			ps[i].Related[j].URI = names[ps[i].Related[j].Buf]
		}
	}
	ps.sort()
	s.report(edits, ps)
	return Check{States: states(edits, a), Problems: ps}
}

// report tells Diagnostics the problems of each buffer with edits, and
// that a buffer told before has none any more.
func (s *Session) report(edits []Edit, ps problems) {
	if s.opts.Diagnostics == nil {
		return
	}
	by := map[int][]Problem{}
	for _, p := range ps {
		by[p.Buf] = append(by[p.Buf], p)
	}
	var out []BufProblems
	told := map[int]string{}
	for _, e := range edits {
		if len(by[e.Buf]) == 0 && s.told[e.Buf] == "" {
			continue
		}
		out = append(out, BufProblems{Buf: e.Buf, URI: e.URI, Problems: append([]Problem{}, by[e.Buf]...)})
		if len(by[e.Buf]) > 0 {
			told[e.Buf] = e.URI
		}
	}
	for buf, uri := range s.told {
		if _, ok := told[buf]; ok {
			continue
		}
		if !slices.ContainsFunc(out, func(b BufProblems) bool { return b.Buf == buf }) {
			out = append(out, BufProblems{Buf: buf, URI: uri, Problems: []Problem{}})
		}
	}
	s.told = told
	if len(out) > 0 {
		s.opts.Diagnostics(out)
	}
}

// States is Check's states, nothing when the edits cannot be saved.
func (s *Session) States(edits []Edit) []BufStates {
	c := s.Check(edits)
	if slices.ContainsFunc(c.Problems, func(p Problem) bool { return p.Severity == SeverityError }) {
		return []BufStates{}
	}
	return c.States
}

func states(edits []Edit, a *analysis) []BufStates {
	out := []BufStates{}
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
		if pl.bad {
			st = ""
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

// editorOf is the Editor of b, which the caller knows it has.
func editorOf(b backend.Backend) backend.Editor {
	e, _ := backend.As[backend.Editor](b)
	return e
}

// checkGoneNests: a line that goes in a nest whose host an Editor's edit
// of the same save deletes (the line of the host is gone, or that of an
// entry it is in) is refused: what the edit does to the root the host
// holds is the Editor's (ghq removes the clone), and the line would be
// written where nothing may be left. (A line that comes out of that nest
// is copied aside before the edit, in Apply.)
func (s *Session) checkGoneNests(a *analysis, ps *problems) {
	for _, pl := range a.lines {
		if pl.bad || (pl.kind != kNew && pl.kind != kMove && pl.kind != kCopy) {
			continue
		}
		if h, t := s.goneHost(a, pl.key, pl.final); h != nil {
			ps.at(pl, "nest-gone", fmt.Sprintf("%s is in %s, which %s holds, and this save deletes the line of it: what it holds may go with it. Save the deletion apart, then make this change", s.display(pl.key, pl.final), s.display(t.Key, t.Path), s.display(h.Key, h.Path)))
		}
	}
}

// goneHost is a host, deleted by an Editor's edit of a, of a nest (its
// root t) that the place (key, p) is in; nil where a host that stays
// holds that root too (two mounts of one directory: one opened, or by
// its spec).
func (s *Session) goneHost(a *analysis, key, p string) (h, t *Node) {
	var gh, gt *Node
	for id, ns := range s.nests {
		h, t = s.nodes[id], s.nodes[ns.root]
		if h == nil || t == nil || t.Key != key || !backend.Within(p, t.Path) {
			continue
		}
		if !s.editorDeletes(a, h) || s.nestedKept(a, ns.spec) {
			return nil, nil
		}
		gh, gt = h, t
	}
	return gh, gt
}

// goneRoot is a root whose host an Editor's edit of a save deletes, its
// nest opened or not: host is the display of the host, (key, dir) the
// root ("" when it cannot be opened), local its directory in the local
// file system ("" when it is not there), by which the root is known
// through any domain that serves it.
type goneRoot struct {
	host, spec string
	key, dir   string
	local      string
}

// inGone: (key, p) is in the root g (or is it).
func (s *Session) inGone(g goneRoot, key, p string) bool {
	if g.key != "" && key == g.key && backend.Within(p, g.dir) {
		return true
	}
	if g.local == "" {
		return false
	}
	lp := s.localPath(key, p)
	return lp != "" && backend.Within(lp, g.local)
}

// maxGoneDepth bounds how deep goneRoots looks under a deleted directory
// for the entries that hold roots.
const maxGoneDepth = 16

// goneRoots are the roots held by what the Editors' edits of a delete: a
// deleted entry that holds one, and the entries that hold one under a
// deleted directory (asked of the backend: a tree deleted holds hosts
// that were never shown, whose nests were never opened, and a buffer of
// a root opened by its own spec holds none). A root that an entry the
// edits keep holds too is not gone (nestedKept), nor one that cannot be
// opened (nothing is there). Called with s.mu held.
func (s *Session) goneRoots(ctx context.Context, a *analysis) []goneRoot {
	var out []goneRoot
	seen := map[string]bool{}
	var walk func(b backend.Backend, key, p string, depth int)
	walk = func(b backend.Backend, key, p string, depth int) {
		if ctx.Err() != nil {
			return
		}
		if spec, ok, err := s.holds(b, p); ok {
			g := goneRoot{host: s.display(key, p), spec: spec}
			if err != nil {
				// No domain to open the local directory it holds in (or
				// two): known by that directory alone.
				if ln, ok := backend.As[backend.LocalNester](b); ok {
					g.local, _ = ln.NestLocal(p)
				}
				if g.local != "" && !seen[g.local] {
					seen[g.local] = true
					out = append(out, g)
				}
				return
			}
			if seen[spec] || s.nestedKept(a, spec) {
				return
			}
			seen[spec] = true
			if r, _, err := s.heldRoot(ctx, spec); err == nil {
				g.key, g.dir, g.local = r.Key, r.Dir, s.localPath(r.Key, r.Dir)
				out = append(out, g)
			}
			return
		}
		if depth >= maxGoneDepth {
			return
		}
		es, err := b.List(ctx, p)
		if err != nil {
			return
		}
		for _, e := range es {
			if e.Type == backend.Dir {
				walk(b, key, backend.Join(p, e.Elem()), depth+1)
			}
		}
	}
	for _, ev := range a.edited {
		b := s.backends[ev.view.Key]
		if !isNester(b) {
			continue
		}
		for _, g := range ev.gone {
			top := true
			for _, o := range ev.gone {
				if o != g && o.Key == g.Key && backend.Within(g.Path, o.Path) {
					top = false
					break
				}
			}
			if top && g.isDir() {
				walk(b, g.Key, g.Path, 0)
			}
		}
	}
	return out
}

// checkGoneRoots is checkGoneNests for the roots of goneRoots: a line
// that goes in one is refused, and a line moved out of a directory one is
// in (what moves is not what the buffer showed, or no more there), and a
// line deleted in one, or of a directory one is in (what it deletes is
// gone with the host before), in the buffers that showed it.
func (s *Session) checkGoneRoots(edits []Edit, a *analysis, gone []goneRoot, ps *problems) {
	if len(gone) == 0 {
		return
	}
	at := func(g goneRoot) string {
		if g.key != "" {
			return s.display(g.key, g.dir)
		}
		return g.local
	}
	msg := func(key, p string, g goneRoot) string {
		if s.holdsGone(g, &Node{Key: key, Path: p}) {
			return fmt.Sprintf("%s has in it %s, which %s holds, and this save deletes the line of it: what it holds may go with it. Save the deletion apart, then make this change", s.display(key, p), at(g), g.host)
		}
		return fmt.Sprintf("%s is in %s, which %s holds, and this save deletes the line of it: what it holds may go with it. Save the deletion apart, then make this change", s.display(key, p), at(g), g.host)
	}
	for _, pl := range a.lines {
		if pl.bad || (pl.kind != kNew && pl.kind != kMove && pl.kind != kCopy) {
			continue
		}
		for _, g := range gone {
			if s.inGone(g, pl.key, pl.final) {
				ps.at(pl, "nest-gone", msg(pl.key, pl.final, g))
				break
			}
			if n := s.nodes[pl.id]; pl.kind == kMove && n != nil && s.holdsGone(g, n) {
				ps.at(pl, "nest-gone", msg(n.Key, n.Path, g))
				break
			}
		}
	}
	reported := map[int]bool{}
	for _, n := range a.gone {
		if editorOf(s.backends[n.Key]) != nil {
			continue // a line of the Editors' (the host's own, perhaps)
		}
		for _, g := range gone {
			if !s.inGone(g, n.Key, n.Path) && !s.holdsGone(g, n) {
				continue
			}
			for _, e := range edits {
				if !reported[e.Buf] && slices.Contains(e.Visible, n.ID) {
					reported[e.Buf] = true
					ps.atBuf(e.Buf, "nest-gone", s.display(n.Key, n.Path)+" is deleted in this buffer. "+msg(n.Key, n.Path, g))
				}
			}
			break
		}
	}
}

// holdsGone: the root g is in the directory n (not n itself).
func (s *Session) holdsGone(g goneRoot, n *Node) bool {
	if g.key != "" && g.key == n.Key && g.dir != n.Path && backend.Within(g.dir, n.Path) {
		return true
	}
	lp := s.localPath(n.Key, n.Path)
	return g.local != "" && lp != "" && g.local != lp && backend.Within(g.local, lp)
}

// nestedKept: a line an Editor's edit keeps is of an entry that holds
// the root of spec (opened or not).
func (s *Session) nestedKept(a *analysis, spec string) bool {
	for _, ev := range a.edited {
		for _, pl := range ev.lines {
			n, ok := s.nodes[pl.id]
			if !ok || pl.id == 0 || n.Key != ev.view.Key {
				continue
			}
			if sp, ok := s.nestSpec(n); ok && sp == spec {
				return true
			}
		}
	}
	return false
}

// editorDeletes: an Editor's edit of a deletes the entry n (its line is
// gone, or that of an entry it is in).
func (s *Session) editorDeletes(a *analysis, n *Node) bool {
	for _, ev := range a.edited {
		for _, g := range ev.gone {
			if g.Key == n.Key && (g.Path == n.Path || backend.Within(n.Path, g.Path)) {
				return true
			}
		}
	}
	return false
}

// checkRoots: a buffer with changes whose directory (or one it is in) is
// moved or deleted by another buffer in the same save. Its paths are of
// where the directory is now: refused, to be saved after the other.
func (s *Session) checkRoots(views map[int]*View, a *analysis, ps *problems) {
	changed := map[int]bool{}
	for _, pl := range a.lines {
		if !pl.edited && pl.kind != kStay {
			changed[pl.buf] = true
		}
	}
	for buf, v := range views {
		root := s.nodes[v.Root]
		if root == nil || v.Edited {
			continue
		}
		has := changed[buf]
		for _, n := range a.gone {
			if n.Key == v.Key && n.Path != root.Path && backend.Within(n.Path, root.Path) {
				has = true
			}
		}
		if !has {
			continue
		}
		moved := false
		for _, pl := range a.lines {
			n := s.nodes[pl.id]
			if pl.id == 0 || pl.buf == buf || n == nil || n.Key != v.Key || !n.isDir() {
				continue
			}
			if a.ident[pl.id] == pl && pl.final != n.Path && backend.Within(root.Path, n.Path) {
				moved = true
			}
		}
		for _, n := range a.deletes {
			if n.Key == v.Key && backend.Within(root.Path, n.Path) {
				moved = true
			}
		}
		if moved {
			ps.atBuf(buf, "root-moved", v.Spec+" is moved or deleted in another buffer, and changed in this one: one save cannot do both. Undo the changes of one buffer, save, then make them again")
		}
	}
}
