package backend

import (
	"context"
	"io"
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

func TestReadOnlyKeepsWhatDoesNotChange(t *testing.T) {
	ro := ReadOnly(nb{})
	if _, ok := Writable(ro); ok || !ro.Info().ReadOnly {
		t.Fatal("still writable")
	}
	n, ok := ro.(Neighbor)
	if !ok {
		t.Fatal("no Neighbor")
	}
	if s, ok := n.Enter("a"); !ok || s != "tree:a" {
		t.Fatalf("Enter: %q %v", s, ok)
	}
	if s, name, ok := n.Parent(); !ok || s != "log:" || name != "x" {
		t.Fatalf("Parent: %q %q %v", s, name, ok)
	}
	g := ro.(Guide)
	if c, _ := g.Choices(context.Background(), "a"); len(c) != 0 {
		t.Fatalf("Choices: %v", c)
	}
	if d, _ := g.Describe(context.Background(), "a", ""); d != "about a" {
		t.Fatalf("Describe: %q", d)
	}
}
