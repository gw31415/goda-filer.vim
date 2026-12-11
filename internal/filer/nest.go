package filer

import (
	"context"
	"errors"
	"fmt"
	"strings"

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
// backend.LocalNester): ok when it holds one, even one whose spec cannot
// be given (holds says why). Locked.
func (s *Session) nestSpec(n *Node) (string, bool) {
	spec, ok, _ := s.holds(s.backends[n.Key], n.Path)
	return spec, ok
}

// holds is the spec of the root that the entry p of b holds: a Nester's
// spec, or the spec of the local directory of a LocalNester, in the domain
// of the LocalOpener of the options that serves it (localSpec). ok with an
// error: the entry holds a root that cannot be opened, for that reason.
func (s *Session) holds(b backend.Backend, p string) (spec string, ok bool, err error) {
	if nb, ok := backend.As[backend.Nester](b); ok {
		spec, ok := nb.Nest(p)
		return spec, ok, nil
	}
	ln, ok := backend.As[backend.LocalNester](b)
	if !ok {
		return "", false, nil
	}
	dir, ok := ln.NestLocal(p)
	if !ok {
		return "", false, nil
	}
	spec, err = s.localSpec(dir)
	return spec, true, err
}

// localSpec is the spec of the local directory dir: in the domain of the
// LocalOpener of the options that serves it. An error when none does, or
// more than one (which is meant cannot be told).
func (s *Session) localSpec(dir string) (string, error) {
	var specs, domains []string
	for _, d := range s.opts.domainNames() {
		if lo, ok := s.opts.Backends[d].(backend.LocalOpener); ok {
			if p, ok := lo.LocalRoot(dir); ok {
				specs, domains = append(specs, d+":"+p), append(domains, d)
			}
		}
	}
	switch len(specs) {
	case 0:
		return "", fmt.Errorf("%s is a local directory, and no backend of the local files (local.Opener) is given that serves it", dir)
	case 1:
		return specs[0], nil
	}
	return "", fmt.Errorf("%s is a local directory served by more than one backend of the local files (%s): give local.Opener one domain", dir, strings.Join(domains, ", "))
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
	spec, ok, err := s.holds(s.backends[n.Key], n.Path)
	if !ok {
		return nil, fmt.Errorf("%s holds no root", s.display(n.Key, n.Path))
	}
	if err != nil {
		return nil, err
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
	t.named(e)
	s.nests[id] = nest{spec: spec, root: t.ID}
	s.nestOf[t.ID] = id
	return t, nil
}

// heldRoot is the root a spec holds, opened: it must be a directory (or a
// link to one), else an error. The nests of the session and the copies of
// a save (run.held) open their roots by it. Called with s.mu held.
func (s *Session) heldRoot(ctx context.Context, spec string) (backend.Root, backend.Entry, error) {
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

// unnest is the root that n holds, and the root that one holds, and so on
// (n itself when it holds none): what opening the spec of n shows. The
// nests are opened (kept), so that the parent of the root is the parent of
// n (parentOf). Roots that hold each other in a ring have no end: the
// root of the ring reached first then (n itself, when n is in the ring).
// s.mu is held, and let go around the openers.
func (s *Session) unnest(ctx context.Context, n *Node) (*Node, error) {
	seen := map[int]bool{n.ID: true}
	for depth := 0; ; depth++ {
		if _, ok := s.nestSpec(n); !ok {
			return n, nil
		}
		if depth == maxNest {
			return nil, fmt.Errorf("%s: roots nested more than %d deep", s.display(n.Key, n.Path), maxNest)
		}
		t, err := s.openNest(ctx, n, true)
		if err != nil {
			return nil, err
		}
		if seen[t.ID] {
			return t, nil
		}
		seen[t.ID] = true
		n = t
	}
}

// Adopt makes the entry via the host of the root that buf shows, when via
// holds that root (or holds one that holds it, unnest): the root's parent
// is then via's (parentOf), as when via was opened. Nothing when via holds
// another root or none, or cannot be opened: the root's parent stays its
// own (false). The nests opened on the way are kept, as an expand of via
// keeps them. The Lua side gives via when it shows the root for via (the
// entry entered while a buffer shows its root, or a buffer read again on a
// new Go side). Openers run with s.mu let go.
func (s *Session) Adopt(ctx context.Context, buf int, via string) bool {
	r, err := s.openRoot(ctx, via)
	if err != nil {
		return false
	}
	if _, ok, err := s.holds(r.B, r.Dir); !ok || err != nil {
		return false
	}
	e, err := r.B.Stat(ctx, r.Dir)
	if err != nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.views[buf]; !ok {
		return false
	}
	s.backends[r.Key] = r.B
	typ := e.Type
	if e.Type == backend.Dir || e.LinkDir {
		typ = backend.Dir
	}
	n := s.node(r.Key, r.Dir, typ, e.LinkDir)
	n.named(e)
	root, err := s.unnest(ctx, n)
	v, ok := s.views[buf]
	if err != nil || !ok || root.ID != v.Root {
		return false
	}
	// Each root on the way down from via is hosted by the one above it,
	// even where another host opened it since (nested kept it as it was).
	for depth := 0; n != root && depth <= maxNest; depth++ {
		t := s.nested(n.ID)
		if t == nil {
			return false
		}
		s.nestOf[t.ID] = n.ID
		n = t
	}
	return n == root
}

// maxNest: how deep unnest goes (a backend whose roots hold new roots
// without end).
const maxNest = 32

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
// name of n there, and the entry there that is n (or its host; 0 for
// none known): the parent of its path, else the parent the backend gives
// its root (backend.Neighbor), else, for a nested root, the parent of its
// host. Where roots nest each other (A: holds B:, B: holds A:), it goes
// up no further than once. Locked.
func (s *Session) parentOf(n *Node) (spec, name string, id int, ok bool) {
	for seen := map[int]bool{n.ID: true}; ; {
		h := s.hostOf(n.ID)
		if h == nil || seen[h.ID] {
			break
		}
		seen[h.ID] = true
		n = h
	}
	if n.Path != "" {
		return s.display(n.Key, backend.Parent(n.Path)), n.Name, n.ID, true
	}
	if nb, ok := backend.As[backend.Neighbor](s.backends[n.Key]); ok {
		spec, name, ok := nb.Parent()
		return spec, name, 0, ok
	}
	return "", "", 0, false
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
