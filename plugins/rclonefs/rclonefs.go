// Package rclonefs is the backend of an rclone remote ("drive:photos",
// ":sftp,host=example.com:/srv"). The remotes come from the rclone config
// file, as for the rclone command; the backends that can be used are those
// the binary imports (github.com/rclone/rclone/backend/...), in the
// configuration module of goda-filer.vim.
//
// The operations go through rclone's operations package, so a remote that
// cannot move or copy on the server falls back the way the rclone command
// does.
package rclonefs

import (
	"context"
	"errors"
	"fmt"
	"io"
	iofs "io/fs"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/rclone/rclone/fs"
	"github.com/rclone/rclone/fs/config"
	"github.com/rclone/rclone/fs/config/configfile"
	"github.com/rclone/rclone/fs/fspath"
	"github.com/rclone/rclone/fs/operations"
	"github.com/rclone/rclone/fs/walk"
	"golang.org/x/sync/errgroup"

	"github.com/gw31415/goda-filer.vim/backend"
)

var (
	installOnce sync.Once
	mu          sync.Mutex
	opened      = map[string]*Remote{}
)

// Opener opens rclone paths: "remote:path", ":backend,opt=val:path"
// (give it as the backend "rclone" in godafiler.Options for
// "rclone:drive:photos"). The rclone backends that it can open are the ones
// the configuration module imports. The config file is the one of the
// rclone command (RCLONE_CONFIG, or the default place).
func Opener() backend.Opener {
	return backend.OpenerFunc(func(ctx context.Context, spec string) (backend.Root, error) {
		name, p, err := fspath.SplitFs(spec)
		if err != nil {
			return backend.Root{}, err
		}
		if name == "" {
			return backend.Root{}, fmt.Errorf("%q has no remote (remote:path)", spec)
		}
		installOnce.Do(install)
		// A path from "/" is opened from "/" (sftp "remote:/srv" is not
		// "remote:srv", which is in the home directory).
		key := name
		if strings.HasPrefix(p, "/") {
			key += "/"
		}
		r, err := open(ctx, key)
		if err != nil {
			return backend.Root{}, err
		}
		return backend.Root{B: r, Key: key, Dir: backend.Clean(p)}, nil
	})
}

// install loads the config file of the rclone command. The command reads
// RCLONE_CONFIG through its --config flag, which a library does not have,
// so it is read here.
func install() {
	if p := os.Getenv("RCLONE_CONFIG"); p != "" {
		_ = config.SetConfigPath(p)
	}
	configfile.Install()
}

func open(ctx context.Context, key string) (*Remote, error) {
	mu.Lock()
	defer mu.Unlock()
	if r, ok := opened[key]; ok {
		return r, nil
	}
	f, err := fs.NewFs(ctx, key)
	if err != nil && !errors.Is(err, fs.ErrorIsFile) {
		return nil, err
	}
	r := New(f)
	opened[key] = r
	return r, nil
}

// Remote is the backend of one rclone Fs, from its root.
//
// It keeps the listing of a directory for a while (listTTL): opening a
// directory asks whether it is one (Stat, which finds it in its parent),
// then lists it, and the directories in it are found in that listing. A
// change made through the Remote drops the listings it touches; a change
// made elsewhere shows once they are old, or at once for a call with
// backend.Fresh (the user reading a directory again). A write never relies
// on a listing kept: whether its destination is free is asked of the
// remote.
type Remote struct {
	f fs.Fs

	mu    sync.Mutex
	lists map[string]listing // by directory
	gen   uint64             // changes made: a listing older than one is not kept
}

type listing struct {
	at time.Time
	es fs.DirEntries
}

// listTTL is how long a listing answers again.
const listTTL = 5 * time.Second

// maxLists bounds the listings kept: past it they are all dropped.
const maxLists = 512

// New makes the backend of f; its paths are those of f.
func New(f fs.Fs) *Remote { return &Remote{f: f, lists: map[string]listing{}} }

// readOnly is implemented by an rclone Fs that cannot be changed (such as
// the Git trees of goda-filer.vim).
type readOnly interface{ ReadOnly() bool }

func (r *Remote) Info() backend.Info {
	ro := false
	if x, ok := r.f.(readOnly); ok {
		ro = x.ReadOnly()
	}
	return backend.Info{Name: "rclone " + fs.ConfigString(r.f), ReadOnly: ro}
}

func mapErr(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, fs.ErrorObjectNotFound), errors.Is(err, fs.ErrorDirNotFound):
		return fmt.Errorf("%w: %v", iofs.ErrNotExist, err)
	case errors.Is(err, fs.ErrorPermissionDenied):
		return fmt.Errorf("%w: %v", iofs.ErrPermission, err)
	case errors.Is(err, fs.ErrorDirExists):
		return fmt.Errorf("%w: %v", iofs.ErrExist, err)
	case errors.Is(err, fs.ErrorDirectoryNotEmpty):
		return fmt.Errorf("%w: %v", backend.ErrNotEmpty, err)
	case errors.Is(err, fs.ErrorNotImplemented), errors.Is(err, fs.ErrorCantMove),
		errors.Is(err, fs.ErrorCantCopy), errors.Is(err, fs.ErrorCantDirMove),
		errors.Is(err, fs.ErrorCantPurge):
		return fmt.Errorf("%w: %v", backend.ErrNotSupported, err)
	}
	return err
}

// notFile: NewObject found no file there (there may be a directory).
func notFile(err error) bool {
	return errors.Is(err, fs.ErrorObjectNotFound) || errors.Is(err, fs.ErrorIsDir) ||
		errors.Is(err, fs.ErrorNotAFile)
}

func objEntry(o fs.Object) backend.Entry {
	return backend.Entry{
		Name:    backend.Base(o.Remote()),
		Type:    backend.File,
		Size:    o.Size(),
		ModTime: o.ModTime(context.Background()),
		Hidden:  strings.HasPrefix(backend.Base(o.Remote()), "."),
	}
}

func dirEntry(ctx context.Context, d fs.Directory) backend.Entry {
	name := backend.Base(d.Remote())
	return backend.Entry{Name: name, Type: backend.Dir, Size: -1, ModTime: d.ModTime(ctx),
		Hidden: strings.HasPrefix(name, ".")}
}

// kept is the listing of dir kept, when there is one young enough and ctx
// takes one.
func (r *Remote) kept(ctx context.Context, dir string) (fs.DirEntries, bool) {
	if backend.IsFresh(ctx) {
		return nil, false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	l, ok := r.lists[dir]
	if !ok || time.Since(l.at) >= listTTL {
		return nil, false
	}
	return l.es, true
}

// list lists dir, or answers with its listing kept.
func (r *Remote) list(ctx context.Context, dir string) (fs.DirEntries, error) {
	if es, ok := r.kept(ctx, dir); ok {
		return es, nil
	}
	r.mu.Lock()
	gen := r.gen
	r.mu.Unlock()
	es, err := r.f.List(ctx, dir)
	if err != nil {
		return nil, err
	}
	r.keep(dir, gen, es)
	return es, nil
}

// keep keeps es, the whole listing of dir begun at the generation gen,
// unless a change was made meanwhile.
func (r *Remote) keep(dir string, gen uint64, es fs.DirEntries) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.gen != gen {
		return
	}
	if len(r.lists) >= maxLists {
		r.lists = map[string]listing{}
	}
	r.lists[dir] = listing{at: time.Now(), es: es}
}

// changed drops the listings that a change of the paths ps touches: those
// of the directories they are in (a file put in a remote with no
// directories of its own makes them, the last one removed takes them), and
// of them and what is in them.
func (r *Remote) changed(ps ...string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.gen++
	for _, p := range ps {
		for d := p; d != ""; {
			d = backend.Parent(d)
			delete(r.lists, d)
		}
		for d := range r.lists {
			if backend.Within(d, p) {
				delete(r.lists, d)
			}
		}
	}
}

// find is the entry p in es (the listing of its parent).
func find(ctx context.Context, es fs.DirEntries, p string) (backend.Entry, error) {
	for _, e := range es {
		if e.Remote() != p {
			continue
		}
		switch x := e.(type) {
		case fs.Object:
			return objEntry(x), nil
		case fs.Directory:
			return dirEntry(ctx, x), nil
		}
	}
	return backend.Entry{}, fmt.Errorf("%s: %w", p, iofs.ErrNotExist)
}

// errTwins: two entries of the directory have the name (a remote that
// allows it: Google Drive). A path names either of them, so nothing is
// done by it: what is done would reach one of them, any.
var errTwins = errors.New("two entries have this name, which a path cannot tell apart")

// one: p names one entry at most. A remote that may hold two entries of
// one name (fs.Features.DuplicateFiles) is asked the listing of the parent
// (kept, as for Stat); the others hold one by their nature.
func (r *Remote) one(ctx context.Context, p string) error {
	if p == "" || !r.f.Features().DuplicateFiles {
		return nil
	}
	es, err := r.list(ctx, backend.Parent(p))
	if errors.Is(err, fs.ErrorDirNotFound) {
		return nil
	}
	if err != nil {
		return mapErr(err)
	}
	n := 0
	for _, e := range es {
		if e.Remote() == p {
			n++
		}
	}
	if n > 1 {
		return fmt.Errorf("%s: %w", p, errTwins)
	}
	return nil
}

func (r *Remote) Stat(ctx context.Context, p string) (backend.Entry, error) {
	if p == "" {
		return backend.Entry{Type: backend.Dir, Size: -1}, nil
	}
	if err := r.one(ctx, p); err != nil {
		return backend.Entry{}, err
	}
	if es, ok := r.kept(ctx, backend.Parent(p)); ok {
		return find(ctx, es, p)
	}
	o, err := r.f.NewObject(ctx, p)
	if err == nil {
		return objEntry(o), nil
	}
	if !notFile(err) {
		return backend.Entry{}, mapErr(err)
	}
	// A directory: find it in its parent (whose listing is kept, for the
	// directories in it).
	es, err := r.list(ctx, backend.Parent(p))
	if err != nil {
		return backend.Entry{}, mapErr(err)
	}
	return find(ctx, es, p)
}

func (r *Remote) List(ctx context.Context, dir string) ([]backend.Entry, error) {
	es, err := r.list(ctx, dir)
	if err != nil {
		return nil, mapErr(err)
	}
	return entries(ctx, es), nil
}

// ListPages lists dir a part at a time, as the remote answers it (rclone's
// ListP: drive, onedrive, dropbox, s3 and others page; a remote without
// ListP, such as sftp and local, answers it at once). A listing kept is
// one part; a listing is kept once it is whole (not one stopped).
func (r *Remote) ListPages(ctx context.Context, dir string, page func([]backend.Entry) error) error {
	if es, ok := r.kept(ctx, dir); ok {
		return page(entries(ctx, es))
	}
	r.mu.Lock()
	gen := r.gen
	r.mu.Unlock()
	var (
		mu  sync.Mutex
		all = fs.DirEntries{}
	)
	err := listP(ctx, r.f, dir, func(es fs.DirEntries) error {
		mu.Lock()
		defer mu.Unlock()
		all = append(all, es...)
		return page(entries(ctx, es))
	})
	if err != nil {
		return mapErr(err)
	}
	r.keep(dir, gen, all)
	return nil
}

// listP is listP of rclone's fs/list (v1.76): the remote's ListP, else its
// List as one part.
func listP(ctx context.Context, f fs.Fs, dir string, callback fs.ListRCallback) error {
	if doListP := f.Features().ListP; doListP != nil {
		return doListP(ctx, dir, callback)
	}
	es, err := f.List(ctx, dir)
	if err != nil {
		return err
	}
	return callback(es)
}

func entries(ctx context.Context, es fs.DirEntries) []backend.Entry {
	out := make([]backend.Entry, 0, len(es))
	for _, e := range es {
		switch x := e.(type) {
		case fs.Object:
			out = append(out, objEntry(x))
		case fs.Directory:
			out = append(out, dirEntry(ctx, x))
		}
	}
	return out
}

func (r *Remote) Open(ctx context.Context, p string) (io.ReadCloser, error) {
	if err := r.one(ctx, p); err != nil {
		return nil, err
	}
	o, err := r.f.NewObject(ctx, p)
	if err != nil {
		return nil, mapErr(err)
	}
	rc, err := o.Open(ctx)
	return rc, mapErr(err)
}

// fileFree fails with fs.ErrExist when there is an entry at p: one in the
// listing kept, or a file the remote has now (one call). The filer has
// made sure that p is free before (Stat); this is so that rclone, which
// writes over a file, never does.
func (r *Remote) fileFree(ctx context.Context, p string) error {
	if es, ok := r.kept(ctx, backend.Parent(p)); ok {
		if _, err := find(ctx, es, p); err == nil {
			return fmt.Errorf("%s: %w", p, iofs.ErrExist)
		}
	}
	_, err := r.f.NewObject(ctx, p)
	switch {
	case err == nil, errors.Is(err, fs.ErrorIsDir), errors.Is(err, fs.ErrorNotAFile):
		return fmt.Errorf("%s: %w", p, iofs.ErrExist)
	case errors.Is(err, fs.ErrorObjectNotFound):
		return nil
	}
	return mapErr(err)
}

// dirFree fails with fs.ErrExist when there is an entry at p, the parent
// of p listed now: a directory moved or copied there would be merged with
// one there.
func (r *Remote) dirFree(ctx context.Context, p string) error {
	es, err := r.list(backend.Fresh(ctx), backend.Parent(p))
	if err != nil && !errors.Is(err, fs.ErrorDirNotFound) {
		return mapErr(err)
	}
	if _, err := find(ctx, es, p); err == nil {
		return fmt.Errorf("%s: %w", p, iofs.ErrExist)
	}
	return nil
}

func (r *Remote) Put(ctx context.Context, p string, rd io.Reader, h backend.PutHint) (backend.Entry, error) {
	if !h.Overwrite {
		if err := r.fileFree(ctx, p); err != nil {
			return backend.Entry{}, err
		}
	} else if err := r.one(ctx, p); err != nil {
		return backend.Entry{}, err
	}
	defer r.changed(p)
	var (
		o   fs.Object
		err error
	)
	if h.Size >= 0 {
		o, err = operations.RcatSize(ctx, r.f, p, io.NopCloser(rd), h.Size, h.ModTime, nil)
	} else {
		o, err = operations.Rcat(ctx, r.f, p, io.NopCloser(rd), h.ModTime, nil)
	}
	if err != nil {
		return backend.Entry{}, mapErr(err)
	}
	return objEntry(o), nil
}

// Mkdir makes dir, which does not exist (backend.Writer: the filer and a
// mount look first; rclone makes nothing over an entry there).
func (r *Remote) Mkdir(ctx context.Context, dir string) error {
	defer r.changed(dir)
	return mapErr(operations.Mkdir(ctx, r.f, dir))
}

func (r *Remote) Remove(ctx context.Context, p string) error {
	if err := r.one(ctx, p); err != nil {
		return err
	}
	defer r.changed(p)
	o, err := r.f.NewObject(ctx, p)
	if err == nil {
		return mapErr(operations.DeleteFile(ctx, o))
	}
	if !notFile(err) {
		return mapErr(err)
	}
	return mapErr(operations.Rmdir(ctx, r.f, p))
}

func (r *Remote) Move(ctx context.Context, src, dst string) error {
	for _, p := range []string{src, dst} {
		if err := r.one(ctx, p); err != nil {
			return err
		}
	}
	defer r.changed(src, dst)
	o, err := r.f.NewObject(ctx, src)
	if err != nil && !notFile(err) {
		return mapErr(err)
	}
	if err != nil {
		// A directory (or nothing, which DirMove says).
		if err := r.dirFree(ctx, dst); err != nil {
			return err
		}
		return mapErr(operations.DirMove(ctx, r.f, src, dst))
	}
	if err := r.fileFree(ctx, dst); err != nil {
		return err
	}
	_, err = operations.Move(ctx, r.f, nil, dst, o)
	return mapErr(err)
}

// Copy copies a file on the server when the remote can (else rclone
// streams it), and a directory as rclone copy does: its files at once, as
// many as --transfers (the rclone config of the context) says, each on
// the server when the remote can.
func (r *Remote) Copy(ctx context.Context, src, dst string) error {
	if err := r.one(ctx, src); err != nil {
		return err
	}
	defer r.changed(dst)
	o, err := r.f.NewObject(ctx, src)
	if err != nil && !notFile(err) {
		return mapErr(err)
	}
	if err != nil {
		if err := r.dirFree(ctx, dst); err != nil {
			return err
		}
		return r.copyDir(ctx, src, dst)
	}
	if err := r.fileFree(ctx, dst); err != nil {
		return err
	}
	_, err = operations.Copy(ctx, r.f, nil, dst, o)
	return mapErr(err)
}

func (r *Remote) copyDir(ctx context.Context, src, dst string) error {
	var (
		dirs []string
		objs []fs.Object
	)
	err := walk.ListR(ctx, r.f, src, true, -1, walk.ListAll, func(es fs.DirEntries) error {
		for _, e := range es {
			switch x := e.(type) {
			case fs.Object:
				objs = append(objs, x)
			case fs.Directory:
				dirs = append(dirs, x.Remote())
			}
		}
		return nil
	})
	if err != nil {
		return mapErr(err)
	}
	rel := func(p string) string { return backend.Join(dst, strings.TrimPrefix(p[len(src):], "/")) }
	if err := operations.Mkdir(ctx, r.f, dst); err != nil {
		return mapErr(err)
	}
	// The directories, parents first; a remote with no empty directories
	// makes them with the files.
	if r.f.Features().CanHaveEmptyDirectories {
		sort.Strings(dirs)
		for _, d := range dirs {
			if err := operations.Mkdir(ctx, r.f, rel(d)); err != nil {
				return mapErr(err)
			}
		}
	}
	g, gctx := errgroup.WithContext(ctx)
	g.SetLimit(max(1, fs.GetConfig(ctx).Transfers))
	for _, o := range objs {
		g.Go(func() error {
			_, err := operations.Copy(gctx, r.f, nil, rel(o.Remote()), o)
			return err
		})
	}
	return mapErr(g.Wait())
}

func (r *Remote) RemoveAll(ctx context.Context, dir string) error {
	if dir == "" {
		return fmt.Errorf("refusing to purge the root of %s", fs.ConfigString(r.f))
	}
	if err := r.one(ctx, dir); err != nil {
		return err
	}
	defer r.changed(dir)
	return mapErr(operations.Purge(ctx, r.f, dir))
}

var (
	_ backend.Pager  = (*Remote)(nil)
	_ backend.Mover  = (*Remote)(nil)
	_ backend.Copier = (*Remote)(nil)
	_ backend.Purger = (*Remote)(nil)
)
