// Package backend is the small file system API that goda-filer.vim edits:
// the greatest common denominator of a local directory, an rclone remote and
// the virtual trees of Git (the log, a commit, the index).
//
// A Backend must implement the four methods of Backend, which read it.
// Everything else is an optional capability found with As (not a type
// assertion, so that it is found through a Wrapper):
// Writer, which changes it (a backend without one is read-only); Mover,
// Copier, Purger, Linker, Symlinker and Localizer (MultiLocalizer), which the filer uses in place of
// the methods of Writer when a backend has them; Editor, which saves the
// buffers of the backend itself; SelfMarker, Guide, Neighbor, Nester and
// LocalNester, which tell about the entries (Nester: the roots of other
// backends that they hold in place; LocalNester: the local directories
// they hold so); Completer, which helps to write the new lines; Pager,
// which lists a directory a part at a time. A
// backend is opened by an Opener, registered with a domain by the
// configuration module, and so are the trash and the marks of other
// plugins (package plugins).
//
// Paths are relative to the root of the backend, separated by "/", with no
// leading "/". The root itself is "". An element of a path is the name of
// an entry, or its Ref, in a backend whose directory can hold two entries
// of one name (Entry.Ref).
package backend

import (
	"cmp"
	"context"
	"errors"
	"io"
	"io/fs"
	"path"
	"reflect"
	"slices"
	"strings"
	"sync"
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
	Name string
	// Ref, in a backend whose directory can hold two entries of one Name:
	// the entry's name in paths, which tells it from the others of its
	// Name. Every method takes it in a path in place of Name, also as an
	// element of the paths of what a directory holds, and keeps taking it
	// for that entry while the entry is there (its Name no longer
	// repeated, too). Empty: Name. A backend gives one to each entry of a
	// repeated name, none like the Name or the Ref of another entry of
	// the directory; without them the filer leaves the entries of that
	// name out (it cannot tell them apart).
	Ref string
	// ID, in a backend that has one for its entries: what tells the entry
	// from every other entry of the backend while it is there, whatever
	// its name or path; opaque, and kept when the entry is renamed or
	// moved in the backend. Empty: none (the entry is told by its path).
	// The filer checks with it that a line renames, moves or deletes the
	// entry it showed and that a buffer of a file writes over the entry
	// it read (see the File and Write of the filer), and a buffer follows
	// its entry by it when a save moves it.
	ID      string
	Type    Type
	Size    int64 // -1 when unknown
	ModTime time.Time
	Mode    fs.FileMode // 0 when the backend has none
	Target  string      // the target of a Symlink, when known
	LinkDir bool        // a Symlink to a directory: shown as one
	// Label is the text of the line of the entry, in a backend whose lines
	// are labels (Info.Labeled): its status, the message of a commit. It
	// may be of more than one line: the line shows the first, and editing
	// the line changes the first (the whole is read and set apart, see
	// lua/goda_filer).
	Label string
	// ReadOnly, in a backend that is not read-only as a whole: a file
	// whose content cannot be written; a directory whose entries cannot be
	// added, removed or renamed (the filer refuses to save such an edit,
	// and a mount shows it and refuses it). The entry itself may still be
	// renamed or removed, as its parent allows (a directory only empty).
	ReadOnly bool
	// Fixed: the entry itself cannot be renamed, moved or removed (nor
	// put in another backend, a copy and a remove), what it holds can (a
	// directory of a repeated name that the backend reaches only as a
	// root of its own). The filer refuses such an edit when it is made (a
	// diagnostic), not in the middle of a save; a copy of it is made.
	Fixed bool
	// Hidden: an entry not shown unless the user asks for hidden ones
	// (g:goda_filer_show_hidden, <Plug>(goda-filer-toggle-hidden)). What is
	// hidden is the backend's to say: the file systems hide the dot files,
	// a list of changes hides nothing.
	Hidden bool
}

// Elem is the element of the path of e in its directory: its Ref, else
// its Name.
func (e Entry) Elem() string {
	if e.Ref != "" {
		return e.Ref
	}
	return e.Name
}

// FirstLine is the first line of a label: what its line shows.
func FirstLine(label string) string {
	first, _, _ := strings.Cut(label, "\n")
	return first
}

// Info describes a backend.
type Info struct {
	Name string // for the user: "local", "rclone drive:", "git status"
	// ReadOnly: a backend that has a Writer cannot be changed now (a
	// read-only remote). A backend with no Writer is read-only anyway.
	ReadOnly bool
	// Cheap: a change is quick and stays on this machine (the local file
	// system), so a plan of such changes may be applied without asking
	// (Plan.Simple, and the user's g:goda_filer_confirm).
	Cheap bool
	// Labeled: a line shows the label of its entry (Entry.Label), its name
	// beside it and not part of the text. Such a buffer is edited only
	// through an Editor (without one it is read-only).
	Labeled bool
	// Ordered: List gives the entries in the order they are shown (the
	// commits of a log, newest first). Otherwise the filer sorts them
	// (Sort).
	Ordered bool
}

// Sort sorts entries as the filer shows them: the directories first, then
// by name, then (entries of one name, Entry.Ref) by the element of their
// paths, so that they keep their order from one listing to the next.
func Sort(es []Entry) {
	if len(es) < 2 {
		return
	}
	// Fold each name once and sort small keys instead of moving whole
	// entries on every comparison. The original index breaks ties stably.
	type key struct {
		lower string
		index int
	}
	order := make([]key, len(es))
	for i := range es {
		order[i] = key{strings.ToLower(es[i].Name), i}
	}
	slices.SortFunc(order, func(x, y key) int {
		a, b := &es[x.index], &es[y.index]
		da, db := a.Type == Dir || a.LinkDir, b.Type == Dir || b.LinkDir
		if da != db {
			if da {
				return -1
			}
			return 1
		}
		if c := strings.Compare(x.lower, y.lower); c != 0 {
			return c
		}
		if c := strings.Compare(a.Name, b.Name); c != 0 {
			return c
		}
		if c := strings.Compare(a.Elem(), b.Elem()); c != 0 {
			return c
		}
		return cmp.Compare(x.index, y.index)
	})
	// Follow each permutation cycle once, marking placed entries in order.
	for i := range order {
		if order[i].index == i {
			continue
		}
		saved := es[i]
		j := i
		for order[j].index != i {
			next := order[j].index
			es[j] = es[next]
			order[j].index = j
			j = next
		}
		es[j] = saved
		order[j].index = j
	}
}

// PutHint tells Put about the data.
type PutHint struct {
	Size      int64 // -1 when unknown
	ModTime   time.Time
	Mode      fs.FileMode
	Overwrite bool // false: fail with fs.ErrExist when p exists
}

// Backend is the required API: reading.
type Backend interface {
	Info() Info
	// Stat returns the entry at p ("" is the root, a Dir). In a backend
	// whose directory can hold two entries of one name (Entry.Ref), p
	// whose last element is a name that two entries or more have (by
	// Name, not by Ref) is an error wrapping fs.ErrExist: the name is
	// taken, by more than one.
	Stat(ctx context.Context, p string) (Entry, error)
	// List returns the entries of the directory dir (in no special order,
	// unless Info.Ordered).
	List(ctx context.Context, dir string) ([]Entry, error)
	// Open opens the file p for reading.
	Open(ctx context.Context, p string) (io.ReadCloser, error)
}

// Writer is a backend that can be changed. Without it (or with
// Info.ReadOnly) a backend is read-only. In a backend whose directory can
// hold two entries of one name (Entry.Ref), a path whose element is a
// name that two entries have reaches neither of them, in every method
// (that of Writer, Mover and the rest): it fails with fs.ErrExist.
type Writer interface {
	// Put writes the file p from r. Its parent directory exists.
	Put(ctx context.Context, p string, r io.Reader, h PutHint) (Entry, error)
	// Mkdir makes the directory dir. Its parent exists; dir does not.
	Mkdir(ctx context.Context, dir string) error
	// Remove removes the file p, or the empty directory p.
	Remove(ctx context.Context, p string) error
}

// Writable is the Writer of b, when b can be changed now (it has one, and
// is not Info.ReadOnly).
func Writable(b Backend) (Writer, bool) {
	w, ok := As[Writer](b)
	if !ok || b.Info().ReadOnly {
		return nil, false
	}
	return w, true
}

// Wrapper is a backend made from another one. As looks through it for the
// capabilities it does not have itself. Unwrap alone is for a wrapper that
// keeps the paths and the entries of what it wraps (ReadOnly, a wrapper
// that logs or counts): a wrapper that changes them (a view of a
// subdirectory, a filtered list) implements the capabilities it keeps
// itself, and hides the rest with Hider.
type Wrapper interface {
	Unwrap() Backend
}

// Hider is a Wrapper that hides capabilities of what it wraps: As finds no
// capability c of it or below it when Hides(c), c being the interface type
// (reflect.TypeFor[backend.Mover]()).
type Hider interface {
	Hides(c reflect.Type) bool
}

// As is the capability T (Writer, Neighbor, an interface of your own) of
// b: b itself when it has it, else what b wraps (Wrapper), and so on,
// unless a Hider on the way hides it. The filer asks for every capability
// with As.
func As[T any](b Backend) (T, bool) {
	var zero T
	for b != nil {
		if t, ok := b.(T); ok {
			return t, true
		}
		if h, ok := b.(Hider); ok && h.Hides(reflect.TypeFor[T]()) {
			return zero, false
		}
		w, ok := b.(Wrapper)
		if !ok {
			break
		}
		b = w.Unwrap()
	}
	return zero, false
}

// Changing are the capabilities that change a backend, which ReadOnly
// hides.
var Changing = []reflect.Type{
	reflect.TypeFor[Writer](),
	reflect.TypeFor[IDUpdater](),
	reflect.TypeFor[Mover](),
	reflect.TypeFor[Copier](),
	reflect.TypeFor[Purger](),
	reflect.TypeFor[Symlinker](),
	reflect.TypeFor[Editor](),
}

// ReadOnly is b as a backend that cannot be changed: Info.ReadOnly, and
// (a Hider) none of the capabilities that change it (Changing). Every
// other capability is kept.
func ReadOnly(b Backend) Backend { return readOnly{b} }

type readOnly struct{ b Backend }

func (r readOnly) Info() Info {
	i := r.b.Info()
	i.ReadOnly = true
	return i
}
func (r readOnly) Stat(ctx context.Context, p string) (Entry, error) { return r.b.Stat(ctx, p) }
func (r readOnly) List(ctx context.Context, dir string) ([]Entry, error) {
	return r.b.List(ctx, dir)
}
func (r readOnly) Open(ctx context.Context, p string) (io.ReadCloser, error) {
	return r.b.Open(ctx, p)
}

// IDOpener and IDUpdater operate on the very object whose nonempty ID
// they check. A wrapper must explicitly opt in at its own path boundary.
type IDOpener interface {
	OpenID(context.Context, string, string) (io.ReadCloser, Entry, error)
}
type IDUpdater interface {
	UpdateID(context.Context, string, string, io.Reader, PutHint) (Entry, error)
}

func (r readOnly) OpenID(ctx context.Context, p, id string) (io.ReadCloser, Entry, error) {
	if b, ok := r.b.(IDOpener); ok {
		return b.OpenID(ctx, p, id)
	}
	return nil, Entry{}, ErrNotSupported
}

func (r readOnly) Unwrap() Backend { return r.b }
func (r readOnly) Hides(c reflect.Type) bool {
	return slices.Contains(Changing, c)
}

// Mover moves src to dst within the backend (a file or a directory with
// its contents). dst does not exist and its parent does. Without it the
// filer copies and removes.
type Mover interface {
	Move(ctx context.Context, src, dst string) error
}

// Copier copies src to dst within the backend (a file, or a directory with
// its contents). dst does not exist and its parent does. Without it the
// filer copies through Open and Put. A directory that holds two entries of
// one name (Entry.Ref) is copied with both, or refused (ErrNotSupported),
// as the filer refuses to copy it entry by entry: the copies of the two
// would have one path.
type Copier interface {
	Copy(ctx context.Context, src, dst string) error
}

// Purger removes the directory dir with its contents. Without it the filer
// removes the entries one by one.
type Purger interface {
	RemoveAll(ctx context.Context, dir string) error
}

// Linker reads symbolic links.
type Linker interface {
	Readlink(ctx context.Context, p string) (string, error)
}

// Symlinker makes symbolic links, in a backend that can be changed
// (Writer).
type Symlinker interface {
	Symlink(ctx context.Context, target, p string) error
}

// Localizer gives the path of p in the local file system, so that the
// editor can open it as a file. Without it the filer reads the file into a
// buffer of its own.
type Localizer interface {
	LocalPath(p string) (string, bool)
}

// MultiLocalizer is a Localizer over several local directories side by
// side, where p can be in more than one of them: LocalPaths is each that
// is there (os.Stat), what deleting p deletes in. LocalPath is one of
// them, or where p would go. With LocalPaths empty, the filer takes
// LocalPath.
type MultiLocalizer interface {
	Localizer
	LocalPaths(p string) []string
}

// Editor is a backend that saves its buffers itself. The filer saves the
// buffers of other backends line by line (a new line is a Put or a Mkdir,
// a line moved a Move, a line gone a Remove); an Editor gets the edited
// lines of a buffer as a whole (Edit), and says what saving them does
// (Check) and does it (Apply). What a line moved, added or gone means is
// the backend's (a commit put under another: a fixup). The required
// methods that change the backend are not used to save its buffers.
type Editor interface {
	// Check is what saving e does, for the user to confirm, or the
	// problems that refuse it, and the warnings. quick: e is being edited
	// (the editor shows the problems as it is typed): it must be quick,
	// and may leave the changes and what takes long out. It changes
	// nothing.
	Check(ctx context.Context, e Edit, quick bool) ([]Change, []Problem)
	// Apply saves e (Check found no problem).
	Apply(ctx context.Context, e Edit) error
}

// Edit is the lines of a buffer of an Editor, as saved: a tree of items.
type Edit struct {
	// Root is the directory the buffer shows.
	Root string
	// Items are the lines, in the order of the buffer.
	Items []Item
	// Gone are the entries the buffer showed that are on no line. An
	// entry it did not show (in a closed directory) is on no line either,
	// and stays with the line above it.
	Gone []string
	// Trash is the trash a delete goes to, as the user's configuration
	// has it (nil when there is none).
	Trash EditTrash
}

// Item is a line of an Edit.
type Item struct {
	// Path is the entry of the line, as read; "" for a new line.
	Path string
	// At is where the line is now: the At of the line it is under (Root
	// for none) joined with its name: the name of the entry in a labeled
	// backend (Info.Labeled), else the name typed (without its "/").
	At string
	// Parent is the index in Items of the line it is under; -1 for none.
	Parent int
	Dir    bool
	// Label is the whole label of the line: its text, with the lines of
	// the label after the first (as read, or as set apart). Old is the
	// label as read ("" for a new line).
	Label, Old string
}

// EditTrash is where a delete of an Editor goes instead of being for
// good: the trashes of the configuration (plugins.Trash), bound to the
// backend of the Edit.
type EditTrash interface {
	// Takes says whether p can go to the trash.
	Takes(p string) bool
	// Trash moves p there.
	Trash(ctx context.Context, p string) error
}

// Change is what saving an Edit does, in a few words, about one item (an
// index in Items; -1 for none). Undoable: it can be undone (if not, the
// filer always asks first).
type Change struct {
	Item     int
	What     string
	Undoable bool
}

// Problem is why an Edit cannot be saved, at an item (an index in Items;
// -1 for the whole buffer), or, a Warning, what it does that the user
// should know: it is saved all the same, but always asked first.
type Problem struct {
	Item    int
	Msg     string
	Warning bool
}

// SelfMarker is a backend that decorates its own entries: the marks of
// the entries of dir, by name. It must be quick. The marks of the Markers
// of the plugins (package plugins) come after them: for an entry marked by
// both, the backend's. An error is no mark: it does not stop the listing.
type SelfMarker interface {
	Marks(ctx context.Context, dir string, names []string) (map[string]Mark, error)
}

// Mark is a decoration of an entry.
type Mark struct {
	// Text is shown after the entry (its Git status), with its highlight
	// group.
	Text  string `json:"text"`
	Group string `json:"group"`
	// Prefix is shown before the text of the line (the date of a commit).
	Prefix      string `json:"prefix,omitempty"`
	PrefixGroup string `json:"prefix_group,omitempty"`
	// Spans colour parts of the text of the line, as read.
	Spans []Span `json:"spans,omitempty"`
	// NameGroup colours the name shown beside the label in a labeled
	// backend ("": as the filer colours it).
	NameGroup string `json:"name_group,omitempty"`
	// Kind is what the entry is, beyond its Type, for the icon plugins
	// (Lua) to choose its icon: "commit", say. "" for none.
	Kind string `json:"kind,omitempty"`
}

// Span is a part of the text of a line (after the ID): its bytes [Col,
// End), and its highlight group.
type Span struct {
	Col   int    `json:"col"`
	End   int    `json:"end"`
	Group string `json:"group"`
}

// Guide is a backend that helps to write its lines (an editor's completion
// and hover). The filer itself does not look at what they say.
type Guide interface {
	// Choices are the labels the entry p can be given, each with what
	// giving it does; none when there is nothing to choose.
	Choices(ctx context.Context, p string) ([]Choice, error)
	// Describe says what the entry p is, whose line is text now ("":
	// nothing to say). Markdown.
	Describe(ctx context.Context, p, text string) (string, error)
}

// Choice is a label an entry can be given (Guide), or a text a new line
// can be given (Completer).
type Choice struct {
	Label  string `json:"label"`
	Action string `json:"action"` // what giving it does, in a few words
	// Meaning is what the label says (for a Guide: Describe of it, when
	// ""). Markdown.
	Meaning string `json:"meaning,omitempty"`
	// Filter is what the editor matches the typing against ("": Label):
	// "name" for the Label "owner/name", say.
	Filter string `json:"filter,omitempty"`
}

// Completer is a backend that helps to write its new lines (an editor's
// completion): the lines of no entry yet, which saving makes entries.
// The filer itself does not look at what it says.
type Completer interface {
	// Complete gives the texts a new line can be given, each replacing
	// the whole text of the line. dir is the directory the line is in: a
	// path of the backend, the directory of the nearest line above it of
	// an entry, as read, joined with the names of the new directories
	// between them (which do not exist yet). text is the text of the line
	// up to the cursor.
	//
	// more: there may be other texts as the line is typed on, and the
	// editor asks again (isIncomplete of LSP); a backend that asks
	// something slow can give what it has at once with more, and the
	// rest at the next question. ctx ends when the editor gives up the
	// question (it typed on): give what there is then.
	Complete(ctx context.Context, dir, text string) (choices []Choice, more bool, err error)
}

// Neighbor is a backend whose entries and root lead to the roots of other
// backends, given as specs ("domain:path"): the commits of a log to their
// trees, and a tree back to the log, say. ok is false where there is none.
// Other ways to show the same place (the whole tree of a commit, or the
// files it changed) are not the backend's to say: the user's
// configuration goes between them.
//
// Enter is a jump: the buffer leaves the entry for the other root. An
// entry whose contents are the other root (a repository and its files, a
// mount and what is mounted) is better a Nester's, which shows that root
// under the entry, in the same buffer; Enter is for a root that is
// another view of the entry, not what is in it (the whole tree of a
// commit, beside the changes the commit holds in the log).
type Neighbor interface {
	// Enter is the spec the entry p opens, entered, in place of itself
	// (a commit of a log: its tree), as a directory.
	Enter(p string) (spec string, ok bool)
	// Parent is the spec of the parent of the root of the backend (the
	// log above the tree of a commit), and the name of the entry there
	// that leads here.
	Parent() (spec, name string, ok bool)
}

// Nester is a backend whose directories hold the roots of other backends
// in place (nested): the entries of the directory p are those of the root
// of spec ("domain:path"), shown under its line in the same buffer, the
// entry still its own (its line, its label and marks, what deleting it
// does are the backend's). What it holds is never asked of the backend:
// neither its List, to show it, nor to copy it (Nest is asked of every
// entry a save copies, and the root is opened then when its nest was not;
// one that cannot be opened is an error, never an empty copy). Deleted
// through a Writer (a backend that is not an Editor), the entry alone
// goes. The lines under it are of the other backend: they are edited and
// saved as any line is, in one plan with the rest (a line moved between
// the two is a move between backends: a copy and a remove), and
// read-only when that backend is.
//
// The root is opened when the entry is first expanded (one that cannot be
// opened is said on its line, and stays closed), and a root that is shown
// above the entry already is not opened again (a cycle). The spec of the
// entry ("domain:p"), opened, is the root it holds, as a buffer whose
// parent is the parent of the entry; so is the root itself once it was
// nested. A deep expand does not open the entries of a Nester (like the
// links to directories).
type Nester interface {
	// Nest is the spec of the root that the directory p holds, ok false
	// for none (p is a directory of its own). Give it as Resolve writes it
	// (canonical), as the buffer that shows the root is found by it.
	Nest(p string) (spec string, ok bool)
}

// LocalNester is a backend whose directories hold directories of the local
// file system in place, as a Nester's hold roots (a repository its clone):
// the directory p holds the local directory NestLocal(p), which the filer
// opens by the LocalOpener of its options, whatever domain that is
// registered with. Everything else is as for a Nester (the local
// directory is the root it holds). A backend is one or the other.
type LocalNester interface {
	// NestLocal is the local directory (an absolute path) that the
	// directory p holds, ok false for none (p is a directory of its own).
	NestLocal(p string) (dir string, ok bool)
}

// Pager is a backend that lists a directory in parts, as they come (a
// remote that answers a large directory a page at a time): the filer
// shows each part as it comes, and the whole once the listing is done.
// Without one, the filer waits for List.
type Pager interface {
	// ListPages lists the directory dir, as List does, calling page with
	// each part of its entries as it comes (in no special order, unless
	// Info.Ordered: then in the order they are shown). The parts are of
	// one listing: an entry is in one of them. An error of page stops the
	// listing, which returns it. An entry of a name that a later part
	// gives again may come without its Ref (Entry.Ref), which is not known
	// yet: the whole listing is then List's (see the function ListPages).
	ListPages(ctx context.Context, dir string, page func([]Entry) error) error
}

// ListPages lists dir of b, and returns the whole listing: through its
// Pager, page called with a copy of each part, else with List (page is
// not called: there is no part before the whole). When the parts give a
// name to two entries or more not each with its Ref (the Pager did not
// know it yet), the whole is asked of List, not Fresh: the listing just
// done may answer it.
func ListPages(ctx context.Context, b Backend, dir string, page func([]Entry) error) ([]Entry, error) {
	pg, ok := As[Pager](b)
	if !ok {
		return b.List(ctx, dir)
	}
	var (
		mu  sync.Mutex
		all []Entry
	)
	err := pg.ListPages(ctx, dir, func(es []Entry) error {
		mu.Lock()
		defer mu.Unlock()
		all = append(all, es...)
		return page(slices.Clone(es))
	})
	if err != nil {
		return nil, err
	}
	if all == nil {
		all = []Entry{}
	}
	if unreffed(all) {
		return b.List(context.WithValue(ctx, freshKey{}, false), dir)
	}
	return all, nil
}

// unreffed: two entries or more of es have one name, and one of them has
// no Ref.
func unreffed(es []Entry) bool {
	seen := make(map[string]bool, len(es))
	bare := map[string]bool{}
	repeated := map[string]bool{}
	for _, e := range es {
		if seen[e.Name] {
			repeated[e.Name] = true
		}
		seen[e.Name] = true
		if e.Ref == "" {
			bare[e.Name] = true
		}
	}
	for name := range repeated {
		if bare[name] {
			return true
		}
	}
	return false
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

type freshKey struct{}

// Fresh is ctx for a call whose caller wants the entries as they are now
// (the user asked to read a directory again): a backend that keeps what it
// read for a while (an rclone remote) asks the remote again.
func Fresh(ctx context.Context) context.Context {
	return context.WithValue(ctx, freshKey{}, true)
}

// IsFresh reports whether ctx is of Fresh: a backend that keeps what it
// read must not answer from it.
func IsFresh(ctx context.Context) bool {
	v, _ := ctx.Value(freshKey{}).(bool)
	return v
}
