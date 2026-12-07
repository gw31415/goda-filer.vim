// Package local is the backend of the local file system. One backend serves
// every local root: its paths are absolute paths without the leading "/".
package local

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/gw31415/goda-filer.vim/backend"
)

// FS is the local file system.
type FS struct{}

// New returns the local backend.
func New() *FS { return &FS{} }

var shared = New()

// The built-in plugin "local", tried first.
func init() {
	backend.Register(backend.Plugin{Name: "local", Order: 0, Opener: Opener()})
}

// Opener opens absolute paths, "~" and "~/...", and "file://" paths.
func Opener() backend.Opener {
	return backend.OpenerFunc(func(ctx context.Context, spec string) (backend.Root, bool, error) {
		p, ok := localSpec(spec)
		if !ok {
			return backend.Root{}, false, nil
		}
		return backend.Root{B: shared, Key: "local", Dir: backend.Clean(p)}, true, nil
	})
}

func localSpec(spec string) (string, bool) {
	spec = strings.TrimPrefix(spec, "file://")
	switch {
	case spec == "~" || strings.HasPrefix(spec, "~/"):
		home, err := os.UserHomeDir()
		if err != nil {
			return "", false
		}
		return filepath.ToSlash(filepath.Join(home, spec[1:])), true
	case filepath.IsAbs(spec):
		return filepath.ToSlash(filepath.Clean(spec)), true
	}
	return "", false
}

func (*FS) abs(p string) string { return "/" + p }

func (*FS) Info() backend.Info {
	return backend.Info{Name: "local", EmptyDirs: true, ModTimePrecision: time.Nanosecond, Local: true}
}

func entry(name string, fi fs.FileInfo, full string) backend.Entry {
	e := backend.Entry{Name: name, Size: fi.Size(), ModTime: fi.ModTime(), Mode: fi.Mode()}
	switch m := fi.Mode(); {
	case m&fs.ModeSymlink != 0:
		e.Type = backend.Symlink
		e.Target, _ = os.Readlink(full)
		if st, err := os.Stat(full); err == nil && st.IsDir() {
			e.LinkDir = true
		}
	case m.IsDir():
		e.Type = backend.Dir
	case m.IsRegular():
		e.Type = backend.File
	default:
		e.Type = backend.Other
	}
	if e.Type == backend.Dir || e.LinkDir {
		e.Size = -1
	}
	return e
}

func (l *FS) Stat(ctx context.Context, p string) (backend.Entry, error) {
	full := l.abs(p)
	fi, err := os.Lstat(full)
	if err != nil {
		return backend.Entry{}, err
	}
	return entry(backend.Base(p), fi, full), nil
}

func (l *FS) List(ctx context.Context, dir string) ([]backend.Entry, error) {
	full := l.abs(dir)
	des, err := os.ReadDir(full)
	if err != nil {
		return nil, err
	}
	es := make([]backend.Entry, 0, len(des))
	for _, de := range des {
		fi, err := de.Info()
		if err != nil {
			continue // removed meanwhile
		}
		es = append(es, entry(de.Name(), fi, filepath.Join(full, de.Name())))
	}
	return es, nil
}

func (l *FS) Open(ctx context.Context, p string) (io.ReadCloser, error) {
	return os.Open(l.abs(p))
}

func (l *FS) Put(ctx context.Context, p string, r io.Reader, h backend.PutHint) (backend.Entry, error) {
	flag := os.O_WRONLY | os.O_CREATE | os.O_EXCL
	if h.Overwrite {
		flag = os.O_WRONLY | os.O_CREATE | os.O_TRUNC
	}
	mode := h.Mode.Perm()
	if mode == 0 {
		mode = 0o644
	}
	full := l.abs(p)
	f, err := os.OpenFile(full, flag, mode)
	if err != nil {
		return backend.Entry{}, err
	}
	if _, err := io.Copy(f, r); err != nil {
		f.Close()
		return backend.Entry{}, err
	}
	if err := f.Close(); err != nil {
		return backend.Entry{}, err
	}
	if !h.ModTime.IsZero() {
		_ = os.Chtimes(full, h.ModTime, h.ModTime)
	}
	return l.Stat(ctx, p)
}

func (l *FS) Mkdir(ctx context.Context, dir string) error {
	return os.Mkdir(l.abs(dir), 0o755)
}

func (l *FS) Remove(ctx context.Context, p string) error {
	err := os.Remove(l.abs(p))
	if errors.Is(err, syscall.ENOTEMPTY) || errors.Is(err, syscall.EEXIST) {
		return fmt.Errorf("%s: %w", p, backend.ErrNotEmpty)
	}
	return err
}

// Move renames src to dst. It never replaces dst.
func (l *FS) Move(ctx context.Context, src, dst string) error {
	if err := rename(l.abs(src), l.abs(dst)); err != nil {
		if errors.Is(err, syscall.EXDEV) {
			return fmt.Errorf("%w: %s and %s are on different file systems", backend.ErrNotSupported, src, dst)
		}
		return err
	}
	return nil
}

func (l *FS) RemoveAll(ctx context.Context, dir string) error {
	full := l.abs(dir)
	if full == "/" {
		return fmt.Errorf("refusing to remove /")
	}
	return os.RemoveAll(full)
}

func (l *FS) Readlink(ctx context.Context, p string) (string, error) {
	return os.Readlink(l.abs(p))
}

func (l *FS) Symlink(ctx context.Context, target, p string) error {
	return os.Symlink(target, l.abs(p))
}

func (l *FS) LocalPath(p string) (string, bool) { return l.abs(p), true }

func (l *FS) Trash(ctx context.Context, p string) error { return trash(l.abs(p)) }

func (l *FS) Decorate(ctx context.Context, dir string, names []string) (map[string]backend.Mark, error) {
	return gitDecorate(ctx, l.abs(dir), names)
}

var (
	_ backend.Mover     = shared
	_ backend.Purger    = shared
	_ backend.Trasher   = shared
	_ backend.Linker    = shared
	_ backend.Localizer = shared
	_ backend.Decorator = shared
)
