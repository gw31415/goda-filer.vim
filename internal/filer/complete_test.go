package filer_test

import (
	"context"
	"slices"
	"testing"

	"github.com/gw31415/goda-filer.vim/backend"
	"github.com/gw31415/goda-filer.vim/internal/filer"
	"github.com/gw31415/goda-filer.vim/plugins/local"
)

// completing is a backend that completes its new lines: it tells what it
// was asked.
type completing struct {
	backend.Backend
	dir, text string
	ctx       context.Context
}

func (c *completing) Unwrap() backend.Backend { return c.Backend }

func (c *completing) Complete(ctx context.Context, dir, text string) ([]backend.Choice, bool, error) {
	c.dir, c.text, c.ctx = dir, text, ctx
	return []backend.Choice{{Label: text + "!", Action: "make"}}, text == "", nil
}

func completingSession(c *completing, readOnly bool) *filer.Session {
	open := backend.OpenerFunc(func(ctx context.Context, path string) (backend.Root, error) {
		r, err := local.Opener().OpenRoot(ctx, path)
		if err != nil {
			return r, err
		}
		if readOnly {
			r.B = backend.ReadOnly(r.B)
		}
		c.Backend = r.B
		r.B = c
		return r, nil
	})
	return filer.NewSession(filer.Options{Backends: map[string]backend.Opener{"local": open}})
}

func TestCompleteNewLines(t *testing.T) {
	dir := t.TempDir()
	tree(t, dir, "a/b/", "f.txt")
	c := &completing{}
	s := completingSession(c, false)
	if _, err := s.Open(ctx, 1, "local:"+dir); err != nil {
		t.Fatal(err)
	}
	b := &buf{t: t, s: s, n: 1}
	b.render()
	b.expand("a/")
	root := backend.Clean(dir)
	// Not told the document of the buffer yet: nothing.
	if _, _, _, _, ok := s.Complete(ctx, "doc", []string{"x"}, 0, 1); ok {
		t.Fatal("completed a buffer of no document")
	}
	s.SetDoc(1, "old")
	s.SetDoc(1, "doc") // renamed
	if _, _, _, _, ok := s.Complete(ctx, "old", []string{"x"}, 0, 1); ok {
		t.Fatal("completed by the old document")
	}
	i := b.find("b/")
	lines := slices.Clone(b.lines)
	lines = slices.Insert(lines, i+1, "    new/", "      yz  ", "\t\t\tq")
	lines = append(lines, "ne", "  under file")
	type want struct {
		lnum, cur int
		ok        bool
		dir, text string
		col, end  int
		more      bool
	}
	ln := len(lines)
	for _, w := range []want{
		{lnum: i + 2, cur: 8, ok: true, dir: root + "/a/b/new", text: "yz", col: 6, end: 8},
		{lnum: i + 2, cur: 6, ok: true, dir: root + "/a/b/new", text: "", col: 6, end: 8, more: true},
		{lnum: i + 2, cur: 5}, // in the indent
		{lnum: i + 3, cur: 4, ok: true, dir: root + "/a/b/new", text: "q", col: 3, end: 4}, // tabs are two
		{lnum: i + 1, cur: 6, ok: true, dir: root + "/a/b", text: "ne", col: 4, end: 8},
		{lnum: ln - 2, cur: 2, ok: true, dir: root, text: "ne", col: 0, end: 2},
		{lnum: ln - 1, cur: 12},       // under a file
		{lnum: i, cur: len(lines[i])}, // an entry
	} {
		c.dir, c.text = "", ""
		cs, col, end, more, ok := s.Complete(ctx, "doc", lines, w.lnum, w.cur)
		if ok != w.ok {
			t.Fatalf("line %q at %d: ok %v", lines[w.lnum], w.cur, ok)
		}
		if !ok {
			continue
		}
		if c.dir != w.dir || c.text != w.text || col != w.col || end != w.end || more != w.more ||
			len(cs) != 1 || cs[0].Label != w.text+"!" {
			t.Fatalf("line %q at %d: asked %q %q, got %v [%d, %d) more %v", lines[w.lnum], w.cur, c.dir, c.text, cs, col, end, more)
		}
	}
	// The question ends with the client's.
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	s.Complete(cctx, "doc", lines, ln-2, 2)
	if c.ctx.Err() == nil {
		t.Fatal("the backend's context did not end")
	}
	// Closed: forgotten.
	s.Close(1)
	if _, _, _, _, ok := s.Complete(ctx, "doc", lines, ln-2, 2); ok {
		t.Fatal("completed a closed buffer")
	}
}

func TestCompleteReadOnly(t *testing.T) {
	dir := t.TempDir()
	c := &completing{}
	s := completingSession(c, true)
	if _, err := s.Open(ctx, 1, "local:"+dir); err != nil {
		t.Fatal(err)
	}
	s.SetDoc(1, "doc")
	if _, _, _, _, ok := s.Complete(ctx, "doc", []string{"x"}, 0, 1); ok || c.text != "" {
		t.Fatal("completed a buffer that cannot be saved")
	}
}
