// Package lsp is the built-in plugin "lsp" of goda-filer.vim, with the
// capability Reporter: the edits that cannot be saved are shown by a
// language server that only sends diagnostics (textDocument/publishDiagnostics)
// to every LSP client that has the filer buffer open. It runs in the host
// process and listens on a Unix socket or TCP (Listen); a client that only
// starts a command reaches the socket through one that copies stdin and
// stdout to it (nc -U PATH). It has no editor side: the client is the
// editor's, set up in the user's config.
package lsp

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"
)

// Position, Range, Location, Diagnostic: as LSP has them. The columns given
// to Publish are bytes of UTF-8 (positionEncoding utf-8); a client that
// cannot take those gets UTF-16, from the text it sent.
type Position struct {
	Line      int `json:"line"`
	Character int `json:"character"`
}

type Range struct {
	Start Position `json:"start"`
	End   Position `json:"end"`
}

type Location struct {
	URI   string `json:"uri"`
	Range Range  `json:"range"`
}

type RelatedInformation struct {
	Location Location `json:"location"`
	Message  string   `json:"message"`
}

type Diagnostic struct {
	Range              Range                `json:"range"`
	Severity           int                  `json:"severity,omitempty"` // 1 error, 2 warning, 3 information, 4 hint
	Code               string               `json:"code,omitempty"`
	Source             string               `json:"source,omitempty"`
	Message            string               `json:"message"`
	RelatedInformation []RelatedInformation `json:"relatedInformation,omitempty"`
}

// Server keeps the diagnostics of each document and sends them to the
// clients that have it open.
type Server struct {
	name string

	mu        sync.Mutex
	diags     map[string][]Diagnostic // key(uri) ->
	conns     map[*conn]bool
	listeners []net.Listener
}

// New makes a server: name is its name to the clients (serverInfo).
func New(name string) *Server {
	return &Server{name: name, diags: map[string][]Diagnostic{}, conns: map[*conn]bool{}}
}

// Publish sets the diagnostics of the document uri (none: an empty list),
// and sends them to the clients that have it open. It does not wait for
// them.
func (s *Server) Publish(uri string, diags []Diagnostic) {
	if diags == nil {
		diags = []Diagnostic{}
	}
	k := key(uri)
	s.mu.Lock()
	if len(diags) == 0 {
		delete(s.diags, k)
	} else {
		s.diags[k] = diags
	}
	var to []*conn
	for c := range s.conns {
		to = append(to, c)
	}
	s.mu.Unlock()
	for _, c := range to {
		c.publish(k, diags)
	}
}

// Listen listens on addr: "unix:PATH" (its directory is made, only for
// you, and a socket left there by a process gone is taken over) or
// "tcp:HOST:PORT".
func Listen(addr string) (net.Listener, error) {
	network, a, ok := strings.Cut(addr, ":")
	if !ok {
		return nil, fmt.Errorf("%q: write it as unix:PATH or tcp:HOST:PORT", addr)
	}
	switch network {
	case "tcp":
		return net.Listen("tcp", a)
	case "unix":
		if err := os.MkdirAll(filepath.Dir(a), 0o700); err != nil {
			return nil, err
		}
		if _, err := os.Lstat(a); err == nil {
			if c, err := net.Dial("unix", a); err == nil {
				c.Close()
				return nil, fmt.Errorf("%s: a server listens there", a)
			}
			if err := os.Remove(a); err != nil {
				return nil, err
			}
		}
		l, err := net.Listen("unix", a)
		if err != nil {
			return nil, err
		}
		if err := os.Chmod(a, 0o600); err != nil {
			l.Close()
			return nil, err
		}
		return l, nil
	}
	return nil, fmt.Errorf("%q: unix or tcp", network)
}

// Serve takes the clients of l until it is closed (Close).
func (s *Server) Serve(l net.Listener) error {
	s.mu.Lock()
	s.listeners = append(s.listeners, l)
	s.mu.Unlock()
	for {
		c, err := l.Accept()
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return nil
			}
			return err
		}
		go s.ServeConn(c)
	}
}

// ServeConn talks to one client on rwc until it exits or rwc closes.
func (s *Server) ServeConn(rwc io.ReadWriteCloser) {
	c := &conn{s: s, rwc: rwc, w: rwc, open: map[string]*doc{}}
	s.mu.Lock()
	s.conns[c] = true
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.conns, c)
		s.mu.Unlock()
		rwc.Close()
	}()
	r := bufio.NewReader(rwc)
	for {
		msg, err := read(r)
		if err != nil {
			return
		}
		if !c.handle(msg) {
			return
		}
	}
}

// Close stops the listeners (and removes a Unix socket) and the clients.
func (s *Server) Close() error {
	s.mu.Lock()
	ls, cs := s.listeners, s.conns
	s.listeners, s.conns = nil, map[*conn]bool{}
	s.mu.Unlock()
	for _, l := range ls {
		l.Close() // a Unix listener removes its socket
	}
	for c := range cs {
		c.rwc.Close()
	}
	return nil
}

// (A scheme of one letter is a drive of MS-Windows.)
var schemeRe = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9+.-]+:`)

// URIFromName is the URI of a buffer of the name, as an editor's LSP client
// makes it: a name with a scheme ("goda-filer://local:/tmp") is the URI
// itself, a path is a file URI.
func URIFromName(name string) string {
	if schemeRe.MatchString(name) {
		return name
	}
	if abs, err := filepath.Abs(name); err == nil {
		name = abs
	}
	return (&url.URL{Scheme: "file", Path: filepath.ToSlash(name)}).String()
}

// key is uri with nothing escaped: clients escape differently.
func key(uri string) string {
	if k, err := url.PathUnescape(uri); err == nil {
		return k
	}
	return uri
}

type doc struct {
	uri   string // as the client wrote it
	lines []string
}

type conn struct {
	s    *Server
	rwc  io.ReadWriteCloser
	wmu  sync.Mutex
	w    io.Writer
	mu   sync.Mutex
	utf8 bool
	open map[string]*doc
}

type message struct {
	ID     json.RawMessage `json:"id,omitempty"`
	Method string          `json:"method,omitempty"`
	Params json.RawMessage `json:"params,omitempty"`
}

func read(r *bufio.Reader) (*message, error) {
	n := -1
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return nil, err
		}
		line = strings.TrimRight(line, "\r\n")
		if line == "" {
			break
		}
		if k, v, ok := strings.Cut(line, ":"); ok && strings.EqualFold(strings.TrimSpace(k), "Content-Length") {
			if n, err = strconv.Atoi(strings.TrimSpace(v)); err != nil {
				return nil, err
			}
		}
	}
	if n < 0 {
		return nil, errors.New("no Content-Length")
	}
	body := make([]byte, n)
	if _, err := io.ReadFull(r, body); err != nil {
		return nil, err
	}
	var m message
	if err := json.Unmarshal(body, &m); err != nil {
		return nil, err
	}
	return &m, nil
}

func (c *conn) send(v any) {
	b, err := json.Marshal(v)
	if err != nil {
		return
	}
	c.wmu.Lock()
	defer c.wmu.Unlock()
	fmt.Fprintf(c.w, "Content-Length: %d\r\n\r\n", len(b))
	c.w.Write(b)
}

func (c *conn) reply(id json.RawMessage, result any) {
	c.send(map[string]any{"jsonrpc": "2.0", "id": id, "result": result})
}

func (c *conn) fail(id json.RawMessage, code int, msg string) {
	c.send(map[string]any{"jsonrpc": "2.0", "id": id, "error": map[string]any{"code": code, "message": msg}})
}

func (c *conn) notify(method string, params any) {
	c.send(map[string]any{"jsonrpc": "2.0", "method": method, "params": params})
}

// handle answers msg; false when the client has exited.
func (c *conn) handle(m *message) bool {
	request := len(m.ID) > 0 && string(m.ID) != "null"
	switch m.Method {
	case "initialize":
		var p struct {
			Capabilities struct {
				General struct {
					PositionEncodings []string `json:"positionEncodings"`
				} `json:"general"`
			} `json:"capabilities"`
		}
		json.Unmarshal(m.Params, &p)
		enc := "utf-16"
		for _, e := range p.Capabilities.General.PositionEncodings {
			if e == "utf-8" {
				enc = "utf-8"
			}
		}
		c.mu.Lock()
		c.utf8 = enc == "utf-8"
		c.mu.Unlock()
		c.reply(m.ID, map[string]any{
			"capabilities": map[string]any{
				"positionEncoding": enc,
				"textDocumentSync": map[string]any{"openClose": true, "change": 1},
			},
			"serverInfo": map[string]any{"name": c.s.name},
		})
	case "shutdown":
		c.reply(m.ID, nil)
	case "exit":
		return false
	case "textDocument/didOpen":
		var p struct {
			TextDocument struct {
				URI  string `json:"uri"`
				Text string `json:"text"`
			} `json:"textDocument"`
		}
		if json.Unmarshal(m.Params, &p) == nil {
			k := key(p.TextDocument.URI)
			c.mu.Lock()
			c.open[k] = &doc{uri: p.TextDocument.URI, lines: strings.Split(p.TextDocument.Text, "\n")}
			c.mu.Unlock()
			c.s.mu.Lock()
			ds := c.s.diags[k]
			c.s.mu.Unlock()
			if len(ds) > 0 {
				c.publish(k, ds)
			}
		}
	case "textDocument/didChange":
		var p struct {
			TextDocument struct {
				URI string `json:"uri"`
			} `json:"textDocument"`
			ContentChanges []struct {
				Range *Range `json:"range"`
				Text  string `json:"text"`
			} `json:"contentChanges"`
		}
		if json.Unmarshal(m.Params, &p) == nil {
			k := key(p.TextDocument.URI)
			c.mu.Lock()
			if d := c.open[k]; d != nil {
				for _, ch := range p.ContentChanges {
					if ch.Range == nil {
						d.lines = strings.Split(ch.Text, "\n")
					}
				}
			}
			c.mu.Unlock()
		}
	case "textDocument/didClose":
		var p struct {
			TextDocument struct {
				URI string `json:"uri"`
			} `json:"textDocument"`
		}
		if json.Unmarshal(m.Params, &p) == nil {
			c.mu.Lock()
			delete(c.open, key(p.TextDocument.URI))
			c.mu.Unlock()
		}
	default:
		if request {
			c.fail(m.ID, -32601, c.s.name+": no "+m.Method)
		}
	}
	return true
}

// publish sends the diagnostics of the document k, if the client has it
// open, in its encoding.
func (c *conn) publish(k string, diags []Diagnostic) {
	c.mu.Lock()
	d := c.open[k]
	if d == nil {
		c.mu.Unlock()
		return
	}
	uri := d.uri
	out := make([]Diagnostic, len(diags))
	copy(out, diags)
	if !c.utf8 {
		for i := range out {
			out[i].Range = utf16Range(d.lines, out[i].Range)
			if rel := out[i].RelatedInformation; len(rel) > 0 {
				out[i].RelatedInformation = make([]RelatedInformation, len(rel))
				for j, ri := range rel {
					if o := c.open[key(ri.Location.URI)]; o != nil {
						ri.Location.Range = utf16Range(o.lines, ri.Location.Range)
					}
					out[i].RelatedInformation[j] = ri
				}
			}
		}
	}
	c.mu.Unlock()
	c.notify("textDocument/publishDiagnostics", map[string]any{"uri": uri, "diagnostics": out})
}

func utf16Range(lines []string, r Range) Range {
	r.Start = utf16Pos(lines, r.Start)
	r.End = utf16Pos(lines, r.End)
	return r
}

// utf16Pos: the column of p (bytes) in UTF-16 code units of its line.
func utf16Pos(lines []string, p Position) Position {
	if p.Line < 0 || p.Line >= len(lines) {
		return p
	}
	s := strings.TrimSuffix(lines[p.Line], "\r")
	if p.Character > len(s) {
		p.Character = len(s)
	}
	n := 0
	for _, r := range s[:p.Character] {
		if r >= 0x10000 && r != utf8.RuneError {
			n += 2
		} else {
			n++
		}
	}
	p.Character = n
	return p
}
