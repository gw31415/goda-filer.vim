package filer

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"slices"
	"strings"

	"golang.org/x/sync/errgroup"

	"github.com/gw31415/goda-filer.vim/backend"
)

// Result is what Apply did.
type Result struct {
	Ops []*Op `json:"ops"`
	// Left are entries the filer made on the way and could not put in
	// place (after a failure): hidden names next to where they were.
	Left []string `json:"left"`
	OK   bool     `json:"ok"`
}

type loc struct{ key, path string }

type run struct {
	s       *Session
	plan    *Plan
	done    int
	ctx     context.Context
	pending map[int]bool // moves not done yet
	staged  map[*pline]loc
	brought map[*pline]bool // brought by the line it is in, copied aside
	left    map[loc]bool
	tag     string
	n       int
	roots   map[string]backend.Root // by spec: the roots opened for the copies (held)
}

// Apply does a plan. It stops at the first failure; the result says what
// was done, what failed and what was not run. Nothing that exists is ever
// replaced.
func (s *Session) Apply(ctx context.Context, id int) (*Result, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.plans[id]
	if !ok {
		return nil, fmt.Errorf("no plan %d", id)
	}
	delete(s.plans, id)
	// What is read after a save is read again.
	s.listed = map[string][]backend.Entry{}
	b := make([]byte, 4)
	_, _ = rand.Read(b)
	r := &run{s: s, plan: p, ctx: ctx, pending: map[int]bool{}, staged: map[*pline]loc{},
		brought: map[*pline]bool{}, left: map[loc]bool{}, tag: hex.EncodeToString(b)}
	for _, op := range p.Ops {
		if op.Kind == "move" {
			r.pending[op.node.ID] = true
		}
	}
	err := r.do(p)
	res := &Result{Ops: p.Ops, OK: err == nil, Left: []string{}}
	for _, op := range p.Ops {
		if op.Status == "" {
			op.Status = "not_run"
		}
	}
	for l := range r.left {
		res.Left = append(res.Left, s.display(l.key, l.path))
	}
	return res, nil
}

// finish notes op done, and tells Options.Progress.
func (r *run) finish(op *Op) {
	op.Status = "done"
	r.done++
	if r.s.opts.Progress != nil {
		r.s.opts.Progress(r.plan.ID, r.done, len(r.plan.Ops), op)
	}
}

func fail(op *Op, err error) error {
	op.Status = "failed"
	op.Error = err.Error()
	return err
}

func (r *run) do(p *Plan) error {
	s := r.s
	deleted := func(n *Node) *Node {
		for _, d := range p.deletes {
			if d.node.Key == n.Key && backend.Within(n.Path, d.node.Path) && d.node != n {
				return d.node
			}
		}
		return nil
	}
	ops := map[*pline]*Op{}
	for _, op := range p.Ops {
		if op.pl != nil {
			ops[op.pl] = op
		}
	}

	// 1. Copies, from the entries as they are now (before anything moves or
	// is deleted), to a hidden name beside them (or beside the deleted
	// directory they are in). And first, what an Editor's edit (step 3)
	// deletes, with the root a deleted host holds perhaps: a line of step
	// 4 that copies or moves it is served from a copy made now, where it
	// goes (aside). So is a copy of what has in it something step 3
	// deletes, or to another backend something deleted.
	var aside []*Op
	for _, op := range p.Ops {
		if op.pl == nil || op.edit != nil || op.node == nil || (op.Kind != "copy" && op.Kind != "move") {
			continue
		}
		// A copy within one backend is made beside its source (not where
		// it goes: in itself, perhaps), as the next one is.
		gi := op.Kind == "copy" && r.goneIn(op)
		if r.destroyed(op.node, map[int]bool{}) || gi && (op.node.Key != op.pl.key || !s.canWrite(op.node.Key) || s.nested(op.node.ID) != nil) {
			if op.Kind == "move" {
				if err := r.same(op.node); err != nil {
					return fail(op, err)
				}
			}
			if brought(op, aside) {
				r.brought[op.pl] = true
			} else if err := r.aside(op); err != nil {
				return fail(op, err)
			} else {
				aside = append(aside, op)
			}
			continue
		}
		if op.Kind != "copy" || op.node.Key != op.pl.key || !s.canWrite(op.node.Key) || s.nested(op.node.ID) != nil || untouched(p, op) && !gi {
			continue
		}
		at := op.node
		if d := deleted(at); d != nil {
			at = d
		}
		dir, err := r.spared(op.node.Key, backend.Parent(at.Path))
		if err != nil {
			return fail(op, err)
		}
		st, err := r.stage(op.node.Key, dir)
		if err != nil {
			return fail(op, err)
		}
		l := loc{op.node.Key, st}
		if err := r.copyTree(op.node.Key, op.node.Path, op.node.Key, st); err != nil {
			r.leftIfThere(l)
			return fail(op, err)
		}
		r.staged[op.pl] = l
		r.left[l] = true
	}

	// 2. Moves out of a deleted directory: out of it first.
	for _, op := range p.Ops {
		if op.Kind != "move" || op.pl == nil || r.brought[op.pl] {
			continue
		}
		if _, ok := r.staged[op.pl]; ok {
			continue // its source is the edit's to delete
		}
		if d := deleted(op.node); d != nil {
			if err := r.evict(op.node, backend.Parent(d.Path)); err != nil {
				return fail(op, err)
			}
		}
	}

	// 3. The edits of the Editors (each made at once), then the deletes.
	for _, op := range p.Ops {
		j := op.edit
		if j == nil || j.done {
			continue
		}
		j.done = true
		if err := editorOf(s.backends[j.key]).Apply(r.ctx, j.edit); err != nil {
			return fail(op, err)
		}
		for _, o := range p.Ops {
			if o.edit == j {
				r.finish(o)
			}
		}
	}
	for _, op := range p.deletes {
		n := op.node
		if err := r.ctx.Err(); err != nil {
			return fail(op, err)
		}
		if err := r.same(n); err != nil {
			return fail(op, err)
		}
		var err error
		if op.Kind == "trash" {
			err = op.trash.Trash(r.ctx, s.backends[n.Key], n.Path)
		} else {
			err = r.removeTree(n.Key, n.Path)
		}
		if err != nil {
			return fail(op, err)
		}
		s.removed(n.Key, n.Path)
		r.finish(op)
	}

	// 4. The lines from the top: each parent is in place before what is
	// in it.
	for _, pl := range p.lines {
		op := ops[pl]
		if op == nil || op.edit != nil {
			continue
		}
		if err := r.ctx.Err(); err != nil {
			return fail(op, err)
		}
		key := pl.key
		if strings.Contains(pl.name, "/") {
			if err := r.mkdirAll(key, backend.Join(pl.cdir, backend.Parent(pl.name))); err != nil {
				return fail(op, err)
			}
		}
		switch pl.kind {
		case kNew:
			if err := r.ensureFree(key, pl.final, nil); err != nil {
				return fail(op, err)
			}
			w, err := r.writer(key)
			if err == nil {
				if pl.dir {
					err = w.Mkdir(r.ctx, pl.final)
				} else {
					_, err = w.Put(r.ctx, pl.final, strings.NewReader(""), backend.PutHint{Size: 0})
				}
			}
			if err != nil {
				return fail(op, err)
			}
		case kMove:
			n := s.nodes[pl.id]
			if n == nil {
				return fail(op, fmt.Errorf("%s is gone", op.Src))
			}
			if n.Key == key && n.Path == pl.final {
				break // evicted and back, or brought by the directory it is in
			}
			if r.brought[pl] && r.there(key, pl.final) {
				delete(r.pending, n.ID)
				break // brought by the line it is in, copied
			}
			if _, ok := r.staged[pl]; !ok {
				if err := r.same(n); err != nil {
					return fail(op, err)
				}
			}
			if err := r.ensureFree(key, pl.final, n); err != nil {
				return fail(op, err)
			}
			if l, ok := r.staged[pl]; ok {
				// Copied aside before the edit that deletes its
				// source (an Editor's): the source is not the
				// filer's to remove, but for one the edit left (it
				// was in the root a deleted host held, and the edit
				// deleted the host alone): moved, then.
				if err := r.move(l.key, l.path, key, pl.final); err != nil {
					return fail(op, err)
				}
				delete(r.left, l)
				if !r.editorGone(n) && r.there(n.Key, n.Path) {
					if err := r.removeTree(n.Key, n.Path); err != nil {
						return fail(op, err)
					}
				}
			} else if err := r.move(n.Key, n.Path, key, pl.final); err != nil {
				return fail(op, err)
			}
			s.moved(n.Key, n.Path, key, pl.final)
			delete(r.pending, n.ID)
			if op.SrcID != "" {
				// The ID there now (another, a copy into another
				// backend), for a buffer that follows the move.
				if e, err := s.backends[key].Stat(r.ctx, pl.final); err == nil {
					op.DstID = e.ID
				}
			}
		case kCopy:
			if r.brought[pl] && r.there(key, pl.final) {
				break // brought by the line it is in, copied
			}
			if err := r.ensureFree(key, pl.final, nil); err != nil {
				return fail(op, err)
			}
			if l, ok := r.staged[pl]; ok {
				if err := r.move(l.key, l.path, key, pl.final); err != nil {
					return fail(op, err)
				}
				delete(r.left, l)
			} else {
				n := s.nodes[pl.id]
				if n == nil {
					return fail(op, fmt.Errorf("%s is gone", op.Src))
				}
				if err := r.copyTree(n.Key, n.Path, key, pl.final); err != nil {
					return fail(op, err)
				}
			}
		}
		r.finish(op)
	}
	return nil
}

// untouched: nothing else of the plan changes what op copies (the entry,
// what it is in or what is in it) or makes something there, and its copy
// is not made inside it: it is copied straight to its place in step 4, not
// to a hidden name first and then moved (on a remote that cannot move on
// the server, a second copy).
func untouched(p *Plan, op *Op) bool {
	n := op.node
	overlaps := func(key, path string) bool {
		return key == n.Key && (backend.Within(path, n.Path) || backend.Within(n.Path, path))
	}
	if backend.Within(op.pl.final, n.Path) {
		return false
	}
	for _, o := range p.Ops {
		if o == op {
			continue
		}
		if o.edit != nil && o.edit.key == n.Key {
			return false
		}
		if o.Kind != "copy" && o.node != nil && overlaps(o.node.Key, o.node.Path) {
			return false
		}
		if o.pl != nil && overlaps(o.pl.key, o.pl.final) {
			return false
		}
	}
	return true
}

// destroyed: an Editor's edit of the plan deletes n, or deletes the host
// of a nest n is in, at any depth. What deleting a host does to the root
// it holds is its backend's (ghq trashes the clone, the mount list only
// unmounts), so a line of step 4 whose source is n may find nothing
// there: it is copied aside first.
func (r *run) destroyed(n *Node, seen map[int]bool) bool {
	if r.editorGone(n) {
		return true
	}
	for _, g := range r.plan.gone {
		if r.s.inGone(g, n.Key, n.Path) {
			return true
		}
	}
	if seen[n.ID] {
		return false // hosts nesting each other
	}
	seen[n.ID] = true
	for id, ns := range r.s.nests {
		h, t := r.s.nodes[id], r.s.nodes[ns.root]
		if h != nil && t != nil && t.Key == n.Key && backend.Within(n.Path, t.Path) && r.destroyed(h, seen) {
			return true
		}
	}
	return false
}

// goneIn: step 3 deletes something in what op copies (an Editor's edit,
// the root of a host deleted, or, the copy going to another backend, a
// delete: within one, the copy is made beside it first). The copy is of
// the entry as it is now.
func (r *run) goneIn(op *Op) bool {
	n := op.node
	in := func(key, p string) bool { return key == n.Key && backend.Within(p, n.Path) && p != n.Path }
	for _, o := range r.plan.Ops {
		if j := o.edit; j != nil && j.key == n.Key {
			for _, g := range j.edit.Gone {
				if in(j.key, g) {
					return true
				}
			}
		}
	}
	for _, g := range r.plan.gone {
		if r.s.holdsGone(g, n) {
			return true
		}
	}
	if op.pl.key != n.Key {
		for _, d := range r.plan.deletes {
			if in(d.node.Key, d.node.Path) {
				return true
			}
		}
	}
	return false
}

// editorGone: an Editor's edit of the plan deletes the entry n (its line
// is gone, or that of an entry it is in).
func (r *run) editorGone(n *Node) bool {
	for _, op := range r.plan.Ops {
		j := op.edit
		if j == nil || j.key != n.Key {
			continue
		}
		for _, g := range j.edit.Gone {
			if n.Path == g || backend.Within(n.Path, g) {
				return true
			}
		}
	}
	return false
}

// aside copies what op copies or moves to a hidden name in the backend
// it goes to, as it is now (step 1): its source is deleted by an
// Editor's edit of the plan. In step 4 the copy is put in place.
func (r *run) aside(op *Op) error {
	st, err := r.stageAt(op.pl)
	if err != nil {
		return err
	}
	l := loc{op.pl.key, st}
	if err := r.copyTree(op.node.Key, op.node.Path, op.pl.key, st); err != nil {
		r.leftIfThere(l)
		return err
	}
	r.staged[op.pl] = l
	r.left[l] = true
	return nil
}

// leftIfThere: a copy to the hidden name l that failed partway is said to
// be left there (Result.Left), if it made anything.
func (r *run) leftIfThere(l loc) {
	if r.there(l.key, l.path) {
		r.left[l] = true
	}
}

// stageAt is a free hidden name for where pl goes: beside it, or beside
// the nearest directory above it that is there (the ones between are
// made by the save), and that the save leaves where it is (spared).
func (r *run) stageAt(pl *pline) (string, error) {
	b := r.s.backends[pl.key]
	for dir := backend.Parent(pl.final); ; dir = backend.Parent(dir) {
		_, err := b.Stat(r.ctx, dir)
		if err == nil || dir == "" {
			if dir, err = r.spared(pl.key, dir); err != nil {
				return "", err
			}
			return r.stage(pl.key, dir)
		}
		if !isNotExist(err) {
			return "", err
		}
	}
}

// spared is dir, or the nearest directory above it, that nothing of the
// save takes along with what is in it (stirred): a copy made in step 1
// is made there. Not where step 3 deletes (an Editor deletes what is in
// the directory it deletes as it finds it then: the copy too, perhaps),
// nor in what a line moves or what step 1 copies (the copy would go with
// it, where it is not looked for, or be copied with it).
func (r *run) spared(key, dir string) (string, error) {
	for d := dir; ; d = backend.Parent(d) {
		if !r.stirred(key, d) {
			return d, nil
		}
		if d == "" {
			return "", fmt.Errorf("%s: no directory to copy to first that this save leaves where it is", r.s.display(key, dir))
		}
	}
}

// stirred: the directory (key, dir) is in, or is, what the save deletes
// (an Editor's edit by its line, or by the same local directory; the
// root of a host deleted; a delete), what a line moves, or what step 1
// copies.
func (r *run) stirred(key, dir string) bool {
	ld := r.s.localPath(key, dir)
	in := func(k, p string) bool {
		if k == key && backend.Within(dir, p) {
			return true
		}
		if ld == "" {
			return false
		}
		for _, lp := range r.s.localPaths(k, p) {
			if backend.Within(ld, lp) {
				return true
			}
		}
		return false
	}
	for _, o := range r.plan.Ops {
		if j := o.edit; j != nil {
			for _, g := range j.edit.Gone {
				if in(j.key, g) {
					return true
				}
			}
			continue
		}
		if o.pl != nil && o.node != nil && (o.Kind == "move" || o.Kind == "copy") && in(o.node.Key, o.node.Path) {
			return true
		}
	}
	for _, d := range r.plan.deletes {
		if in(d.node.Key, d.node.Path) {
			return true
		}
	}
	for _, g := range r.plan.gone {
		if r.s.inGone(g, key, dir) {
			return true
		}
	}
	return false
}

// brought: the source of op is in the source of a line copied aside
// before it, and goes where that copy brings what is in it (the same
// place in its destination). It is brought along, not copied aside too.
func brought(op *Op, aside []*Op) bool {
	n := op.node
	for _, o := range aside {
		m := o.node
		if m != n && m.Key == n.Key && backend.Within(n.Path, m.Path) &&
			op.pl.key == o.pl.key && op.pl.final == backend.Join(o.pl.final, n.Path[len(m.Path):]) {
			return true
		}
	}
	return false
}

// there: the entry (key, p) is there.
func (r *run) there(key, p string) bool {
	_, err := r.s.backends[key].Stat(r.ctx, p)
	return err == nil
}

// stage returns a free hidden name in dir.
func (r *run) stage(key, dir string) (string, error) {
	b := r.s.backends[key]
	for {
		r.n++
		p := backend.Join(dir, fmt.Sprintf(".goda-filer-%s-%d", r.tag, r.n))
		_, err := b.Stat(r.ctx, p)
		if isNotExist(err) {
			return p, nil
		}
		if err != nil {
			return "", err
		}
	}
}

// same checks, just before a step renames, moves or deletes the entry
// of n by its path, that the entry there is still the one n was read
// as (Session.sameEntry), the backend asked now (backend.Fresh).
func (r *run) same(n *Node) error {
	return r.s.sameEntry(backend.Fresh(r.ctx), n)
}

// evict moves n out of the way, to a hidden name in dir; it is moved to
// its place later.
func (r *run) evict(n *Node, dir string) error {
	if err := r.same(n); err != nil {
		return err
	}
	st, err := r.stage(n.Key, dir)
	if err != nil {
		return err
	}
	if err := r.move(n.Key, n.Path, n.Key, st); err != nil {
		return err
	}
	r.s.moved(n.Key, n.Path, n.Key, st)
	r.left[loc{n.Key, st}] = true
	return nil
}

// ensureFree makes sure that p does not exist: an entry there that is still
// to move elsewhere is moved out of the way. self is the entry going to p
// (a move), which may already be there under another case.
func (r *run) ensureFree(key, p string, self *Node) error {
	b := r.s.backends[key]
	_, err := b.Stat(r.ctx, p)
	if isNotExist(err) {
		return nil
	}
	if errors.Is(err, fs.ErrExist) {
		// The name is two entries' (backend.Entry.Ref): each moved out of
		// the way, if each is still to move elsewhere.
		ns, _, known := r.s.occupants(r.ctx, key, p)
		if !known || slices.ContainsFunc(ns, func(n *Node) bool { return !r.pending[n.ID] }) {
			return fmt.Errorf("%s: %w", r.s.display(key, p), err)
		}
		for _, n := range ns {
			if err := r.evict(n, backend.Parent(p)); err != nil {
				return err
			}
		}
		return nil
	}
	if err != nil {
		return err
	}
	if self != nil && self.Key == key && self.Path == p {
		return nil
	}
	if occ := r.s.lookup(key, p); occ != nil && r.pending[occ.ID] {
		if err := r.evict(occ, backend.Parent(p)); err != nil {
			return err
		}
		return nil
	}
	if self != nil && self.Key == key && strings.EqualFold(self.Path, p) {
		// A rename of the case on a case-insensitive backend: through a
		// hidden name.
		return r.evict(self, backend.Parent(self.Path))
	}
	return fmt.Errorf("%s: %w", r.s.display(key, p), fs.ErrExist)
}

func (r *run) mkdirAll(key, dir string) error {
	if dir == "" {
		return nil
	}
	b := r.s.backends[key]
	e, err := b.Stat(r.ctx, dir)
	if err == nil {
		if e.Type != backend.Dir && !e.LinkDir {
			return fmt.Errorf("%s is not a directory", r.s.display(key, dir))
		}
		return nil
	}
	if !isNotExist(err) {
		return err
	}
	if err := r.mkdirAll(key, backend.Parent(dir)); err != nil {
		return err
	}
	w, err := r.writer(key)
	if err != nil {
		return err
	}
	return w.Mkdir(r.ctx, dir)
}

// writer is the Writer of the backend of key, or an error when it cannot
// be changed.
func (r *run) writer(key string) (backend.Writer, error) {
	w, ok := backend.Writable(r.s.backends[key])
	if !ok {
		return nil, fmt.Errorf("%s: %w", r.s.display(key, ""), backend.ErrReadOnly)
	}
	return w, nil
}

// move moves (k1, p1) to (k2, p2): within a backend by its Mover, else by
// a copy and a remove.
func (r *run) move(k1, p1, k2, p2 string) error {
	if k1 == k2 && p1 != p2 && p1 != "" && backend.Within(p2, p1) {
		return fmt.Errorf("cannot move %s into itself (%s)", r.s.display(k1, p1), r.s.display(k2, p2))
	}
	if k1 == k2 {
		if m, ok := backend.As[backend.Mover](r.s.backends[k1]); ok {
			err := m.Move(r.ctx, p1, p2)
			if !errors.Is(err, backend.ErrNotSupported) {
				return err
			}
		}
	}
	if err := r.copyTree(k1, p1, k2, p2); err != nil {
		return err
	}
	return r.removeTree(k1, p1)
}

// copyTree copies (k1, p1) to (k2, p2), a file or a directory with its
// contents. The files of a directory are copied copyJobs at a time (the
// directories one after the other, each before what is in it).
func (r *run) copyTree(k1, p1, k2, p2 string) error {
	g, ctx := errgroup.WithContext(r.ctx)
	g.SetLimit(copyJobs)
	err := r.copyIn(ctx, g, k1, r.s.backends[k1], p1, k2, p2, nil)
	if werr := g.Wait(); err == nil {
		err = werr
	}
	return err
}

// copyJobs is how many files a copy of a directory copies at once.
const copyJobs = 4

// copyIn copies the entry p1 of the backend b1 (of key k1) to (k2, p2): a
// directory now, the files in it in g. An entry that holds a root
// (backend.Nester) is that root: it is asked of the backend (held), not of
// the nodes of the session, as a tree that is copied holds entries that
// were never shown, whose nests were never opened; so it is never copied
// as the empty directory the backend lists. path is what is being copied
// on the way down: the entries, and the roots they hold.
func (r *run) copyIn(ctx context.Context, g *errgroup.Group, k1 string, b1 backend.Backend, p1, k2, p2 string, path []loc) error {
	path = append(slices.Clip(path), loc{k1, p1})
	if root, ok, err := r.held(ctx, b1, p1); err != nil {
		return err
	} else if ok {
		// A root that is one of the entries being copied, or that is
		// above one, holds them: copied, they would be copied again,
		// without end.
		for _, c := range path {
			if c.key == root.Key && backend.Within(c.path, root.Dir) {
				return fmt.Errorf("cannot copy %s: it holds %s, which holds it already (a cycle)", r.s.display(k1, p1), r.s.display(root.Key, root.Dir))
			}
		}
		path = append(path, loc{root.Key, root.Dir})
		k1, b1, p1 = root.Key, root.B, root.Dir
	}
	if k1 == k2 && backend.Within(p2, p1) {
		return fmt.Errorf("cannot copy %s into itself (%s)", r.s.display(k1, p1), r.s.display(k2, p2))
	}
	e, err := b1.Stat(ctx, p1)
	if err != nil {
		return err
	}
	if e.Type != backend.Dir {
		return r.copyOne(ctx, k1, b1, p1, k2, p2)
	}
	// A directory of a Nester is copied entry by entry: what its entries
	// hold is not its Copier's to know.
	if k1 == k2 && !isNester(b1) {
		if c, ok := backend.As[backend.Copier](b1); ok {
			err := c.Copy(ctx, p1, p2)
			if !errors.Is(err, backend.ErrNotSupported) {
				return err
			}
		}
	}
	w2, err := r.writer(k2)
	if err != nil {
		return err
	}
	es, err := b1.List(ctx, p1)
	if err != nil {
		return err
	}
	// Two entries of one name would be copied to one path: the second
	// copy would find the first there. Said before anything is made.
	for name := range repeated(es) {
		return fmt.Errorf("%s holds two entries named %q, which an entry by entry copy cannot keep both of: %w", r.s.display(k1, p1), name, backend.ErrNotSupported)
	}
	if err := w2.Mkdir(ctx, p2); err != nil {
		return err
	}
	for _, c := range es {
		c1, c2 := backend.Join(p1, c.Elem()), backend.Join(p2, c.Name)
		// A directory, or an entry that holds a root, now (in order);
		// a file in g.
		if _, holds, _ := r.s.holds(b1, c1); c.Type == backend.Dir || holds {
			if err := r.copyIn(ctx, g, k1, b1, c1, k2, c2, path); err != nil {
				return err
			}
			continue
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		g.Go(func() error { return r.copyOne(ctx, k1, b1, c1, k2, c2) })
	}
	return nil
}

// copyOne copies the entry p1 of b1 (of key k1) that is not a directory.
func (r *run) copyOne(ctx context.Context, k1 string, b1 backend.Backend, p1, k2, p2 string) error {
	e, err := b1.Stat(ctx, p1)
	if err != nil {
		return err
	}
	if k1 == k2 {
		if c, ok := backend.As[backend.Copier](b1); ok {
			err := c.Copy(ctx, p1, p2)
			if !errors.Is(err, backend.ErrNotSupported) {
				return err
			}
		}
	}
	return r.copyEntry(ctx, e, k1, b1, p1, k2, p2)
}

// copyEntry copies e, the entry (k1, p1) that is not a directory, through
// Open and Put (or as a link).
func (r *run) copyEntry(ctx context.Context, e backend.Entry, k1 string, b1 backend.Backend, p1, k2, p2 string) error {
	b2 := r.s.backends[k2]
	w2, err := r.writer(k2)
	if err != nil {
		return err
	}
	switch e.Type {
	case backend.Symlink:
		l1, ok1 := backend.As[backend.Linker](b1)
		l2, ok2 := backend.As[backend.Symlinker](b2)
		if ok1 && ok2 {
			t, err := l1.Readlink(ctx, p1)
			if err != nil {
				return err
			}
			return l2.Symlink(ctx, t, p2)
		}
		if e.LinkDir {
			return fmt.Errorf("%s: cannot copy a link to a directory here: %w", r.s.display(k1, p1), backend.ErrNotSupported)
		}
	case backend.Other:
		return fmt.Errorf("%s: cannot copy a special file: %w", r.s.display(k1, p1), backend.ErrNotSupported)
	}
	rc, err := b1.Open(ctx, p1)
	if err != nil {
		return err
	}
	defer rc.Close()
	_, err = w2.Put(ctx, p2, rc, backend.PutHint{Size: e.Size, ModTime: e.ModTime, Mode: e.Mode})
	return err
}

// held is the root that the entry p of the backend b holds
// (backend.Nester): ok is false where it holds none. Its root is opened
// now when its nest was not (kept for the save: one spec, one opening),
// and it is an error when it cannot be: the copy fails, rather than
// make an empty directory where the root should be.
func (r *run) held(ctx context.Context, b backend.Backend, p string) (backend.Root, bool, error) {
	spec, ok, err := r.s.holds(b, p)
	if !ok {
		return backend.Root{}, false, nil
	}
	if err != nil {
		return backend.Root{}, false, err
	}
	if root, ok := r.roots[spec]; ok {
		return root, true, nil
	}
	root, _, err := r.s.heldRoot(ctx, spec)
	if err != nil {
		return backend.Root{}, false, err
	}
	if r.roots == nil {
		r.roots = map[string]backend.Root{}
	}
	r.roots[spec] = root
	return root, true, nil
}

// removeTree removes (k, p) with its contents, for good. The entry of a
// nest is removed as the entry alone: what it holds is not its backend's
// (what deleting it does is the backend's own to do).
func (r *run) removeTree(k, p string) error {
	b := r.s.backends[k]
	if pu, ok := backend.As[backend.Purger](b); ok {
		e, err := b.Stat(r.ctx, p)
		if err != nil {
			return err
		}
		if e.Type == backend.Dir {
			err := pu.RemoveAll(r.ctx, p)
			if !errors.Is(err, backend.ErrNotSupported) {
				return err
			}
		}
	}
	e, err := b.Stat(r.ctx, p)
	if err != nil {
		return err
	}
	if _, holds, _ := r.s.holds(b, p); e.Type == backend.Dir && !holds {
		es, err := b.List(r.ctx, p)
		if err != nil {
			return err
		}
		for _, c := range es {
			if err := r.removeTree(k, backend.Join(p, c.Elem())); err != nil {
				return err
			}
		}
	}
	w, err := r.writer(k)
	if err != nil {
		return err
	}
	return w.Remove(r.ctx, p)
}
