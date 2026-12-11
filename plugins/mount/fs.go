//go:build unix

package mount

import (
	"context"
	"errors"
	"fmt"
	"io"
	iofs "io/fs"
	"path"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/rclone/rclone/fs"
	"github.com/rclone/rclone/fs/fserrors"
	"github.com/rclone/rclone/fs/hash"

	"github.com/gw31415/goda-filer.vim/backend"
	"github.com/gw31415/goda-filer.vim/plugins"
)

// bfs shows a backend as an rclone file system, for the VFS of a mount: the
// directory base of b, or, when only is set, the file only of the
// directory base. In that view the other entries of base are hidden, but
// the files an application makes beside it (a temporary file it renames
// over the file to save it) can be made, and are seen.
type bfs struct {
	b        backend.Backend
	w        backend.Writer // nil when b cannot be changed (mounted read-only)
	spec     string
	base     string
	only     string
	since    time.Time
	features *fs.Features
	trashes  []plugins.Trash
	failed   func(remote string, err error) // a write that could not be saved

	mu   sync.Mutex
	made map[string]bool // with only: the names made in base through the mount
	ro   map[string]bool // the entries read-only (backend.Entry.ReadOnly), as last read

	readers atomic.Int64 // files open for reading
	// used is when a file was last opened through the mount (unix
	// nanoseconds): NFS has no open and close, so a file read is in use
	// only while it is read.
	used atomic.Int64
}

func newFs(ctx context.Context, b backend.Backend, spec, base, only string, trashes []plugins.Trash, failed func(string, error)) *bfs {
	w, _ := backend.Writable(b)
	f := &bfs{b: b, w: w, spec: spec, base: base, only: only, since: time.Now(), made: map[string]bool{}, ro: map[string]bool{}, trashes: trashes, failed: failed}
	if e, err := b.Stat(ctx, base); err == nil {
		f.note("", e)
	}
	f.features = (&fs.Features{CanHaveEmptyDirectories: true}).Fill(ctx, f)
	return f
}

func (f *bfs) Name() string             { return "goda-filer" }
func (f *bfs) Root() string             { return f.spec }
func (f *bfs) String() string           { return f.spec }
func (f *bfs) Precision() time.Duration { return time.Second }
func (f *bfs) Hashes() hash.Set         { return hash.Set(hash.None) }
func (f *bfs) Features() *fs.Features   { return f.features }

// path is the path in the backend of remote.
func (f *bfs) path(remote string) string { return backend.Join(f.base, remote) }

// hidden: remote is an entry of base the view of only does not show.
func (f *bfs) hidden(remote string) bool {
	if f.only == "" || remote == "" {
		return false
	}
	top, _, _ := cutSlash(remote)
	if top == f.only {
		return false
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return !f.made[top]
}

// madeHere notes that remote was made through the mount (for the view of only).
func (f *bfs) madeHere(remote string) {
	if f.only == "" {
		return
	}
	top, _, _ := cutSlash(remote)
	f.mu.Lock()
	f.made[top] = true
	f.mu.Unlock()
}

// use notes that a file is opened through the mount now.
func (f *bfs) use() { f.used.Store(time.Now().UnixNano()) }

// note records whether the entry at remote is read-only.
func (f *bfs) note(remote string, e backend.Entry) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if e.ReadOnly {
		f.ro[remote] = true
	} else {
		delete(f.ro, remote)
	}
}

// forget forgets remote and what is under it (moved away).
func (f *bfs) forget(remote string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for p := range f.ro {
		if p == remote || strings.HasPrefix(p, remote+"/") {
			delete(f.ro, p)
		}
	}
}

// readOnly: the entry at remote (a path of the VFS) is read-only
// (backend.Entry.ReadOnly): a file whose content cannot be written, a
// directory whose entries cannot be added, removed or renamed.
func (f *bfs) readOnly(remote string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.ro[remote]
}

// parentOf is the directory of remote ("" for the root).
func parentOf(remote string) string {
	if i := strings.LastIndexByte(remote, '/'); i >= 0 {
		return remote[:i]
	}
	return ""
}

func cutSlash(p string) (string, string, bool) {
	for i := 0; i < len(p); i++ {
		if p[i] == '/' {
			return p[:i], p[i+1:], true
		}
	}
	return p, "", false
}

func (f *bfs) modTime(t time.Time) time.Time {
	if t.IsZero() {
		return f.since
	}
	return t
}

// isDir: e is shown as a directory (a link to one too).
func isDir(e backend.Entry) bool { return e.Type == backend.Dir || e.LinkDir }

func (f *bfs) List(ctx context.Context, dir string) (fs.DirEntries, error) {
	if f.hidden(dir) {
		return nil, fs.ErrorDirNotFound
	}
	es, err := f.b.List(ctx, f.path(dir))
	if err != nil {
		if errors.Is(err, iofs.ErrNotExist) {
			return nil, fs.ErrorDirNotFound
		}
		return nil, err
	}
	out := make(fs.DirEntries, 0, len(es))
	seen := make(map[string]int, len(es))
	for _, e := range es {
		seen[e.Elem()]++
	}
	for _, e := range es {
		// An entry of a repeated name (as Google Drive allows) is under
		// its Ref (backend.Entry.Ref), the name of its path: the
		// directory holds no two entries of one name. Two of one path
		// (a backend that gives no Refs) are left out, as the filer
		// leaves them out: every operation is of a path.
		remote := path.Join(dir, e.Elem())
		if f.hidden(remote) || seen[e.Elem()] > 1 {
			continue
		}
		f.note(remote, e)
		switch {
		case isDir(e):
			out = append(out, fs.NewDir(remote, f.modTime(e.ModTime)))
		case e.Type == backend.File || e.Type == backend.Symlink:
			out = append(out, &object{f: f, remote: remote, e: e})
		}
	}
	return out, nil
}

func (f *bfs) NewObject(ctx context.Context, remote string) (fs.Object, error) {
	if f.hidden(remote) {
		return nil, fs.ErrorObjectNotFound
	}
	e, err := f.b.Stat(ctx, f.path(remote))
	if err != nil {
		if errors.Is(err, iofs.ErrNotExist) {
			return nil, fs.ErrorObjectNotFound
		}
		return nil, err
	}
	f.note(remote, e)
	if isDir(e) {
		return nil, fs.ErrorIsDir
	}
	return &object{f: f, remote: remote, e: e}, nil
}

func (f *bfs) Put(ctx context.Context, in io.Reader, src fs.ObjectInfo, options ...fs.OpenOption) (fs.Object, error) {
	o := &object{f: f, remote: src.Remote()}
	if err := o.Update(ctx, in, src, options...); err != nil {
		return nil, err
	}
	return o, nil
}

func (f *bfs) Mkdir(ctx context.Context, dir string) error {
	if dir == "" {
		return nil
	}
	e, err := f.b.Stat(ctx, f.path(dir))
	if err == nil {
		if isDir(e) && !f.hidden(dir) {
			return nil
		}
		return fmt.Errorf("%s: %w", dir, iofs.ErrExist)
	}
	if !errors.Is(err, iofs.ErrNotExist) {
		return err
	}
	if err := f.Mkdir(ctx, backend.Parent(dir)); err != nil {
		return err
	}
	if f.readOnly(parentOf(dir)) {
		return fs.ErrorPermissionDenied
	}
	if f.w == nil {
		return fs.ErrorPermissionDenied
	}
	if err := f.w.Mkdir(ctx, f.path(dir)); err != nil {
		return err
	}
	f.madeHere(dir)
	return nil
}

// remove deletes p of the backend as the filer does: to the first trash
// that takes it, else for good.
func (f *bfs) remove(ctx context.Context, p string) error {
	for _, t := range f.trashes {
		if t.Takes(f.b, p) {
			return t.Trash(ctx, f.b, p)
		}
	}
	if f.w == nil {
		return fs.ErrorPermissionDenied
	}
	return f.w.Remove(ctx, p)
}

func (f *bfs) Rmdir(ctx context.Context, dir string) error {
	if f.readOnly(parentOf(dir)) {
		return fs.ErrorPermissionDenied
	}
	if f.hidden(dir) {
		return fs.ErrorDirNotFound
	}
	if es, err := f.b.List(ctx, f.path(dir)); err == nil && len(es) > 0 {
		return fs.ErrorDirectoryNotEmpty
	}
	err := f.remove(ctx, f.path(dir))
	if errors.Is(err, iofs.ErrNotExist) {
		return fs.ErrorDirNotFound
	}
	if errors.Is(err, backend.ErrNotEmpty) {
		return fs.ErrorDirectoryNotEmpty
	}
	return err
}

// Move moves the file src to remote, over the file there (a rename): one
// with an ID or a Ref is written over (over), not removed.
func (f *bfs) Move(ctx context.Context, src fs.Object, remote string) (fs.Object, error) {
	if f.readOnly(parentOf(src.Remote())) || f.readOnly(parentOf(remote)) {
		return nil, fs.ErrorPermissionDenied
	}
	so, ok := src.(*object)
	mv, can := backend.As[backend.Mover](f.b)
	if !ok || so.f != f || !can {
		return nil, fs.ErrorCantMove
	}
	if f.hidden(so.remote) {
		return nil, fs.ErrorObjectNotFound
	}
	dst := f.path(remote)
	if e, err := f.b.Stat(ctx, dst); err == nil {
		if isDir(e) || f.hidden(remote) {
			return nil, fmt.Errorf("%s: %w", remote, iofs.ErrExist)
		}
		if e.ReadOnly {
			return nil, fmt.Errorf("%s: %w", remote, backend.ErrReadOnly)
		}
		if f.w == nil {
			return nil, fs.ErrorPermissionDenied
		}
		if e.Ref != "" || e.ID != "" {
			return f.over(ctx, so, remote, dst)
		}
		if err := f.w.Remove(ctx, dst); err != nil {
			return nil, err
		}
	} else if !errors.Is(err, iofs.ErrNotExist) {
		// Not over what cannot be told (two entries of one name, say).
		return nil, err
	}
	if err := mv.Move(ctx, f.path(so.remote), dst); err != nil {
		return nil, err
	}
	f.madeHere(remote)
	f.forget(so.remote)
	e, err := f.b.Stat(ctx, dst)
	if err != nil {
		return nil, err
	}
	f.note(remote, e)
	return &object{f: f, remote: remote, e: e}, nil
}

// over moves the file so over the file at remote (dst, its path in the
// backend), an entry with an ID or a Ref (backend.Entry): written over
// with the bytes of so, then so removed. The entry is kept, its ID with
// it (and its revisions, where the backend keeps them): a remove and a
// move would make another entry, and the path of one of a repeated name,
// its Ref (name@ID), is no name to make one by.
func (f *bfs) over(ctx context.Context, so *object, remote, dst string) (fs.Object, error) {
	src := f.path(so.remote)
	se, err := f.b.Stat(ctx, src)
	if err != nil {
		return nil, err
	}
	rc, err := f.b.Open(ctx, src)
	if err != nil {
		return nil, err
	}
	e, err := f.w.Put(ctx, dst, rc, backend.PutHint{Size: se.Size, ModTime: se.ModTime, Mode: se.Mode, Overwrite: true})
	rc.Close()
	if err != nil {
		return nil, err
	}
	if err := f.w.Remove(ctx, src); err != nil {
		return nil, err
	}
	f.forget(so.remote)
	if e.Name == "" {
		if e, err = f.b.Stat(ctx, dst); err != nil {
			return nil, err
		}
	}
	f.note(remote, e)
	return &object{f: f, remote: remote, e: e}, nil
}

// DirMove moves the directory srcRemote of src to dstRemote, which does not exist.
func (f *bfs) DirMove(ctx context.Context, src fs.Fs, srcRemote, dstRemote string) error {
	if f.readOnly(parentOf(srcRemote)) || f.readOnly(parentOf(dstRemote)) {
		return fs.ErrorPermissionDenied
	}
	mv, can := backend.As[backend.Mover](f.b)
	if sf, ok := src.(*bfs); !ok || sf != f || !can {
		return fs.ErrorCantDirMove
	}
	if f.hidden(srcRemote) {
		return fs.ErrorDirNotFound
	}
	if _, err := f.b.Stat(ctx, f.path(dstRemote)); err == nil {
		return fs.ErrorDirExists
	}
	if err := mv.Move(ctx, f.path(srcRemote), f.path(dstRemote)); err != nil {
		return err
	}
	f.madeHere(dstRemote)
	f.forget(srcRemote)
	return nil
}

// object is a file of the backend.
type object struct {
	f      *bfs
	remote string
	e      backend.Entry
}

func (o *object) String() string                              { return o.remote }
func (o *object) Remote() string                              { return o.remote }
func (o *object) ModTime(context.Context) time.Time           { return o.f.modTime(o.e.ModTime) }
func (o *object) Size() int64                                 { return o.e.Size }
func (o *object) Fs() fs.Info                                 { return o.f }
func (o *object) Storable() bool                              { return true }
func (o *object) SetModTime(context.Context, time.Time) error { return fs.ErrorCantSetModTime }

func (o *object) Hash(context.Context, hash.Type) (string, error) {
	return "", hash.ErrUnsupported
}

// Open reads the file, from the offset and to the limit the options ask
// (backend.Open reads it from the start: a seek is a read and a discard,
// unless the file can seek).
func (o *object) Open(ctx context.Context, options ...fs.OpenOption) (io.ReadCloser, error) {
	var offset, limit int64 = 0, -1
	for _, opt := range options {
		switch x := opt.(type) {
		case *fs.SeekOption:
			offset = x.Offset
		case *fs.RangeOption:
			offset, limit = x.Decode(o.e.Size)
		}
	}
	rc, err := o.f.b.Open(ctx, o.f.path(o.remote))
	if err != nil {
		return nil, err
	}
	if offset > 0 {
		if s, ok := rc.(io.Seeker); ok {
			_, err = s.Seek(offset, io.SeekStart)
		} else {
			_, err = io.CopyN(io.Discard, rc, offset)
		}
		if err != nil && !errors.Is(err, io.EOF) {
			rc.Close()
			return nil, err
		}
	}
	var r io.Reader = rc
	if limit >= 0 {
		r = io.LimitReader(rc, limit)
	}
	o.f.readers.Add(1)
	return &reader{Reader: r, c: rc, f: o.f}, nil
}

type reader struct {
	io.Reader
	c    io.Closer
	f    *bfs
	once sync.Once
}

func (r *reader) Close() error {
	r.once.Do(func() { r.f.readers.Add(-1) })
	return r.c.Close()
}

// Update writes the file (made, or over itself).
func (o *object) Update(ctx context.Context, in io.Reader, src fs.ObjectInfo, options ...fs.OpenOption) error {
	err := o.update(ctx, in, src)
	if err != nil && o.f.failed != nil {
		o.f.failed(o.remote, err)
	}
	return err
}

// errRefused: a write the backend refuses, not tried again.
func errRefused(err error) error { return fserrors.NoRetryError(err) }

func (o *object) update(ctx context.Context, in io.Reader, src fs.ObjectInfo) error {
	p := o.f.path(o.remote)
	old, err := o.f.b.Stat(ctx, p)
	if err == nil {
		if o.f.hidden(o.remote) {
			// Not over a hidden entry of base.
			return errRefused(fmt.Errorf("%s: %w", o.remote, iofs.ErrExist))
		}
		if old.ReadOnly {
			// A file that cannot be written (as the filer has it).
			return errRefused(fmt.Errorf("%s: %w", o.remote, backend.ErrReadOnly))
		}
	} else if !errors.Is(err, iofs.ErrNotExist) {
		// Not over what cannot be told (two entries of one name, say).
		return errRefused(err)
	} else if o.f.readOnly(parentOf(o.remote)) {
		// Not made in a read-only directory.
		return errRefused(fmt.Errorf("%s: %w", o.remote, backend.ErrReadOnly))
	}
	if o.f.w == nil {
		return errRefused(fmt.Errorf("%s: %w", o.remote, backend.ErrReadOnly))
	}
	e, err := o.f.w.Put(ctx, p, in, backend.PutHint{
		Size:      src.Size(),
		ModTime:   src.ModTime(ctx),
		Overwrite: true,
	})
	if err != nil {
		return err
	}
	o.f.madeHere(o.remote)
	if e.Name == "" {
		if e, err = o.f.b.Stat(ctx, p); err != nil {
			return err
		}
	}
	o.f.note(o.remote, e)
	o.e = e
	return nil
}

func (o *object) Remove(ctx context.Context) error {
	if o.f.readOnly(parentOf(o.remote)) {
		return fs.ErrorPermissionDenied
	}
	if o.f.hidden(o.remote) {
		return fs.ErrorObjectNotFound
	}
	return o.f.remove(ctx, o.f.path(o.remote))
}

var (
	_ fs.Fs       = (*bfs)(nil)
	_ fs.Mover    = (*bfs)(nil)
	_ fs.DirMover = (*bfs)(nil)
	_ fs.Object   = (*object)(nil)
)
