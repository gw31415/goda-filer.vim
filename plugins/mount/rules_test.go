//go:build unix

package mount

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/gw31415/goda-filer.vim/backend"
	"github.com/gw31415/goda-filer.vim/plugins/local"
)

// The backends of the tests: local files, and local files seen as the
// backends whose rules the mount must keep.
func testBackends() map[string]backend.Opener {
	wrap := func(f func(backend.Backend) backend.Backend) backend.Opener {
		return backend.OpenerFunc(func(ctx context.Context, p string) (backend.Root, error) {
			r, err := local.Opener().OpenRoot(ctx, p)
			r.B = f(r.B)
			return r, err
		})
	}
	return map[string]backend.Opener{
		"local":   local.Opener(),
		"ro":      wrap(func(b backend.Backend) backend.Backend { return roBackend{b} }),
		"labeled": wrap(func(b backend.Backend) backend.Backend { return labeled{b} }),
		"editor":  wrap(func(b backend.Backend) backend.Backend { return editor{b} }),
		"rofile":  wrap(func(b backend.Backend) backend.Backend { return roFiles{b} }),
	}
}

type roBackend struct{ backend.Backend }

// Unwrap: the capabilities of the local backend (its Writer), so that
// the mount is read-only for the rule tested, not for want of a Writer.
func (b roBackend) Unwrap() backend.Backend { return b.Backend }

func (b roBackend) Info() backend.Info {
	i := b.Backend.Info()
	i.ReadOnly = true
	return i
}

type labeled struct{ backend.Backend }

// Unwrap: the capabilities of the local backend (its Writer), so that
// the mount is read-only for the rule tested, not for want of a Writer.
func (b labeled) Unwrap() backend.Backend { return b.Backend }

func (b labeled) Info() backend.Info {
	i := b.Backend.Info()
	i.Labeled = true
	return i
}

type editor struct{ backend.Backend }

// Unwrap: the capabilities of the local backend (its Writer), so that
// the mount is read-only for the rule tested, not for want of a Writer.
func (b editor) Unwrap() backend.Backend { return b.Backend }

func (editor) Check(context.Context, backend.Edit, bool) ([]backend.Change, []backend.Problem) {
	return nil, nil
}
func (editor) Apply(context.Context, backend.Edit) error { return nil }

// roFiles: the files and directories named "ro*" are read-only
// (Entry.ReadOnly).
type roFiles struct{ backend.Backend }

func (b roFiles) mark(e backend.Entry) backend.Entry {
	if strings.HasPrefix(e.Name, "ro") {
		e.ReadOnly = true
	}
	return e
}

func (b roFiles) Stat(ctx context.Context, p string) (backend.Entry, error) {
	e, err := b.Backend.Stat(ctx, p)
	if err == nil && e.Name == "" {
		e.Name = backend.Base(p)
	}
	return b.mark(e), err
}

func (b roFiles) List(ctx context.Context, dir string) ([]backend.Entry, error) {
	es, err := b.Backend.List(ctx, dir)
	for i := range es {
		es[i] = b.mark(es[i])
	}
	return es, err
}

func (b roFiles) Move(ctx context.Context, src, dst string) error {
	return b.Backend.(backend.Mover).Move(ctx, src, dst)
}

// Unwrap: the Writer of the local backend, which backend.As finds only
// through it (the paths are those of the local backend).
func (b roFiles) Unwrap() backend.Backend { return b.Backend }

// testTrash takes the files named "t*": it moves them to "<name>.trashed".
type testTrash struct{}

func (testTrash) Takes(b backend.Backend, p string) bool {
	return strings.HasPrefix(backend.Base(p), "t")
}

func (testTrash) Trash(ctx context.Context, b backend.Backend, p string) error {
	return b.(backend.Mover).Move(ctx, p, p+".trashed")
}

// A backend that cannot be changed, and the backends the filer saves only
// through an Editor (labeled, or an Editor), are mounted read-only.
func TestReadOnlyBackends(t *testing.T) {
	canMount(t)
	for _, domain := range []string{"ro", "labeled", "editor"} {
		t.Run(domain, func(t *testing.T) {
			src := t.TempDir()
			write(t, filepath.Join(src, "a.txt"), "A")
			state := filepath.Join(t.TempDir(), "s")
			start(t, state, domain+":"+src, "unmount")
			mp := filepath.Join(state, mountDir)
			if b, err := os.ReadFile(filepath.Join(mp, "a.txt")); err != nil || string(b) != "A" {
				t.Fatalf("read: %q %v", b, err)
			}
			for what, err := range map[string]error{
				"write":  os.WriteFile(filepath.Join(mp, "a.txt"), []byte("X"), 0o644),
				"create": os.WriteFile(filepath.Join(mp, "new.txt"), []byte("N"), 0o644),
				"mkdir":  os.Mkdir(filepath.Join(mp, "d"), 0o755),
				"rename": os.Rename(filepath.Join(mp, "a.txt"), filepath.Join(mp, "b.txt")),
				"remove": os.Remove(filepath.Join(mp, "a.txt")),
			} {
				if err == nil {
					t.Errorf("%s: not refused", what)
				}
			}
			stop(t, state)
			if ns := names(t, src); !slices.Equal(ns, []string{"a.txt"}) {
				t.Fatalf("changed: %v", ns)
			}
			if b, _ := os.ReadFile(filepath.Join(src, "a.txt")); string(b) != "A" {
				t.Fatalf("written: %q", b)
			}
		})
	}
}

// A read-only file (Entry.ReadOnly) is shown without write permission,
// and is not opened for writing nor truncated; it may be renamed and
// removed, as in the filer.
func TestReadOnlyFile(t *testing.T) {
	canMount(t)
	src := t.TempDir()
	write(t, filepath.Join(src, "ro.txt"), "R")
	state := filepath.Join(t.TempDir(), "s")
	start(t, state, "rofile:"+src, "unmount")
	mp := filepath.Join(state, mountDir)
	fi, err := os.Stat(filepath.Join(mp, "ro.txt"))
	if err != nil || fi.Mode().Perm()&0o222 != 0 {
		t.Fatalf("mode: %v %v", fi, err)
	}
	if err := os.WriteFile(filepath.Join(mp, "ro.txt"), []byte("X"), 0o644); !errors.Is(err, os.ErrPermission) {
		t.Errorf("write: %v", err)
	}
	// FUSE refuses the open; NFS has no open (its ACCESS of go-nfs grants
	// all), and refuses the write, by the close at the latest.
	if f, err := os.OpenFile(filepath.Join(mp, "ro.txt"), os.O_RDWR, 0); err == nil {
		if runtime.GOOS == "linux" {
			t.Error("opened for writing")
		}
		_, werr := f.WriteAt([]byte("Y"), 0)
		if cerr := f.Close(); werr == nil && cerr == nil {
			t.Error("written")
		}
	}
	if err := os.Truncate(filepath.Join(mp, "ro.txt"), 0); !errors.Is(err, os.ErrPermission) {
		t.Errorf("truncate: %v", err)
	}
	if b, err := os.ReadFile(filepath.Join(mp, "ro.txt")); err != nil || string(b) != "R" {
		t.Errorf("read: %q %v", b, err)
	}
	if err := os.Rename(filepath.Join(mp, "ro.txt"), filepath.Join(mp, "ro2.txt")); err != nil {
		t.Errorf("rename: %v", err)
	}
	stop(t, state)
	if ns := names(t, src); !slices.Equal(ns, []string{"ro2.txt"}) {
		t.Fatalf("left: %v", ns)
	}
	if b, _ := os.ReadFile(filepath.Join(src, "ro2.txt")); string(b) != "R" {
		t.Fatalf("written: %q", b)
	}
}

// A read-only directory is shown without write permission, and nothing is
// made, removed or renamed in it, or moved in or out; what is in it can
// be written (it is not read-only itself), and the directory can be
// renamed.
func TestReadOnlyDir(t *testing.T) {
	canMount(t)
	src := t.TempDir()
	write(t, filepath.Join(src, "rodir", "x.txt"), "X")
	write(t, filepath.Join(src, "a.txt"), "A")
	state := filepath.Join(t.TempDir(), "s")
	start(t, state, "rofile:"+src, "unmount")
	mp := filepath.Join(state, mountDir)
	ro := filepath.Join(mp, "rodir")
	fi, err := os.Stat(ro)
	if err != nil || fi.Mode().Perm()&0o222 != 0 {
		t.Fatalf("mode: %v %v", fi, err)
	}
	for what, err := range map[string]error{
		"create":     os.WriteFile(filepath.Join(ro, "new.txt"), []byte("N"), 0o644),
		"mkdir":      os.Mkdir(filepath.Join(ro, "d"), 0o755),
		"remove":     os.Remove(filepath.Join(ro, "x.txt")),
		"rename":     os.Rename(filepath.Join(ro, "x.txt"), filepath.Join(ro, "y.txt")),
		"move out":   os.Rename(filepath.Join(ro, "x.txt"), filepath.Join(mp, "x.txt")),
		"move in":    os.Rename(filepath.Join(mp, "a.txt"), filepath.Join(ro, "a.txt")),
		"symlink in": os.Symlink("x.txt", filepath.Join(ro, "l")),
	} {
		if !errors.Is(err, os.ErrPermission) {
			t.Errorf("%s: %v", what, err)
		}
	}
	if err := os.WriteFile(filepath.Join(ro, "x.txt"), []byte("X2"), 0o644); err != nil {
		t.Errorf("write in it: %v", err)
	}
	if err := os.Rename(ro, filepath.Join(mp, "rodir2")); err != nil {
		t.Errorf("rename it: %v", err)
	}
	stop(t, state)
	if got := walk(t, src); !slices.Equal(got, []string{"a.txt", "rodir2/", "rodir2/x.txt"}) {
		t.Fatalf("left: %v", got)
	}
	if b, _ := os.ReadFile(filepath.Join(src, "rodir2", "x.txt")); string(b) != "X2" {
		t.Fatalf("x.txt: %q", b)
	}
}

// walk is every path under dir ("a/", "a/b.txt"), sorted.
func walk(t *testing.T, dir string) []string {
	t.Helper()
	var out []string
	err := filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil || p == dir {
			return err
		}
		rel, _ := filepath.Rel(dir, p)
		if d.IsDir() {
			rel += "/"
		}
		out = append(out, rel)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(out)
	return out
}

// A delete goes to the trash that takes it, as in the filer.
func TestTrash(t *testing.T) {
	canMount(t)
	src := t.TempDir()
	write(t, filepath.Join(src, "trash.txt"), "T")
	write(t, filepath.Join(src, "gone.txt"), "G")
	state := filepath.Join(t.TempDir(), "s")
	start(t, state, "local:"+src, "unmount")
	mp := filepath.Join(state, mountDir)
	for _, n := range []string{"trash.txt", "gone.txt"} {
		if err := os.Remove(filepath.Join(mp, n)); err != nil {
			t.Fatal(err)
		}
	}
	stop(t, state)
	if ns := names(t, src); !slices.Equal(ns, []string{"trash.txt.trashed"}) {
		t.Fatalf("left: %v", ns)
	}
}
