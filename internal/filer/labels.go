package filer

import (
	"context"
	"strings"

	"github.com/gw31415/goda-filer.vim/backend"
)

// The Session is the lsp.Lines of its buffers: it completes and describes
// the lines of the entries of a backend.Guide.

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
func (s *Session) Choices(line string) ([]backend.Choice, int, int, bool) {
	g, n, _, col, end, ok := s.guide(line)
	if !ok {
		return nil, 0, 0, false
	}
	ctx := context.Background()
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
