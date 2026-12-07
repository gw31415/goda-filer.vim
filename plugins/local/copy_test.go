package local

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gw31415/goda-filer.vim/backend"
)

func TestCopy(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	rel := func(p string) string { return strings.TrimPrefix(filepath.ToSlash(filepath.Join(dir, p)), "/") }
	old := time.Date(2020, 1, 2, 3, 4, 5, 0, time.UTC)

	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(os.MkdirAll(filepath.Join(dir, "src/sub"), 0o755))
	must(os.WriteFile(filepath.Join(dir, "src/a.txt"), []byte("a"), 0o600))
	must(os.WriteFile(filepath.Join(dir, "src/sub/b.txt"), []byte("b"), 0o644))
	must(os.Symlink("a.txt", filepath.Join(dir, "src/link")))
	must(os.Chtimes(filepath.Join(dir, "src/a.txt"), old, old))

	var c backend.Copier = New()

	// A file.
	must(c.Copy(ctx, rel("src/a.txt"), rel("a2.txt")))
	if b, _ := os.ReadFile(filepath.Join(dir, "a2.txt")); string(b) != "a" {
		t.Fatalf("a2.txt = %q", b)
	}
	fi, err := os.Stat(filepath.Join(dir, "a2.txt"))
	must(err)
	if fi.Mode().Perm() != 0o600 || !fi.ModTime().Equal(old) {
		t.Fatalf("a2.txt: mode %v, mtime %v", fi.Mode().Perm(), fi.ModTime())
	}

	// A directory with its contents and a symbolic link.
	must(c.Copy(ctx, rel("src"), rel("dst")))
	if b, _ := os.ReadFile(filepath.Join(dir, "dst/sub/b.txt")); string(b) != "b" {
		t.Fatalf("dst/sub/b.txt = %q", b)
	}
	if target, err := os.Readlink(filepath.Join(dir, "dst/link")); err != nil || target != "a.txt" {
		t.Fatalf("dst/link -> %q, %v", target, err)
	}

	// Never replaces.
	must(os.WriteFile(filepath.Join(dir, "keep.txt"), []byte("keep"), 0o644))
	if err := c.Copy(ctx, rel("src/a.txt"), rel("keep.txt")); !errors.Is(err, fs.ErrExist) {
		t.Fatalf("copy over a file: %v", err)
	}
	if err := c.Copy(ctx, rel("src"), rel("dst")); !errors.Is(err, fs.ErrExist) {
		t.Fatalf("copy over a directory: %v", err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "keep.txt")); string(b) != "keep" {
		t.Fatalf("keep.txt = %q", b)
	}
}
