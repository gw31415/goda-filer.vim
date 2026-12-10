package rclonefs_test

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"testing"

	"github.com/rclone/rclone/fs"

	"github.com/gw31415/goda-filer.vim/backend"
	"github.com/gw31415/goda-filer.vim/plugins/rclonefs"
)

var runs int

// pagedFs is a countFs that lists in parts of 2 entries (ListP), as a
// remote that pages; with paged false, it has no ListP (as sftp).
func pagedFs(t *testing.T, root string, paged bool) *countFs {
	t.Helper()
	// (A root of its own each time: the memory remote outlives a test.)
	runs++
	c := newCountFs(t, fmt.Sprintf("%s%d", root, runs), 0)
	if !paged {
		c.feat.ListP = nil
		return c
	}
	c.feat.ListP = func(ctx context.Context, dir string, callback fs.ListRCallback) error {
		c.inc("ListP")
		es, err := c.Fs.List(ctx, dir)
		if err != nil {
			return err
		}
		for len(es) > 0 {
			n := min(2, len(es))
			if err := callback(es[:n]); err != nil {
				return err
			}
			es = es[n:]
		}
		return nil
	}
	return c
}

// pages lists dir of b with ListPages: the names of each part.
func pages(b *rclonefs.Remote, ctx context.Context, dir string, stop int) ([][]string, error) {
	var out [][]string
	err := b.ListPages(ctx, dir, func(es []backend.Entry) error {
		var part []string
		for _, e := range es {
			part = append(part, e.Name)
		}
		sort.Strings(part)
		out = append(out, part)
		if stop > 0 && len(out) == stop {
			return errors.New("stopped")
		}
		return nil
	})
	return out, err
}

func fill(t *testing.T, b *rclonefs.Remote, n int) {
	t.Helper()
	for i := range n {
		p := fmt.Sprintf("d/f%d", i)
		if _, err := b.Put(ctx, p, strings.NewReader(p), backend.PutHint{Size: int64(len(p))}); err != nil {
			t.Fatal(err)
		}
	}
}

func joined(parts [][]string) string {
	var all []string
	for _, p := range parts {
		all = append(all, p...)
	}
	sort.Strings(all)
	return strings.Join(all, " ")
}

// A remote with ListP: the parts as it gives them, the whole kept (and
// then one part); one stopped is not kept.
func TestListPagesPaged(t *testing.T) {
	c := pagedFs(t, ":memory:paged", true)
	b := rclonefs.New(c)
	if _, ok := backend.As[backend.Pager](b); !ok {
		t.Fatal("no Pager")
	}
	fill(t, b, 5)
	c.take()
	got, err := pages(b, ctx, "d", 0)
	if err != nil || len(got) != 3 || joined(got) != "f0 f1 f2 f3 f4" {
		t.Fatal(got, err)
	}
	if n, _ := c.take(); n != "ListP=1" {
		t.Fatal("calls:", n)
	}
	// Kept: one part, no call.
	got, err = pages(b, ctx, "d", 0)
	if err != nil || len(got) != 1 || joined(got) != "f0 f1 f2 f3 f4" {
		t.Fatal("kept:", got, err)
	}
	if got := names(t, b, "d"); len(got) != 5 {
		t.Fatal(got)
	}
	if n, _ := c.take(); n != "" {
		t.Fatal("calls for a listing kept:", n)
	}
	// Fresh: asked again.
	if _, err := pages(b, backend.Fresh(ctx), "d", 0); err != nil {
		t.Fatal(err)
	}
	if n, _ := c.take(); n != "ListP=1" {
		t.Fatal("fresh:", n)
	}

	// Stopped after its first part: not kept.
	c2 := pagedFs(t, ":memory:paged2", true)
	b2 := rclonefs.New(c2)
	fill(t, b2, 5)
	c2.take()
	got, err = pages(b2, ctx, "d", 1)
	if err == nil || len(got) != 1 {
		t.Fatal("stopped:", got, err)
	}
	if got := names(t, b2, "d"); len(got) != 5 {
		t.Fatal(got)
	}
	if n, _ := c2.take(); n != "List=1 ListP=1" {
		t.Fatal("a listing stopped was kept:", n)
	}
	// A directory not there.
	_, lerr := b2.List(ctx, "nothing")
	if _, err := pages(b2, ctx, "nothing", 0); (err == nil) != (lerr == nil) {
		t.Fatal("a directory not there:", err, lerr)
	}
}

// A remote without ListP: List, as one part, kept.
func TestListPagesWhole(t *testing.T) {
	c := pagedFs(t, ":memory:whole", false)
	b := rclonefs.New(c)
	fill(t, b, 5)
	c.take()
	got, err := pages(b, ctx, "d", 0)
	if err != nil || len(got) != 1 || joined(got) != "f0 f1 f2 f3 f4" {
		t.Fatal(got, err)
	}
	if n, _ := c.take(); n != "List=1" {
		t.Fatal("calls:", n)
	}
	if got := names(t, b, "d"); len(got) != 5 {
		t.Fatal(got)
	}
	if n, _ := c.take(); n != "" {
		t.Fatal("not kept:", n)
	}
}
