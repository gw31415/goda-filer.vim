package filer

import (
	"strings"

	"github.com/gw31415/goda-filer.vim/backend"
)

// The Session is the plugins.Labels of its buffers.

// guide is the entry of the line, if it is one of a backend.LabelGuide:
// with its label as read, and the bytes of the label written in the line.
func (s *Session) guide(line string) (g backend.LabelGuide, n Node, label string, col, end int, ok bool) {
	_, id, _, _, col, _ := parseLine(line)
	if id == 0 {
		return nil, Node{}, "", 0, 0, false
	}
	label = strings.TrimRight(line[col:], "\r \t")
	end = col + len(label)
	s.mu.Lock()
	defer s.mu.Unlock()
	p, found := s.nodes[id]
	if !found {
		return nil, Node{}, "", 0, 0, false
	}
	if g, ok = s.backends[p.Key].(backend.LabelGuide); !ok {
		return nil, Node{}, "", 0, 0, false
	}
	return g, *p, label, col, end, true
}

// LabelChoices: plugins.Labels. (The backend is asked with the lock let
// go: it may take a while.)
func (s *Session) LabelChoices(line string) ([]backend.LabelChoice, int, int, bool) {
	g, n, _, col, end, ok := s.guide(line)
	if !ok {
		return nil, 0, 0, false
	}
	cs := g.LabelChoices(n.Path, n.Label)
	for i := range cs {
		if cs[i].Meaning == "" {
			cs[i].Meaning = g.LabelMeaning(n.Path, cs[i].Label)
		}
	}
	return cs, col, end, true
}

// LabelMeaning: plugins.Labels.
func (s *Session) LabelMeaning(line string) (string, int, int, bool) {
	g, n, label, col, end, ok := s.guide(line)
	if !ok || label == "" {
		return "", 0, 0, false
	}
	return g.LabelMeaning(n.Path, label), col, end, true
}
