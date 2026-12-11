//go:build unix

package mount

import (
	"bytes"
	"context"
	"fmt"
	"io"
	iofs "io/fs"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gw31415/goda-filer.vim/backend"
)

// twinb is a directory of files held by ID, as Google Drive holds them:
// two can have one name. An entry of a repeated name has the Ref
// name@ID, which reaches it while it is there (its name of its own
// again, too); a name that two have reaches neither (fs.ErrExist); a Ref
// of no entry, of a name an entry has, is not a name (fs.ErrNotExist), as
// rclonefs has them.
type twinb struct {
	mu    sync.Mutex
	files []*tfile
	next  int
}

type tfile struct {
	name, id string
	data     []byte
}

func (b *twinb) add(name, data string) string {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.next++
	f := &tfile{name: name, id: fmt.Sprintf("id%d", b.next), data: []byte(data)}
	b.files = append(b.files, f)
	return f.id
}

// dump is each file, "name@ID:data", sorted.
func (b *twinb) dump() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	var out []string
	for _, f := range b.files {
		out = append(out, f.name+"@"+f.id+":"+string(f.data))
	}
	sort.Strings(out)
	return out
}

func (b *twinb) count(name string) int {
	n := 0
	for _, f := range b.files {
		if f.name == name {
			n++
		}
	}
	return n
}

// find is the file of p (nil: none, and the name to make it by). Locked.
func (b *twinb) find(p string) (*tfile, error) {
	if name, id, ok := strings.Cut(p, "@"); ok {
		for _, f := range b.files {
			if f.name == name && f.id == id {
				return f, nil
			}
		}
		if b.count(name) > 0 {
			return nil, fmt.Errorf("%s: no entry has this Ref: %w", p, iofs.ErrNotExist)
		}
	}
	switch b.count(p) {
	case 0:
		return nil, nil
	case 1:
		for _, f := range b.files {
			if f.name == p {
				return f, nil
			}
		}
	}
	return nil, fmt.Errorf("%s: two entries have this name: %w", p, iofs.ErrExist)
}

func (b *twinb) entry(f *tfile) backend.Entry {
	e := backend.Entry{Name: f.name, ID: f.id, Type: backend.File, Size: int64(len(f.data)), ModTime: time.Unix(1, 0)}
	if b.count(f.name) > 1 {
		e.Ref = f.name + "@" + f.id
	}
	return e
}

func (b *twinb) Info() backend.Info { return backend.Info{Name: "twins"} }

func (b *twinb) Stat(_ context.Context, p string) (backend.Entry, error) {
	if p == "" {
		return backend.Entry{Type: backend.Dir, Size: -1}, nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	f, err := b.find(p)
	if err != nil {
		return backend.Entry{}, err
	}
	if f == nil {
		return backend.Entry{}, fmt.Errorf("%s: %w", p, iofs.ErrNotExist)
	}
	e := b.entry(f)
	if strings.Contains(p, "@") {
		e.Ref = p
	}
	return e, nil
}

func (b *twinb) List(_ context.Context, dir string) ([]backend.Entry, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	var out []backend.Entry
	for _, f := range b.files {
		out = append(out, b.entry(f))
	}
	return out, nil
}

func (b *twinb) Open(_ context.Context, p string) (io.ReadCloser, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	f, err := b.find(p)
	if err == nil && f == nil {
		err = iofs.ErrNotExist
	}
	if err != nil {
		return nil, err
	}
	return io.NopCloser(bytes.NewReader(bytes.Clone(f.data))), nil
}

func (b *twinb) Put(_ context.Context, p string, r io.Reader, h backend.PutHint) (backend.Entry, error) {
	data, err := io.ReadAll(r)
	if err != nil {
		return backend.Entry{}, err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	f, err := b.find(p)
	if err != nil {
		return backend.Entry{}, err
	}
	if f != nil && !h.Overwrite {
		return backend.Entry{}, fmt.Errorf("%s: %w", p, iofs.ErrExist)
	}
	if f == nil {
		b.next++
		f = &tfile{name: p, id: fmt.Sprintf("id%d", b.next)}
		b.files = append(b.files, f)
	}
	f.data = data
	return b.entry(f), nil
}

func (b *twinb) Mkdir(context.Context, string) error { return backend.ErrNotSupported }

func (b *twinb) Remove(_ context.Context, p string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	f, err := b.find(p)
	if err == nil && f == nil {
		err = iofs.ErrNotExist
	}
	if err != nil {
		return err
	}
	for i, g := range b.files {
		if g == f {
			b.files = append(b.files[:i], b.files[i+1:]...)
		}
	}
	return nil
}

func (b *twinb) Move(_ context.Context, src, dst string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	f, err := b.find(src)
	if err == nil && f == nil {
		err = iofs.ErrNotExist
	}
	if err != nil {
		return err
	}
	g, err := b.find(dst)
	if err != nil {
		return err
	}
	if g != nil {
		return fmt.Errorf("%s: %w", dst, iofs.ErrExist)
	}
	f.name = dst
	return nil
}

// A file saved over by its rename (an editor's atomic save: a file
// written beside it, renamed over it) in a mount of a backend whose
// entries have IDs is written over, the entry itself: its ID stays, and
// one of a repeated name (shown as name@ID) is not removed and made
// again as a file named "name@ID".
func TestMoveOverTwin(t *testing.T) {
	ctx := context.Background()
	b := &twinb{}
	a1 := b.add("a.txt", "one")
	a2 := b.add("a.txt", "two")
	c := b.add("c.txt", "c")
	b.add("tmp", "new")
	b.add("tmp2", "new c")
	f := newFs(ctx, b, "twins:", "", "", nil, nil)
	es, err := f.List(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	var ns []string
	for _, e := range es {
		ns = append(ns, e.Remote())
	}
	sort.Strings(ns)
	if got := strings.Join(ns, " "); got != "a.txt@"+a1+" a.txt@"+a2+" c.txt tmp tmp2" {
		t.Fatal(got)
	}
	move := func(src, dst string) {
		t.Helper()
		o, err := f.NewObject(ctx, src)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.Move(ctx, o, dst); err != nil {
			t.Fatal(err)
		}
	}
	move("tmp", "a.txt@"+a1)
	move("tmp2", "c.txt")
	want := []string{"a.txt@" + a1 + ":new", "a.txt@" + a2 + ":two", "c.txt@" + c + ":new c"}
	if got := b.dump(); strings.Join(got, " ") != strings.Join(want, " ") {
		t.Fatalf("got  %q\nwant %q", got, want)
	}
}
