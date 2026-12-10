package lsp

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gw31415/goda-filer.vim/backend"
)

type client struct {
	t  *testing.T
	c  net.Conn
	r  *bufio.Reader
	id int
}

func dial(t *testing.T, network, addr string) *client {
	t.Helper()
	c, err := net.Dial(network, addr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return &client{t: t, c: c, r: bufio.NewReader(c)}
}

func (c *client) write(v map[string]any) {
	v["jsonrpc"] = "2.0"
	b, _ := json.Marshal(v)
	fmt.Fprintf(c.c, "Content-Length: %d\r\n\r\n%s", len(b), b)
}

func (c *client) read() map[string]any {
	c.t.Helper()
	c.c.SetReadDeadline(time.Now().Add(2 * time.Second))
	m, err := read(c.r)
	if err != nil {
		c.t.Fatal(err)
	}
	out := map[string]any{"method": m.Method}
	var p any
	json.Unmarshal(m.Params, &p)
	out["params"] = p
	return out
}

func (c *client) request(method string, params any) map[string]any {
	c.t.Helper()
	c.id++
	c.write(map[string]any{"id": c.id, "method": method, "params": params})
	c.c.SetReadDeadline(time.Now().Add(2 * time.Second))
	n := 0
	for {
		l, err := c.r.ReadString('\n')
		if err != nil {
			c.t.Fatal(err)
		}
		if l == "\r\n" {
			break
		}
		fmt.Sscanf(l, "Content-Length: %d", &n)
	}
	b := make([]byte, n)
	if _, err := io.ReadFull(c.r, b); err != nil {
		c.t.Fatal(err)
	}
	var v map[string]any
	json.Unmarshal(b, &v)
	return v
}

func (c *client) notify(method string, params any) {
	c.write(map[string]any{"method": method, "params": params})
}

func diag(line, col, end int) Diagnostic {
	return Diagnostic{Range: Range{Start: Position{line, col}, End: Position{line, end}}, Severity: 1, Code: "duplicate", Message: "two lines"}
}

func chars(t *testing.T, m map[string]any) []float64 {
	t.Helper()
	var out []float64
	for _, d := range m["params"].(map[string]any)["diagnostics"].([]any) {
		r := d.(map[string]any)["range"].(map[string]any)
		out = append(out, r["start"].(map[string]any)["character"].(float64), r["end"].(map[string]any)["character"].(float64))
	}
	return out
}

func TestUnixUTF16(t *testing.T) {
	s := New("test", nil)
	sock := filepath.Join(t.TempDir(), "d", "s.sock")
	l, err := Listen("unix:" + sock)
	if err != nil {
		t.Fatal(err)
	}
	go s.Serve(l)
	defer s.Close()
	// One listens already: refused.
	if _, err := Listen("unix:" + sock); err == nil {
		t.Fatal("listened twice")
	}

	uri := "goda-filer://local:/tmp/x (2)"
	// Published before the client opens it: sent on didOpen.
	s.Publish(uri, []Diagnostic{diag(0, 4, 13)}) // "/12 " + "日本語" (9 bytes)
	c := dial(t, "unix", sock)
	res := c.request("initialize", map[string]any{"capabilities": map[string]any{}})
	caps := res["result"].(map[string]any)["capabilities"].(map[string]any)
	if caps["positionEncoding"] != "utf-16" {
		t.Fatalf("encoding %v", caps["positionEncoding"])
	}
	c.notify("initialized", map[string]any{})
	c.notify("textDocument/didOpen", map[string]any{"textDocument": map[string]any{"uri": uri, "text": "/12 日本語\n/13 b\n"}})
	m := c.read()
	if m["method"] != "textDocument/publishDiagnostics" || m["params"].(map[string]any)["uri"] != uri {
		t.Fatalf("got %v", m)
	}
	if got := chars(t, m); fmt.Sprint(got) != "[4 7]" {
		t.Fatalf("utf-16 columns %v", got)
	}
	// Gone: an empty list.
	s.Publish(uri, nil)
	if got := chars(t, c.read()); len(got) != 0 {
		t.Fatalf("not cleared: %v", got)
	}
	// A document not open is not sent.
	s.Publish("goda-filer://other", []Diagnostic{diag(0, 0, 1)})
	s.Publish(uri, []Diagnostic{diag(1, 4, 5)})
	if got := chars(t, c.read()); fmt.Sprint(got) != "[4 5]" {
		t.Fatalf("got %v", got)
	}
	if r := c.request("textDocument/definition", map[string]any{}); r["error"] == nil {
		t.Fatalf("definition answered: %v", r)
	}
	if r := c.request("shutdown", nil); r["error"] != nil {
		t.Fatalf("shutdown: %v", r)
	}
}

func TestTCPUTF8(t *testing.T) {
	s := New("test", nil)
	l, err := Listen("tcp:127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go s.Serve(l)
	defer s.Close()
	c := dial(t, "tcp", l.Addr().String())
	res := c.request("initialize", map[string]any{"capabilities": map[string]any{"general": map[string]any{"positionEncodings": []string{"utf-16", "utf-8"}}}})
	if e := res["result"].(map[string]any)["capabilities"].(map[string]any)["positionEncoding"]; e != "utf-8" {
		t.Fatalf("encoding %v", e)
	}
	uri := "file:///tmp/a%20b"
	c.notify("textDocument/didOpen", map[string]any{"textDocument": map[string]any{"uri": uri, "text": "/1 日本語"}})
	s.Publish("file:///tmp/a b", []Diagnostic{diag(0, 3, 12)})
	m := c.read()
	if m["params"].(map[string]any)["uri"] != uri {
		t.Fatalf("uri %v", m["params"])
	}
	if got := chars(t, m); fmt.Sprint(got) != "[3 12]" {
		t.Fatalf("utf-8 columns %v", got)
	}
}

func TestURIFromName(t *testing.T) {
	for name, want := range map[string]string{
		"goda-filer://local:/tmp": "goda-filer://local:/tmp",
		"/tmp/a b":                "file:///tmp/a%20b",
	} {
		if got := URIFromName(name); got != want {
			t.Errorf("%q: %q, want %q", name, got, want)
		}
	}
}

// The same document, however a client writes its URI: escaped or not,
// and with its empty authority or without it (vscode-uri, coc.nvim).
func TestKey(t *testing.T) {
	want := key("goda-filer:///local:/tmp/a b")
	for _, uri := range []string{
		"goda-filer:///local:/tmp/a%20b",
		"goda-filer:/local%3A/tmp/a%20b",
		"goda-filer:/local:/tmp/a b",
	} {
		if got := key(uri); got != want {
			t.Errorf("%q: %q, want %q", uri, got, want)
		}
	}
	if key("goda-filer://local:/tmp") == key("goda-filer:/tmp") {
		t.Error("an authority dropped")
	}
}

// A client that writes the URI another way (coc.nvim: "goda-filer:/..."
// for "goda-filer:///...") gets the diagnostics by its own URI, related
// lines too.
func TestPublishClientURI(t *testing.T) {
	sock := filepath.Join(t.TempDir(), "c.sock")
	l, err := Listen("unix:" + sock)
	if err != nil {
		t.Fatal(err)
	}
	s := New("test", nil)
	go s.Serve(l)
	defer s.Close()
	c := dial(t, "unix", sock)
	c.request("initialize", map[string]any{})
	mine := "goda-filer:/local%3A/tmp"
	c.notify("textDocument/didOpen", map[string]any{"textDocument": map[string]any{"uri": mine, "text": "/1 a\n/2 a\n"}})
	name := "goda-filer:///local:/tmp"
	s.Publish(name, []Diagnostic{{
		Range: RangeOf(1, 3, 4), Message: "two lines",
		RelatedInformation: []RelatedInformation{{Location: Location{URI: name, Range: RangeOf(0, 3, 4)}}},
	}})
	m := c.read()
	p := m["params"].(map[string]any)
	d := p["diagnostics"].([]any)[0].(map[string]any)
	rel := d["relatedInformation"].([]any)[0].(map[string]any)["location"].(map[string]any)
	if p["uri"] != mine || rel["uri"] != mine {
		t.Fatalf("got %v", m)
	}
	// Closed: its diagnostics are taken back.
	c.notify("textDocument/didClose", map[string]any{"textDocument": map[string]any{"uri": mine}})
	m = c.read()
	p = m["params"].(map[string]any)
	if p["uri"] != mine || len(p["diagnostics"].([]any)) != 0 {
		t.Fatalf("closed: got %v", m)
	}
}

// Publish: the diagnostics of a document, with a related line.
func TestPublish(t *testing.T) {
	sock := filepath.Join(t.TempDir(), "r.sock")
	l, err := Listen("unix:" + sock)
	if err != nil {
		t.Fatal(err)
	}
	s := New("test", nil)
	go s.Serve(l)
	defer s.Close()
	c := dial(t, "unix", sock)
	c.request("initialize", map[string]any{"capabilities": map[string]any{"general": map[string]any{"positionEncodings": []string{"utf-8"}}}})
	uri := "goda-filer://local:/tmp"
	c.notify("textDocument/didOpen", map[string]any{"textDocument": map[string]any{"uri": uri, "text": "/1 a\n/2 a\n"}})
	s.Publish(uri, []Diagnostic{{
		Range: RangeOf(1, 3, 4), Severity: 1, Code: "duplicate", Source: "goda-filer", Message: "two lines",
		RelatedInformation: []RelatedInformation{{Location: Location{URI: uri, Range: RangeOf(0, 3, 4)}, Message: "the other"}},
	}})
	m := c.read()
	d := m["params"].(map[string]any)["diagnostics"].([]any)[0].(map[string]any)
	rel := d["relatedInformation"].([]any)[0].(map[string]any)["location"].(map[string]any)
	if d["code"] != "duplicate" || d["source"] != "goda-filer" || rel["uri"] != uri || fmt.Sprint(chars(t, m)) != "[3 4]" {
		t.Fatalf("got %v", m)
	}
}

// A client that stops reading does not hold Publish (called with the
// filer held), and one that reads slowly gets the last diagnostics.
func TestPublishSlowClient(t *testing.T) {
	sock := filepath.Join(t.TempDir(), "s.sock")
	l, err := Listen("unix:" + sock)
	if err != nil {
		t.Fatal(err)
	}
	s := New("test", nil)
	go s.Serve(l)
	defer s.Close()
	uri := "goda-filer:///local:/tmp"
	open := func() *client {
		c := dial(t, "unix", sock)
		c.request("initialize", map[string]any{})
		c.notify("textDocument/didOpen", map[string]any{"textDocument": map[string]any{"uri": uri, "text": "/1 a\n"}})
		c.request("shutdown", nil) // answered after didOpen: it is open
		return c
	}
	open() // never read again
	fast := open()
	big := strings.Repeat("x", 4096)
	done := make(chan struct{})
	go func() {
		for i := 0; i < 4*sendQueue; i++ {
			s.Publish(uri, []Diagnostic{{Range: RangeOf(0, 0, 1), Message: big}})
		}
		s.Publish(uri, nil)
		close(done)
	}()
	for {
		m := fast.read()
		if ds, ok := m["params"].(map[string]any)["diagnostics"].([]any); ok && len(ds) == 0 {
			break
		}
	}
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Publish waits for the client that does not read")
	}
}

// fakeLabels: the lines "/N label", the label after "/N ".
type fakeLabels struct{}

func (fakeLabels) split(line string) (string, int, int, bool) {
	rest := strings.TrimLeft(line, " ")
	sp := strings.IndexByte(rest, ' ')
	if !strings.HasPrefix(rest, "/") || sp < 0 {
		return "", 0, 0, false
	}
	col := len(line) - len(rest) + sp + 1
	return line[col:], col, len(line), true
}

func (f fakeLabels) Choices(_ context.Context, line string) ([]backend.Choice, int, int, bool) {
	_, col, end, ok := f.split(line)
	if !ok {
		return nil, 0, 0, false
	}
	return []backend.Choice{{Label: "M.", Action: "stage", Meaning: "`M.` staged"}, {Label: "日.", Action: "odd"}}, col, end, true
}

func (f fakeLabels) Describe(line string) (string, int, int, bool) {
	l, col, end, ok := f.split(line)
	if !ok {
		return "", 0, 0, false
	}
	return "`" + l + "` means " + l, col, end, true
}

func TestLines(t *testing.T) {
	testLines(t, nil)
	testLines(t, fakeLabels{})
}

func testLines(t *testing.T, lines Lines) {
	s := New("test", lines)
	l, err := Listen("tcp:127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go s.Serve(l)
	defer s.Close()
	uri := "goda-filer://gitstatus:/r:"
	pos := func(line, char int) map[string]any {
		return map[string]any{"textDocument": map[string]any{"uri": uri}, "position": map[string]any{"line": line, "character": char}}
	}
	c := dial(t, "tcp", l.Addr().String())
	caps := c.request("initialize", map[string]any{"capabilities": map[string]any{}})["result"].(map[string]any)["capabilities"].(map[string]any)
	if caps["hoverProvider"] != true || caps["completionProvider"] == nil {
		t.Fatalf("capabilities %v", caps)
	}
	c.notify("textDocument/didOpen", map[string]any{"textDocument": map[string]any{"uri": uri, "text": "sub/\n  /12 日M\n"}})
	// Without Lines: nothing.
	if lines == nil {
		if items := c.request("textDocument/completion", pos(1, 6))["result"].(map[string]any)["items"].([]any); len(items) != 0 {
			t.Fatalf("items without lines: %v", items)
		}
		return
	}
	// Before the label (in the ID): nothing; on a line of no entry: nothing.
	for _, p := range []map[string]any{pos(1, 3), pos(0, 2)} {
		if items := c.request("textDocument/completion", p)["result"].(map[string]any)["items"].([]any); len(items) != 0 {
			t.Fatalf("items at %v: %v", p, items)
		}
	}
	// At the start of the label: each replaces the whole label (UTF-16: 日 is one).
	items := c.request("textDocument/completion", pos(1, 6))["result"].(map[string]any)["items"].([]any)
	if len(items) != 2 {
		t.Fatalf("items %v", items)
	}
	it := items[0].(map[string]any)
	te := it["textEdit"].(map[string]any)
	r := te["range"].(map[string]any)
	if it["label"] != "M." || it["detail"] != "stage" || te["newText"] != "M." ||
		fmt.Sprint(r["start"].(map[string]any)["character"], r["end"].(map[string]any)["character"]) != "6 8" ||
		it["documentation"].(map[string]any)["value"] != "`M.` staged" {
		t.Fatalf("item %v", it)
	}
	if items[1].(map[string]any)["documentation"] != nil {
		t.Fatalf("documentation without a meaning: %v", items[1])
	}
	h := c.request("textDocument/hover", pos(1, 7))["result"].(map[string]any)
	if h["contents"].(map[string]any)["value"] != "`日M` means 日M" {
		t.Fatalf("hover %v", h)
	}
	if h := c.request("textDocument/hover", pos(0, 1)); h["result"] != nil {
		t.Fatalf("hover on no entry %v", h)
	}
}

func (f fakeLabels) Complete(context.Context, string, []string, int, int) ([]backend.Choice, int, int, bool, bool) {
	return nil, 0, 0, false, false
}

// newLines completes the new lines (no "/"): with "wait", it waits for
// the request to be cancelled.
type newLines struct {
	fakeLabels
	cancelled chan bool
}

func (n newLines) Complete(ctx context.Context, doc string, lines []string, lnum, cur int) ([]backend.Choice, int, int, bool, bool) {
	line := lines[lnum]
	text := strings.TrimLeft(line, " ")
	if strings.HasPrefix(text, "/") {
		return nil, 0, 0, false, false
	}
	col := len(line) - len(text)
	if strings.HasPrefix(text, "wait") {
		<-ctx.Done()
		n.cancelled <- true
		return []backend.Choice{{Label: "late"}}, col, len(line), true, true
	}
	return []backend.Choice{
		{Label: "gw31415/dotfiles", Filter: "dotfiles", Action: "clone", Meaning: "my dotfiles"},
		{Label: doc + "/"},
	}, col, len(line), true, true
}

func TestNewLines(t *testing.T) {
	n := newLines{cancelled: make(chan bool, 1)}
	s := New("test", n)
	l, err := Listen("tcp:127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go s.Serve(l)
	defer s.Close()
	uri := "goda-filer://ghq:/x%20y"
	pos := func(line, char int) map[string]any {
		return map[string]any{"textDocument": map[string]any{"uri": uri}, "position": map[string]any{"line": line, "character": char}}
	}
	c := dial(t, "tcp", l.Addr().String())
	caps := c.request("initialize", map[string]any{"capabilities": map[string]any{}})["result"].(map[string]any)["capabilities"].(map[string]any)
	if fmt.Sprint(caps["completionProvider"]) != "map[triggerCharacters:[/]]" {
		t.Fatalf("capabilities %v", caps)
	}
	c.notify("textDocument/didOpen", map[string]any{"textDocument": map[string]any{"uri": uri, "text": "/1 a/\n  日dot\nwait\n"}})
	res := c.request("textDocument/completion", pos(1, 4))["result"].(map[string]any)
	items := res["items"].([]any)
	if res["isIncomplete"] != true || len(items) != 2 {
		t.Fatalf("result %v", res)
	}
	it := items[0].(map[string]any)
	r := it["textEdit"].(map[string]any)["range"].(map[string]any)
	if it["filterText"] != "dotfiles" || it["kind"] != float64(17) || it["detail"] != "clone" ||
		fmt.Sprint(r["start"].(map[string]any)["character"], r["end"].(map[string]any)["character"]) != "2 6" {
		t.Fatalf("item %v", it)
	}
	// The document by its key (unescaped); a directory is a folder.
	if it := items[1].(map[string]any); it["label"] != "goda-filer://ghq:/x y/" || it["kind"] != float64(19) || it["filterText"] != it["label"] {
		t.Fatalf("item %v", it)
	}
	// A request cancelled: the backend's context ends, and it answers
	// with what it has. Others are answered meanwhile.
	c.id++
	c.write(map[string]any{"id": c.id, "method": "textDocument/completion", "params": pos(2, 2)})
	waiting := c.id
	if h := c.request("textDocument/hover", pos(0, 4)); h["id"] != float64(c.id) {
		t.Fatalf("hover %v", h)
	}
	c.notify("$/cancelRequest", map[string]any{"id": waiting})
	select {
	case <-n.cancelled:
	case <-time.After(2 * time.Second):
		t.Fatal("not cancelled")
	}
	m, err := read(c.r)
	if err != nil || string(m.ID) != fmt.Sprint(waiting) {
		t.Fatalf("answer %v %v", m, err)
	}
}
