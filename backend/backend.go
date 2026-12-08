// Package backend is the small file system API that goda-filer.vim edits:
// the greatest common denominator of a local directory, an rclone remote and
// the virtual trees of Git (the log, a commit, the index).
//
// A Backend must implement the seven methods of Backend. Everything else is
// an optional capability (Mover, Copier, Purger, Linker, Localizer,
// Labeler, Arranger, Ordered, Folded, Neighbor) found with a type assertion; the filer falls back to the
// required methods when a backend lacks one. A backend is opened by a plugin (package plugins),
// and so are the trash and the marks (Git status): they are plugins too,
// not capabilities of a backend.
//
// Paths are relative to the root of the backend, separated by "/", with no
// leading "/". The root itself is "".
package backend

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"path"
	"strings"
	"time"
)

// Errors. Backends wrap the io/fs sentinels (fs.ErrNotExist, fs.ErrExist,
// fs.ErrPermission) for the usual cases, and these for the rest.
var (
	// ErrReadOnly: the backend (or this part of it) cannot be changed.
	ErrReadOnly = errors.New("read-only")
	// ErrNotSupported: the backend cannot do this operation at all.
	ErrNotSupported = errors.New("not supported")
	// ErrNotEmpty: Remove of a directory that has entries.
	ErrNotEmpty = errors.New("directory not empty")
)

// Type is the kind of an entry.
type Type int

const (
	File Type = iota
	Dir
	Symlink
	Other
)

func (t Type) String() string {
	switch t {
	case File:
		return "file"
	case Dir:
		return "dir"
	case Symlink:
		return "symlink"
	}
	return "other"
}

// Entry is one entry of a directory.
type Entry struct {
	Name    string
	Type    Type
	Size    int64 // -1 when unknown
	ModTime time.Time
	Mode    fs.FileMode // 0 when the backend has none
	Target  string      // the target of a Symlink, when known
	LinkDir bool        // a Symlink to a directory: shown as one
	// Label is the label of the entry, the text of its line, when it is not
	// its name: the backends that are Labelers set it.
	Label string
}

// Info describes a backend.
type Info struct {
	Name             string // for the user: "local", "rclone drive:", "git status"
	ReadOnly         bool
	EmptyDirs        bool // can hold an empty directory
	CaseInsensitive  bool
	ModTimePrecision time.Duration
	// Local is true for the local file system: the filer may apply a
	// simple change without asking (auto_confirm).
	Local bool
}

// PutHint tells Put about the data.
type PutHint struct {
	Size      int64 // -1 when unknown
	ModTime   time.Time
	Mode      fs.FileMode
	Overwrite bool // false: fail with fs.ErrExist when p exists
}

// Backend is the required API.
type Backend interface {
	Info() Info
	// Stat returns the entry at p ("" is the root, a Dir).
	Stat(ctx context.Context, p string) (Entry, error)
	// List returns the entries of the directory dir, in no special order.
	List(ctx context.Context, dir string) ([]Entry, error)
	// Open opens the file p for reading.
	Open(ctx context.Context, p string) (io.ReadCloser, error)
	// Put writes the file p from r. Its parent directory exists.
	Put(ctx context.Context, p string, r io.Reader, h PutHint) (Entry, error)
	// Mkdir makes the directory dir. Its parent exists; dir does not.
	Mkdir(ctx context.Context, dir string) error
	// Remove removes the file p, or the empty directory p.
	Remove(ctx context.Context, p string) error
}

// Mover moves src to dst within the backend (a file or a directory with
// its contents). dst does not exist and its parent does. Without it the
// filer copies and removes.
type Mover interface {
	Move(ctx context.Context, src, dst string) error
}

// Copier copies src to dst within the backend (a file, or a directory with
// its contents). dst does not exist and its parent does. Without it the
// filer copies through Open and Put.
type Copier interface {
	Copy(ctx context.Context, src, dst string) error
}

// Purger removes the directory dir with its contents. Without it the filer
// removes the entries one by one.
type Purger interface {
	RemoveAll(ctx context.Context, dir string) error
}

// Linker reads and makes symbolic links.
type Linker interface {
	Readlink(ctx context.Context, p string) (string, error)
	Symlink(ctx context.Context, target, p string) error
}

// Localizer gives the path of p in the local file system, so that the
// editor can open it as a file. Without it the filer reads the file into a
// buffer of its own.
type Localizer interface {
	LocalPath(p string) (string, bool)
}

// The text of a line of a buffer is the label of its entry. The label of
// an entry is its name, and editing it renames (Move), unless the backend
// is a Labeler.
//
// Labeler is a backend whose entries have labels of their own (Entry.Label:
// the Git status of a file, say). Its buffers show each line as the label,
// the name beside it and not part of the text, and every directory open at
// first. A line is changed by editing its label (Relabel), or deleted
// (Remove); lines are not added, copied or moved there (but in an
// Arranger), and names are not edited. Its files are read, not written.
type Labeler interface {
	// CheckRelabel checks a change of the label of p (Entry.Label) from
	// old to new before it is saved: what it does, in a few words, and
	// whether it can be undone (if not, the filer always asks first). An
	// error refuses it.
	CheckRelabel(p, old, new string) (what string, undoable bool, err error)
	// Relabel makes the change.
	Relabel(ctx context.Context, p, old, new string) error
	// RemoveNote says what Remove (or RemoveAll) of p does, in a few
	// words, when it is not a plain delete; "" otherwise.
	RemoveNote(p string) string
}

// Ordered is a backend whose List gives the entries of some directories in
// the order they are to be shown (the commits of a log, newest first). The
// filer sorts the entries of the others: the directories first, then by
// name.
type Ordered interface {
	InOrder(dir string) bool
}

// Folded is a Labeler some of whose directories are shown closed when
// first seen (the commits of a log, each of which opens to the files it
// changed); the others are open then, as in every Labeler.
type Folded interface {
	Labeler
	Folded(p string) bool
}

// Neighbor is a backend whose entries and root lead to the roots of other
// backends, given as specs ("domain:path"): the commits of a log to their
// trees, and a tree back to the log, say. A method gives "" where there is
// none. Other ways to show the same place (the whole tree of a commit, or
// the files it changed) are not the backend's to say: the user's
// configuration goes between them.
type Neighbor interface {
	// Link is the spec the entry p opens in place of itself (a commit of a
	// log: its tree), as a directory.
	Link(p string) string
	// Up is the spec of the parent of the root of the backend (the log
	// above the tree of a commit), and the name of the entry there that
	// leads here.
	Up() (spec, name string)
}

// Arranger is a Labeler whose lines can be moved as well: put in another
// order (in a directory it lists in order, Ordered) or under another line,
// and new directory lines typed to hold them. Lines are still not copied.
// A buffer of an Arranger is saved as a whole: the filer gives the backend
// the new arrangement of the lines (with their labels, and the entries
// whose lines are gone), and the backend says what it does, step by step,
// or refuses it, line by line. Relabel and Remove are not used for it.
// What a moved line means is the backend's (the commits of a log: a new
// order, or one commit put into another).
type Arranger interface {
	Labeler
	// CheckArrange checks a new arrangement before it is saved: the steps
	// it makes, for the user to confirm, or the problems that refuse it
	// (each at a line, Line -1 for the whole buffer). It changes nothing.
	CheckArrange(ctx context.Context, a Arrangement) ([]Step, []LineProblem)
	// Arrange makes it.
	Arrange(ctx context.Context, a Arrangement) error
}

// Arrangement is the lines of a buffer of an Arranger, as saved.
type Arrangement struct {
	// Root is the directory the buffer shows.
	Root string
	// Lines in the order of the buffer.
	Lines []Placed
	// Gone are the entries the buffer showed that are on no line. An
	// entry it did not show (in a closed directory) is on no line either,
	// and stays with the line above it.
	Gone []string
}

// Placed is a line of an Arrangement.
type Placed struct {
	// Path is the entry of the line, as read; "" for a new line.
	Path string
	// At is where the line is now: the At of the line it is under (Root
	// for none) joined with the name of its entry (the text typed, without
	// its "/", for a new line).
	At string
	// Parent is the index in Lines of the line it is under; -1 for none.
	Parent int
	Label  string
	Dir    bool
	// Long is the whole label of the line, when it was edited in a buffer
	// of its own (a LongLabeler) and the line still shows it (Label is
	// its LineLabel); "" otherwise.
	Long string
}

// LongLabeler is an Arranger some of whose labels are longer than a line
// (the whole message of a commit): the line shows a label made of it
// (LineLabel: the date and the subject), and the whole is edited in a
// buffer of its own, then saved with the other lines (Placed.Long).
type LongLabeler interface {
	Arranger
	// LongLabel is the whole label of p as read, and the filetype to edit
	// it in ("" for none); ok is false when p has none.
	LongLabel(ctx context.Context, p string) (text, filetype string, ok bool, err error)
	// LineLabel is the label of the line of p whose whole label is text;
	// an error refuses text.
	LineLabel(p, text string) (string, error)
}

// Step is a change an Arrangement makes, in a few words.
type Step struct {
	What string
	// Line is the line it is about (an index in Lines; -1 for none).
	Line int
}

// LineProblem is why an Arrangement cannot be saved, at a line (an index
// in Lines; -1 for the whole buffer), or, a Warning, what it does that the
// user should know (it is saved all the same).
type LineProblem struct {
	Line    int
	Msg     string
	Warning bool
}

// ArrangeDiagnoser is an Arranger that tells, while its buffer is edited,
// what it will say of the lines when they are saved (a warning, or a
// problem CheckArrange will refuse), for the diagnostics. It is asked at
// each change: it must be quick, and leave what takes long (finding the
// conflicts) to CheckArrange. It changes nothing.
type ArrangeDiagnoser interface {
	Arranger
	DiagnoseArrange(ctx context.Context, a Arrangement) []LineProblem
}

// LabelGuide is a Labeler that helps to write its labels: which labels an
// entry can be given, and what a label means (an editor's completion and
// hover, say). The filer itself does not look at what labels say.
type LabelGuide interface {
	Labeler
	// LabelChoices are the labels p, whose label is old (as read), can be
	// given (those CheckRelabel takes), each with what giving it does;
	// none when there is nothing to choose.
	LabelChoices(p, old string) []LabelChoice
	// LabelMeaning is what the label of p says, in a few words ("": nothing
	// to say).
	LabelMeaning(p, label string) string
}

// LabelChoice is a label an entry can be given.
type LabelChoice struct {
	Label  string `json:"label"`
	Action string `json:"action"` // what giving it does, in a few words
	// Meaning is what the label says (LabelMeaning): the filer fills it
	// in when the backend leaves it "".
	Meaning string `json:"meaning,omitempty"`
}

// Join joins path elements into a backend path ("" stays out).
func Join(elem ...string) string {
	var parts []string
	for _, e := range elem {
		if e = strings.Trim(e, "/"); e != "" {
			parts = append(parts, e)
		}
	}
	if len(parts) == 0 {
		return ""
	}
	return Clean(strings.Join(parts, "/"))
}

// Clean cleans p into a backend path: no leading or trailing "/", no "."
// or "..". A path above the root becomes "".
func Clean(p string) string {
	p = path.Clean("/" + p)
	return strings.TrimPrefix(p, "/")
}

// Parent is the parent of p ("" for an entry of the root and for the root).
func Parent(p string) string {
	i := strings.LastIndexByte(p, '/')
	if i < 0 {
		return ""
	}
	return p[:i]
}

// Base is the last element of p ("" for the root).
func Base(p string) string {
	return p[strings.LastIndexByte(p, '/')+1:]
}

// Within reports whether p is dir or inside it.
func Within(p, dir string) bool {
	return dir == "" || p == dir || strings.HasPrefix(p, dir+"/")
}
