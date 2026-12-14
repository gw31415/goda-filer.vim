package rclonefs_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	iofs "io/fs"
	"os"
	"path"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rclone/rclone/backend/overview"
	"github.com/rclone/rclone/fs"
	"github.com/rclone/rclone/fs/config/configmap"
	"github.com/rclone/rclone/fs/hash"

	"github.com/gw31415/goda-filer.vim/backend"
	"github.com/gw31415/goda-filer.vim/internal/filer"
	"github.com/gw31415/goda-filer.vim/plugins/local"
	"github.com/gw31415/goda-filer.vim/plugins/rclonefs"
)

// The rclone backend gfvtwins is a remote that holds its entries by ID,
// as Google Drive does, so that a folder can hold two of one name: a path
// is found by names, each the first entry of it (by ID). Its option
// root_folder_id roots it at a folder, as Drive's, and its root is not
// removed nor moved (as Drive's: a purge of it does nothing). The
// backend gfvtwinsflat is it without root_folder_id. Its option store
// names the entries (one per test); it lists a part per entry (ListP).
func init() {
	for _, name := range []string{"gfvtwins", "gfvtwinsflat"} {
		opts := []fs.Option{{Name: "store"}}
		if name == "gfvtwins" {
			opts = append(opts, fs.Option{Name: "root_folder_id"})
		}
		fs.Register(&fs.RegInfo{Name: name, Description: "test", Options: opts, Overview: new(overview.BackendConfig),
			NewFs: func(ctx context.Context, name, root string, m configmap.Mapper) (fs.Fs, error) {
				sn, _ := m.Get("store")
				rootID, _ := m.Get("root_folder_id")
				if rootID == "" {
					rootID = "root"
				}
				f := &tfs{st: storeOf(sn), name: name, root: root, rootID: rootID}
				f.feat = (&fs.Features{DuplicateFiles: true, CanHaveEmptyDirectories: true}).Fill(ctx, f)
				return f, nil
			}})
	}
}

type tnode struct {
	id, name, parent string
	dir              bool
	data             []byte
}

type store struct {
	opens, updates, puts int
	beforeList           func() error
	mu                   sync.Mutex
	nodes                map[string]*tnode
	next                 int
}

var (
	storesMu sync.Mutex
	stores   = map[string]*store{}
)

func storeOf(name string) *store {
	storesMu.Lock()
	defer storesMu.Unlock()
	if s, ok := stores[name]; ok {
		return s
	}
	s := &store{nodes: map[string]*tnode{"root": {id: "root", dir: true}}}
	stores[name] = s
	return s
}

// add adds an entry to the folder parent: its ID.
func (s *store) add(parent, name string, dir bool, data string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.next++
	id := fmt.Sprintf("id%03d", s.next)
	s.nodes[id] = &tnode{id: id, name: name, parent: parent, dir: dir, data: []byte(data)}
	return id
}

// addID adds an entry with the ID id (which may sort before the others:
// the first of its name, which a path finds).
func (s *store) addID(id, parent, name string, dir bool, data string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.nodes[id] = &tnode{id: id, name: name, parent: parent, dir: dir, data: []byte(data)}
}

// del deletes the entry id (as if elsewhere).
func (s *store) del(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.nodes, id)
}

// children of the folder id, by ID. Locked.
func (s *store) children(id string) []*tnode {
	var out []*tnode
	for _, n := range s.nodes {
		if n.parent == id {
			out = append(out, n)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].id < out[j].id })
	return out
}

// dump is every entry, "path:content" ("path/" for a folder), sorted.
func (s *store) dump() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []string
	var walk func(id, at string)
	walk = func(id, at string) {
		for _, c := range s.children(id) {
			p := path.Join(at, c.name)
			if c.dir {
				out = append(out, p+"/")
				walk(c.id, p)
			} else {
				out = append(out, p+":"+string(c.data))
			}
		}
	}
	walk("root", "")
	sort.Strings(out)
	return out
}

type tfs struct {
	st                 *store
	name, root, rootID string
	feat               *fs.Features
}

func (f *tfs) Name() string             { return f.name }
func (f *tfs) Root() string             { return f.root }
func (f *tfs) String() string           { return "gfvtwins " + f.rootID }
func (f *tfs) Precision() time.Duration { return time.Second }
func (f *tfs) Hashes() hash.Set         { return hash.Set(hash.None) }
func (f *tfs) Features() *fs.Features   { return f.feat }

// find is the entry at p (the first of each name), nil for none. Locked.
func (f *tfs) find(p string) *tnode {
	n := f.st.nodes[f.rootID]
	if p == "" {
		return n
	}
	for el := range strings.SplitSeq(p, "/") {
		var next *tnode
		for _, c := range f.st.children(n.id) {
			if c.name == el {
				next = c
				break
			}
		}
		if next == nil {
			return nil
		}
		n = next
	}
	return n
}

func (f *tfs) entry(n *tnode, remote string) fs.DirEntry {
	if n.dir {
		return fs.NewDir(remote, time.Unix(0, 0)).SetID(n.id)
	}
	return &tobj{f: f, n: n, remote: remote}
}

func (f *tfs) List(ctx context.Context, dir string) (fs.DirEntries, error) {
	f.st.mu.Lock()
	defer f.st.mu.Unlock()
	if f.st.beforeList != nil {
		if err := f.st.beforeList(); err != nil {
			return nil, err
		}
	}
	d := f.find(dir)
	if d == nil || !d.dir {
		return nil, fs.ErrorDirNotFound
	}
	var out fs.DirEntries
	for _, c := range f.st.children(d.id) {
		out = append(out, f.entry(c, path.Join(dir, c.name)))
	}
	return out, nil
}

// ListP gives an entry a part.
func (f *tfs) ListP(ctx context.Context, dir string, callback fs.ListRCallback) error {
	es, err := f.List(ctx, dir)
	if err != nil {
		return err
	}
	for _, e := range es {
		if err := callback(fs.DirEntries{e}); err != nil {
			return err
		}
	}
	return nil
}

func (f *tfs) NewObject(ctx context.Context, remote string) (fs.Object, error) {
	f.st.mu.Lock()
	defer f.st.mu.Unlock()
	n := f.find(remote)
	switch {
	case n == nil:
		return nil, fs.ErrorObjectNotFound
	case n.dir:
		return nil, fs.ErrorIsDir
	}
	return &tobj{f: f, n: n, remote: remote}, nil
}

// Put writes over the first file of the name, as Drive does.
func (f *tfs) Put(ctx context.Context, in io.Reader, src fs.ObjectInfo, options ...fs.OpenOption) (fs.Object, error) {
	data, err := io.ReadAll(in)
	if err != nil {
		return nil, err
	}
	f.st.mu.Lock()
	defer f.st.mu.Unlock()
	f.st.puts++
	if n := f.find(src.Remote()); n != nil && !n.dir {
		n.data = data
		return &tobj{f: f, n: n, remote: src.Remote()}, nil
	}
	d := f.find(clean(path.Dir(src.Remote())))
	if d == nil {
		return nil, fs.ErrorDirNotFound
	}
	f.st.next++
	n := &tnode{id: fmt.Sprintf("id%03d", f.st.next), name: path.Base(src.Remote()), parent: d.id, data: data}
	f.st.nodes[n.id] = n
	return &tobj{f: f, n: n, remote: src.Remote()}, nil
}

func clean(p string) string {
	if p = path.Clean(p); p == "." {
		return ""
	}
	return p
}

func (f *tfs) Mkdir(ctx context.Context, dir string) error {
	f.st.mu.Lock()
	defer f.st.mu.Unlock()
	if dir == "" || f.find(dir) != nil {
		return nil
	}
	d := f.find(clean(path.Dir(dir)))
	if d == nil {
		return fs.ErrorDirNotFound
	}
	f.st.next++
	id := fmt.Sprintf("id%03d", f.st.next)
	f.st.nodes[id] = &tnode{id: id, name: path.Base(dir), parent: d.id, dir: true}
	return nil
}

func (f *tfs) Rmdir(ctx context.Context, dir string) error {
	f.st.mu.Lock()
	defer f.st.mu.Unlock()
	if dir == "" {
		return errors.New("can't purge root directory")
	}
	n := f.find(dir)
	if n == nil || !n.dir {
		return fs.ErrorDirNotFound
	}
	if len(f.st.children(n.id)) > 0 {
		return fs.ErrorDirectoryNotEmpty
	}
	delete(f.st.nodes, n.id)
	return nil
}

// Purge does nothing to the root, as Drive's.
func (f *tfs) Purge(ctx context.Context, dir string) error {
	f.st.mu.Lock()
	defer f.st.mu.Unlock()
	if dir == "" {
		return nil
	}
	n := f.find(dir)
	if n == nil || !n.dir {
		return fs.ErrorDirNotFound
	}
	var del func(id string)
	del = func(id string) {
		for _, c := range f.st.children(id) {
			del(c.id)
		}
		delete(f.st.nodes, id)
	}
	del(n.id)
	return nil
}

// place is the folder and the name of a new entry at remote. Locked.
func (f *tfs) place(remote string) (*tnode, string, error) {
	if f.find(remote) != nil {
		return nil, "", fs.ErrorDirExists
	}
	d := f.find(clean(path.Dir(remote)))
	if d == nil {
		return nil, "", fs.ErrorDirNotFound
	}
	return d, path.Base(remote), nil
}

// Move moves the file itself (by its ID), from any Fs of the store.
func (f *tfs) Move(ctx context.Context, src fs.Object, remote string) (fs.Object, error) {
	o, ok := src.(*tobj)
	if !ok || o.f.st != f.st {
		return nil, fs.ErrorCantMove
	}
	f.st.mu.Lock()
	defer f.st.mu.Unlock()
	d, name, err := f.place(remote)
	if err != nil {
		return nil, err
	}
	o.n.parent, o.n.name = d.id, name
	return &tobj{f: f, n: o.n, remote: remote}, nil
}

func (f *tfs) Copy(ctx context.Context, src fs.Object, remote string) (fs.Object, error) {
	o, ok := src.(*tobj)
	if !ok || o.f.st != f.st {
		return nil, fs.ErrorCantCopy
	}
	f.st.mu.Lock()
	defer f.st.mu.Unlock()
	d, name, err := f.place(remote)
	if err != nil {
		return nil, err
	}
	f.st.next++
	n := &tnode{id: fmt.Sprintf("id%03d", f.st.next), name: name, parent: d.id, data: bytes.Clone(o.n.data)}
	f.st.nodes[n.id] = n
	return &tobj{f: f, n: n, remote: remote}, nil
}

// DirMove moves a folder found by its path in src (not its root, as
// Drive's).
func (f *tfs) DirMove(ctx context.Context, src fs.Fs, srcRemote, dstRemote string) error {
	s, ok := src.(*tfs)
	if !ok || s.st != f.st {
		return fs.ErrorCantDirMove
	}
	if srcRemote == "" {
		return errors.New("can't move root directory")
	}
	f.st.mu.Lock()
	defer f.st.mu.Unlock()
	n := s.find(srcRemote)
	if n == nil || !n.dir {
		return fs.ErrorDirNotFound
	}
	d, name, err := f.place(dstRemote)
	if err != nil {
		return err
	}
	n.parent, n.name = d.id, name
	return nil
}

type tobj struct {
	f      *tfs
	n      *tnode
	remote string
}

func (o *tobj) Fs() fs.Info                                     { return o.f }
func (o *tobj) String() string                                  { return o.remote }
func (o *tobj) Remote() string                                  { return o.remote }
func (o *tobj) ModTime(context.Context) time.Time               { return time.Unix(0, 0) }
func (o *tobj) Size() int64                                     { return int64(len(o.n.data)) }
func (o *tobj) Hash(context.Context, hash.Type) (string, error) { return "", hash.ErrUnsupported }
func (o *tobj) Storable() bool                                  { return true }
func (o *tobj) SetModTime(context.Context, time.Time) error     { return nil }
func (o *tobj) ID() string                                      { return o.n.id }

func (o *tobj) Open(ctx context.Context, options ...fs.OpenOption) (io.ReadCloser, error) {
	o.f.st.mu.Lock()
	defer o.f.st.mu.Unlock()
	o.f.st.opens++
	return io.NopCloser(bytes.NewReader(bytes.Clone(o.n.data))), nil
}

func (o *tobj) Update(ctx context.Context, in io.Reader, src fs.ObjectInfo, options ...fs.OpenOption) error {
	data, err := io.ReadAll(in)
	if err != nil {
		return err
	}
	o.f.st.mu.Lock()
	defer o.f.st.mu.Unlock()
	o.f.st.updates++
	o.n.data = data
	return nil
}

func (o *tobj) Remove(ctx context.Context) error {
	o.f.st.mu.Lock()
	defer o.f.st.mu.Unlock()
	delete(o.f.st.nodes, o.n.id)
	return nil
}

// twinStore makes a store of its own: two files a.txt ("one", "two"),
// b.txt, two folders e (with x.txt, and with y.txt); and the Remote of it.
func twinStore(t *testing.T, flat bool) (*store, backend.Backend, map[string]string) {
	t.Helper()
	runs++
	sn := "s" + strconv.Itoa(runs)
	st := storeOf(sn)
	ids := map[string]string{}
	ids["a1"] = st.add("root", "a.txt", false, "one")
	ids["a2"] = st.add("root", "a.txt", false, "two")
	st.add("root", "b.txt", false, "b")
	ids["e1"] = st.add("root", "e", true, "")
	ids["e2"] = st.add("root", "e", true, "")
	st.add(ids["e1"], "x.txt", false, "x")
	st.add(ids["e2"], "y.txt", false, "y")
	kind := "gfvtwins"
	if flat {
		kind = "gfvtwinsflat"
	}
	r, err := rclonefs.Opener().OpenRoot(ctx, ":"+kind+",store="+sn+":")
	if err != nil {
		t.Fatal(err)
	}
	return st, r.B, ids
}

func read(t *testing.T, b backend.Backend, p string) string {
	t.Helper()
	rc, err := b.Open(ctx, p)
	if err != nil {
		t.Fatal(err)
	}
	defer rc.Close()
	data, _ := io.ReadAll(rc)
	return string(data)
}

func eqs(t *testing.T, got, want []string) {
	t.Helper()
	if strings.Join(got, " ") != strings.Join(want, " ") {
		t.Fatalf("got  %q\nwant %q", got, want)
	}
}

// refs is the entries of dir, "name" or "name ref".
func refs(t *testing.T, b backend.Backend, dir string) []string {
	t.Helper()
	es, err := b.List(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range es {
		out = append(out, strings.TrimSpace(e.Name+" "+e.Ref))
	}
	sort.Strings(out)
	return out
}

// Two entries of one name have Refs (name@ID), by which each is reached;
// the name is a path of neither.
func TestTwins(t *testing.T) {
	st, b, ids := twinStore(t, false)
	a1, a2, e1, e2 := "a.txt@"+ids["a1"], "a.txt@"+ids["a2"], "e@"+ids["e1"], "e@"+ids["e2"]
	eqs(t, refs(t, b, ""), []string{"a.txt " + a1, "a.txt " + a2, "b.txt", "e " + e1, "e " + e2})
	w := b.(backend.Writer)
	mv := b.(backend.Mover)
	cp := b.(backend.Copier)
	pu := b.(backend.Purger)

	// The name: neither.
	for what, err := range map[string]error{
		"stat": func() error { _, err := b.Stat(ctx, "a.txt"); return err }(),
		"open": func() error { _, err := b.Open(ctx, "a.txt"); return err }(),
		"put": func() error {
			_, err := w.Put(ctx, "a.txt", strings.NewReader("z"), backend.PutHint{Size: 1})
			return err
		}(),
		"over": func() error {
			_, err := w.Put(ctx, "a.txt", strings.NewReader("z"), backend.PutHint{Size: 1, Overwrite: true})
			return err
		}(),
		"mkdir":  w.Mkdir(ctx, "a.txt"),
		"remove": w.Remove(ctx, "a.txt"),
		"move":   mv.Move(ctx, "a.txt", "c.txt"),
		"onto":   mv.Move(ctx, "b.txt", "a.txt"),
		"copy":   cp.Copy(ctx, "a.txt", "c.txt"),
		"in":     func() error { _, err := b.List(ctx, "e"); return err }(),
	} {
		if !errors.Is(err, iofs.ErrExist) {
			t.Errorf("%s: %v", what, err)
		}
	}
	eqs(t, st.dump(), []string{"a.txt:one", "a.txt:two", "b.txt:b", "e/", "e/", "e/x.txt:x", "e/y.txt:y"})

	// Each by its Ref.
	if e, err := b.Stat(ctx, a2); err != nil || e.Name != "a.txt" || e.Ref != a2 {
		t.Fatal(e, err)
	}
	if got := read(t, b, a2); got != "two" {
		t.Fatal(got)
	}
	if _, err := w.Put(ctx, a2, strings.NewReader("TWO"), backend.PutHint{Size: 3, Overwrite: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := w.Put(ctx, a2, strings.NewReader("z"), backend.PutHint{Size: 1}); !errors.Is(err, iofs.ErrExist) {
		t.Fatal("put over a file by its Ref:", err)
	}
	eqs(t, st.dump(), []string{"a.txt:TWO", "a.txt:one", "b.txt:b", "e/", "e/", "e/x.txt:x", "e/y.txt:y"})

	// In a folder of a repeated name: by the Fs rooted at it.
	eqs(t, refs(t, b, e2), []string{"y.txt"})
	if got := read(t, b, e2+"/y.txt"); got != "y" {
		t.Fatal(got)
	}
	if err := w.Mkdir(ctx, e1+"/new"); err != nil {
		t.Fatal(err)
	}
	if err := mv.Move(ctx, e2+"/y.txt", "y.txt"); err != nil {
		t.Fatal(err)
	}
	if err := cp.Copy(ctx, e1, "f"); err != nil {
		t.Fatal(err)
	}
	eqs(t, st.dump(), []string{"a.txt:TWO", "a.txt:one", "b.txt:b", "e/", "e/", "e/new/", "e/x.txt:x", "f/", "f/new/", "f/x.txt:x", "y.txt:y"})

	// The folder itself is not moved nor removed: rclone does not, by
	// the root of the Fs rooted at it. Nothing is done.
	if err := mv.Move(ctx, e1, "g"); err == nil || errors.Is(err, backend.ErrNotSupported) {
		t.Fatal("moved a folder of a repeated name:", err)
	}
	if err := pu.RemoveAll(ctx, e1); err == nil || errors.Is(err, backend.ErrNotSupported) {
		t.Fatal("purged a folder of a repeated name:", err)
	}
	if err := w.Remove(ctx, e2); err == nil {
		t.Fatal("removed a folder of a repeated name")
	}

	// One renamed: the other is of its name alone, and its Ref still
	// reaches it.
	if err := mv.Move(ctx, a1, "c.txt"); err != nil {
		t.Fatal(err)
	}
	eqs(t, refs(t, b, ""), []string{"a.txt", "b.txt", "c.txt", "e " + e1, "e " + e2, "f", "y.txt"})
	if got := read(t, b, "a.txt"); got != "TWO" {
		t.Fatal(got)
	}
	if err := w.Remove(ctx, a2); err != nil {
		t.Fatal(err)
	}
	eqs(t, st.dump(), []string{"b.txt:b", "c.txt:one", "e/", "e/", "e/new/", "e/x.txt:x", "f/", "f/new/", "f/x.txt:x", "y.txt:y"})
}

// A remote whose backend cannot be rooted at a folder: what a folder of a
// repeated name holds cannot be reached.
func TestTwinsFlat(t *testing.T) {
	_, b, ids := twinStore(t, true)
	if _, err := b.List(ctx, "e@"+ids["e1"]); !errors.Is(err, backend.ErrNotSupported) {
		t.Fatal(err)
	}
	if got := read(t, b, "a.txt@"+ids["a1"]); got != "one" {
		t.Fatal(got)
	}
}

// Listed a part at a time, an entry of a name that a later part gives
// again has no Ref in its part: the whole listing has them all.
func TestTwinsPages(t *testing.T) {
	_, b, ids := twinStore(t, false)
	var parts []string
	es, err := backend.ListPages(ctx, b, "", func(es []backend.Entry) error {
		for _, e := range es {
			parts = append(parts, e.Elem())
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	eqs(t, parts, []string{"a.txt", "a.txt@" + ids["a2"], "b.txt", "e", "e@" + ids["e2"]})
	var whole []string
	for _, e := range es {
		whole = append(whole, e.Elem())
	}
	sort.Strings(whole)
	eqs(t, whole, []string{"a.txt@" + ids["a1"], "a.txt@" + ids["a2"], "b.txt", "e@" + ids["e1"], "e@" + ids["e2"]})
}

// In the filer: both are shown, and one is renamed, itself.
func TestTwinsFiler(t *testing.T) {
	st, _, _ := twinStore(t, false)
	runsSpec := fmt.Sprintf(":gfvtwins,store=s%d:", runs)
	s := filer.NewSession(filer.Options{Backends: map[string]backend.Opener{"rclone": rclonefs.Opener()}})
	if _, err := s.Open(ctx, 1, "rclone:"+runsSpec); err != nil {
		t.Fatal(err)
	}
	ls, err := s.Render(ctx, 1, filer.State{Hidden: true})
	if err != nil {
		t.Fatal(err)
	}
	var lines, names []string
	for _, l := range ls {
		lines = append(lines, l.Text)
		names = append(names, l.Name)
	}
	eqs(t, names, []string{"e", "e", "a.txt", "a.txt", "b.txt"})
	lines[3] = strings.Replace(lines[3], "a.txt", "c.txt", 1)
	var visible []int
	for _, l := range ls {
		visible = append(visible, l.ID)
	}
	p, err := s.Plan(ctx, []filer.Edit{{Buf: 1, Lines: lines, Visible: visible}})
	if err != nil {
		t.Fatal(err)
	}
	res, err := s.Apply(ctx, p.ID)
	if err != nil || !res.OK {
		t.Fatal(err, res.Ops[0])
	}
	eqs(t, st.dump(), []string{"a.txt:one", "b.txt:b", "c.txt:two", "e/", "e/", "e/x.txt:x", "e/y.txt:y"})
}

// render renders the buffer n of s: its lines and their IDs.
func render(t *testing.T, s *filer.Session, n int) ([]string, []int) {
	t.Helper()
	ls, err := s.Render(ctx, n, filer.State{Hidden: true})
	if err != nil {
		t.Fatal(err)
	}
	var lines []string
	var visible []int
	for _, l := range ls {
		lines = append(lines, l.Text)
		visible = append(visible, l.ID)
	}
	return lines, visible
}

// In the filer, a folder of a repeated name (Entry.Fixed) is not renamed,
// moved (into another backend too: a copy, then a remove that rclone
// does not do) nor deleted: refused at the line, as it is edited, and
// nothing is done. What it holds is edited, and it is copied.
func TestTwinsFilerDir(t *testing.T) {
	setup := func(t *testing.T) (*store, *filer.Session, string) {
		st, _, _ := twinStore(t, false)
		dst := t.TempDir()
		s := filer.NewSession(filer.Options{Backends: map[string]backend.Opener{
			"rclone": rclonefs.Opener(), "local": local.Opener(),
		}})
		if _, err := s.Open(ctx, 1, fmt.Sprintf("rclone::gfvtwins,store=s%d:", runs)); err != nil {
			t.Fatal(err)
		}
		if _, err := s.Open(ctx, 2, "local:"+dst); err != nil {
			t.Fatal(err)
		}
		return st, s, dst
	}
	refused := func(t *testing.T, s *filer.Session, edits ...filer.Edit) {
		t.Helper()
		var pe *filer.ProblemsError
		_, err := s.Plan(ctx, edits)
		if !errors.As(err, &pe) || !slices.ContainsFunc(pe.Problems, func(p filer.Problem) bool { return p.Code == "fixed" }) {
			t.Fatalf("not refused as fixed: %v", err)
		}
	}
	whole := []string{"a.txt:one", "a.txt:two", "b.txt:b", "e/", "e/", "e/x.txt:x", "e/y.txt:y"}
	t.Run("rename", func(t *testing.T) {
		st, s, _ := setup(t)
		lines, visible := render(t, s, 1)
		lines[1] = strings.Replace(lines[1], "e/", "g/", 1)
		refused(t, s, filer.Edit{Buf: 1, Lines: lines, Visible: visible})
		eqs(t, st.dump(), whole)
	})
	t.Run("delete", func(t *testing.T) {
		st, s, _ := setup(t)
		lines, visible := render(t, s, 1)
		refused(t, s, filer.Edit{Buf: 1, Lines: append(lines[:1:1], lines[2:]...), Visible: visible})
		eqs(t, st.dump(), whole)
	})
	t.Run("into another backend", func(t *testing.T) {
		st, s, dst := setup(t)
		lines, visible := render(t, s, 1)
		local, lv := render(t, s, 2)
		moved := strings.TrimSpace(lines[1])
		refused(t, s,
			filer.Edit{Buf: 1, Lines: append(lines[:1:1], lines[2:]...), Visible: visible},
			filer.Edit{Buf: 2, Lines: append(local, moved), Visible: lv})
		eqs(t, st.dump(), whole)
		if des, _ := os.ReadDir(dst); len(des) != 0 {
			t.Fatal("copied")
		}
		// A copy of it (the line put again, the other left): made.
		p, err := s.Plan(ctx, []filer.Edit{{Buf: 2, Lines: append(local, moved), Visible: lv}})
		if err != nil {
			t.Fatal(err)
		}
		if res, err := s.Apply(ctx, p.ID); err != nil || !res.OK {
			t.Fatal(err, res)
		}
		if data, err := os.ReadFile(dst + "/e/y.txt"); err != nil || string(data) != "y" {
			t.Fatal(string(data), err)
		}
		eqs(t, st.dump(), whole)
	})
}

// raceStore is a store of its own with a file b.txt and folders d (with
// in.txt) and g, its Remote, and the IDs.
func raceStore(t *testing.T) (*store, backend.Backend, map[string]string) {
	t.Helper()
	runs++
	sn := "s" + strconv.Itoa(runs)
	st := storeOf(sn)
	ids := map[string]string{}
	ids["b"] = st.add("root", "b.txt", false, "b")
	ids["d"] = st.add("root", "d", true, "")
	st.add(ids["d"], "in.txt", false, "in")
	ids["g"] = st.add("root", "g", true, "")
	r, err := rclonefs.Opener().OpenRoot(ctx, ":gfvtwins,store="+sn+":")
	if err != nil {
		t.Fatal(err)
	}
	return st, r.B, ids
}

// An entry of a name of its own, as listed, is the one a step acts on,
// though another of its name came since the listing (kept for a while),
// which the remote finds first by the path: a file is written over,
// removed and moved itself; a folder, which rclone reaches by its path,
// is refused (fs.ErrExist) and nothing is done.
func TestTwinsCameSince(t *testing.T) {
	setup := func(t *testing.T) (*store, backend.Backend) {
		st, b, _ := raceStore(t)
		eqs(t, refs(t, b, ""), []string{"b.txt", "d", "g"}) // listed, and kept
		st.addID("id000", "root", "b.txt", false, "other")
		st.addID("id000d", "root", "d", true, "")
		st.addID("id000g", "root", "g", true, "")
		return st, b
	}
	t.Run("put over", func(t *testing.T) {
		st, b := setup(t)
		if _, err := b.(backend.Writer).Put(ctx, "b.txt", strings.NewReader("B"), backend.PutHint{Size: 1, Overwrite: true}); err != nil {
			t.Fatal(err)
		}
		eqs(t, st.dump(), []string{"b.txt:B", "b.txt:other", "d/", "d/", "d/in.txt:in", "g/", "g/"})
	})
	t.Run("remove", func(t *testing.T) {
		st, b := setup(t)
		if err := b.(backend.Writer).Remove(ctx, "b.txt"); err != nil {
			t.Fatal(err)
		}
		eqs(t, st.dump(), []string{"b.txt:other", "d/", "d/", "d/in.txt:in", "g/", "g/"})
	})
	t.Run("move", func(t *testing.T) {
		st, b := setup(t)
		if err := b.(backend.Mover).Move(ctx, "b.txt", "c.txt"); err != nil {
			t.Fatal(err)
		}
		eqs(t, st.dump(), []string{"b.txt:other", "c.txt:b", "d/", "d/", "d/in.txt:in", "g/", "g/"})
	})
	t.Run("folders", func(t *testing.T) {
		st, b := setup(t)
		for what, err := range map[string]error{
			"remove": b.(backend.Writer).Remove(ctx, "g"),
			"purge":  b.(backend.Purger).RemoveAll(ctx, "d"),
			"move":   b.(backend.Mover).Move(ctx, "d", "f"),
			"copy":   b.(backend.Copier).Copy(ctx, "d", "f"),
		} {
			if !errors.Is(err, iofs.ErrExist) {
				t.Errorf("%s: %v", what, err)
			}
		}
		eqs(t, st.dump(), []string{"b.txt:b", "b.txt:other", "d/", "d/", "d/in.txt:in", "g/", "g/"})
	})
}

// A step that changes what is in a folder whose name two entries have is
// refused, the folder on the way listed: rclone would find the path
// through either.
func TestTwinsOnTheWay(t *testing.T) {
	st, b, _ := raceStore(t)
	st.addID("id000d", "root", "d", true, "")
	st.addID("id000i", "id000d", "in.txt", false, "other")
	w := b.(backend.Writer)
	for what, err := range map[string]error{
		"remove": w.Remove(ctx, "d/in.txt"),
		"put": func() error {
			_, err := w.Put(ctx, "d/in.txt", strings.NewReader("z"), backend.PutHint{Size: 1, Overwrite: true})
			return err
		}(),
		"mkdir": w.Mkdir(ctx, "d/new"),
		"move":  b.(backend.Mover).Move(ctx, "b.txt", "d/b.txt"),
	} {
		if !errors.Is(err, iofs.ErrExist) {
			t.Errorf("%s: %v", what, err)
		}
	}
	eqs(t, st.dump(), []string{"b.txt:b", "d/", "d/", "d/in.txt:in", "d/in.txt:other", "g/"})
}

// So too when the listing of the folder's parent, kept, does not have the
// twin, come since: the folders on the way are listed again for a step
// that changes what is in them, not taken from a listing kept.
func TestTwinsOnTheWayKept(t *testing.T) {
	st, b, _ := raceStore(t)
	eqs(t, refs(t, b, ""), []string{"b.txt", "d", "g"}) // listed, and kept
	st.addID("id000d", "root", "d", true, "")
	st.addID("id000i", "id000d", "in.txt", false, "other")
	w := b.(backend.Writer)
	for what, err := range map[string]error{
		"remove": w.Remove(ctx, "d/in.txt"),
		"put": func() error {
			_, err := w.Put(ctx, "d/in.txt", strings.NewReader("z"), backend.PutHint{Size: 1, Overwrite: true})
			return err
		}(),
		"mkdir": w.Mkdir(ctx, "d/new"),
		"move":  b.(backend.Mover).Move(ctx, "b.txt", "d/b.txt"),
	} {
		if !errors.Is(err, iofs.ErrExist) {
			t.Errorf("%s: %v", what, err)
		}
	}
	eqs(t, st.dump(), []string{"b.txt:b", "d/", "d/", "d/in.txt:in", "d/in.txt:other", "g/"})
}

// A Ref whose entry went, its name now another entry's, is not made as
// a name (a file or a folder named "a.txt@id001" beside a.txt): a put, a
// mkdir, a move there are refused (fs.ErrNotExist), and nothing is made.
func TestTwinsRefGone(t *testing.T) {
	st, b, ids := twinStore(t, false)
	a1 := "a.txt@" + ids["a1"]
	eqs(t, refs(t, b, ""), []string{"a.txt " + a1, "a.txt a.txt@" + ids["a2"], "b.txt", "e e@" + ids["e1"], "e e@" + ids["e2"]})
	if err := b.(backend.Writer).Remove(ctx, a1); err != nil {
		t.Fatal(err)
	}
	w := b.(backend.Writer)
	for what, err := range map[string]error{
		"over": func() error {
			_, err := w.Put(ctx, a1, strings.NewReader("z"), backend.PutHint{Size: 1, Overwrite: true})
			return err
		}(),
		"put": func() error {
			_, err := w.Put(ctx, a1, strings.NewReader("z"), backend.PutHint{Size: 1})
			return err
		}(),
		"mkdir": w.Mkdir(ctx, a1),
		"move":  b.(backend.Mover).Move(ctx, "b.txt", a1),
		"copy":  b.(backend.Copier).Copy(ctx, "b.txt", a1),
		"in":    w.Mkdir(ctx, a1+"/new"),
	} {
		if !errors.Is(err, iofs.ErrNotExist) {
			t.Errorf("%s: %v", what, err)
		}
	}
	eqs(t, st.dump(), []string{"a.txt:two", "b.txt:b", "e/", "e/", "e/x.txt:x", "e/y.txt:y"})
	// A name with an @ of no entry's name is a name.
	if err := w.Mkdir(ctx, "c@d"); err != nil {
		t.Fatal(err)
	}
}

// The ID of a Drive shortcut has a TAB (two IDs joined): its Ref has it
// percent-encoded, one element on one line, and reaches it.
func TestTwinsShortcutID(t *testing.T) {
	st, b, _ := raceStore(t)
	st.addID("act\tsh", "root", "b.txt", false, "shortcut")
	st.addID("p%/@q", "root", "b.txt", false, "odd")
	var got []string
	for _, r := range refs(t, b, "") {
		if strings.HasPrefix(r, "b.txt ") {
			got = append(got, r)
		}
	}
	eqs(t, got, []string{"b.txt b.txt@act%09sh", "b.txt b.txt@id001", "b.txt b.txt@p%25%2F%40q"})
	if got := read(t, b, "b.txt@act%09sh"); got != "shortcut" {
		t.Fatal(got)
	}
	if got := read(t, b, "b.txt@p%25%2F%40q"); got != "odd" {
		t.Fatal(got)
	}
	if _, err := b.Stat(ctx, "b.txt@act\tsh"); err == nil {
		t.Fatal("the ID as it is is a Ref")
	}
	// A shortcut to a folder of a repeated name: what it holds is not
	// reached (Drive's root_folder_id does not take its ID).
	st.addID("act\tdir", "root", "d", true, "")
	if _, err := b.List(backend.Fresh(ctx), "d@act%09dir"); !errors.Is(err, backend.ErrNotSupported) {
		t.Fatal(err)
	}
}

// In the filer, the twins listed a part at a time, in different parts:
// the whole listing shows each once, by its Ref, whatever the parts
// showed of them before it.
func TestTwinsFilerPages(t *testing.T) {
	_, _, ids := twinStore(t, false)
	s := filer.NewSession(filer.Options{Backends: map[string]backend.Opener{"rclone": rclonefs.Opener()}})
	if _, err := s.Open(ctx, 1, fmt.Sprintf("rclone::gfvtwins,store=s%d:", runs)); err != nil {
		t.Fatal(err)
	}
	parts := 0
	ls, _, err := s.RenderWith(ctx, 1, filer.State{Hidden: true}, filer.ListOpts{Part: func([]filer.Line, bool) { parts++ }})
	if err != nil {
		t.Fatal(err)
	}
	if parts < 2 {
		t.Fatalf("%d parts", parts)
	}
	var names, specs []string
	seen := map[int]bool{}
	for _, l := range ls {
		if seen[l.ID] {
			t.Fatalf("line %d twice", l.ID)
		}
		seen[l.ID] = true
		names = append(names, l.Name)
		spec := s.Entries([]int{l.ID})[0].Spec
		specs = append(specs, spec[strings.LastIndexAny(spec, ":/")+1:])
	}
	eqs(t, names, []string{"e", "e", "a.txt", "a.txt", "b.txt"})
	eqs(t, specs, []string{"e@" + ids["e1"], "e@" + ids["e2"], "a.txt@" + ids["a1"], "a.txt@" + ids["a2"], "b.txt"})
}

// A buffer's write is checked against the entry at its path now, not as
// the listing kept has it: the file read deleted and another of its name
// made since (elsewhere), the write is refused (filer.ErrChanged), not
// done into the file deleted, and the new one is left.
func TestTwinsWriteFresh(t *testing.T) {
	st, _, ids := raceStore(t)
	spec := fmt.Sprintf("rclone::gfvtwins,store=s%d:b.txt", runs)
	s := filer.NewSession(filer.Options{Backends: map[string]backend.Opener{"rclone": rclonefs.Opener()}})
	f, err := s.Read(ctx, spec)
	if err != nil || f.ID != ids["b"] {
		t.Fatal(f.ID, err)
	}
	st.del(ids["b"])
	st.addID("id000", "root", "b.txt", false, "other")
	if _, err := s.Write(ctx, spec, []byte("mine"), filer.WriteOpts{ID: f.ID, Name: "b.txt"}); !errors.Is(err, filer.ErrChanged) {
		t.Fatal(err)
	}
	eqs(t, st.dump(), []string{"b.txt:other", "d/", "d/in.txt:in", "g/"})
}

func TestTwinsSelectedEntry(t *testing.T) {
	st, b, ids := twinStore(t, false)
	root := fmt.Sprintf("rclone::gfvtwins,store=s%d:", runs)
	s := filer.NewSession(filer.Options{Backends: map[string]backend.Opener{"rclone": rclonefs.Opener()}})
	// The spelling of the literal file also names a Ref of the singleton.
	st.addID("A", "root", "note", false, "original A")
	st.addID("B", "root", "note@A", false, "original B")
	st.addID("C", "root", "literal@ok", false, "other")
	if _, err := s.Open(ctx, 1, root); err != nil {
		t.Fatal(err)
	}
	lines, err := s.Render(ctx, 1, filer.State{})
	if err != nil {
		t.Fatal(err)
	}
	entries := map[string]filer.EntryInfo{}
	for _, l := range lines {
		e, err := s.Entry(l.ID)
		if err != nil || e.EntryID != l.EntryID || e.Domain+":"+e.Key != l.Key {
			t.Fatal(e, l, err)
		}
		entries[e.EntryID] = e
	}
	readRow := func(id string) (filer.File, error) {
		e := entries[id]
		return s.ReadEntry(ctx, e.Spec, e.Domain+":"+e.Key, e.EntryID)
	}
	for id, want := range map[string]string{ids["a1"]: "one", ids["a2"]: "two", "C": "other", "A": "original A"} {
		if f, err := readRow(id); err != nil || string(f.Data) != want || f.ID != id {
			t.Fatal(id, f, err)
		}
	}
	literal := entries["B"]
	if literal.Spec != root+"note@A" {
		t.Fatal(literal)
	}
	if f, err := s.Read(ctx, literal.Spec); err != nil || f.ID != "A" || string(f.Data) != "original A" {
		t.Fatal(f, err)
	}
	original := st.dump()
	opens := st.opens
	refuse := func(key, id, spec string) {
		t.Helper()
		if _, err := s.ReadEntry(ctx, spec, key, id); !errors.Is(err, filer.ErrChanged) {
			t.Fatal(err)
		}
		if _, err := s.Write(ctx, spec, []byte("wrong"), filer.WriteOpts{ExpectedKey: key, ID: id, Name: "note", Anew: true}); !errors.Is(err, filer.ErrChanged) {
			t.Fatal(err)
		}
		if st.opens != opens || st.updates != 0 || st.puts != 0 {
			t.Fatal(st.opens, st.updates, st.puts)
		}
	}
	refuse(root, "B", literal.Spec)
	refuse("another:", "A", root+"note")
	st.beforeList = func() error { return errors.New("metadata unavailable") }
	refuse(root, "A", root+"note")
	st.beforeList = nil
	// The same named candidate no longer supplies an ID.
	st.nodes["A"].id = ""
	refuse(root, "A", root+"note")
	st.nodes["A"].id = "A"
	refuse(root, "A", root+"absent")
	// Swap the candidate between Stat and the actual update.
	calls := 0
	st.beforeList = func() error {
		calls++
		if calls == 2 {
			st.nodes["A"].id = "other"
		}
		return nil
	}
	if _, err := s.Write(ctx, root+"note", []byte("wrong"), filer.WriteOpts{ExpectedKey: root, ID: "A"}); !errors.Is(err, filer.ErrChanged) || calls != 2 {
		t.Fatal(calls, err)
	}
	st.beforeList = nil
	st.nodes["A"].id = "A"
	if st.opens != opens || st.updates != 0 || st.puts != 0 {
		t.Fatal(st.opens, st.updates, st.puts)
	}
	eqs(t, st.dump(), original)
	// A read-only wrapper can read the selected object but cannot update it.
	ro := filer.NewSession(filer.Options{Backends: map[string]backend.Opener{"ro": backend.OpenerFunc(func(context.Context, string) (backend.Root, error) {
		return backend.Root{B: backend.ReadOnly(b), Dir: "note"}, nil
	})}})
	if f, err := ro.ReadEntry(ctx, "ro:note", "ro:", "A"); err != nil || !f.ReadOnly {
		t.Fatal(f, err)
	}
	if _, err := ro.Write(ctx, "ro:note", nil, filer.WriteOpts{ExpectedKey: "ro:", ID: "A"}); !errors.Is(err, backend.ErrReadOnly) {
		t.Fatal(err)
	}
	if w, err := s.Write(ctx, root+"literal@ok", []byte("right"), filer.WriteOpts{ExpectedKey: root, ID: "C"}); err != nil || w.ID != "C" || st.updates != 1 || st.puts != 0 {
		t.Fatal(w, err)
	}
}
