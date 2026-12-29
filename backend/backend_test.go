package backend

import (
	"context"
	"io"
	"slices"
	"testing"
)

type nb struct{}

func (nb) Info() Info                                          { return Info{Name: "nb"} }
func (nb) Stat(context.Context, string) (Entry, error)         { return Entry{}, nil }
func (nb) List(context.Context, string) ([]Entry, error)       { return nil, nil }
func (nb) Open(context.Context, string) (io.ReadCloser, error) { return nil, ErrNotSupported }
func (nb) Put(context.Context, string, io.Reader, PutHint) (Entry, error) {
	return Entry{}, nil
}
func (nb) Mkdir(context.Context, string) error  { return nil }
func (nb) Remove(context.Context, string) error { return nil }
func (nb) Enter(p string) (string, bool)        { return "tree:" + p, true }
func (nb) Parent() (string, string, bool)       { return "log:", "x", true }
func (nb) Choices(context.Context, string) ([]Choice, error) {
	return []Choice{{Label: "pick"}}, nil
}
func (nb) Describe(_ context.Context, p, _ string) (string, error) { return "about " + p, nil }

type updatable struct{ nb }

func (updatable) UpdateID(context.Context, string, string, io.Reader, PutHint) (Entry, error) {
	return Entry{}, nil
}

func TestReadOnlyKeepsWhatDoesNotChange(t *testing.T) {
	ro := ReadOnly(nb{})
	if _, ok := Writable(ro); ok || !ro.Info().ReadOnly {
		t.Fatal("still writable")
	}
	n, ok := As[Neighbor](ro)
	if !ok {
		t.Fatal("no Neighbor")
	}
	if s, ok := n.Enter("a"); !ok || s != "tree:a" {
		t.Fatalf("Enter: %q %v", s, ok)
	}
	if s, name, ok := n.Parent(); !ok || s != "log:" || name != "x" {
		t.Fatalf("Parent: %q %q %v", s, name, ok)
	}
	g, _ := As[Guide](ro)
	if d, _ := g.Describe(context.Background(), "a", ""); d != "about a" {
		t.Fatalf("Describe: %q", d)
	}
	for _, ok := range []bool{has[Writer](ro), has[Mover](ro), has[Editor](ro)} {
		if ok {
			t.Fatal("a capability that changes it")
		}
	}
	if !has[IDUpdater](updatable{}) || has[IDUpdater](ReadOnly(updatable{})) {
		t.Fatal("read-only wrapper exposed the identity-bound updater")
	}
	// A capability of your own, through a wrapper of your own.
	if _, ok := As[sizer](wrap{ReadOnly(sized{})}); !ok {
		t.Fatal("own capability lost")
	}
	if _, ok := As[Writer](wrap{nb{}}); !ok {
		t.Fatal("Writer not found through a wrapper")
	}
}

func has[T any](b Backend) bool { _, ok := As[T](b); return ok }

type sizer interface{ Size() int64 }

type sized struct{ nb }

func (sized) Size() int64 { return 1 }

type wrap struct{ Backend }

func (w wrap) Unwrap() Backend { return w.Backend }

func TestFresh(t *testing.T) {
	ctx := context.Background()
	if IsFresh(ctx) {
		t.Fatal("fresh by default")
	}
	if !IsFresh(Fresh(ctx)) {
		t.Fatal("not fresh")
	}
}

// Entries of one name keep one order, whatever order they come in: by the
// elements of their paths.
func TestSortTwins(t *testing.T) {
	a := []Entry{
		{Name: "b"}, {Name: "a", Ref: "a@2"}, {Name: "d", Type: Dir, Ref: "d@9"},
		{Name: "a", Ref: "a@1"}, {Name: "d", Type: Dir, Ref: "d@3"},
	}
	b := slices.Clone(a)
	slices.Reverse(b)
	Sort(a)
	Sort(b)
	var got, rev []string
	for i := range a {
		got, rev = append(got, a[i].Elem()), append(rev, b[i].Elem())
	}
	want := []string{"d@3", "d@9", "a@1", "a@2", "b"}
	if !slices.Equal(got, want) || !slices.Equal(rev, want) {
		t.Fatalf("got %q and %q, want %q", got, rev, want)
	}
}

func TestSortStableNames(t *testing.T) {
	entries := []Entry{
		{Name: "ä", ID: "first"}, {Name: "Ä", ID: "upper"}, {Name: "a", ID: "file"},
		{Name: "z", LinkDir: true, ID: "link"}, {Name: "ä", ID: "second"}, {Name: "b", Type: Dir, ID: "dir"},
	}
	Sort(entries)
	var got []string
	for _, e := range entries {
		got = append(got, e.ID)
	}
	if !slices.Equal(got, []string{"dir", "link", "file", "upper", "first", "second"}) {
		t.Fatalf("order %q", got)
	}
}
