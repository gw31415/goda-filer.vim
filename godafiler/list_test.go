package godafiler

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Shougo/goda.vim/sdk"

	"github.com/gw31415/goda-filer.vim/backend"
	"github.com/gw31415/goda-filer.vim/plugins/local"
)

// fakeHost keeps what the plugin notifies.
type fakeHost struct {
	mu    sync.Mutex
	calls [][]any
	got   chan struct{}
}

func (*fakeHost) Meta() sdk.Meta                                    { return sdk.Meta{Host: "none"} }
func (*fakeHost) Call(context.Context, string, ...any) (any, error) { return nil, nil }
func (*fakeHost) Eval(context.Context, string) (any, error)         { return nil, nil }
func (*fakeHost) Cmd(context.Context, string) error                 { return nil }
func (h *fakeHost) Notify(_ context.Context, fn string, args ...any) error {
	h.mu.Lock()
	h.calls = append(h.calls, append([]any{fn}, args...))
	h.mu.Unlock()
	select {
	case h.got <- struct{}{}:
	default:
	}
	return nil
}

func (h *fakeHost) listed() [][]any {
	h.mu.Lock()
	defer h.mu.Unlock()
	var out [][]any
	for _, c := range h.calls {
		if c[0] == "goda_filer#internal#goda#listed" {
			out = append(out, c[1:])
		}
	}
	return out
}

// slowList lists a while after it is asked (unless cancelled).
type slowList struct {
	backend.Backend
	delay time.Duration
}

func (s slowList) Unwrap() backend.Backend { return s.Backend }
func (s slowList) List(ctx context.Context, dir string) ([]backend.Entry, error) {
	select {
	case <-time.After(s.delay):
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	return s.Backend.List(ctx, dir)
}

func testPlugin(t *testing.T, delay time.Duration) (*plugin, *fakeHost, string) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("a"), 0o644); err != nil {
		t.Fatal(err)
	}
	slow := backend.OpenerFunc(func(ctx context.Context, p string) (backend.Root, error) {
		r, err := local.Opener().OpenRoot(ctx, p)
		r.B = slowList{r.B, delay}
		return r, err
	})
	p := Plugin(Options{Backends: map[string]backend.Opener{"local": local.Opener(), "slow": slow}}).(*plugin)
	h := &fakeHost{got: make(chan struct{}, 16)}
	var sh sdk.Host = h
	p.host.Store(&sh)
	return p, h, dir
}

func (h *fakeHost) wait(t *testing.T) {
	t.Helper()
	select {
	case <-h.got:
	case <-time.After(5 * time.Second):
		t.Fatal("not told")
	}
}

// A quick listing is the answer; a slow one is told when it is done.
func TestListAsync(t *testing.T) {
	p, h, dir := testPlugin(t, 300*time.Millisecond)
	ctx := context.Background()
	res := p.listAsync(ctx, 1, 1, "open", listReq{Wait: 1000, Spec: "local:" + dir})
	if res["done"] != true || res["error"] != "" {
		t.Fatalf("quick: %v", res)
	}
	if lines := res["result"].(map[string]any)["lines"]; lines == nil {
		t.Fatalf("no lines: %v", res)
	}
	res = p.listAsync(ctx, 2, 2, "open", listReq{Wait: 50, Spec: "slow:" + dir})
	if res["pending"] != true {
		t.Fatalf("slow: %v", res)
	}
	h.wait(t)
	got := h.listed()
	if len(got) != 1 || fmt.Sprint(got[0][0]) != "2" || got[0][2] != "" {
		t.Fatalf("told %v", got)
	}
}

// A listing asked again for the same buffer, or a close, before the one
// at work is done: only the last is told, and the view is the last one's.
func TestListAsyncSuperseded(t *testing.T) {
	p, h, dir := testPlugin(t, 300*time.Millisecond)
	ctx := context.Background()
	if res := p.listAsync(ctx, 1, 1, "open", listReq{Wait: 0, Spec: "slow:" + dir}); res["pending"] != true {
		t.Fatalf("slow: %v", res)
	}
	if res := p.listAsync(ctx, 2, 1, "open", listReq{Wait: 0, Spec: "slow:" + filepath.Dir(dir)}); res["pending"] != true {
		t.Fatalf("slow: %v", res)
	}
	h.wait(t)
	time.Sleep(100 * time.Millisecond)
	got := h.listed()
	if len(got) != 1 || fmt.Sprint(got[0][0]) != "2" {
		t.Fatalf("told %v", got)
	}
	info, err := p.s.RootInfo(1)
	if err != nil || info["spec"] != "slow:"+filepath.Dir(dir) {
		t.Fatalf("view %v %v", info, err)
	}

	if res := p.listAsync(ctx, 3, 3, "open", listReq{Wait: 0, Spec: "slow:" + dir}); res["pending"] != true {
		t.Fatalf("slow: %v", res)
	}
	p.close(3)
	time.Sleep(500 * time.Millisecond)
	if got := h.listed(); len(got) != 1 {
		t.Fatalf("told after a close: %v", got)
	}
	if _, err := p.s.RootInfo(3); err == nil {
		t.Fatal("the view of a buffer closed stays")
	}
}

// pagedList lists in parts of one entry, a while apart, in reverse order
// of name (as a remote that pages, in an order of its own).
type pagedList struct {
	backend.Backend
	delay time.Duration
}

func (s pagedList) Unwrap() backend.Backend { return s.Backend }
func (s pagedList) ListPages(ctx context.Context, dir string, page func([]backend.Entry) error) error {
	es, err := s.Backend.List(ctx, dir)
	if err != nil {
		return err
	}
	sort.Slice(es, func(i, j int) bool { return es[i].Name > es[j].Name })
	for _, e := range es {
		select {
		case <-time.After(s.delay):
		case <-ctx.Done():
			return ctx.Err()
		}
		if err := page([]backend.Entry{e}); err != nil {
			return err
		}
	}
	return nil
}

func pagedPlugin(t *testing.T, delay time.Duration, names ...string) (*plugin, *fakeHost, string) {
	t.Helper()
	dir := t.TempDir()
	for _, n := range names {
		if err := os.WriteFile(filepath.Join(dir, n), []byte(n), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	paged := backend.OpenerFunc(func(ctx context.Context, p string) (backend.Root, error) {
		r, err := local.Opener().OpenRoot(ctx, p)
		r.B = pagedList{r.B, delay}
		return r, err
	})
	p := Plugin(Options{Backends: map[string]backend.Opener{"paged": paged}}).(*plugin)
	h := &fakeHost{got: make(chan struct{}, 64)}
	var sh sdk.Host = h
	p.host.Store(&sh)
	return p, h, dir
}

// told is what h was told: "part:a,b" for a part ("root" for one with only
// the root), "listed" for a listing.
func (h *fakeHost) told(seq int) []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	var out []string
	for _, c := range h.calls {
		if fmt.Sprint(c[1]) != fmt.Sprint(seq) {
			continue
		}
		switch c[0] {
		case "goda_filer#internal#goda#listed_part":
			var names []string
			part := c[2].(map[string]any)
			lines := part["lines"].([]any)
			if len(lines) == 0 && part["root"] != nil {
				out = append(out, "root")
				continue
			}
			for _, l := range lines {
				m := l.(map[string]any)
				names = append(names, fmt.Sprint(m["name"])+"="+fmt.Sprint(m["sort"]))
			}
			out = append(out, "part:"+strings.Join(names, ","))
		case "goda_filer#internal#goda#listed":
			out = append(out, "listed")
		}
	}
	return out
}

// rooted: a part of seq gave the root, once.
func (h *fakeHost) rooted(seq int) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	n := 0
	for _, c := range h.calls {
		if c[0] == "goda_filer#internal#goda#listed_part" && fmt.Sprint(c[1]) == fmt.Sprint(seq) && c[2].(map[string]any)["root"] != nil {
			n++
		}
	}
	return n == 1
}

func (h *fakeHost) waitListed(t *testing.T, seq int) []string {
	t.Helper()
	deadline := time.After(5 * time.Second)
	for {
		got := h.told(seq)
		if len(got) > 0 && got[len(got)-1] == "listed" {
			return got
		}
		select {
		case <-h.got:
		case <-deadline:
			t.Fatalf("not listed: %v", got)
		}
	}
}

// A listing pending sends its lines as they come, sorted within each
// part, the dot files left out, then the whole, the root opened with the
// first of them; a quick one, or one that does not ask for them, sends
// none.
func TestListParts(t *testing.T) {
	p, h, dir := pagedPlugin(t, 150*time.Millisecond, "B.txt", "a.txt", "c.txt", ".hid")
	ctx := context.Background()
	res := p.listAsync(ctx, 1, 1, "open", listReq{Wait: 0, Parts: true, Spec: "paged:" + dir})
	if res["pending"] != true {
		t.Fatalf("pending: %v", res)
	}
	got := h.waitListed(t, 1)
	if len(got) < 3 {
		t.Fatalf("not in parts: %v", got)
	}
	if !h.rooted(1) {
		t.Fatalf("no root: %v", got)
	}
	var names []string
	for _, g := range got[:len(got)-1] {
		if g == "root" {
			continue
		}
		part := strings.Split(strings.TrimPrefix(g, "part:"), ",")
		if !sort.SliceIsSorted(part, func(i, j int) bool {
			_, a, _ := strings.Cut(part[i], "=")
			_, b, _ := strings.Cut(part[j], "=")
			return a < b
		}) {
			t.Fatalf("a part not sorted: %v", got)
		}
		names = append(names, part...)
	}
	sort.Strings(names)
	if all := strings.Join(names, ","); all != "B.txt=b.txt,a.txt=a.txt,c.txt=c.txt" {
		t.Fatalf("parts: %v", got)
	}

	// Done within the wait: no part.
	p, h, dir = pagedPlugin(t, 10*time.Millisecond, "a", "b")
	if res := p.listAsync(ctx, 2, 1, "open", listReq{Wait: 2000, Parts: true, Spec: "paged:" + dir}); res["done"] != true {
		t.Fatalf("quick: %v", res)
	}
	time.Sleep(300 * time.Millisecond)
	if got := h.told(2); len(got) != 0 {
		t.Fatalf("a quick listing told %v", got)
	}
	// Not asked for: no part.
	if res := p.listAsync(ctx, 3, 1, "render", listReq{Wait: 0, Fresh: true}); res["pending"] != true {
		t.Fatalf("pending: %v", res)
	}
	if got := h.waitListed(t, 3); len(got) != 1 {
		t.Fatalf("parts not asked for: %v", got)
	}
}

// The parts of a listing stop when another listing of the buffer is
// asked, or the buffer is closed: nothing of it is told after.
func TestListPartsDropped(t *testing.T) {
	p, h, dir := pagedPlugin(t, 200*time.Millisecond, "a", "b", "c", "d", "e")
	ctx := context.Background()
	p.listAsync(ctx, 1, 1, "open", listReq{Wait: 0, Parts: true, Spec: "paged:" + dir})
	deadline := time.After(5 * time.Second)
	for len(h.told(1)) == 0 {
		select {
		case <-h.got:
		case <-deadline:
			t.Fatal("no part")
		}
	}
	p.listAsync(ctx, 2, 1, "open", listReq{Wait: 0, Parts: true, Spec: "paged:" + dir})
	before := len(h.told(1))
	h.waitListed(t, 2)
	if got := h.told(1); len(got) != before {
		t.Fatalf("the listing dropped told %v", got)
	}

	p.listAsync(ctx, 3, 3, "open", listReq{Wait: 0, Parts: true, Spec: "paged:" + dir})
	time.Sleep(450 * time.Millisecond)
	p.close(3)
	before = len(h.told(3))
	time.Sleep(1200 * time.Millisecond)
	if got := h.told(3); len(got) != before {
		t.Fatalf("told after a close: %v", got)
	}
}
