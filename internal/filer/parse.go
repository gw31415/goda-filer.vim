package filer

import (
	"fmt"
	"path"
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

	// A line of a view of a backend.Editor (parseEdited), with its whole
	// label and the label as read.
	edited     bool
	label, old string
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
		// A line of an entry as it was read is that name, spaces at its
		// end too ("trail "): only typed text is trimmed.
		if n, ok := s.nodes[id]; ok && id != 0 && !v.Labeled {
			raw := strings.TrimRight(text, "\r")[col:]
			base := path.Base(n.Path)
			if raw == base || n.isDir() && raw == base+"/" {
				name, endCol = base, col+len(base)
			}
		}
		pl := &pline{buf: v.Buf, view: v, lnum: i + 1, id: id, name: name, dir: dir, indent: indent, col: col, endCol: endCol}
		if err := checkName(name); err != nil {
			ps.at(pl, "bad-name", err.Error())
		} else if other := s.idInName(name); other != 0 {
			ps.at(pl, "id-in-name", fmt.Sprintf("the hidden ID /%d of another line is in this name (J, gJ or a put joined it): undo that", other))
		}
		if id != 0 {
			n, ok := s.nodes[id]
			if ok {
				pl.dir = n.isDir()
			} else {
				ps.at(pl, "unknown-entry", fmt.Sprintf("unknown entry /%d: the hidden ID of this line was changed; undo the change", id))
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

// parseEdited parses the lines of a view of a backend.Editor: a tree, as
// parseBuffer reads it, each line with its whole label: its text, then the
// lines of the label of its entry after the first (of labels, those set
// apart, by entry, else as read). A line keeps its entry wherever it goes:
// what that means is the backend's, which checks the lines. In a labeled
// view the name of a line of an entry is that of the entry (its text is
// its label); else, and for a new line, it is the text.
func (s *Session) parseEdited(v *View, lines []string, labels map[int]string, ps *problems) []*pline {
	type frame struct {
		indent int
		pl     *pline
	}
	var stack []frame
	var out []*pline
	root := s.nodes[v.Root]
	for i, text := range lines {
		if strings.TrimSpace(text) == "" {
			continue
		}
		indent, id, name, dir, col, endCol := parseLine(text)
		label := strings.TrimRight(text[col:], "\r \t")
		pl := &pline{buf: v.Buf, view: v, lnum: i + 1, id: id, indent: indent, col: col, endCol: endCol,
			edited: true, name: name, dir: dir, label: label}
		n, ok := s.nodes[id]
		switch {
		case id == 0:
			if err := checkName(name); err != nil {
				ps.at(pl, "bad-name", err.Error())
			}
		case !ok || n.Key != v.Key:
			ps.at(pl, "unknown-entry", fmt.Sprintf("unknown entry /%d: undo the change", id))
			pl.id = 0
		default:
			pl.dir, pl.old = n.isDir(), n.Label
			if v.Labeled {
				pl.name = backend.Base(n.Path)
			} else if err := checkName(name); err != nil {
				ps.at(pl, "bad-name", err.Error())
			}
			whole, set := labels[id]
			if !set {
				whole = n.Label
			}
			if _, rest, ok := strings.Cut(whole, "\n"); ok {
				pl.label += "\n" + rest
			}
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

// idInName is an ID of the session that a name holds as "/{digits} " (the
// hidden ID of a line joined to it), or 0.
func (s *Session) idInName(name string) int {
	for i := strings.IndexByte(name, '/'); i >= 0; {
		rest := name[i+1:]
		if sp := strings.IndexByte(rest, ' '); sp > 0 {
			if n, err := strconv.Atoi(rest[:sp]); err == nil && n > 0 {
				if _, ok := s.nodes[n]; ok {
					return n
				}
			}
		}
		j := strings.IndexByte(rest, '/')
		if j < 0 {
			break
		}
		i += 1 + j
	}
	return 0
}
