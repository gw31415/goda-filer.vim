package filer

import (
	"fmt"
	"strconv"
	"strings"
)

// pline is a line of a buffer being saved.
type pline struct {
	buf    int
	view   *View
	lnum   int // 1-based
	id     int // 0: new
	name   string
	dir    bool // ends with "/" (a new entry), or the node is a directory
	parent *pline
	indent int

	kind  kind
	final string // the path it ends at (in view.Key)
}

type kind int

const (
	kNone        kind = iota
	kNew              // create
	kStay             // the entry itself, in place (it moves with its parent)
	kMove             // the entry itself, moved here
	kCopy             // a copy of the entry
	kCarriedCopy      // inside a copied directory: copied with it
	kLost             // a deleted entry that cannot come back
)

func indentWidth(s string) (int, string) {
	w := 0
	for i, r := range s {
		switch r {
		case ' ':
			w++
		case '\t':
			w += 2
		default:
			return w, s[i:]
		}
	}
	return w, ""
}

// parseLine splits a line into its indent, ID (0 for none) and name.
func parseLine(s string) (indent, id int, name string, dir bool) {
	s = strings.TrimRight(s, "\r")
	indent, rest := indentWidth(s)
	if strings.HasPrefix(rest, "/") {
		if sp := strings.IndexByte(rest, ' '); sp > 1 {
			if n, err := strconv.Atoi(rest[1:sp]); err == nil && n > 0 {
				id, rest = n, rest[sp+1:]
			}
		}
	}
	rest = strings.TrimRight(rest, " \t")
	if strings.HasSuffix(rest, "/") {
		dir = true
		rest = strings.TrimRight(rest, "/")
	}
	return indent, id, rest, dir
}

func checkName(name string) error {
	if name == "" {
		return fmt.Errorf("empty name")
	}
	if strings.ContainsRune(name, 0) {
		return fmt.Errorf("a name with NUL")
	}
	for _, c := range strings.Split(name, "/") {
		switch c {
		case "":
			return fmt.Errorf("%q: an empty part", name)
		case ".", "..":
			return fmt.Errorf("%q: %q is not a name", name, c)
		}
	}
	return nil
}

// parseBuffer parses the lines of a buffer into a tree. A line under a line
// with a smaller indent belongs to it, which must be a directory.
func (s *Session) parseBuffer(v *View, lines []string) ([]*pline, error) {
	type frame struct {
		indent int
		pl     *pline
	}
	var stack []frame
	var out []*pline
	for i, text := range lines {
		if strings.TrimSpace(text) == "" {
			continue
		}
		indent, id, name, dir := parseLine(text)
		if err := checkName(name); err != nil {
			return nil, fmt.Errorf("line %d: %v", i+1, err)
		}
		pl := &pline{buf: v.Buf, view: v, lnum: i + 1, id: id, name: name, dir: dir, indent: indent}
		if id != 0 {
			n, ok := s.nodes[id]
			if !ok {
				return nil, fmt.Errorf("line %d: unknown entry /%d", i+1, id)
			}
			pl.dir = n.isDir()
		}
		for len(stack) > 0 && stack[len(stack)-1].indent >= indent {
			stack = stack[:len(stack)-1]
		}
		if len(stack) > 0 {
			pl.parent = stack[len(stack)-1].pl
		}
		// Every line is pushed: a deeper line under a file is an error.
		stack = append(stack, frame{indent, pl})
		if pl.parent != nil && !pl.parent.dir {
			return nil, fmt.Errorf("line %d: %q is under the file %q", i+1, name, pl.parent.name)
		}
		out = append(out, pl)
	}
	return out, nil
}
