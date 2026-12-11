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

	kind kind
	// key and final: the backend the line is in, and the path it ends
	// at there: the directory it is in (cdir, of the line above it: the
	// root of the view for none) joined with its name, or, for its entry
	// where it was in the line above it (carried), with the element of
	// its path (a Ref, backend.Entry.Ref). A line under the entry of a
	// nest is in the root nested (another backend). real is the name it
	// ends with.
	key, final string
	real       string
	cdir       string
	cnode      int // the node of the directory it is in (0: a new one)

	// The directory of the lines under it (inKey, inDir, inNode): its
	// own path, or for the entry of a nest, the root nested (host). A
	// host not opened has no inKey.
	inKey, inDir string
	inNode       int
	host         bool
	// nested: under the entry of a nest (at any depth).
	nested bool

	// A line of a view of a backend.Editor, the view's own (not nested):
	// the Editor saves it. It has its whole label and the label as read.
	edited     bool
	label, old string
	// frozen: a line nested in the view of another backend whose lines
	// are labels or which is an Editor: it is shown, not saved here
	// (checkFrozen).
	frozen bool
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

// parseLines parses the lines of a buffer into a tree. A line under a line
// with a smaller indent belongs to it, which must be a directory. A line
// with a problem is kept, marked bad, and so is every line under it.
//
// The lines of a view of a backend.Editor are its own (edited), each with
// its whole label: its text, then the lines of the label of its entry after
// the first (of labels, those set apart, by entry, else as read). A line
// keeps its entry wherever it goes: what that means is the backend's,
// which checks the lines. In a labeled backend the name of a line of an
// entry is that of the entry (its text is its label); else, and for a new
// line, it is the text.
//
// The lines under the entry of a nest are of the backend nested, read as
// the lines of its own view are; but those of a backend whose lines are
// labels or which is an Editor are only shown here (frozen).
func (s *Session) parseLines(v *View, lines []string, labels map[int]string, ps *problems) []*pline {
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
		pl := &pline{buf: v.Buf, view: v, lnum: i + 1, id: id, name: name, dir: dir, indent: indent, col: col, endCol: endCol}
		for len(stack) > 0 && stack[len(stack)-1].indent >= indent {
			stack = stack[:len(stack)-1]
		}
		if len(stack) > 0 {
			pl.parent = stack[len(stack)-1].pl
		}
		// Every line is pushed: a deeper line under a file is an error.
		stack = append(stack, frame{indent, pl})
		pl.key, pl.cdir, pl.cnode = v.Key, root.Path, root.ID
		if q := pl.parent; q != nil {
			pl.key, pl.cdir, pl.cnode = q.inKey, q.inDir, q.inNode
			pl.nested = q.nested || q.host
		}
		b := s.backends[pl.key]
		switch {
		case pl.parent != nil && pl.parent.host && pl.key == "":
			// What it holds is not read yet.
			pl.key = pl.parent.view.Key
			s.parseNormal(v, pl, text, ps)
			if !pl.parent.bad {
				ps.at(pl, "nest-closed", fmt.Sprintf("%q is not open: open it, then write in it", pl.parent.name))
			}
		case v.Edited && !pl.nested:
			pl.edited = true
			s.parseEdited(v, pl, text, labels, ps)
		case pl.nested && (b.Info().Labeled || isEditor(b)):
			pl.frozen = true
			s.parseFrozen(pl, text, b.Info().Labeled, ps)
		default:
			s.parseNormal(v, pl, text, ps)
		}
		if pl.parent != nil && !pl.parent.dir && !pl.parent.bad {
			ps.at(pl, "under-file", fmt.Sprintf("%q is under the file %q", pl.name, pl.parent.name))
		}
		if pl.parent != nil && pl.parent.bad {
			pl.bad = true
		}
		pl.final = backend.Join(pl.cdir, pl.name)
		pl.real = backend.Base(pl.final)
		if s.carried(pl) {
			// Its entry where it was: by its own path still, which tells
			// it from another entry of its name.
			n := s.nodes[pl.id]
			pl.final, pl.real = backend.Join(pl.cdir, backend.Base(n.Path)), n.Name
		}
		pl.inKey, pl.inDir, pl.inNode = pl.key, pl.final, pl.id
		if n, ok := s.nodes[pl.id]; ok && pl.id != 0 {
			if _, nests := s.nestSpec(n); nests {
				pl.host, pl.dir = true, true
				pl.inKey, pl.inDir, pl.inNode = "", "", 0
				if t := s.nested(n.ID); t != nil {
					pl.inKey, pl.inDir, pl.inNode = t.Key, t.Path, t.ID
				}
			}
		}
		out = append(out, pl)
	}
	return out
}

func isEditor(b backend.Backend) bool {
	_, ok := backend.As[backend.Editor](b)
	return ok
}

// parseNormal reads a line saved line by line (not an Editor's): a name.
func (s *Session) parseNormal(v *View, pl *pline, text string, ps *problems) {
	// A line of an entry as it was read is that name, spaces at its end
	// too ("trail "): only typed text is trimmed.
	if n, ok := s.nodes[pl.id]; ok && pl.id != 0 {
		raw := strings.TrimRight(text, "\r")[pl.col:]
		base := n.Name
		if raw == base || n.isDir() && raw == base+"/" {
			pl.name, pl.endCol = base, pl.col+len(base)
		}
	}
	if err := checkName(pl.name); err != nil {
		ps.at(pl, "bad-name", err.Error())
	} else if other := s.idInName(pl.name); other != 0 {
		ps.at(pl, "id-in-name", fmt.Sprintf("the hidden ID /%d of another line is in this name (J, gJ or a put joined it): undo that", other))
	}
	if pl.id != 0 {
		n, ok := s.nodes[pl.id]
		if ok {
			pl.dir = n.isDir()
		} else {
			ps.at(pl, "unknown-entry", fmt.Sprintf("unknown entry /%d: the hidden ID of this line was changed; undo the change", pl.id))
			pl.id = 0
		}
	}
}

// parseEdited reads a line of the view's own backend.Editor.
func (s *Session) parseEdited(v *View, pl *pline, text string, labels map[int]string, ps *problems) {
	pl.label = strings.TrimRight(text[pl.col:], "\r \t")
	n, ok := s.nodes[pl.id]
	switch {
	case pl.id == 0:
		if err := checkName(pl.name); err != nil {
			ps.at(pl, "bad-name", err.Error())
		}
	case ok && n.Key != v.Key:
		// An entry of a nested root, put among the Editor's lines.
		ps.at(pl, "bad-edit", fmt.Sprintf("%s cannot go here: the lines here are of %s; put it back under the entry it was in", s.display(n.Key, n.Path), s.backends[v.Key].Info().Name))
		pl.id = 0
	case !ok:
		ps.at(pl, "unknown-entry", fmt.Sprintf("unknown entry /%d: undo the change", pl.id))
		pl.id = 0
	default:
		pl.dir, pl.old = n.isDir(), n.Label
		if v.Labeled {
			pl.name = n.Name
		} else if err := checkName(pl.name); err != nil {
			ps.at(pl, "bad-name", err.Error())
		}
		whole, set := labels[pl.id]
		if !set {
			whole = n.Label
		}
		if _, rest, ok := strings.Cut(whole, "\n"); ok {
			pl.label += "\n" + rest
		}
	}
}

// parseFrozen reads a line nested from a backend whose lines are not
// saved here: it must stay as it is (checkFrozen). Its name is its
// entry's.
func (s *Session) parseFrozen(pl *pline, text string, labeled bool, ps *problems) {
	refuse := func() {
		ps.at(pl, "read-only", fmt.Sprintf("%s is %s: its lines are edited in a buffer of its own, not where it is nested", s.display(pl.key, pl.cdir), backend.ErrReadOnly))
	}
	n, ok := s.nodes[pl.id]
	if pl.id == 0 || !ok || n.Key != pl.key {
		refuse()
		pl.id = 0
		return
	}
	pl.dir, pl.name = n.isDir(), n.Name
	raw := strings.TrimRight(text[pl.col:], "\r \t")
	want := backend.FirstLine(n.Label)
	if !labeled {
		want = strings.TrimRight(pl.name, " \t")
		raw = strings.TrimRight(raw, "/")
	}
	if raw != want {
		refuse()
	}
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
