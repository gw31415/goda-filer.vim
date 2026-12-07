package filer

import (
	"fmt"
	"sort"
	"strings"
)

// Problem is a reason the edits cannot be saved as they are, at a line of a
// buffer. It has the shape of an LSP Diagnostic (0-based lines, byte
// columns), so that an editor's own display and an LSP server show the same
// list, and the editor side only draws it.
type Problem struct {
	Buf      int       `json:"buf"`
	Line     int       `json:"line"`    // 0-based
	Col      int       `json:"col"`     // the name: bytes [col, end_col)
	EndCol   int       `json:"end_col"` //
	Severity int       `json:"severity"`
	Code     string    `json:"code"`
	Message  string    `json:"message"`
	Related  []Related `json:"related,omitempty"`
}

// Related is another line the problem is about (the other line of a
// duplicate).
type Related struct {
	Buf     int    `json:"buf"`
	Line    int    `json:"line"` // 0-based
	Col     int    `json:"col"`
	EndCol  int    `json:"end_col"`
	Message string `json:"message"`
}

// The severities, as LSP numbers them.
const (
	SeverityError   = 1
	SeverityWarning = 2
)

// The codes of the problems:
//
//	duplicate      two lines end at one path
//	exists         something is already there that the buffers do not show
//	under-file     a line is under a file
//	bad-name       an empty name, ".", "..", a NUL
//	unknown-entry  an ID that is not known (typed, or of an entry gone)
//	into-itself    a directory moved into itself
//	views-differ   an entry changed in one buffer but not in another
//	read-only      a change to a read-only backend
//	gone           the buffer's directory is gone

type problems []Problem

func (ps *problems) at(pl *pline, code, msg string) *Problem {
	pl.bad = true
	*ps = append(*ps, Problem{
		Buf: pl.buf, Line: pl.lnum - 1, Col: pl.col, EndCol: pl.endCol,
		Severity: SeverityError, Code: code, Message: msg,
	})
	return &(*ps)[len(*ps)-1]
}

func (ps *problems) atBuf(buf int, code, msg string) {
	*ps = append(*ps, Problem{Buf: buf, Severity: SeverityError, Code: code, Message: msg})
}

// ProblemsError is the error of a plan of edits that cannot be saved: the
// problems, all of them.
type ProblemsError struct {
	Problems []Problem
}

func (e *ProblemsError) Error() string {
	p := e.Problems[0]
	msg := fmt.Sprintf("line %d: %s", p.Line+1, p.Message)
	if n := len(e.Problems) - 1; n > 0 {
		msg += fmt.Sprintf(" (and %d more)", n)
	}
	return msg
}

func (ps problems) err() error {
	if len(ps) == 0 {
		return nil
	}
	ps.sort()
	return &ProblemsError{Problems: ps}
}

// sort orders the problems by buffer (as the edits came) and line.
func (ps problems) sort() {
	order := map[int]int{}
	for _, p := range ps {
		if _, ok := order[p.Buf]; !ok {
			order[p.Buf] = len(order)
		}
	}
	sort.SliceStable(ps, func(i, j int) bool {
		if ps[i].Buf != ps[j].Buf {
			return order[ps[i].Buf] < order[ps[j].Buf]
		}
		return ps[i].Line < ps[j].Line
	})
}

// where names a line for a message: "line 3", or "line 3 of local:/x" in
// another buffer than from.
func where(pl *pline, from *pline) string {
	if from != nil && pl.buf != from.buf {
		return fmt.Sprintf("line %d of %s", pl.lnum, pl.view.Spec)
	}
	return fmt.Sprintf("line %d", pl.lnum)
}

func joinWhere(pls []*pline, from *pline) string {
	var ws []string
	for _, o := range pls {
		ws = append(ws, where(o, from))
	}
	return strings.Join(ws, ", ")
}

func relatedOf(pl *pline, msg string) Related {
	return Related{Buf: pl.buf, Line: pl.lnum - 1, Col: pl.col, EndCol: pl.endCol, Message: msg}
}
