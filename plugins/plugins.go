// Package plugins is the plugin API of goda-filer.vim, the Go side.
//
// A plugin gives the filer one capability, and the configuration module
// (config/main.go) declares them in godafiler.Options:
//
//	Backends  backend.Opener by domain: opens the specs "domain:path" (plugins/local, plugins/rclonefs)
//	Trashes   Trash: takes a delete to a trash (plugins/trash)
//	Markers   Marker: marks the entries of a directory (plugins/git: Git status)
//	Reporters Reporter: is told the problems that keep the edits from being saved
//
// The core of the filer has none of these capabilities itself. A spec always
// names its backend ("local:/home/me", "rclone:drive:photos"): there is no
// default backend. Trashes and markers are asked in the order they are
// listed. The built-in plugins are no different from the others. The
// Lua side has its own form (lua/goda_filer/plugins.lua): a plugin is a
// table of capabilities, found on 'runtimepath'.
package plugins

import (
	"context"

	"github.com/gw31415/goda-filer.vim/backend"
)

// Trash is a trash: Takes says, when the plan is made, whether p of b can
// go to it (and changes nothing); Trash moves it there.
type Trash interface {
	Takes(b backend.Backend, p string) bool
	Trash(ctx context.Context, b backend.Backend, p string) error
}

// Mark is a decoration of an entry, shown after its name: its Git status.
// In a buffer of a backend.Labeler, a mark with no text colours the label.
type Mark struct {
	Text  string `json:"text"`  // a short text ("M", "?")
	Group string `json:"group"` // a highlight group
	// Spans colour parts of the label, in a buffer of a backend.Labeler
	// (the date of a commit, say).
	Spans []Span `json:"spans,omitempty"`
	// NameGroup colours the name shown after the label, in a buffer of a
	// backend.Labeler ("": as the filer colours it).
	NameGroup string `json:"name_group,omitempty"`
	// Icon is the icon of the entry, in place of the one the icon plugins
	// (Lua) give it (a commit, say), with its highlight group.
	Icon      string `json:"icon,omitempty"`
	IconGroup string `json:"icon_group,omitempty"`
}

// Span is a part of a label: its bytes [Col, End), and its highlight group.
type Span struct {
	Col   int    `json:"col"`
	End   int    `json:"end"`
	Group string `json:"group"`
}

// Marker gives marks to the entries of dir of b, by name. An error or no
// mark is no mark: a marker must not stop the listing.
type Marker interface {
	Marks(ctx context.Context, b backend.Backend, dir string, names []string) (map[string]Mark, error)
}

// Late is a Marker that may take a while (it runs a command, say): a
// listing waits for it only briefly. When it is late, the listing shows the
// marks it gave last for the directory, and its new marks follow when it
// answers (Options.MarksLater of the filer). Late says whether it is one.
type Late interface {
	Marker
	Late() bool
}

// TrashFunc makes a Trash of two functions.
type TrashFunc struct {
	TakesFunc func(b backend.Backend, p string) bool
	TrashFunc func(ctx context.Context, b backend.Backend, p string) error
}

func (t TrashFunc) Takes(b backend.Backend, p string) bool { return t.TakesFunc(b, p) }
func (t TrashFunc) Trash(ctx context.Context, b backend.Backend, p string) error {
	return t.TrashFunc(ctx, b, p)
}

// MarkerFunc makes a Marker of a function.
type MarkerFunc func(ctx context.Context, b backend.Backend, dir string, names []string) (map[string]Mark, error)

func (f MarkerFunc) Marks(ctx context.Context, b backend.Backend, dir string, names []string) (map[string]Mark, error) {
	return f(ctx, b, dir, names)
}

// LocalPath is the path of p of b in the local file system, for a plugin
// that works on local files (backend.Localizer).
func LocalPath(b backend.Backend, p string) (string, bool) {
	l, ok := b.(backend.Localizer)
	if !ok {
		return "", false
	}
	return l.LocalPath(p)
}

// Labels tells about the labels of the lines of the filer's buffers, for a
// plugin that helps to write them (the LSP server's completion and hover).
// A line is given as its text (the text of a line of a buffer, as it is
// now); it is about the entry of the ID in it, of a backend.LabelGuide. ok
// is false for any other line. col and end are the bytes of the label in
// the line.
type Labels interface {
	// LabelChoices are the labels the entry can be given (see
	// backend.LabelGuide).
	LabelChoices(line string) (choices []backend.LabelChoice, col, end int, ok bool)
	// LabelMeaning is what the label written in the line says.
	LabelMeaning(line string) (meaning string, col, end int, ok bool)
}

// LabelsUser is a plugin that uses Labels: the filer gives it its Labels
// when it starts, whichever capability the plugin is listed for (a
// Reporter, say).
type LabelsUser interface {
	UseLabels(Labels)
}

// Problem is a reason the edits cannot be saved as they are, at a line of a
// buffer. It has the shape of an LSP Diagnostic (0-based lines, byte
// columns of UTF-8), so that the editor's own display and an LSP server
// show the same list.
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
// duplicate). Name is the name of its buffer.
type Related struct {
	Buf     int    `json:"buf"`
	Name    string `json:"name"`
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

// BufferProblems are the problems of one buffer, by its name (the name the
// editor gives it, as its LSP client makes the URI of: a name with a
// scheme, "goda-filer://local:/tmp", is the URI itself).
type BufferProblems struct {
	Buf      int
	Name     string
	Problems []Problem
}

// Reporter is told the problems each time the edits are checked (as they
// are typed, and on a save): every buffer with edits or told before, the
// empty list for a buffer without problems any more. It must not block:
// Report runs in the request of the editor.
type Reporter interface {
	Report(bufs []BufferProblems)
}
