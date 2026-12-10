package filer

import (
	"context"
	"strings"

	"github.com/gw31415/goda-filer.vim/backend"
)

// The Session is the lsp.Lines of its buffers: it completes and describes
// the lines of the entries of a backend.Guide, and completes the new lines
// of a backend.Completer.

// guide is the entry of the line, if it is one of a backend.Guide, with the
// text of the line after the ID and its bytes in the line.
func (s *Session) guide(line string) (g backend.Guide, n Node, text string, col, end int, ok bool) {
	_, id, _, _, col, _ := parseLine(line)
	if id == 0 {
		return nil, Node{}, "", 0, 0, false
	}
	text = strings.TrimRight(line[col:], "\r \t")
	end = col + len(text)
	s.mu.Lock()
	defer s.mu.Unlock()
	p, found := s.nodes[id]
	if !found {
		return nil, Node{}, "", 0, 0, false
	}
	if g, ok = backend.As[backend.Guide](s.backends[p.Key]); !ok {
		return nil, Node{}, "", 0, 0, false
	}
	return g, *p, text, col, end, true
}

// Choices are the labels the entry of the line can be given, each with
// what it means (Describe, when the backend leaves it out). The backend
// is asked with the lock let go: it may take a while.
func (s *Session) Choices(ctx context.Context, line string) ([]backend.Choice, int, int, bool) {
	g, n, _, col, end, ok := s.guide(line)
	if !ok {
		return nil, 0, 0, false
	}
	cs, err := g.Choices(ctx, n.Path)
	if err != nil {
		return nil, 0, 0, false
	}
	for i := range cs {
		if cs[i].Meaning == "" {
			cs[i].Meaning, _ = g.Describe(ctx, n.Path, cs[i].Label)
		}
	}
	return cs, col, end, true
}

// Describe says what the entry of the line is.
func (s *Session) Describe(line string) (string, int, int, bool) {
	g, n, text, col, end, ok := s.guide(line)
	if !ok {
		return "", 0, 0, false
	}
	d, err := g.Describe(context.Background(), n.Path, text)
	if err != nil {
		return "", 0, 0, false
	}
	return d, col, end, true
}

// SetDoc tells the document of buf, as the language server knows it
// (lsp.Key of the URI of the buffer): Complete is asked by it. A buffer
// renamed is told again.
func (s *Session) SetDoc(buf int, doc string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if old, ok := s.docOf[buf]; ok && s.docs[old] == buf {
		delete(s.docs, old)
	}
	s.docs[doc] = buf
	s.docOf[buf] = doc
}

// forgetDoc forgets the document of buf (closed). Locked.
func (s *Session) forgetDoc(buf int) {
	if old, ok := s.docOf[buf]; ok && s.docs[old] == buf {
		delete(s.docs, old)
	}
	delete(s.docOf, buf)
}

// Complete completes the new line lnum of the document doc (SetDoc), with
// the cursor at its byte cur: the texts the backend.Completer of its
// buffer gives, which replace the bytes [col, end) of the line (its text,
// after the indent), and more (ask again as it is typed on). Not in a
// buffer that cannot be saved. The backend is asked with the lock let go.
func (s *Session) Complete(ctx context.Context, doc string, lines []string, lnum, cur int) (cs []backend.Choice, col, end int, more, ok bool) {
	if lnum < 0 || lnum >= len(lines) {
		return nil, 0, 0, false, false
	}
	line := strings.TrimRight(lines[lnum], "\r")
	indent, id, _, _, col, _ := parseLine(line)
	if id != 0 || cur < col || cur > len(line) {
		return nil, 0, 0, false, false
	}
	c, dir, ok := s.newLineDir(doc, lines, lnum, indent)
	if !ok {
		return nil, 0, 0, false, false
	}
	cs, more, err := c.Complete(ctx, dir, line[col:cur])
	if err != nil {
		return nil, 0, 0, false, false
	}
	return cs, col, col + len(strings.TrimRight(line[col:], " \t")), more, true
}

// newLineDir is the backend.Completer of the directory of the new line
// lnum of the buffer of doc (of the indent), and that directory: the path
// of the nearest line above it of an entry (a directory; for the entry of
// a nest, the root it holds, of the backend nested), as read, else of the
// root, joined with the names of the new directories between them. ok is
// false for a line under a file, and in a backend that cannot be saved.
func (s *Session) newLineDir(doc string, lines []string, lnum, indent int) (c backend.Completer, dir string, ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	buf, found := s.docs[doc]
	v := s.views[buf]
	if !found || v == nil {
		return nil, "", false
	}
	root := s.nodes[v.Root]
	if root == nil {
		return nil, "", false
	}
	key, base := v.Key, root.Path
	var names []string
	want := indent
	for i := lnum - 1; i >= 0 && want > 0; i-- {
		if strings.TrimSpace(lines[i]) == "" {
			continue
		}
		ind, id, name, isDir, _, _ := parseLine(lines[i])
		if ind >= want {
			continue
		}
		want = ind
		if id != 0 {
			n, known := s.nodes[id]
			if !known {
				return nil, "", false
			}
			if _, nests := s.nestSpec(n); nests {
				t := s.nested(id)
				if t == nil {
					return nil, "", false // not open
				}
				n = t
			} else if !n.isDir() {
				return nil, "", false
			}
			key, base = n.Key, n.Path
			break
		}
		if !isDir {
			return nil, "", false // under a new file
		}
		names = append([]string{name}, names...)
	}
	b := s.backends[key]
	if b == nil {
		return nil, "", false
	}
	if c, ok = backend.As[backend.Completer](b); !ok {
		return nil, "", false
	}
	if _, w := backend.Writable(b); !w {
		if _, e := backend.As[backend.Editor](b); !e || b.Info().ReadOnly || key != v.Key {
			return nil, "", false
		}
	}
	return c, backend.Join(append([]string{base}, names...)...), true
}
