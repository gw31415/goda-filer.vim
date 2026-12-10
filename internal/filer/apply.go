package filer

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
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
	left    map[loc]bool
	tag     string
	n       int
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
		left: map[loc]bool{}, tag: hex.EncodeToString(b)}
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
	// directory they are in).
	for _, op := range p.Ops {
		if op.Kind != "copy" || op.node.Key != op.pl.key || !s.canWrite(op.node.Key) || s.nested(op.node.ID) != nil || untouched(p, op) {
			continue
		}
		at := op.node
		if d := deleted(at); d != nil {
			at = d
		}
		st, err := r.stage(op.node.Key, backend.Parent(at.Path))
		if err != nil {
			return fail(op, err)
		}
		if err := r.copyTree(op.node.Key, op.node.Path, op.node.Key, st); err != nil {
			return fail(op, err)
		}
		l := loc{op.node.Key, st}
		r.staged[op.pl] = l
		r.left[l] = true
	}

	// 2. Moves out of a deleted directory: out of it first.
	for _, op := range p.Ops {
		if op.Kind != "move" {
			continue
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
			if err := r.ensureFree(key, pl.final, n); err != nil {
				return fail(op, err)
			}
			if n.Key == key && n.Path == pl.final {
				break // evicted and back
			}
			if err := r.move(n.Key, n.Path, key, pl.final); err != nil {
				return fail(op, err)
			}
			s.moved(n.Key, n.Path, key, pl.final)
			delete(r.pending, n.ID)
		case kCopy:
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

// evict moves n out of the way, to a hidden name in dir; it is moved to
// its place later.
func (r *run) evict(n *Node, dir string) error {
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
// directories one after the other, each before what is in it). The entry
// of a nest is the root it holds (opened).
func (r *run) copyTree(k1, p1, k2, p2 string) error {
	if n := r.s.lookup(k1, p1); n != nil {
		if t := r.s.nested(n.ID); t != nil {
			k1, p1 = t.Key, t.Path
		}
	}
	g, ctx := errgroup.WithContext(r.ctx)
	g.SetLimit(copyJobs)
	err := r.copyIn(ctx, g, k1, p1, k2, p2)
	if werr := g.Wait(); err == nil {
		err = werr
	}
	return err
}

// copyJobs is how many files a copy of a directory copies at once.
const copyJobs = 4

// copyIn copies (k1, p1) to (k2, p2): a directory now, the files in it in
// g.
func (r *run) copyIn(ctx context.Context, g *errgroup.Group, k1, p1, k2, p2 string) error {
	b1 := r.s.backends[k1]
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
	w2, err := r.writer(k2)
	if err != nil {
		return err
	}
	if e.Type == backend.Dir {
		if err := w2.Mkdir(ctx, p2); err != nil {
			return err
		}
		es, err := b1.List(ctx, p1)
		if err != nil {
			return err
		}
		for _, c := range es {
			c1, c2 := backend.Join(p1, c.Name), backend.Join(p2, c.Name)
			if c.Type == backend.Dir {
				if err := r.copyIn(ctx, g, k1, c1, k2, c2); err != nil {
					return err
				}
				continue
			}
			if ctx.Err() != nil {
				return ctx.Err()
			}
			g.Go(func() error { return r.copyOne(ctx, k1, c1, k2, c2) })
		}
		return nil
	}
	return r.copyEntry(ctx, e, k1, p1, k2, p2)
}

// copyOne copies the entry (k1, p1) that is not a directory.
func (r *run) copyOne(ctx context.Context, k1, p1, k2, p2 string) error {
	b1 := r.s.backends[k1]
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
	return r.copyEntry(ctx, e, k1, p1, k2, p2)
}

// copyEntry copies e, the entry (k1, p1) that is not a directory, through
// Open and Put (or as a link).
func (r *run) copyEntry(ctx context.Context, e backend.Entry, k1, p1, k2, p2 string) error {
	b1, b2 := r.s.backends[k1], r.s.backends[k2]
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

// removeTree removes (k, p) with its contents, for good.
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
	if e.Type == backend.Dir {
		es, err := b.List(r.ctx, p)
		if err != nil {
			return err
		}
		for _, c := range es {
			if err := r.removeTree(k, backend.Join(p, c.Name)); err != nil {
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
