package filer

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"strings"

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
	b := make([]byte, 4)
	_, _ = rand.Read(b)
	r := &run{s: s, ctx: ctx, pending: map[int]bool{}, staged: map[*pline]loc{},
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
		if op.Kind != "copy" || op.node.Key != op.pl.view.Key || s.backends[op.node.Key].Info().ReadOnly {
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

	// 3. The arrangements (each made at once), relabels, then deletes.
	for _, op := range p.Ops {
		j := op.arrange
		if op.Kind != "arrange" || j.done {
			continue
		}
		j.done = true
		if err := s.backends[j.key].(backend.Arranger).Arrange(r.ctx, j.arr); err != nil {
			return fail(op, err)
		}
		for _, o := range p.Ops {
			if o.arrange == j {
				o.Status = "done"
			}
		}
	}
	for _, op := range p.Ops {
		if op.Kind != "relabel" {
			continue
		}
		n := op.node
		if err := s.backends[n.Key].(backend.Labeler).Relabel(r.ctx, n.Path, op.From, op.To); err != nil {
			return fail(op, err)
		}
		n.Label = op.To
		op.Status = "done"
	}
	for _, op := range p.deletes {
		n := op.node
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
		op.Status = "done"
	}

	// 4. The lines from the top: each parent is in place before what is
	// in it.
	for _, pl := range p.lines {
		op := ops[pl]
		if op == nil || op.Kind == "relabel" || op.Kind == "arrange" {
			continue
		}
		key := pl.view.Key
		b := s.backends[key]
		if strings.Contains(pl.name, "/") {
			parent := pl.view.Root
			base := s.nodes[parent].Path
			if pl.parent != nil {
				base = pl.parent.final
			}
			if err := r.mkdirAll(key, backend.Join(base, backend.Parent(pl.name))); err != nil {
				return fail(op, err)
			}
		}
		switch pl.kind {
		case kNew:
			if err := r.ensureFree(key, pl.final, nil); err != nil {
				return fail(op, err)
			}
			var err error
			if pl.dir {
				err = b.Mkdir(r.ctx, pl.final)
			} else {
				_, err = b.Put(r.ctx, pl.final, strings.NewReader(""), backend.PutHint{Size: 0})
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
		op.Status = "done"
	}
	return nil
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
	return b.Mkdir(r.ctx, dir)
}

// move moves (k1, p1) to (k2, p2): within a backend by its Mover, else by
// a copy and a remove.
func (r *run) move(k1, p1, k2, p2 string) error {
	if k1 == k2 && p1 != p2 && p1 != "" && backend.Within(p2, p1) {
		return fmt.Errorf("cannot move %s into itself (%s)", r.s.display(k1, p1), r.s.display(k2, p2))
	}
	if k1 == k2 {
		if m, ok := r.s.backends[k1].(backend.Mover); ok {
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
// contents.
func (r *run) copyTree(k1, p1, k2, p2 string) error {
	b1, b2 := r.s.backends[k1], r.s.backends[k2]
	e, err := b1.Stat(r.ctx, p1)
	if err != nil {
		return err
	}
	if k1 == k2 {
		if c, ok := b1.(backend.Copier); ok {
			err := c.Copy(r.ctx, p1, p2)
			if !errors.Is(err, backend.ErrNotSupported) {
				return err
			}
		}
	}
	switch e.Type {
	case backend.Dir:
		if err := b2.Mkdir(r.ctx, p2); err != nil {
			return err
		}
		es, err := b1.List(r.ctx, p1)
		if err != nil {
			return err
		}
		for _, c := range es {
			if err := r.copyTree(k1, backend.Join(p1, c.Name), k2, backend.Join(p2, c.Name)); err != nil {
				return err
			}
		}
		return nil
	case backend.Symlink:
		l1, ok1 := b1.(backend.Linker)
		l2, ok2 := b2.(backend.Linker)
		if ok1 && ok2 {
			t, err := l1.Readlink(r.ctx, p1)
			if err != nil {
				return err
			}
			return l2.Symlink(r.ctx, t, p2)
		}
		if e.LinkDir {
			return fmt.Errorf("%s: cannot copy a link to a directory here: %w", r.s.display(k1, p1), backend.ErrNotSupported)
		}
	case backend.Other:
		return fmt.Errorf("%s: cannot copy a special file: %w", r.s.display(k1, p1), backend.ErrNotSupported)
	}
	rc, err := b1.Open(r.ctx, p1)
	if err != nil {
		return err
	}
	defer rc.Close()
	_, err = b2.Put(r.ctx, p2, rc, backend.PutHint{Size: e.Size, ModTime: e.ModTime, Mode: e.Mode})
	return err
}

// removeTree removes (k, p) with its contents, for good.
func (r *run) removeTree(k, p string) error {
	b := r.s.backends[k]
	if pu, ok := b.(backend.Purger); ok {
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
	return b.Remove(r.ctx, p)
}
