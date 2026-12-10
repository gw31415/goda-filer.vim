package filer

import (
	"context"
	"errors"
	"fmt"

	"github.com/gw31415/goda-filer.vim/backend"
)

// Nests: a directory of a backend.Nester holds the root of another
// backend in place. Its line is its own entry (a node of its backend, the
// host); the lines under it are the entries of the root it holds (nodes of
// the other backend), as if they were in it. The root is opened when the
// host is first expanded, and kept (nests) while its spec is the same.

// nest is the root a host holds, once opened.
type nest struct {
	spec string
	root int // the node of the root
}

// errCycle: the root of a nest is shown above it already.
var errCycle = errors.New("shown above already: not opened again (a cycle)")

// nestSpec is the spec of the root that the node n holds (backend.Nester,
// backend.LocalNester). Locked.
func (s *Session) nestSpec(n *Node) (string, bool) {
	return s.holds(s.backends[n.Key], n.Path)
}

// holds is the spec of the root that the entry p of b holds: a Nester's
// spec, or the spec of the local directory of a LocalNester, in the domain
// of the LocalOpener of the options (noLocal when none is given: the entry
// holds a root that cannot be opened).
func (s *Session) holds(b backend.Backend, p string) (string, bool) {
	if nb, ok := backend.As[backend.Nester](b); ok {
		return nb.Nest(p)
	}
	ln, ok := backend.As[backend.LocalNester](b)
	if !ok {
		return "", false
	}
	dir, ok := ln.NestLocal(p)
	if !ok {
		return "", false
	}
	return s.localSpec(dir), true
}

// noLocal is the spec of a local directory where the options give no
// backend.LocalOpener (heldRoot says so).
const noLocal = ""

// localSpec is the spec of the local directory dir: in the domain of the
// first LocalOpener of the options (by name) that serves it, noLocal when
// none does.
func (s *Session) localSpec(dir string) string {
	for _, d := range s.opts.domainNames() {
		if lo, ok := s.opts.Backends[d].(backend.LocalOpener); ok {
			if p, ok := lo.LocalRoot(dir); ok {
				return d + ":" + p
			}
		}
	}
	return noLocal
}

// isNester: the entries of b may hold roots (backend.Nester,
// backend.LocalNester).
func isNester(b backend.Backend) bool {
	if _, ok := backend.As[backend.Nester](b); ok {
		return true
	}
	_, ok := backend.As[backend.LocalNester](b)
	return ok
}

// nested is the root the node id holds, when it was opened (nil else).
// Locked.
func (s *Session) nested(id int) *Node {
	n, ok := s.nodes[id]
	if !ok {
		return nil
	}
	ns, ok := s.nests[id]
	if !ok {
		return nil
	}
	if spec, ok := s.nestSpec(n); !ok || spec != ns.spec {
		return nil
	}
	return s.nodes[ns.root]
}

// openNest opens the root that the node n holds (kept once opened). With
// unlock, s.mu is let go around the opener and the backend (a listing);
// else it is held (a plan, a save). Called with s.mu held.
func (s *Session) openNest(ctx context.Context, n *Node, unlock bool) (*Node, error) {
	spec, ok := s.nestSpec(n)
	if !ok {
		return nil, fmt.Errorf("%s holds no root", s.display(n.Key, n.Path))
	}
	if t := s.nested(n.ID); t != nil {
		return t, nil
	}
	id := n.ID
	if unlock {
		s.mu.Unlock()
	}
	r, e, err := s.heldRoot(ctx, spec)
	if unlock {
		s.mu.Lock()
	}
	if err != nil {
		return nil, err
	}
	if _, ok := s.nodes[id]; !ok {
		return nil, fmt.Errorf("%s is gone", s.display(n.Key, n.Path))
	}
	if r.Key == n.Key && backend.Within(n.Path, r.Dir) {
		return nil, fmt.Errorf("%s: %w", spec, errCycle)
	}
	s.backends[r.Key] = r.B
	t := s.node(r.Key, r.Dir, backend.Dir, e.LinkDir)
	s.nests[id] = nest{spec: spec, root: t.ID}
	s.nestOf[t.ID] = id
	return t, nil
}

// heldRoot is the root a spec holds, opened: it must be a directory (or a
// link to one), else an error. The nests of the session and the copies of
// a save (run.held) open their roots by it. Called with s.mu held.
func (s *Session) heldRoot(ctx context.Context, spec string) (backend.Root, backend.Entry, error) {
	if spec == noLocal {
		return backend.Root{}, backend.Entry{}, errors.New("a local directory, and no backend of the local files is given (local.Opener)")
	}
	r, err := s.openRoot(ctx, spec)
	if err != nil {
		return backend.Root{}, backend.Entry{}, err
	}
	e, err := r.B.Stat(ctx, r.Dir)
	if err != nil {
		return backend.Root{}, backend.Entry{}, fmt.Errorf("%s: %w", spec, err)
	}
	if e.Type != backend.Dir && !e.LinkDir {
		return backend.Root{}, backend.Entry{}, fmt.Errorf("%s: not a directory", spec)
	}
	return r, e, nil
}

// cycle: the root t, nested under the containers above (the root of the
// view, the directories and the nested roots on the way down), would show
// one of them again inside itself.
func cycle(t *Node, above []*Node) bool {
	for _, c := range above {
		if c.Key == t.Key && backend.Within(c.Path, t.Path) {
			return true
		}
	}
	return false
}

// nestMark is the mark of the line of a host whose root cannot be shown:
// why, as an error.
func nestMark(err error) backend.Mark {
	return backend.Mark{Text: err.Error(), Group: "DiagnosticError"}
}

// hostOf is the node that holds the root node id (it was nested), or nil.
// It is the root recorded when the nest was opened, as long as the host
// is not opened with another: what the buffers show under the host is
// this root, whether it can be opened still or not. Locked.
func (s *Session) hostOf(id int) *Node {
	h, ok := s.nestOf[id]
	if !ok {
		return nil
	}
	if ns, ok := s.nests[h]; !ok || ns.root != id || s.nodes[h] == nil {
		return nil
	}
	return s.nodes[h]
}

// parentOf is the spec of the directory that holds the node n, with the
// name of n there: the parent of its path, else the parent the backend
// gives its root (backend.Neighbor), else, for a nested root, the parent
// of its host. Where roots nest each other (A: holds B:, B: holds A:),
// it goes up no further than once. Locked.
func (s *Session) parentOf(n *Node) (spec, name string, ok bool) {
	for seen := map[int]bool{n.ID: true}; ; {
		h := s.hostOf(n.ID)
		if h == nil || seen[h.ID] {
			break
		}
		seen[h.ID] = true
		n = h
	}
	if n.Path != "" {
		return s.display(n.Key, backend.Parent(n.Path)), backend.Base(n.Path), true
	}
	if nb, ok := backend.As[backend.Neighbor](s.backends[n.Key]); ok {
		return nb.Parent()
	}
	return "", "", false
}

// forgetNests forgets the nests of the node id, gone.
func (s *Session) forgetNests(id int) {
	if ns, ok := s.nests[id]; ok {
		if s.nestOf[ns.root] == id {
			delete(s.nestOf, ns.root)
		}
		delete(s.nests, id)
	}
	delete(s.nestOf, id)
}
