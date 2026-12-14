// Package rclonefs is the backend of an rclone remote ("drive:photos",
// ":sftp,host=example.com:/srv"). The remotes come from the rclone config
// file, as for the rclone command; the backends that can be used are those
// the binary imports (github.com/rclone/rclone/backend/...), in the
// configuration module of goda-filer.vim.
//
// The operations go through rclone's operations package, so a remote that
// cannot move or copy on the server falls back the way the rclone command
// does.
package rclonefs

import (
	"context"
	"errors"
	"fmt"
	"io"
	iofs "io/fs"
	"os"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/rclone/rclone/fs"
	"github.com/rclone/rclone/fs/config"
	"github.com/rclone/rclone/fs/config/configfile"
	"github.com/rclone/rclone/fs/config/configmap"
	"github.com/rclone/rclone/fs/fspath"
	"github.com/rclone/rclone/fs/object"
	"github.com/rclone/rclone/fs/operations"
	"github.com/rclone/rclone/fs/walk"
	"golang.org/x/sync/errgroup"

	"github.com/gw31415/goda-filer.vim/backend"
)

var (
	installOnce sync.Once
	mu          sync.Mutex
	opened      = map[string]*Remote{}
)

// Opener opens rclone paths: "remote:path", ":backend,opt=val:path"
// (give it as the backend "rclone" in godafiler.Options for
// "rclone:drive:photos"). The rclone backends that it can open are the ones
// the configuration module imports. The config file is the one of the
// rclone command (RCLONE_CONFIG, or the default place).
func Opener() backend.Opener {
	return backend.OpenerFunc(func(ctx context.Context, spec string) (backend.Root, error) {
		name, p, err := fspath.SplitFs(spec)
		if err != nil {
			return backend.Root{}, err
		}
		if name == "" {
			return backend.Root{}, fmt.Errorf("%q has no remote (remote:path)", spec)
		}
		installOnce.Do(install)
		// A path from "/" is opened from "/" (sftp "remote:/srv" is not
		// "remote:srv", which is in the home directory).
		key := name
		if strings.HasPrefix(p, "/") {
			key += "/"
		}
		r, err := open(ctx, key)
		if err != nil {
			return backend.Root{}, err
		}
		return backend.Root{B: r, Key: key, Dir: backend.Clean(p)}, nil
	})
}

// install loads the config file of the rclone command. The command reads
// RCLONE_CONFIG through its --config flag, which a library does not have,
// so it is read here.
func install() {
	if p := os.Getenv("RCLONE_CONFIG"); p != "" {
		_ = config.SetConfigPath(p)
	}
	configfile.Install()
}

func open(ctx context.Context, key string) (*Remote, error) {
	mu.Lock()
	defer mu.Unlock()
	if r, ok := opened[key]; ok {
		return r, nil
	}
	f, err := fs.NewFs(ctx, key)
	if err != nil && !errors.Is(err, fs.ErrorIsFile) {
		return nil, err
	}
	r := New(f)
	opened[key] = r
	return r, nil
}

// Remote is the backend of one rclone Fs, from its root.
//
// It keeps the listing of a directory for a while (listTTL): opening a
// directory asks whether it is one (Stat, which finds it in its parent),
// then lists it, and the directories in it are found in that listing. A
// change made through the Remote drops the listings it touches; a change
// made elsewhere shows once they are old, or at once for a call with
// backend.Fresh (the user reading a directory again). A write never relies
// on a listing kept for its destination being free: that is asked of the
// remote. In a remote that can hold two entries of one name, a step on an
// entry acts on the entry as listed (spot), not on what the path finds
// then, and a directory, which rclone reaches by its path, is checked
// against its parent listed again just before.
type Remote struct {
	f fs.Fs

	mu    sync.Mutex
	lists map[string]listing // by directory (a path of the backend)
	gen   uint64             // changes made: a listing older than one is not kept
	subs  map[string]fs.Fs   // the Fs rooted at a directory of a repeated name, by its ID
}

type listing struct {
	at time.Time
	es fs.DirEntries
}

// listTTL is how long a listing answers again.
const listTTL = 5 * time.Second

// maxLists bounds the listings kept: past it they are all dropped.
const maxLists = 512

// New makes the backend of f; its paths are those of f.
func New(f fs.Fs) *Remote {
	return &Remote{f: f, lists: map[string]listing{}, subs: map[string]fs.Fs{}}
}

// readOnly is implemented by an rclone Fs that cannot be changed (such as
// the Git trees of goda-filer.vim).
type readOnly interface{ ReadOnly() bool }

func (r *Remote) Info() backend.Info {
	ro := false
	if x, ok := r.f.(readOnly); ok {
		ro = x.ReadOnly()
	}
	return backend.Info{Name: "rclone " + fs.ConfigString(r.f), ReadOnly: ro}
}

func mapErr(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, fs.ErrorObjectNotFound), errors.Is(err, fs.ErrorDirNotFound):
		return fmt.Errorf("%w: %v", iofs.ErrNotExist, err)
	case errors.Is(err, fs.ErrorPermissionDenied):
		return fmt.Errorf("%w: %v", iofs.ErrPermission, err)
	case errors.Is(err, fs.ErrorDirExists):
		return fmt.Errorf("%w: %v", iofs.ErrExist, err)
	case errors.Is(err, fs.ErrorDirectoryNotEmpty):
		return fmt.Errorf("%w: %v", backend.ErrNotEmpty, err)
	case errors.Is(err, fs.ErrorNotImplemented), errors.Is(err, fs.ErrorCantMove),
		errors.Is(err, fs.ErrorCantCopy), errors.Is(err, fs.ErrorCantDirMove),
		errors.Is(err, fs.ErrorCantPurge):
		return fmt.Errorf("%w: %v", backend.ErrNotSupported, err)
	}
	return err
}

// notFile: NewObject found no file there (there may be a directory).
func notFile(err error) bool {
	return errors.Is(err, fs.ErrorObjectNotFound) || errors.Is(err, fs.ErrorIsDir) ||
		errors.Is(err, fs.ErrorNotAFile)
}

func (r *Remote) objEntry(o fs.Object) backend.Entry {
	return backend.Entry{
		Name:    backend.Base(o.Remote()),
		ID:      r.entryID(o),
		Type:    backend.File,
		Size:    o.Size(),
		ModTime: o.ModTime(context.Background()),
		Hidden:  strings.HasPrefix(backend.Base(o.Remote()), "."),
	}
}

func (r *Remote) dirEntry(ctx context.Context, d fs.Directory) backend.Entry {
	name := backend.Base(d.Remote())
	return backend.Entry{Name: name, ID: r.entryID(d), Type: backend.Dir, Size: -1, ModTime: d.ModTime(ctx),
		Hidden: strings.HasPrefix(name, ".")}
}

// kept is the listing of dir kept, when there is one young enough and ctx
// takes one.
func (r *Remote) kept(ctx context.Context, dir string) (fs.DirEntries, bool) {
	if backend.IsFresh(ctx) {
		return nil, false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	l, ok := r.lists[dir]
	if !ok || time.Since(l.at) >= listTTL {
		return nil, false
	}
	return l.es, true
}

// list lists dir, or answers with its listing kept.
func (r *Remote) list(ctx context.Context, dir string) (fs.DirEntries, error) {
	if es, ok := r.kept(ctx, dir); ok {
		return es, nil
	}
	r.mu.Lock()
	gen := r.gen
	r.mu.Unlock()
	f, rel, err := r.dirAt(ctx, dir, false)
	if err != nil {
		return nil, err
	}
	es, err := f.List(ctx, rel)
	if err != nil {
		return nil, err
	}
	r.keep(dir, gen, es)
	return es, nil
}

// keep keeps es, the whole listing of dir begun at the generation gen,
// unless a change was made meanwhile.
func (r *Remote) keep(dir string, gen uint64, es fs.DirEntries) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.gen != gen {
		return
	}
	if len(r.lists) >= maxLists {
		r.lists = map[string]listing{}
	}
	r.lists[dir] = listing{at: time.Now(), es: es}
}

// changed drops the listings that a change of the paths ps touches: those
// of the directories they are in (a file put in a remote with no
// directories of its own makes them, the last one removed takes them), and
// of them and what is in them.
func (r *Remote) changed(ps ...string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.gen++
	for _, p := range ps {
		for d := p; d != ""; {
			d = backend.Parent(d)
			delete(r.lists, d)
		}
		for d := range r.lists {
			if backend.Within(d, p) {
				delete(r.lists, d)
			}
		}
	}
}

// find is the entry named name in es (the listing of its directory), as a
// backend entry. An entry of a remote that can hold two entries of one
// name is found by its Ref too, given (by refs) in the listing es.
func (r *Remote) find(ctx context.Context, es fs.DirEntries, name string) (backend.Entry, error) {
	for _, e := range es {
		if backend.Base(e.Remote()) != name {
			continue
		}
		switch x := e.(type) {
		case fs.Object:
			return r.objEntry(x), nil
		case fs.Directory:
			return r.dirEntry(ctx, x), nil
		}
	}
	return backend.Entry{}, fmt.Errorf("%s: %w", name, iofs.ErrNotExist)
}

// errTwins: two entries of the directory have the name (a remote that
// allows it: Google Drive), which is then a path of neither (each has its
// Ref): nothing is done by it, as it would reach one of them, any.
var errTwins = errors.New("two entries have this name")

// errDirTwin: a directory of a repeated name is reached by the Fs rooted
// at it (sub), whose root rclone does not rename, move or remove.
var errDirTwin = errors.New("a directory whose name another entry has too cannot be renamed, moved or removed through rclone (rename one of them in the remote's own app)")

// dup: the remote can hold two entries of one name in a directory
// (fs.Features.DuplicateFiles: Google Drive). Its entries of a repeated
// name are given Refs, name@ID (backend.Entry.Ref), and its paths are
// read with them (at).
func (r *Remote) dup() bool { return r.f.Features().DuplicateFiles }

// entryID is the Entry.ID of e: its ID only in a remote whose
// directories can hold two entries of one name (Features DuplicateFiles),
// where the ID tells them apart and is kept through a rename or a move.
// Other remotes give none: the ID of some is a version's, another after
// each upload or rename, and the filer would take the entry for another.
func (r *Remote) entryID(e fs.DirEntry) string {
	if !r.dup() {
		return ""
	}
	return idOf(e)
}

// idOf is the ID of the entry e of the remote ("" when it has none).
func idOf(e fs.DirEntry) string {
	if x, ok := e.(fs.IDer); ok {
		return x.ID()
	}
	return ""
}

// refID is the ID of an entry as its Ref writes it: "%", "/", "@" and the
// control characters percent-encoded ("%09"), so that a Ref is one
// element of a path, on one line, read back the one way. (The ID of a
// Google Drive shortcut is two IDs joined by a TAB, "actual\tshortcut";
// the IDs of Drive have none of these otherwise.)
func refID(id string) string {
	var b strings.Builder
	for i := 0; i < len(id); i++ {
		c := id[i]
		if c == '%' || c == '/' || c == '@' || c < 0x20 || c == 0x7f {
			fmt.Fprintf(&b, "%%%02X", c)
		} else {
			b.WriteByte(c)
		}
	}
	return b.String()
}

// splitRef splits an element of a path that may be a Ref (name@ID, the ID
// as refID writes it).
func splitRef(el string) (name, id string, ok bool) {
	i := strings.LastIndexByte(el, '@')
	if i <= 0 || i == len(el)-1 {
		return "", "", false
	}
	return el[:i], el[i+1:], true
}

// errRefGone: a path whose element is a Ref (name@ID) of no entry of the
// directory now, while an entry has its name: the entry of the Ref went
// (or is another's now), and the Ref is not made as a name.
var errRefGone = errors.New("no entry has this Ref now (the entry it named was renamed, moved or deleted): read the directory again")

// refGone: el is a Ref (name@ID) of no entry of es, a name of which an
// entry of es has.
func refGone(es fs.DirEntries, el string) bool {
	name, _, ok := splitRef(el)
	return ok && byRef(es, el) == nil && count(es, name) > 0
}

// byRef is the entry of es whose Ref is el, or nil.
func byRef(es fs.DirEntries, el string) fs.DirEntry {
	name, id, ok := splitRef(el)
	if !ok {
		return nil
	}
	for _, e := range es {
		if backend.Base(e.Remote()) == name && refID(idOf(e)) == id {
			return e
		}
	}
	return nil
}

// spot is where an entry of the remote is, by a path of the backend: at
// rel in f (the remote's Fs, or one rooted at a directory of a repeated
// name, sub). In a remote that can hold two entries of one name, e is the
// entry as listed: the one whose Ref the path ends with (ref), else the
// one entry of the name; n is how many entries of the directory, as
// listed, have the name (0 in another remote). A step that changes the
// entry acts on e (by its ID), never on what the remote finds by the path
// then: another entry of the name may have come since it was listed, and
// rclone's steps by path (NewObject, a Put over a file) take the first of
// a name, whichever it is.
type spot struct {
	f   fs.Fs
	rel string
	e   fs.DirEntry
	ref bool
	n   int
}

// at is where p is. In a remote that can hold two entries of one name,
// its directory is listed (as kept, see list): a last element that is a
// Ref is that entry, else a name that two entries have is an error
// (errTwins, wrapping io/fs.ErrExist): it is a path of neither. write: p
// is to be changed: the directories on its way are checked too (dirAt),
// and a last element that is the Ref of no entry, of a name an entry
// has, is an error (errRefGone), not a name to make.
func (r *Remote) at(ctx context.Context, p string, write bool) (spot, error) {
	if !r.dup() || p == "" {
		return spot{f: r.f, rel: p}, nil
	}
	dir, el := backend.Parent(p), backend.Base(p)
	f, rel, err := r.dirAt(ctx, dir, write)
	if err != nil {
		return spot{}, err
	}
	es, err := r.list(ctx, dir)
	if errors.Is(err, fs.ErrorDirNotFound) {
		return spot{f: f, rel: backend.Join(rel, el)}, nil
	}
	if err != nil {
		return spot{}, mapErr(err)
	}
	if e := byRef(es, el); e != nil {
		return spot{f: f, rel: backend.Join(rel, backend.Base(e.Remote())), e: e, ref: true, n: 1}, nil
	}
	if write && refGone(es, el) {
		// Not made as a name beside the entry of the name.
		return spot{}, fmt.Errorf("%s: %w: %w", p, errRefGone, iofs.ErrNotExist)
	}
	s := spot{f: f, rel: backend.Join(rel, el)}
	for _, e := range es {
		if backend.Base(e.Remote()) == el {
			s.n++
			s.e = e
		}
	}
	if s.n > 1 {
		return spot{}, fmt.Errorf("%s: %w: %w", p, errTwins, iofs.ErrExist)
	}
	return s, nil
}

// target is where p is, for a step that changes the entry there (at): in
// a remote that can hold two entries of one name, when the listing kept
// has none at p (or none of its Ref), the remote is asked again (an
// entry may have come since the listing), so that the step has the entry
// it acts on.
func (r *Remote) target(ctx context.Context, p string) (spot, error) {
	s, err := r.at(ctx, p, true)
	if !r.dup() || p == "" || err == nil && s.e != nil || err != nil && !errors.Is(err, errRefGone) {
		return s, err
	}
	return r.at(backend.Fresh(ctx), p, true)
}

// errChanged: the entry listed at a path is not the one entry of its name
// there now: another of the name has come since (or it went).
var errChanged = errors.New("the entries of this name have changed since they were listed: read the directory again")

// still checks that the directory listed at p (s.e, the one entry of its
// name) is still the one entry of its name, its parent listed now: rclone
// renames, moves and removes a directory by its path, which would reach
// another of the name, come since. (Not by the Fs rooted at it, sub,
// whose root rclone does not move nor remove.)
func (r *Remote) still(ctx context.Context, p string, s spot) error {
	es, err := r.list(backend.Fresh(ctx), backend.Parent(p))
	if err != nil {
		return mapErr(err)
	}
	var now []fs.DirEntry
	for _, e := range es {
		if backend.Base(e.Remote()) == backend.Base(s.rel) {
			now = append(now, e)
		}
	}
	switch {
	case len(now) == 0:
		return fmt.Errorf("%s: %w", p, iofs.ErrNotExist)
	case len(now) > 1 || idOf(now[0]) != idOf(s.e):
		return fmt.Errorf("%s: %w: %w", p, errChanged, iofs.ErrExist)
	}
	return nil
}

// dirAt is where the directory dir is: its path in the remote's Fs, or,
// from an element that is the Ref of a directory, in the Fs rooted at
// that directory (sub). Only an element that may be a Ref (name@ID) has
// its directory listed; a name that two entries have, in the listing
// kept, is an error. strict (for a step that changes what is in dir):
// every directory on the way is listed now (not as kept: a twin of a
// directory on the way may have come since the listing kept, and rclone
// would find the path through the first of them, any), a name that two
// have there is an error, and so is a Ref of no entry there whose name
// an entry has (errRefGone): it is not made as a name.
func (r *Remote) dirAt(ctx context.Context, dir string, strict bool) (fs.Fs, string, error) {
	if !r.dup() || dir == "" {
		return r.f, dir, nil
	}
	f, rel, done := r.f, "", ""
	for _, el := range strings.Split(dir, "/") {
		var (
			e    fs.DirEntry
			es   fs.DirEntries
			have bool // es is the listing of done
		)
		if strict {
			var err error
			if es, err = r.list(backend.Fresh(ctx), done); err != nil && !errors.Is(err, fs.ErrorDirNotFound) {
				return nil, "", mapErr(err)
			}
			have = true
		}
		if _, _, ok := splitRef(el); ok {
			if !have {
				var err error
				if es, err = r.list(ctx, done); err != nil && !errors.Is(err, fs.ErrorDirNotFound) {
					return nil, "", mapErr(err)
				}
				have = true
			}
			e = byRef(es, el)
			if e == nil && strict && refGone(es, el) {
				return nil, "", fmt.Errorf("%s: %w: %w", backend.Join(done, el), errRefGone, iofs.ErrNotExist)
			}
		}
		if e == nil {
			// A name: of two, seen in the listing kept (or, strict, the
			// listing of done now); else not listed for it, which would
			// list every directory on the way.
			if !have {
				es, _ = r.kept(ctx, done)
			}
			if count(es, el) > 1 {
				return nil, "", fmt.Errorf("%s: %w: %w", backend.Join(done, el), errTwins, iofs.ErrExist)
			}
		}
		done = backend.Join(done, el)
		if e == nil {
			rel = backend.Join(rel, el)
			continue
		}
		d, ok := e.(fs.Directory)
		if !ok {
			return nil, "", fmt.Errorf("%s: not a directory: %w", done, iofs.ErrNotExist)
		}
		sub, err := r.sub(ctx, d.ID())
		if err != nil {
			return nil, "", fmt.Errorf("%s: %w", done, err)
		}
		f, rel = sub, ""
	}
	return f, rel, nil
}

// count is how many entries of es have the name.
func count(es fs.DirEntries, name string) int {
	n := 0
	for _, e := range es {
		if backend.Base(e.Remote()) == name {
			n++
		}
	}
	return n
}

// rootOption is the option of an rclone backend that roots a remote at a
// directory by its ID (Google Drive's): the way to reach what a directory
// of a repeated name holds, which its path does not tell.
const rootOption = "root_folder_id"

// sub is the Fs of the remote rooted at its directory id, by the option
// rootOption of its backend (kept). A backend without it cannot reach
// what such a directory holds (backend.ErrNotSupported).
func (r *Remote) sub(ctx context.Context, id string) (fs.Fs, error) {
	r.mu.Lock()
	f, ok := r.subs[id]
	r.mu.Unlock()
	if ok {
		return f, nil
	}
	if strings.Contains(id, "\t") {
		// A Google Drive shortcut ("actual\tshortcut"), which the option
		// does not take (Drive answers that the folder is not found).
		return nil, fmt.Errorf("what a shortcut to a folder of a repeated name holds cannot be reached in %s: %w", fs.ConfigString(r.f), backend.ErrNotSupported)
	}
	cs := fs.ConfigStringFull(r.f)
	info, _, _, _, err := fs.ParseRemote(cs)
	if err != nil || !slices.ContainsFunc(info.Options, func(o fs.Option) bool { return o.Name == rootOption }) {
		return nil, fmt.Errorf("what a directory of a repeated name holds cannot be reached in %s: %w", fs.ConfigString(r.f), backend.ErrNotSupported)
	}
	parsed, err := fspath.Parse(cs)
	if err != nil {
		return nil, err
	}
	cfg := configmap.Simple{}
	for k, v := range parsed.Config {
		cfg[k] = v
	}
	cfg[rootOption] = id
	f, err = fs.NewFs(ctx, parsed.Name+","+cfg.String()+":")
	if err != nil {
		return nil, mapErr(err)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.subs) >= maxLists {
		r.subs = map[string]fs.Fs{}
	}
	r.subs[id] = f
	return f, nil
}

// across is ctx for an operation between two Fs of the remote (one rooted
// at a directory of it, sub): one remote, so done on the server where it
// can be.
func across(ctx context.Context, a, b fs.Fs) context.Context {
	if a == b {
		return ctx
	}
	ctx, ci := fs.AddConfig(ctx)
	ci.ServerSideAcrossConfigs = true
	return ctx
}

func (r *Remote) Stat(ctx context.Context, p string) (backend.Entry, error) {
	if p == "" {
		return backend.Entry{Type: backend.Dir, Size: -1}, nil
	}
	if r.dup() {
		s, err := r.at(ctx, p, false)
		if err != nil {
			return backend.Entry{}, err
		}
		es, err := r.list(ctx, backend.Parent(p))
		if err != nil {
			return backend.Entry{}, mapErr(err)
		}
		if s.ref {
			e := r.entries(ctx, fs.DirEntries{s.e})[0]
			e.Ref, e.Fixed = backend.Base(p), e.Type == backend.Dir
			return e, nil
		}
		return r.find(ctx, es, backend.Base(p))
	}
	if es, ok := r.kept(ctx, backend.Parent(p)); ok {
		return r.find(ctx, es, backend.Base(p))
	}
	o, err := r.f.NewObject(ctx, p)
	if err == nil {
		return r.objEntry(o), nil
	}
	if !notFile(err) {
		return backend.Entry{}, mapErr(err)
	}
	// A directory: find it in its parent (whose listing is kept, for the
	// directories in it).
	es, err := r.list(ctx, backend.Parent(p))
	if err != nil {
		return backend.Entry{}, mapErr(err)
	}
	return r.find(ctx, es, backend.Base(p))
}

func (r *Remote) List(ctx context.Context, dir string) ([]backend.Entry, error) {
	es, err := r.list(ctx, dir)
	if err != nil {
		return nil, mapErr(err)
	}
	return r.entries(ctx, es), nil
}

// ListPages lists dir a part at a time, as the remote answers it (rclone's
// ListP: drive, onedrive, dropbox, s3 and others page; a remote without
// ListP, such as sftp and local, answers it at once). A listing kept is
// one part; a listing is kept once it is whole (not one stopped). In a
// remote that can hold two entries of one name, an entry of a name given
// again in a later part comes without its Ref: the whole listing is
// List's then (backend.ListPages).
func (r *Remote) ListPages(ctx context.Context, dir string, page func([]backend.Entry) error) error {
	if es, ok := r.kept(ctx, dir); ok {
		return page(r.entries(ctx, es))
	}
	r.mu.Lock()
	gen := r.gen
	r.mu.Unlock()
	f, rel, err := r.dirAt(ctx, dir, false)
	if err != nil {
		return err
	}
	var (
		mu   sync.Mutex
		all  = fs.DirEntries{}
		seen = map[string]int{}
	)
	err = listP(ctx, f, rel, func(es fs.DirEntries) error {
		mu.Lock()
		defer mu.Unlock()
		all = append(all, es...)
		return page(r.refs(ctx, es, seen))
	})
	if err != nil {
		return mapErr(err)
	}
	r.keep(dir, gen, all)
	return nil
}

// listP is listP of rclone's fs/list (v1.76): the remote's ListP, else its
// List as one part.
func listP(ctx context.Context, f fs.Fs, dir string, callback fs.ListRCallback) error {
	if doListP := f.Features().ListP; doListP != nil {
		return doListP(ctx, dir, callback)
	}
	es, err := f.List(ctx, dir)
	if err != nil {
		return err
	}
	return callback(es)
}

// entries are the entries es (a whole listing) of the backend: in a remote
// that can hold two entries of one name, those of a repeated name with
// their Refs (refs).
func (r *Remote) entries(ctx context.Context, es fs.DirEntries) []backend.Entry {
	return r.refs(ctx, es, map[string]int{})
}

// refs are the entries es of a listing, given the names seen in the parts
// of it before (counted, and counted with es): in a remote that can hold
// two entries of one name, each of a name that two have (so far) gets the
// Ref name@ID (refID), unless one of them has no ID (then none does: the filer
// leaves them out).
func (r *Remote) refs(ctx context.Context, es fs.DirEntries, seen map[string]int) []backend.Entry {
	out := make([]backend.Entry, 0, len(es))
	var ids []string
	for _, e := range es {
		switch x := e.(type) {
		case fs.Object:
			out = append(out, r.objEntry(x))
		case fs.Directory:
			out = append(out, r.dirEntry(ctx, x))
		default:
			continue
		}
		ids = append(ids, idOf(e))
	}
	if !r.dup() {
		return out
	}
	noID := map[string]bool{}
	for i, e := range out {
		seen[e.Name]++
		if ids[i] == "" {
			noID[e.Name] = true
		}
	}
	for i, e := range out {
		if seen[e.Name] > 1 && !noID[e.Name] {
			out[i].Ref = e.Name + "@" + refID(ids[i])
			// Reached as the root of the Fs rooted at it (sub), which
			// rclone does not move nor remove (errDirTwin).
			out[i].Fixed = e.Type == backend.Dir
		}
	}
	return out
}

// errNotFile is the error of a spot found by its Ref that is not a file.
func errNotFile(p string) error {
	return fmt.Errorf("%s: %w", p, fs.ErrorIsDir)
}

func (r *Remote) Open(ctx context.Context, p string) (io.ReadCloser, error) {
	s, err := r.at(ctx, p, false)
	if err != nil {
		return nil, err
	}
	o, err := r.object(ctx, s)
	if err != nil {
		if errors.Is(err, fs.ErrorIsDir) {
			err = errNotFile(p)
		}
		return nil, mapErr(err)
	}
	rc, err := o.Open(ctx)
	return rc, mapErr(err)
}

// OpenID returns metadata from the selected object itself. Never fall
// back to NewObject by name when the listed object or its ID is gone.
func (r *Remote) OpenID(ctx context.Context, p, id string) (io.ReadCloser, backend.Entry, error) {
	s, err := r.at(backend.Fresh(ctx), p, false)
	if err != nil {
		return nil, backend.Entry{}, err
	}
	o, ok := s.e.(fs.Object)
	if !ok || id == "" || r.entryID(o) != id {
		return nil, backend.Entry{}, errChanged
	}
	e := r.objEntry(o)
	if e.ID != id {
		return nil, backend.Entry{}, errChanged
	}
	rc, err := o.Open(ctx)
	return rc, e, mapErr(err)
}

// UpdateID never creates a replacement, even for :write!.
func (r *Remote) UpdateID(ctx context.Context, p, id string, rd io.Reader, h backend.PutHint) (backend.Entry, error) {
	s, err := r.target(backend.Fresh(ctx), p)
	if err != nil {
		return backend.Entry{}, err
	}
	if s.e == nil || id == "" || r.entryID(s.e) != id {
		return backend.Entry{}, errChanged
	}
	defer r.changed(p)
	return r.update(ctx, p, s, rd, h)
}

// fileFree fails with fs.ErrExist when there is an entry at p (at s): one
// in the listing kept, or a file the remote has now (one call). The filer
// has made sure that p is free before (Stat); this is so that rclone,
// which writes over a file, never does.
func (r *Remote) fileFree(ctx context.Context, p string, s spot) error {
	if s.e != nil || s.n > 0 {
		return fmt.Errorf("%s: %w", p, iofs.ErrExist)
	}
	if es, ok := r.kept(ctx, backend.Parent(p)); ok {
		if _, err := r.find(ctx, es, backend.Base(s.rel)); err == nil {
			return fmt.Errorf("%s: %w", p, iofs.ErrExist)
		}
	}
	_, err := s.f.NewObject(ctx, s.rel)
	switch {
	case err == nil, errors.Is(err, fs.ErrorIsDir), errors.Is(err, fs.ErrorNotAFile):
		return fmt.Errorf("%s: %w", p, iofs.ErrExist)
	case errors.Is(err, fs.ErrorObjectNotFound):
		return nil
	}
	return mapErr(err)
}

// dirFree fails with fs.ErrExist when there is an entry at p (at s), the
// parent of p listed now: a directory moved or copied there would be
// merged with one there.
func (r *Remote) dirFree(ctx context.Context, p string, s spot) error {
	if s.e != nil {
		return fmt.Errorf("%s: %w", p, iofs.ErrExist)
	}
	es, err := r.list(backend.Fresh(ctx), backend.Parent(p))
	if err != nil && !errors.Is(err, fs.ErrorDirNotFound) {
		return mapErr(err)
	}
	if count(es, backend.Base(s.rel)) > 0 {
		return fmt.Errorf("%s: %w", p, iofs.ErrExist)
	}
	return nil
}

func (r *Remote) Put(ctx context.Context, p string, rd io.Reader, h backend.PutHint) (backend.Entry, error) {
	var (
		s   spot
		err error
	)
	if h.Overwrite {
		s, err = r.target(ctx, p)
	} else {
		s, err = r.at(ctx, p, true)
	}
	if err != nil {
		return backend.Entry{}, err
	}
	if !h.Overwrite {
		if err := r.fileFree(ctx, p, s); err != nil {
			return backend.Entry{}, err
		}
	}
	defer r.changed(p)
	if s.e != nil {
		// The file listed there (by its Ref, or the one of its name):
		// written over, itself, not the first of its name that the
		// remote has now.
		return r.update(ctx, p, s, rd, h)
	}
	var o fs.Object
	if h.Size >= 0 {
		o, err = operations.RcatSize(ctx, s.f, s.rel, io.NopCloser(rd), h.Size, h.ModTime, nil)
	} else {
		o, err = operations.Rcat(ctx, s.f, s.rel, io.NopCloser(rd), h.ModTime, nil)
	}
	if err != nil {
		return backend.Entry{}, mapErr(err)
	}
	return r.objEntry(o), nil
}

func (r *Remote) update(ctx context.Context, p string, s spot, rd io.Reader, h backend.PutHint) (backend.Entry, error) {
	o, ok := s.e.(fs.Object)
	if !ok {
		return backend.Entry{}, mapErr(errNotFile(p))
	}
	mod := h.ModTime
	if mod.IsZero() {
		mod = time.Now()
	}
	info := object.NewStaticObjectInfo(o.Remote(), mod, h.Size, true, nil, o.Fs())
	if err := o.Update(ctx, rd, info); err != nil {
		return backend.Entry{}, mapErr(err)
	}
	e := r.objEntry(o)
	if s.ref {
		e.Ref = backend.Base(p)
	}
	return e, nil
}

// Mkdir makes dir, which does not exist (backend.Writer: the filer and a
// mount look first; rclone makes nothing over an entry there, but in a
// remote that can hold two entries of one name, where it is asked here).
func (r *Remote) Mkdir(ctx context.Context, dir string) error {
	s, err := r.at(ctx, dir, true)
	if err != nil {
		return err
	}
	if s.e != nil || s.n > 0 {
		return fmt.Errorf("%s: %w", dir, iofs.ErrExist)
	}
	defer r.changed(dir)
	return mapErr(operations.Mkdir(ctx, s.f, s.rel))
}

func (r *Remote) Remove(ctx context.Context, p string) error {
	s, err := r.target(ctx, p)
	if err != nil {
		return err
	}
	defer r.changed(p)
	switch x := s.e.(type) {
	case fs.Object:
		// The file listed (by its Ref, or the one of its name), itself.
		return mapErr(operations.DeleteFile(ctx, x))
	case fs.Directory:
		if s.ref {
			return fmt.Errorf("%s: %w", p, errDirTwin)
		}
		if err := r.still(ctx, p, s); err != nil {
			return err
		}
		return mapErr(operations.Rmdir(ctx, s.f, s.rel))
	}
	if r.dup() {
		return fmt.Errorf("%s: %w", p, iofs.ErrNotExist)
	}
	o, err := s.f.NewObject(ctx, s.rel)
	if err == nil {
		return mapErr(operations.DeleteFile(ctx, o))
	}
	if !notFile(err) {
		return mapErr(err)
	}
	return mapErr(operations.Rmdir(ctx, s.f, s.rel))
}

// Move moves src to dst. A file of a repeated name is moved by its Ref,
// itself; a directory of one is not (errDirTwin, which the filer does
// not take for a copy and a remove: they would fail at the remove).
func (r *Remote) Move(ctx context.Context, src, dst string) error {
	s, err := r.target(ctx, src)
	if err != nil {
		return err
	}
	d, err := r.at(ctx, dst, true)
	if err != nil {
		return err
	}
	if _, ok := s.e.(fs.Directory); ok && s.ref {
		return fmt.Errorf("%s: %w", src, errDirTwin)
	}
	defer r.changed(src, dst)
	o, err := r.object(ctx, s)
	if err != nil && !notFile(err) {
		return mapErr(err)
	}
	if err != nil {
		// A directory (or nothing, which DirMove says).
		if err := r.dirFree(ctx, dst, d); err != nil {
			return err
		}
		if s.e != nil {
			if err := r.still(ctx, src, s); err != nil {
				return err
			}
		}
		if s.f == d.f {
			return mapErr(operations.DirMove(ctx, s.f, s.rel, d.rel))
		}
		if do := d.f.Features().DirMove; do != nil {
			return mapErr(do(ctx, s.f, s.rel, d.rel))
		}
		return fmt.Errorf("%s: %w", src, backend.ErrNotSupported)
	}
	if err := r.fileFree(ctx, dst, d); err != nil {
		return err
	}
	_, err = operations.Move(across(ctx, s.f, d.f), d.f, nil, d.rel, o)
	return mapErr(err)
}

// object is the file at s: the one listed (by its Ref, or the one of its
// name), else, where none is listed, the one the remote has at its path
// now.
func (r *Remote) object(ctx context.Context, s spot) (fs.Object, error) {
	if s.e != nil {
		if o, ok := s.e.(fs.Object); ok {
			return o, nil
		}
		return nil, fs.ErrorIsDir
	}
	return s.f.NewObject(ctx, s.rel)
}

// Copy copies a file on the server when the remote can (else rclone
// streams it), and a directory as rclone copy does: its files at once, as
// many as --transfers (the rclone config of the context) says, each on
// the server when the remote can.
func (r *Remote) Copy(ctx context.Context, src, dst string) error {
	s, err := r.at(ctx, src, false)
	if err != nil {
		return err
	}
	d, err := r.at(ctx, dst, true)
	if err != nil {
		return err
	}
	defer r.changed(dst)
	o, err := r.object(ctx, s)
	if err != nil && !notFile(err) {
		return mapErr(err)
	}
	if err != nil {
		if err := r.dirFree(ctx, dst, d); err != nil {
			return err
		}
		sf, srel := s.f, s.rel
		if x, ok := s.e.(fs.Directory); ok && s.ref {
			// A directory of a repeated name: what it holds, from it.
			if sf, err = r.sub(ctx, x.ID()); err != nil {
				return fmt.Errorf("%s: %w", src, err)
			}
			srel = ""
		} else if ok {
			// By its path: still the one of its name.
			if err := r.still(ctx, src, s); err != nil {
				return err
			}
		}
		return r.copyDir(ctx, sf, srel, d.f, d.rel)
	}
	if err := r.fileFree(ctx, dst, d); err != nil {
		return err
	}
	_, err = operations.Copy(across(ctx, s.f, d.f), d.f, nil, d.rel, o)
	return mapErr(err)
}

// copyDir copies the directory src of sf to dst of df. One that holds two
// entries of one name, at any depth, is refused (backend.ErrNotSupported):
// rclone writes a copy over a file of its name, so the copy would keep one
// of them.
func (r *Remote) copyDir(ctx context.Context, sf fs.Fs, src string, df fs.Fs, dst string) error {
	var (
		dirs []string
		objs []fs.Object
	)
	seen := map[string]bool{}
	twice := ""
	err := walk.ListR(ctx, sf, src, true, -1, walk.ListAll, func(es fs.DirEntries) error {
		for _, e := range es {
			// (Only where names can repeat: in a bucket a key and a
			// prefix of one name, a file and a directory, copy as both.)
			if sf.Features().DuplicateFiles && seen[e.Remote()] && twice == "" {
				twice = e.Remote()
			}
			seen[e.Remote()] = true
			switch x := e.(type) {
			case fs.Object:
				objs = append(objs, x)
			case fs.Directory:
				dirs = append(dirs, x.Remote())
			}
		}
		return nil
	})
	if err != nil {
		return mapErr(err)
	}
	if twice != "" {
		return fmt.Errorf("%s: two entries have this name, which a copy would make one: %w", twice, backend.ErrNotSupported)
	}
	rel := func(p string) string { return backend.Join(dst, strings.TrimPrefix(p[len(src):], "/")) }
	if err := operations.Mkdir(ctx, df, dst); err != nil {
		return mapErr(err)
	}
	// The directories, parents first; a remote with no empty directories
	// makes them with the files.
	if df.Features().CanHaveEmptyDirectories {
		sort.Strings(dirs)
		for _, d := range dirs {
			if err := operations.Mkdir(ctx, df, rel(d)); err != nil {
				return mapErr(err)
			}
		}
	}
	g, gctx := errgroup.WithContext(across(ctx, sf, df))
	g.SetLimit(max(1, fs.GetConfig(ctx).Transfers))
	for _, o := range objs {
		g.Go(func() error {
			_, err := operations.Copy(gctx, df, nil, rel(o.Remote()), o)
			return err
		})
	}
	return mapErr(g.Wait())
}

func (r *Remote) RemoveAll(ctx context.Context, dir string) error {
	if dir == "" {
		return fmt.Errorf("refusing to purge the root of %s", fs.ConfigString(r.f))
	}
	s, err := r.target(ctx, dir)
	if err != nil {
		return err
	}
	if s.ref || s.rel == "" {
		// Not by the root of the Fs rooted at it, which rclone leaves.
		return fmt.Errorf("%s: %w", dir, errDirTwin)
	}
	if r.dup() {
		if s.e == nil {
			return fmt.Errorf("%s: %w", dir, iofs.ErrNotExist)
		}
		if err := r.still(ctx, dir, s); err != nil {
			return err
		}
	}
	defer r.changed(dir)
	return mapErr(operations.Purge(ctx, s.f, s.rel))
}

var (
	_ backend.Pager  = (*Remote)(nil)
	_ backend.Mover  = (*Remote)(nil)
	_ backend.Copier = (*Remote)(nil)
	_ backend.Purger = (*Remote)(nil)
)
