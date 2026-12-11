package rclonefs_test

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	_ "github.com/rclone/rclone/backend/memory"
	"github.com/rclone/rclone/fstest/mockfs"
	"github.com/rclone/rclone/fstest/mockobject"

	"github.com/gw31415/goda-filer.vim/backend"
	"github.com/gw31415/goda-filer.vim/internal/filer"
	"github.com/gw31415/goda-filer.vim/plugins/local"
	"github.com/gw31415/goda-filer.vim/plugins/rclonefs"
)

var ctx = context.Background()

func names(t *testing.T, b backend.Backend, dir string) []string {
	t.Helper()
	es, err := b.List(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range es {
		n := e.Name
		if e.Type == backend.Dir {
			n += "/"
		}
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

func TestBackend(t *testing.T) {
	t.Setenv("RCLONE_CONFIG", filepath.Join(t.TempDir(), "rclone.conf"))
	// (A bucket of its own each time: the memory remote outlives a test.)
	runs++
	bucket := fmt.Sprintf("bucket%d", runs)
	r, err := rclonefs.Opener().OpenRoot(ctx, ":memory:"+bucket+"/dir")
	if err != nil {
		t.Fatal(err)
	}
	b := r.B.(interface {
		backend.Backend
		backend.Writer
	})
	if err := b.Mkdir(ctx, bucket); err != nil {
		t.Fatal(err)
	}
	if err := b.Mkdir(ctx, r.Dir); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Put(ctx, r.Dir+"/a.txt", strings.NewReader("hello"), backend.PutHint{Size: 5}); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Put(ctx, r.Dir+"/a.txt", strings.NewReader("x"), backend.PutHint{Size: 1}); err == nil {
		t.Fatal("Put replaced a file")
	}
	if err := b.(backend.Mover).Move(ctx, r.Dir+"/a.txt", r.Dir+"/b.txt"); err != nil {
		t.Fatal(err)
	}
	if err := b.(backend.Copier).Copy(ctx, r.Dir+"/b.txt", r.Dir+"/c.txt"); err != nil {
		t.Fatal(err)
	}
	if got := names(t, b, r.Dir); strings.Join(got, " ") != "b.txt c.txt" {
		t.Fatal(got)
	}
	rc, err := b.Open(ctx, r.Dir+"/c.txt")
	if err != nil {
		t.Fatal(err)
	}
	data, _ := io.ReadAll(rc)
	rc.Close()
	if string(data) != "hello" {
		t.Fatal(string(data))
	}
	if e, err := b.Stat(ctx, r.Dir); err != nil || e.Type != backend.Dir {
		t.Fatal(e, err)
	}
	if _, err := b.Stat(ctx, r.Dir+"/nope"); err == nil {
		t.Fatal("Stat of nothing")
	}
}

// A file moved from a local buffer to a buffer of a remote.
func TestMoveAcrossBackends(t *testing.T) {
	t.Setenv("RCLONE_CONFIG", filepath.Join(t.TempDir(), "rclone.conf"))
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "f.txt"), []byte("data"), 0o644); err != nil {
		t.Fatal(err)
	}
	runs++
	box := fmt.Sprintf("box%d", runs)
	r, err := rclonefs.Opener().OpenRoot(ctx, ":memory:"+box)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.B.(backend.Writer).Mkdir(ctx, box); err != nil {
		t.Fatal(err)
	}
	s := filer.NewSession(filer.Options{Backends: map[string]backend.Opener{
		"local": local.Opener(), "rclone": rclonefs.Opener(),
	}})
	if _, err := s.Open(ctx, 1, "local:"+dir); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Open(ctx, 2, "rclone::memory:"+box); err != nil {
		t.Fatal(err)
	}
	l1, err := s.Render(ctx, 1, filer.State{Hidden: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Render(ctx, 2, filer.State{Hidden: true}); err != nil {
		t.Fatal(err)
	}
	p, err := s.Plan(ctx, []filer.Edit{{Buf: 1, Lines: nil, Visible: []int{l1[0].ID}}, {Buf: 2, Lines: []string{l1[0].Text, "new/x.txt"}}})
	if err != nil {
		t.Fatal(err)
	}
	res, err := s.Apply(ctx, p.ID)
	if err != nil || !res.OK {
		t.Fatal(err, res.Ops[0])
	}
	if got := names(t, r.B, box); strings.Join(got, " ") != "f.txt new/" {
		t.Fatal(got)
	}
	if _, err := os.Stat(filepath.Join(dir, "f.txt")); !os.IsNotExist(err) {
		t.Fatal("not removed from the local directory")
	}
}

// A remote that may hold two files of one name (Google Drive) but gives
// them no IDs does nothing by the path of two: it would reach either of
// them.
func TestTwinsNoIDs(t *testing.T) {
	f, err := mockfs.NewFs(ctx, "mock", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	f.Features().DuplicateFiles = true
	m := f.(*mockfs.Fs)
	m.AddObject(mockobject.New("a.txt"))
	m.AddObject(mockobject.New("a.txt"))
	m.AddObject(mockobject.New("b.txt"))
	r := rclonefs.New(f)
	if _, err := r.Stat(ctx, "b.txt"); err != nil {
		t.Fatal(err)
	}
	for what, err := range map[string]error{
		"stat":   func() error { _, err := r.Stat(ctx, "a.txt"); return err }(),
		"open":   func() error { _, err := r.Open(ctx, "a.txt"); return err }(),
		"remove": r.Remove(ctx, "a.txt"),
		"move":   r.Move(ctx, "a.txt", "c.txt"),
		"copy":   r.Copy(ctx, "a.txt", "c.txt"),
		"over":   r.Move(ctx, "b.txt", "a.txt"),
	} {
		if err == nil || !strings.Contains(err.Error(), "two entries") {
			t.Errorf("%s: %v", what, err)
		}
	}
}
