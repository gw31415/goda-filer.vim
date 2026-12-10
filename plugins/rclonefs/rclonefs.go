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
	"strings"
	"sync"

	"github.com/rclone/rclone/fs"
	"github.com/rclone/rclone/fs/config"
	"github.com/rclone/rclone/fs/config/configfile"
	"github.com/rclone/rclone/fs/fspath"
	"github.com/rclone/rclone/fs/operations"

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
type Remote struct {
	f fs.Fs
}

// New makes the backend of f; its paths are those of f.
func New(f fs.Fs) *Remote { return &Remote{f: f} }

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

func objEntry(o fs.Object) backend.Entry {
	return backend.Entry{
		Name:    backend.Base(o.Remote()),
		Type:    backend.File,
		Size:    o.Size(),
		ModTime: o.ModTime(context.Background()),
		Hidden:  strings.HasPrefix(backend.Base(o.Remote()), "."),
	}
}

// errTwins: two entries of the directory have the name (a remote that
// allows it: Google Drive). A path names either of them, so nothing is
// done by it: what is done would reach one of them, any.
var errTwins = errors.New("two entries have this name, which a path cannot tell apart")

// one: p names one entry at most. A remote that may hold two entries of
// one name (fs.Features.DuplicateFiles) is asked the listing of the parent;
// the others hold one by their nature.
func (r *Remote) one(ctx context.Context, p string) error {
	if p == "" || !r.f.Features().DuplicateFiles {
		return nil
	}
	es, err := r.f.List(ctx, backend.Parent(p))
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
	o, err := r.f.NewObject(ctx, p)
	if err == nil {
		return objEntry(o), nil
	}
	if !errors.Is(err, fs.ErrorObjectNotFound) && !errors.Is(err, fs.ErrorIsDir) &&
		!errors.Is(err, fs.ErrorNotAFile) {
		return backend.Entry{}, mapErr(err)
	}
	// A directory: find it in its parent.
	es, err := r.f.List(ctx, backend.Parent(p))
	if err != nil {
		return backend.Entry{}, mapErr(err)
	}
	for _, e := range es {
		if d, ok := e.(fs.Directory); ok && d.Remote() == p {
			return backend.Entry{Name: backend.Base(p), Type: backend.Dir, Size: -1,
				ModTime: d.ModTime(ctx)}, nil
		}
	}
	return backend.Entry{}, fmt.Errorf("%s: %w", p, iofs.ErrNotExist)
}

func (r *Remote) List(ctx context.Context, dir string) ([]backend.Entry, error) {
	es, err := r.f.List(ctx, dir)
	if err != nil {
		return nil, mapErr(err)
	}
	out := make([]backend.Entry, 0, len(es))
	for _, e := range es {
		switch x := e.(type) {
		case fs.Object:
			out = append(out, objEntry(x))
		case fs.Directory:
			name := backend.Base(x.Remote())
			out = append(out, backend.Entry{Name: name, Type: backend.Dir,
				Size: -1, ModTime: x.ModTime(ctx), Hidden: strings.HasPrefix(name, ".")})
		}
	}
	return out, nil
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

func (r *Remote) exists(ctx context.Context, p string) (bool, error) {
	_, err := r.Stat(ctx, p)
	if err == nil {
		return true, nil
	}
	if errors.Is(err, iofs.ErrNotExist) {
		return false, nil
	}
	return false, err
}

func (r *Remote) Put(ctx context.Context, p string, rd io.Reader, h backend.PutHint) (backend.Entry, error) {
	if !h.Overwrite {
		if ok, err := r.exists(ctx, p); err != nil {
			return backend.Entry{}, err
		} else if ok {
			return backend.Entry{}, fmt.Errorf("%s: %w", p, iofs.ErrExist)
		}
	} else if err := r.one(ctx, p); err != nil {
		return backend.Entry{}, err
	}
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

func (r *Remote) Mkdir(ctx context.Context, dir string) error {
	if ok, err := r.exists(ctx, dir); err != nil {
		return err
	} else if ok {
		return fmt.Errorf("%s: %w", dir, iofs.ErrExist)
	}
	return mapErr(operations.Mkdir(ctx, r.f, dir))
}

func (r *Remote) Remove(ctx context.Context, p string) error {
	e, err := r.Stat(ctx, p)
	if err != nil {
		return err
	}
	if e.Type == backend.Dir {
		return mapErr(operations.Rmdir(ctx, r.f, p))
	}
	o, err := r.f.NewObject(ctx, p)
	if err != nil {
		return mapErr(err)
	}
	return mapErr(operations.DeleteFile(ctx, o))
}

func (r *Remote) Move(ctx context.Context, src, dst string) error {
	if ok, err := r.exists(ctx, dst); err != nil {
		return err
	} else if ok {
		return fmt.Errorf("%s: %w", dst, iofs.ErrExist)
	}
	e, err := r.Stat(ctx, src)
	if err != nil {
		return err
	}
	if e.Type == backend.Dir {
		return mapErr(operations.DirMove(ctx, r.f, src, dst))
	}
	o, err := r.f.NewObject(ctx, src)
	if err != nil {
		return mapErr(err)
	}
	_, err = operations.Move(ctx, r.f, nil, dst, o)
	return mapErr(err)
}

// Copy copies a file on the server when the remote can (else rclone
// streams it). A directory is left to the filer (ErrNotSupported).
func (r *Remote) Copy(ctx context.Context, src, dst string) error {
	if err := r.one(ctx, src); err != nil {
		return err
	}
	o, err := r.f.NewObject(ctx, src)
	if err != nil {
		if errors.Is(err, fs.ErrorIsDir) || errors.Is(err, fs.ErrorObjectNotFound) {
			return backend.ErrNotSupported
		}
		return mapErr(err)
	}
	if ok, err := r.exists(ctx, dst); err != nil {
		return err
	} else if ok {
		return fmt.Errorf("%s: %w", dst, iofs.ErrExist)
	}
	_, err = operations.Copy(ctx, r.f, nil, dst, o)
	return mapErr(err)
}

func (r *Remote) RemoveAll(ctx context.Context, dir string) error {
	if dir == "" {
		return fmt.Errorf("refusing to purge the root of %s", fs.ConfigString(r.f))
	}
	if err := r.one(ctx, dir); err != nil {
		return err
	}
	return mapErr(operations.Purge(ctx, r.f, dir))
}

var (
	_ backend.Mover  = (*Remote)(nil)
	_ backend.Copier = (*Remote)(nil)
	_ backend.Purger = (*Remote)(nil)
)
