// Package backend is the small file system API that goda-filer.vim edits:
// the greatest common denominator of a local directory, an rclone remote and
// the virtual trees of Git (a commit, the index, a stash).
//
// A Backend must implement the seven methods of Backend. Everything else is
// an optional capability (Mover, Copier, Purger, Trasher, Linker, Decorator,
// Localizer) found with a type assertion; the filer falls back to the
// required methods when a backend lacks one.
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
}

// Info describes a backend.
type Info struct {
	Name             string // for the user: "local", "rclone drive:", "git"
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

// Trasher moves p to a trash from which the user can get it back. A
// backend without it can only delete for good, and the filer says so. The
// token says where p went in the trash, for Restore.
type Trasher interface {
	Trash(ctx context.Context, p string) (token string, err error)
	// Restore moves what Trash put in the trash (token) back to dst, which
	// does not exist; its parent does.
	Restore(ctx context.Context, token, dst string) error
}

// Linker reads and makes symbolic links.
type Linker interface {
	Readlink(ctx context.Context, p string) (string, error)
	Symlink(ctx context.Context, target, p string) error
}

// Mark is a decoration of an entry, such as its Git status.
type Mark struct {
	Text  string // a short text shown after the name ("M", "??")
	Group string // a highlight group
}

// Decorator gives marks to the entries of dir (by name).
type Decorator interface {
	Decorate(ctx context.Context, dir string, names []string) (map[string]Mark, error)
}

// Localizer gives the path of p in the local file system, so that the
// editor can open it as a file. Without it the filer reads the file into a
// buffer of its own.
type Localizer interface {
	LocalPath(p string) (string, bool)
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
