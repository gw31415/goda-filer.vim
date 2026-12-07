package filer_test

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/gw31415/goda-filer.vim/backend"
	"github.com/gw31415/goda-filer.vim/filer"
	"github.com/gw31415/goda-filer.vim/plugins"
	"github.com/gw31415/goda-filer.vim/plugins/local"
)

// slowMarker marks every entry with text after delay: a late marker.
type slowMarker struct {
	mu    sync.Mutex
	delay time.Duration
	text  string
}

func (*slowMarker) Late() bool { return true }

func (m *slowMarker) Marks(ctx context.Context, _ backend.Backend, _ string, names []string) (map[string]plugins.Mark, error) {
	m.mu.Lock()
	delay, text := m.delay, m.text
	m.mu.Unlock()
	select {
	case <-time.After(delay):
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	out := map[string]plugins.Mark{}
	for _, n := range names {
		out[n] = plugins.Mark{Text: text, Group: "G"}
	}
	return out, nil
}

func (m *slowMarker) set(delay time.Duration, text string) {
	m.mu.Lock()
	m.delay, m.text = delay, text
	m.mu.Unlock()
}

func lateSession(m plugins.Marker, got chan []filer.MarkUpdate) *filer.Session {
	return filer.NewSession(filer.Options{
		Backends:   map[string]backend.Opener{"local": local.Opener()},
		Markers:    []plugins.Marker{m},
		MarksLater: func(u []filer.MarkUpdate) { got <- u },
		LateWait:   20 * time.Millisecond,
	})
}

func marksOf(t *testing.T, s *filer.Session, buf int) map[string]string {
	t.Helper()
	ls, err := s.Render(ctx, buf, filer.State{Hidden: true})
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, l := range ls {
		out[l.Name] = l.Mark.Text
	}
	return out
}

// A late marker that answers in time is waited for; one that does not is
// not: the listing shows its last marks, and the new ones follow.
func TestLateMarker(t *testing.T) {
	dir := t.TempDir()
	tree(t, dir, "a.txt", "b/")
	m := &slowMarker{delay: 0, text: "1"}
	got := make(chan []filer.MarkUpdate, 10)
	s := lateSession(m, got)
	if _, err := s.Open(ctx, 1, "local:"+dir); err != nil {
		t.Fatal(err)
	}
	if ms := marksOf(t, s, 1); ms["a.txt"] != "1" || ms["b"] != "1" {
		t.Fatalf("in time: got %v", ms)
	}

	m.set(300*time.Millisecond, "2")
	start := time.Now()
	ms := marksOf(t, s, 1)
	if d := time.Since(start); d > 200*time.Millisecond {
		t.Fatalf("the listing waited %v for the late marker", d)
	}
	if ms["a.txt"] != "1" {
		t.Fatalf("late: want the last marks, got %v", ms)
	}
	select {
	case u := <-got:
		if len(u) != 2 {
			t.Fatalf("updates: %v", u)
		}
		for _, x := range u {
			if x.Mark.Text != "2" {
				t.Fatalf("updates: %v", u)
			}
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no marks came later")
	}
	// The next listing shows them at once.
	m.set(300*time.Millisecond, "2")
	if ms := marksOf(t, s, 1); ms["a.txt"] != "2" {
		t.Fatalf("after: got %v", ms)
	}
	// Same marks: nothing is sent.
	select {
	case u := <-got:
		t.Fatalf("sent the same marks again: %v", u)
	case <-time.After(500 * time.Millisecond):
	}
}

// Without MarksLater, every marker is waited for.
func TestLateMarkerWaitedWithoutNotify(t *testing.T) {
	dir := t.TempDir()
	tree(t, dir, "a.txt")
	m := &slowMarker{delay: 100 * time.Millisecond, text: "x"}
	s := filer.NewSession(filer.Options{
		Backends: map[string]backend.Opener{"local": local.Opener()},
		Markers:  []plugins.Marker{m},
	})
	if _, err := s.Open(ctx, 1, "local:"+dir); err != nil {
		t.Fatal(err)
	}
	if ms := marksOf(t, s, 1); ms["a.txt"] != "x" {
		t.Fatalf("got %v", ms)
	}
}
