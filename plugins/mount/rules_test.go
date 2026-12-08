//go:build unix

package mount

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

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

func (b roBackend) Info() backend.Info {
	i := b.Backend.Info()
	i.ReadOnly = true
	return i
}

type labeled struct{ backend.Backend }

func (b labeled) Info() backend.Info {
	i := b.Backend.Info()
	i.Labeled = true
	return i
}

type editor struct{ backend.Backend }

func (editor) Check(context.Context, backend.Edit, bool) ([]backend.Change, []backend.Problem) {
	return nil, nil
}
func (editor) Apply(context.Context, backend.Edit) error { return nil }

// roFiles: the files named "ro*" cannot be written (Entry.ReadOnly).
type roFiles struct{ backend.Backend }

func (b roFiles) mark(e backend.Entry) backend.Entry {
	if strings.HasPrefix(e.Name, "ro") && e.Type == backend.File {
		e.ReadOnly = true
	}
	return e
}

func (b roFiles) Stat(ctx context.Context, p string) (backend.Entry, error) {
	e, err := b.Backend.Stat(ctx, p)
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

// A file that cannot be written (Entry.ReadOnly) is not written: the cache
// of the mount takes the write, but it is not saved, and is noted as not
// saved. (A rename over it is a delete and a rename, which the filer
// allows too.)
func TestReadOnlyFile(t *testing.T) {
	canMount(t)
	src := t.TempDir()
	write(t, filepath.Join(src, "ro.txt"), "R")
	write(t, filepath.Join(src, "a.txt"), "A")
	state := filepath.Join(t.TempDir(), "s")
	start(t, state, "rofile:"+src, "unmount")
	mp := filepath.Join(state, mountDir)
	_ = os.WriteFile(filepath.Join(mp, "ro.txt"), []byte("X"), 0o644)
	// The cache writes back after 5s.
	end := time.Now().Add(20 * time.Second)
	var failed []byte
	for time.Now().Before(end) {
		if failed, _ = os.ReadFile(filepath.Join(state, failedFile)); len(failed) > 0 {
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
	if !strings.Contains(string(failed), "ro.txt: ") {
		t.Errorf("not noted: %q", failed)
	}
	stop(t, state)
	if b, _ := os.ReadFile(filepath.Join(src, "ro.txt")); string(b) != "R" {
		t.Fatalf("written: %q", b)
	}
	if b, _ := os.ReadFile(filepath.Join(src, "a.txt")); string(b) != "A" {
		t.Fatalf("a.txt: %q", b)
	}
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
