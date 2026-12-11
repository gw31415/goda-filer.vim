package filer

import (
	"fmt"
	"sort"
	"strings"
)

// Problem is a reason the edits cannot be saved as they are (or, a
// warning, what saving them does that the user should know), at a line of
// a buffer. It has the shape of an LSP Diagnostic (0-based lines, byte
// columns of UTF-8): the language server sends it as one (package lsp).
type Problem struct {
	Buf      int       `json:"buf"`
	Line     int       `json:"line"`    // 0-based
	Col      int       `json:"col"`     // the text: bytes [col, end_col)
	EndCol   int       `json:"end_col"` //
	Severity int       `json:"severity"`
	Code     string    `json:"code"`
	Message  string    `json:"message"`
	Related  []Related `json:"related,omitempty"`
}

// Related is another line the problem is about (the other line of a
// duplicate), in the buffer of the URI.
type Related struct {
	Buf     int    `json:"buf"`
	URI     string `json:"uri"`
	Line    int    `json:"line"` // 0-based
	Col     int    `json:"col"`
	EndCol  int    `json:"end_col"`
	Message string `json:"message"`
}

// BufProblems are the problems of one buffer, by the URI of its document
// (Edit.URI).
type BufProblems struct {
	Buf      int       `json:"buf"`
	URI      string    `json:"uri"`
	Problems []Problem `json:"problems"`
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
//	id-in-name     a name holding the hidden ID of an entry (lines joined)
//	into-itself    a directory moved into itself
//	views-differ   an entry changed in one buffer but not in another
//	root-moved     a buffer changed whose directory another buffer moves
//	               or deletes in the same save
//	nest           the root an entry holds cannot be opened, or it holds
//	               it no more
//	nest-closed    a line under the entry of a nest that is not open
//	nest-gone      a line goes in a nest whose host an Editor's edit of
//	               the same save deletes, or moves a directory that has
//	               one in it, or a line deleted is in one or has one in it
//	nest-moved     a line is deleted under the entry of a nest that is
//	               renamed or moved in its own backend in the same save
//	read-only      a change to a read-only backend
//	fixed          an entry renamed, moved or deleted that the backend
//	               cannot rename, move nor delete (backend.Entry.Fixed)
//	changed        an entry renamed, moved or deleted is not the one its
//	               line showed (another entry has its path now)
//	gone           the buffer's directory is gone
//	bad-edit       a backend.Editor refuses the lines
//	edit-warning   what a backend.Editor says of the lines (a warning)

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
