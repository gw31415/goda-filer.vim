package filer

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/gw31415/goda-filer.vim/backend"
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

	col, endCol int  // the bytes of the name in the line
	bad         bool // a problem of its own or of a line above it: not checked further

	kind  kind
	final string // the path it ends at (in view.Key)

	// A line of a labeled view: its name is that of its entry, and label
	// is the text after its ID.
	labeled bool
	label   string
	// A line of a view of a backend.Arranger: it may move (parseArranged).
	arranged bool
}

type kind int

const (
	kNone        kind = iota
	kNew              // create
	kStay             // the entry itself, in place (it moves with its parent)
	kMove             // the entry itself, moved here
	kCopy             // a copy of the entry
	kCarriedCopy      // inside a copied directory: copied with it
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

// parseLine splits a line into its indent, ID (0 for none) and name, and
// the bytes [col, endCol) of the name (with its "/") in the line.
func parseLine(s string) (indent, id int, name string, dir bool, col, endCol int) {
	s = strings.TrimRight(s, "\r")
	indent, rest := indentWidth(s)
	if strings.HasPrefix(rest, "/") {
		if sp := strings.IndexByte(rest, ' '); sp > 1 {
			if n, err := strconv.Atoi(rest[1:sp]); err == nil && n > 0 {
				id, rest = n, rest[sp+1:]
			}
		}
	}
	col = len(s) - len(rest)
	rest = strings.TrimRight(rest, " \t")
	endCol = col + len(rest)
	if strings.HasSuffix(rest, "/") {
		dir = true
		rest = strings.TrimRight(rest, "/")
	}
	return indent, id, rest, dir, col, endCol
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
// with a smaller indent belongs to it, which must be a directory. A line
// with a problem is kept, marked bad, and so is every line under it.
func (s *Session) parseBuffer(v *View, lines []string, ps *problems) []*pline {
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
		indent, id, name, dir, col, endCol := parseLine(text)
		pl := &pline{buf: v.Buf, view: v, lnum: i + 1, id: id, name: name, dir: dir, indent: indent, col: col, endCol: endCol}
		if err := checkName(name); err != nil {
			ps.at(pl, "bad-name", err.Error())
		}
		if id != 0 {
			n, ok := s.nodes[id]
			if ok {
				pl.dir = n.isDir()
			} else {
				ps.at(pl, "unknown-entry", fmt.Sprintf("unknown entry /%d: type the line again without it", id))
				pl.id = 0
			}
		}
		for len(stack) > 0 && stack[len(stack)-1].indent >= indent {
			stack = stack[:len(stack)-1]
		}
		if len(stack) > 0 {
			pl.parent = stack[len(stack)-1].pl
		}
		// Every line is pushed: a deeper line under a file is an error.
		stack = append(stack, frame{indent, pl})
		if pl.parent != nil && !pl.parent.dir && !pl.parent.bad {
			ps.at(pl, "under-file", fmt.Sprintf("%q is under the file %q", name, pl.parent.name))
		}
		if pl.parent != nil && pl.parent.bad {
			pl.bad = true
		}
		out = append(out, pl)
	}
	return out
}

// parseLabeled parses the lines of a labeled view: each is an entry of the
// view, in place, with its label. Lines are not added, copied or moved
// there: a line without an ID, or a second line of an ID, is a problem.
func (s *Session) parseLabeled(v *View, lines []string, ps *problems) []*pline {
	var out []*pline
	seen := map[int]bool{}
	for i, text := range lines {
		if strings.TrimSpace(text) == "" {
			continue
		}
		indent, id, _, _, col, endCol := parseLine(text)
		label := strings.TrimRight(text[col:], "\r \t")
		pl := &pline{buf: v.Buf, view: v, lnum: i + 1, id: id, indent: indent, col: col, endCol: endCol, labeled: true, label: label}
		n, ok := s.nodes[id]
		switch {
		case id == 0:
			ps.at(pl, "labeled-new", "lines cannot be added here: edit the labels, or delete lines")
		case !ok || n.Key != v.Key:
			ps.at(pl, "unknown-entry", fmt.Sprintf("unknown entry /%d: undo the change", id))
			pl.id = 0
		case seen[id]:
			ps.at(pl, "labeled-copy", "lines cannot be copied here: delete this one")
		default:
			seen[id] = true
			pl.name, pl.dir, pl.final = backend.Base(n.Path), n.isDir(), n.Path
		}
		out = append(out, pl)
	}
	return out
}

// parseArranged parses the lines of a view of a backend.Arranger: a tree,
// as parseBuffer reads it, of the entries of the view, with their labels.
// A line moves (the backend says what that means), but is not copied: a
// second line of an ID is a problem. A line without an ID is a new one,
// its label its name.
func (s *Session) parseArranged(v *View, lines []string, ps *problems) []*pline {
	type frame struct {
		indent int
		pl     *pline
	}
	var stack []frame
	var out []*pline
	seen := map[int]bool{}
	root := s.nodes[v.Root]
	for i, text := range lines {
		if strings.TrimSpace(text) == "" {
			continue
		}
		indent, id, name, dir, col, endCol := parseLine(text)
		label := strings.TrimRight(text[col:], "\r \t")
		pl := &pline{buf: v.Buf, view: v, lnum: i + 1, id: id, indent: indent, col: col, endCol: endCol,
			labeled: true, arranged: true, label: label}
		n, ok := s.nodes[id]
		switch {
		case id == 0:
			pl.name, pl.dir = name, dir
			if err := checkName(name); err != nil {
				ps.at(pl, "bad-name", err.Error())
			}
		case !ok || n.Key != v.Key:
			ps.at(pl, "unknown-entry", fmt.Sprintf("unknown entry /%d: undo the change", id))
			pl.id = 0
		case seen[id]:
			ps.at(pl, "labeled-copy", "lines cannot be copied here: delete this one")
		default:
			seen[id] = true
			pl.name, pl.dir = backend.Base(n.Path), n.isDir()
		}
		for len(stack) > 0 && stack[len(stack)-1].indent >= indent {
			stack = stack[:len(stack)-1]
		}
		if len(stack) > 0 {
			pl.parent = stack[len(stack)-1].pl
		}
		stack = append(stack, frame{indent, pl})
		if pl.parent != nil && !pl.parent.dir && !pl.parent.bad {
			ps.at(pl, "under-file", fmt.Sprintf("this line is under the file %q", pl.parent.name))
		}
		if pl.parent != nil && pl.parent.bad {
			pl.bad = true
		}
		parent := root.Path
		if pl.parent != nil {
			parent = pl.parent.final
		}
		pl.final = backend.Join(parent, pl.name)
		out = append(out, pl)
	}
	return out
}
