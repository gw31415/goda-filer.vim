# Writing goda-filer plugins

English | [日本語](DEVELOPERS.ja.md)

This document is for people who write Go plugins for goda-filer.vim. It describes the Go API and how the filer uses plugins.

> [!WARNING]
> **The API is not settled yet and changes without notice.** goda-filer.vim has no release tags and no compatibility promise. A single commit to `main` can rename or remove types and methods, change signatures or meanings, or add required methods. There is no transition period and no announcement beforehand. If your plugin stops building or behaves differently, check this document and the commit history.

## Contents

- [How it fits together](#how-it-fits-together)
- [Your first backend](#your-first-backend)
- [Distributing a plugin](#distributing-a-plugin)
- [Reference](#reference)
  - [Specs and Root](#specs-and-root)
  - [Backend (the 4 required methods)](#backend-the-4-required-methods)
  - [Optional capabilities and As](#optional-capabilities-and-as)
  - [Writing](#writing)
  - [Marks](#marks)
  - [Labels and Editor](#labels-and-editor)
  - [Completion and hover](#completion-and-hover)
  - [Linking to other roots](#linking-to-other-roots)
  - [Listing in parts](#listing-in-parts)
  - [Trashes and markers](#trashes-and-markers)
  - [The configuration module](#the-configuration-module)
  - [Helper functions](#helper-functions)
- [Testing](#testing)
- [Examples](#examples)
- [About API changes](#about-api-changes)

## How it fits together

goda-filer has a Lua side (display and editing) and a Go side (reading and writing, planning and applying saves). The Go side is a binary that [goda.vim](https://github.com/Shougo/goda.vim) builds, and the Go module it is built from is called the **configuration module** (`:help goda-filer-config`). The default configuration module is [config/main.go](config/main.go) in this repository.

Go plugins do not register themselves. They only provide functions that make values, and the `main.go` of the configuration module lists those values in `godafiler.Options`. There are 3 roles.

| Role    | `Options` field | Type                        | How the filer uses it                                                                               | Built-in examples                         |
| ------- | --------------- | --------------------------- | --------------------------------------------------------------------------------------------------- | ----------------------------------------- |
| Backend | `Backends`      | `map[string]backend.Opener` | Chosen by the domain of a spec                                                                      | local, rclonefs, gitstatus, gitlog, mount |
| Trash   | `Trashes`       | `[]plugins.Trash`           | Asked in order; the first that accepts gets the item. If none accepts, the item is deleted for good | trash                                     |
| Marker  | `Markers`       | `[]plugins.Marker`          | All are asked. If two mark the same entry, the earlier one wins                                     | git                                       |

The filer itself has none of these. Local files are one of the built-in plugins too, written with the same API as outside plugins.

Editor-side looks such as icons come from Lua plugins, which work differently (`:help goda-filer-plugins`).

## Your first backend

Let's make a backend that shows the inside of a zip file, read-only. Its spec is `zip:/path/to/a.zip:dir`.

### 1. Create a module

```sh
mkdir zipfiler && cd zipfiler
go mod init example.com/zipfiler
go get github.com/gw31415/goda-filer.vim@latest
```

### 2. Write the backend

A backend needs only the 4 reading methods (`Info`, `Stat`, `List`, `Open`). The `zip.Reader` of `archive/zip` is an `io/fs.FS`, so it can be passed on almost as it is.

```go
// Package zipfiler is a goda-filer backend that shows the inside of a zip file, read-only.
package zipfiler

import (
	"archive/zip"
	"context"
	"fmt"
	"io"
	"io/fs"
	"strings"
	"sync"

	"github.com/gw31415/goda-filer.vim/backend"
)

var (
	mu     sync.Mutex
	opened = map[string]*zipFS{} // one per zip file path
)

// Opener opens "zip:/path/to/a.zip:dir".
func Opener() backend.Opener {
	return backend.OpenerFunc(func(ctx context.Context, path string) (backend.Root, error) {
		file, dir, _ := strings.Cut(path, ".zip:")
		file = strings.TrimSuffix(file, ".zip") + ".zip"
		mu.Lock()
		defer mu.Unlock()
		z, ok := opened[file]
		if !ok {
			r, err := zip.OpenReader(file)
			if err != nil {
				return backend.Root{}, err
			}
			z = &zipFS{r: r, name: file}
			opened[file] = z
		}
		return backend.Root{B: z, Key: file + ":", Dir: backend.Clean(dir)}, nil
	})
}

type zipFS struct {
	r    *zip.ReadCloser
	name string
}

var _ backend.Backend = (*zipFS)(nil)

func (z *zipFS) Info() backend.Info {
	return backend.Info{Name: "zip " + z.name}
}

// fsPath turns a backend path (root "") into an io/fs path (root ".").
func fsPath(p string) string {
	if p == "" {
		return "."
	}
	return p
}

func entryOf(fi fs.FileInfo) backend.Entry {
	e := backend.Entry{Name: fi.Name(), Type: backend.File, Size: fi.Size(), ModTime: fi.ModTime(), Mode: fi.Mode()}
	if fi.IsDir() {
		e.Type, e.Size = backend.Dir, -1
	}
	return e
}

func (z *zipFS) Stat(ctx context.Context, p string) (backend.Entry, error) {
	fi, err := fs.Stat(z.r, fsPath(p))
	if err != nil {
		return backend.Entry{}, err
	}
	e := entryOf(fi)
	e.Name = backend.Base(p)
	return e, nil
}

func (z *zipFS) List(ctx context.Context, dir string) ([]backend.Entry, error) {
	des, err := fs.ReadDir(z.r, fsPath(dir))
	if err != nil {
		return nil, err
	}
	es := make([]backend.Entry, 0, len(des))
	for _, de := range des {
		fi, err := de.Info()
		if err != nil {
			return nil, fmt.Errorf("%s: %w", de.Name(), err)
		}
		es = append(es, entryOf(fi))
	}
	return es, nil
}

func (z *zipFS) Open(ctx context.Context, p string) (io.ReadCloser, error) {
	return z.r.Open(fsPath(p))
}
```

- `Key` is the part of the spec that this backend holds as its root. Here it is the zip file's path followed by `:`, and `Key` joined with `Dir` (`/tmp/a.zip:docs`) is exactly the string written after `zip:`.
- The filer calls `OpenRoot` every time it opens a spec, so the example returns the same backend for the same zip file. To keep it short, it never closes the zip files it opens.
- It has neither a `Writer` nor an `Editor`, so the backend is read-only. Its buffers cannot be changed (`nomodifiable`).

### 3. Add it to the configuration module

Copy `config/` to `stdpath('config')/goda-filer` as `:help goda-filer-config` says, and add the backend to `Backends` in `main.go`.

```go
import "example.com/zipfiler"

opts := godafiler.Options{
	Backends: map[string]backend.Opener{
		"local": local.Opener(),
		"zip":   zipfiler.Opener(), // zip:/path/to/a.zip:dir
	},
	Trashes: []plugins.Trash{trash.New()},
}
```

For a module that is not published yet, write `require` and `replace` in the configuration module's `go.mod` by hand.

```text
require example.com/zipfiler v0.0.0
replace example.com/zipfiler => /path/to/zipfiler
```

Build with `:call goda_filer#build()` and open it with `:edit goda-filer:///zip:/tmp/a.zip:`.

## Distributing a plugin

A Go plugin is an ordinary Go module. There are 2 ways to publish one.

- **As a Go module**: users add an import and one line to `main.go` and run `:call goda_filer#build()`. `go mod tidy` runs before the build, so the `require` in `go.mod` is added too.
- **As a Vim plugin as well**: put `go.mod` at the top of the repository and have users install it with their plugin manager. goda.vim builds the modules required by the configuration module's `go.mod` that are installed as plugins together in a `go.work` (`:help g:goda#workspace`). So updating the plugin builds the new code without raising the version in `go.mod`. Lazily loaded plugins are not found, and gopls and `go build` run by hand inside the configuration module use the versions in `go.mod`. The same repository can hold Vim help (`doc/`) and Lua plugins. The external plugin [goda-filer-ghq](https://github.com/gw31415/goda-filer-ghq) is published this way.

Either way, the user chooses the domain name (with `"gd": rclonefs.Opener()`, specs are `gd:...`). A domain name starts with a lowercase letter and uses only lowercase letters, digits, `-` and `_`. If any name breaks this rule, opening any spec gives an error.

## Reference

The API has 3 packages.

| Package                                       | Contents                                                                    |
| --------------------------------------------- | --------------------------------------------------------------------------- |
| `github.com/gw31415/goda-filer.vim/backend`   | The backend API: required methods and optional capabilities                 |
| `github.com/gw31415/goda-filer.vim/plugins`   | The trash and marker API                                                    |
| `github.com/gw31415/goda-filer.vim/godafiler` | The types and functions the configuration module uses (`Options`, `Plugin`) |

Packages under `internal/` cannot be imported. For all of them, the latest definitions are in the code and its doc comments.

### Specs and Root

A place is written as a spec `{domain}:{key}{path}` (`:help goda-filer-spec`). The filer splits the spec at its first `:` and passes the rest to `OpenRoot(ctx, path)` of the domain's `backend.Opener`.

```go
type Opener interface {
	OpenRoot(ctx context.Context, path string) (Root, error)
}

type Root struct {
	B   Backend
	Key string
	Dir string
}
```

- `B` is the opened backend, and `Dir` is the path in `B` that the spec points to. Besides a directory shown by a buffer, it can be a file or a path that does not exist yet (a file about to be written).
- `Key` is the part of the spec before `Dir` (`/` for local, `gdrive:` for rclone). The buffer is named `domain:` + `Key` + `Dir`.
- The spec of an entry is also made as `domain:` + `Key` + path, and is passed to `OpenRoot` again when it is opened. Passing `Key` joined with a path `p` to `OpenRoot` must give back the same `Key` and `p`.
- `OpenRoot` is called not only to open buffers but also to read and write files and to open nested roots. Return quickly, and return the same backend for the same `Key` (local shares one). Each time it opens a spec, the filer replaces the backend of that `Key` with the one returned.
- Roots with the same domain and `Key` are treated as sharing one backend. The same file seen from two such roots is one entry, and moving its line between them is a move (between different `Key`s it is a copy and a delete).
- Return an error from `OpenRoot` only when the root itself cannot be opened. A `Dir` that does not exist is not an error: a missing path is treated as a new file, and writing to it creates it with `Put`. When a spec is opened as a buffer and `Dir` is not a directory, the filer gives the error.
- When one function is enough, use `backend.OpenerFunc`.

### Backend (the 4 required methods)

```go
type Backend interface {
	Info() Info
	Stat(ctx context.Context, p string) (Entry, error)
	List(ctx context.Context, dir string) ([]Entry, error)
	Open(ctx context.Context, p string) (io.ReadCloser, error)
}
```

| Method           | What it does                                                                                                                               |
| ---------------- | ------------------------------------------------------------------------------------------------------------------------------------------ |
| `Info()`         | The properties of the backend (table below)                                                                                                |
| `Stat(ctx, p)`   | The entry of `p`. `""` (the root) is a `Dir`                                                                                               |
| `List(ctx, dir)` | The entries of directory `dir`, in any order (unless `Info.Ordered`). Entries whose names are not UTF-8 or contain a newline are not shown |
| `Open(ctx, p)`   | Reads file `p`                                                                                                                             |

**Paths** are relative to the root, separated by `/`, with no leading `/`. The root is `""`. Build them with `backend.Join`, `Clean`, `Parent` and `Base`.

**Errors**: in the common cases, wrap `fs.ErrNotExist`, `fs.ErrExist` or `fs.ErrPermission` from `io/fs`. There are also `backend.ErrReadOnly` (cannot be changed), `backend.ErrNotSupported` (this operation is not possible) and `backend.ErrNotEmpty` (`Remove` of a non-empty directory). When `Move`, `Copy` or `RemoveAll` returns `ErrNotSupported`, the filer goes on the same way as when the capability is missing.

**ctx** ends when the user cancels, among other things. In slow work, check whether ctx has ended and return early if it has (but `plugins.Late` markers are called with a separate ctx with a 30-second timeout, and `Guide.Describe` with a ctx that never ends). If the ctx of a listing's `List` or `ListPages` was made with `backend.Fresh` (the user asked to read again), return the current contents, not a remembered listing (`backend.IsFresh(ctx)`). `Stat` and `Open` never get this flag.

**Concurrency**: the filer calls methods from several goroutines at once (listings in the background, directory copies 4 at a time). Write backends to cope with that.

The fields of `Info` are:

| Field      | Meaning                                                                                                                                                                                      |
| ---------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `Name`     | A name to show the user (`"local"`, `"rclone drive:"`)                                                                                                                                       |
| `ReadOnly` | Cannot be changed right now, even with a `Writer`                                                                                                                                            |
| `Cheap`    | Changes are fast and stay on this machine (local files, for example). Affects `simple` in save plans and is used by the user's `g:goda_filer_confirm` to decide whether to skip confirmation |
| `Labeled`  | Lines show a label (`Entry.Label`), not the name ([Labels and Editor](#labels-and-editor))                                                                                                   |
| `Ordered`  | Keep the order of `List`. Otherwise the filer sorts (directories first, then by name; `backend.Sort`)                                                                                        |

The fields of `Entry` are:

| Field               | Meaning                                                                                               |
| ------------------- | ----------------------------------------------------------------------------------------------------- |
| `Name`              | The name                                                                                              |
| `Type`              | `backend.File`, `Dir`, `Symlink` or `Other`                                                           |
| `Size`              | Bytes, or `-1` if unknown                                                                             |
| `ModTime`, `Mode`   | Modification time and mode (zero if none)                                                             |
| `Target`, `LinkDir` | The target of a symbolic link, and whether it is a directory (shown as a directory)                   |
| `Label`             | The text shown on the line in an `Info.Labeled` backend. May span several lines                       |
| `ReadOnly`          | A file that cannot be written, or a directory whose contents cannot be changed, in a writable backend |
| `Hidden`            | An entry not shown until the user asks (`g:goda_filer_show_hidden`). The backend decides what to hide |

### Optional capabilities and As

Beyond the 4 methods of `Backend`, everything is an optional capability (an interface). The filer looks for capabilities with `backend.As[T](b)`, not with type assertions (only `backend.LocalOpener` and `plugins.LateMarker` are checked with type assertions on the opener and the marker themselves; those are not found through wrappers).

```go
w, ok := backend.As[backend.Mover](b)
```

`As` looks for a capability that `b` lacks in the backends that `b` wraps (`Unwrap()` of `backend.Wrapper`), in order. So:

- A wrapper that changes neither paths nor entries (logging, counting) only writes `Unwrap`, and the wrapped backend's capabilities are used as they are.
- A wrapper that changes paths or entries (showing only a subdirectory, filtering listings) implements the capabilities it keeps itself and hides the rest with `Hides(c reflect.Type)` of `backend.Hider`.
- `backend.ReadOnly(b)` makes a writable backend read-only (it hides the changing capabilities, `backend.Changing`, and keeps the rest).

Use `As` when you take out a capability yourself, too. The filer has no special handling for any format and treats every backend through these capabilities alone.

| Capability       | Methods                  | What it does                                                             |
| ---------------- | ------------------------ | ------------------------------------------------------------------------ |
| `Writer`         | `Put`, `Mkdir`, `Remove` | Writes. With neither `Writer` nor `Editor`, the backend is read-only     |
| `Mover`          | `Move`                   | Moves within the backend                                                 |
| `Copier`         | `Copy`                   | Copies within the backend                                                |
| `Purger`         | `RemoveAll`              | Deletes a directory with its contents                                    |
| `Linker`         | `Readlink`               | Reads a symbolic link                                                    |
| `Symlinker`      | `Symlink`                | Creates a symbolic link                                                  |
| `Localizer`      | `LocalPath`              | The local path of an entry                                               |
| `MultiLocalizer` | `LocalPaths`             | Which of several stacked local directories hold an entry                 |
| `Editor`         | `Check`, `Apply`         | The backend saves the buffer itself                                      |
| `SelfMarker`     | `Marks`                  | Marks for its own entries                                                |
| `Guide`          | `Choices`, `Describe`    | The labels that can be set and their descriptions (completion and hover) |
| `Completer`      | `Complete`               | Completion for new lines                                                 |
| `Neighbor`       | `Enter`, `Parent`        | Moving from an entry or a root to another root                           |
| `Nester`         | `Nest`                   | A directory holds the root of another backend in place                   |
| `LocalNester`    | `NestLocal`              | A directory holds a local directory in place                             |
| `Pager`          | `ListPages`              | Returns a listing part by part as it arrives                             |

### Writing

```go
type Writer interface {
	Put(ctx context.Context, p string, r io.Reader, h PutHint) (Entry, error)
	Mkdir(ctx context.Context, dir string) error
	Remove(ctx context.Context, p string) error
}
```

- `Put` writes file `p` from `r`. The parent directory exists. If `h.Overwrite` is false and `p` exists, return `fs.ErrExist`. `PutHint` also carries the size (`-1` if unknown), modification time and mode.
- `Mkdir` creates a directory. The parent exists and `dir` does not.
- `Remove` deletes a file or an empty directory. A non-empty one gives `backend.ErrNotEmpty`.
- `backend.Writable(b)` reports whether the backend can be written line by line (it has a `Writer` and is not `Info.ReadOnly`). The filer treats a backend as savable when it has a `Writer` or an `Editor` and is not `Info.ReadOnly`, so an `Editor`-only backend saves even though `Writable` is false.

A `Writer` is enough to save. The other capabilities let the filer do what a `Writer` alone cannot do well.

- `Mover`, `Copier`: `dst` does not exist and its parent does. They are used only between roots with the same `Key`. Without them the filer uses the `Writer` instead (a move is a copy and a delete, a copy is `Open` and `Put`). Directories holding nested roots are not passed to `Copy`; they are copied entry by entry. If a directory has two entries with the same name (possible on Google Drive) and a copy cannot keep both, refuse with `ErrNotSupported`.
- `Purger`: without it the filer deletes entries one by one.
- `Localizer`: if there is a local path, a file opened from the filer becomes an ordinary buffer of that path. Without it the file is read into a buffer of the filer's own. Trashes and markers also use it to handle local files (`plugins.LocalPath`).
- `MultiLocalizer`: for a backend that stacks several local directories, it returns every path where `p` exists. Deleting `p` from all of them is the backend's job; the filer uses this to know which directories a save touches. If it is empty, `LocalPath` is used.
- `Symlinker` is used only in backends with a `Writer`.

### Marks

A mark (`backend.Mark`) is a decoration added to an entry's line.

| Field                   | Meaning                                                                              |
| ----------------------- | ------------------------------------------------------------------------------------ |
| `Text`, `Group`         | Text shown after the line and its highlight group (Git status)                       |
| `Prefix`, `PrefixGroup` | Shown before the text of the line (a commit date)                                    |
| `Spans`                 | Highlights for byte ranges `[Col, End)` of the line's text                           |
| `NameGroup`             | In a `Labeled` buffer, the color of the name shown after the line                    |
| `Kind`                  | The kind of the entry (`"commit"`, for example). Lua icon plugins get it as `e.kind` |

A backend can mark its own entries with `SelfMarker`. Return quickly. An error does not stop the listing, but marks returned together with an error are still used, so return nil with an error. These marks come before the marks of markers ([Trashes and markers](#trashes-and-markers)).

Highlight groups used by marks are defined as default links in `highlights` of a Lua plugin (`:help goda-filer-plugins`; the built-in example is [lua/goda_filer/plugins/git.lua](lua/goda_filer/plugins/git.lua)).

### Labels and Editor

In an ordinary backend, a line's text is the entry's name, and editing it renames the entry. On save, the filer turns the lines into `Put`, `Mkdir`, `Move` and `Remove`.

In an `Info.Labeled` backend, lines show a label (`Entry.Label`: a 2-letter status, a commit message), not the name, and the name is shown after the line. A label may span several lines; the line shows the first. Such buffers can be saved only if the backend is an `Editor`.

An `Editor` takes the whole buffer and saves it itself, instead of line-by-line operations. Backends that are not `Labeled` can use it too.

```go
type Editor interface {
	Check(ctx context.Context, e Edit, quick bool) ([]Change, []Problem)
	Apply(ctx context.Context, e Edit) error
}
```

- `Check` returns what saving would do (`Change`) and the reasons to stop the save or warnings (`Problem`). It changes nothing. When `quick` is true, it is a call during editing (made on every change), and slow checks may be skipped.
- `Apply` saves. It is called only when a `Check` with `quick` false returned at least one `Change` and no problem that stops the save. With no `Change`, there is taken to be nothing to save, and no warning is shown.

The fields of `Edit` are:

| Field   | Meaning                                                     |
| ------- | ----------------------------------------------------------- |
| `Root`  | The directory the buffer shows                              |
| `Items` | The lines (`Item`), in buffer order                         |
| `Gone`  | Entries that were in the buffer but are on no line any more |
| `Trash` | The user's configured trash (`EditTrash`), or nil           |

The fields of `Item` are:

| Field          | Meaning                                                                                                                                                                          |
| -------------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `Path`         | The entry's path when it was read. `""` for a new line                                                                                                                           |
| `At`           | Where it is now: the `At` of its parent line (the line it is indented under), or `Root`, joined with its name. The name is the entry's name; for a new line it is the typed text |
| `Parent`       | The index in `Items` of its immediate parent line, or `-1`                                                                                                                       |
| `Dir`          | Whether it is a directory                                                                                                                                                        |
| `Label`, `Old` | The whole label, and the label when it was read (`""` for a new line)                                                                                                            |

A `Change` has `Item` (`-1` if none), a description `What`, and whether it can be undone, `Undoable`. If any change cannot be undone, the filer always asks for confirmation. A `Problem` has `Item` (`-1` for the whole buffer), `Msg` and `Warning`. A warning does not stop the save, but the filer always asks for confirmation when there is one.

The backend decides what moving, adding or deleting a line means. The filer does not look inside labels. Examples are gitstatus (stage, discard) and gitlog (reorder, reword, fixup) ([plugins/gitstatus](plugins/gitstatus), [plugins/gitlog](plugins/gitlog)).

### Completion and hover

The built-in language server asks backends for completion and hover. The filer itself does not look at the answers.

- `Guide`: `Choices(ctx, p)` gives the labels that can be set on entry `p` and what setting each one does (`Choice`). `Describe(ctx, p, text)` describes entry `p` whose current text is `text` (Markdown).
- `Completer`: `Complete(ctx, dir, text)` completes a new line, returning candidates that replace the whole text of the line. `dir` is the directory the line goes into, and `text` is the text up to the cursor. Setting `more` to true makes the editor ask again (LSP `isIncomplete`), so a slow query can return what it has first. ctx ends when the editor stops asking.

A `Choice` has `Label`, `Action` (what setting it does), `Meaning` (a Markdown description) and `Filter` (the text matched against the input; `Label` if empty).

### Linking to other roots

There are 2 ways to link an entry to the root of another backend.

- **Nesting** (`Nester`, `LocalNester`): the entry is a directory whose contents are another root. Expanding it shows the entries of that root in the same buffer, under the entry, and they can be edited and saved like other lines. If the nested root is `Labeled` or an `Editor`, though, its lines are only shown and cannot be edited, and nested lines are not part of an `Editor`'s `Edit`. Mounts and what they mount, and ghq repositories and their clones, work this way.
  - `Nester.Nest(p)` returns the spec of the root that `p` holds. Return it in the one canonical form that `:help goda_filer.resolve()` returns, because the filer uses that spec to find buffers already showing the root.
  - `LocalNester.NestLocal(p)` returns only the absolute path of a local directory. The filer opens it with the `backend.LocalOpener` among the configured `Backends` (`local.Opener()`, whatever name it is registered under), so the plugin does not need to know the domain of local files. If there is no such opener, or there are two or more, the entry holds a root that cannot be opened, and its line says so.
  - A backend has only one of the two (if it has both, only `Nester` is used). The backend is never asked about nested contents (not for listings, not for copies).
- **Moving** (`Neighbor`): `Enter(p)` is the spec to open instead when entering entry `p`. With `<CR>` (`<Plug>(goda-filer-open)`), the buffer switches to that root. `Parent()` is the spec of the root's parent and the name of the entry there. `<Plug>(goda-filer-parent)` goes there and puts the cursor on that entry. The filer asks for `Parent()` only when the buffer shows the backend's root (`""`); otherwise it goes to the parent of the path.

Use nesting for contents the entry holds, and moving for another view of the entry. A gitlog commit holds its changes in the log, and `Enter` moves to its whole tree.

### Listing in parts

A backend with a `Pager` can return a large directory part by part as it arrives. The filer shows each part as it comes, but only for the first directory listed (the one opened or expanded).

```go
type Pager interface {
	ListPages(ctx context.Context, dir string, page func([]Entry) error) error
}
```

- Each part is a piece of one listing, and each entry is in exactly one part.
- If `page` returns an error, stop listing and return that error.
- Listings of other directories, copies, deletes, save plans and mounts use `List`, so `List` must still return the whole listing.
- With `Info.Ordered`, return the parts in display order too.

### Trashes and markers

These are the 2 interfaces of the `plugins` package.

```go
type Trash interface {
	Takes(b backend.Backend, p string) bool
	Trash(ctx context.Context, b backend.Backend, p string) error
}

type Marker interface {
	Marks(ctx context.Context, b backend.Backend, dir string, names []string) (map[string]backend.Mark, error)
}
```

- `Trash.Takes` is asked while the save plan is made, and answers whether `p` can go to the trash. It changes nothing. `Trash` actually puts it there. If no trash accepts, the delete is permanent.
- `Marker.Marks` returns the marks of entries `names` in directory `dir`, by name. An error is the same as no marks, and the listing does not stop.
- Wrap slow markers, such as ones that run a command, in `plugins.Late(m)` (the built-in git marker does). The listing waits for them only until a 50 ms deadline counted from when rendering starts. There is one deadline for the whole rendering, and time spent in `List` counts against it. If the marker misses it, the marks it last gave for that directory are shown, and when new marks arrive they replace each entry's marks.
- When a function is enough, use `plugins.TrashFunc` or `plugins.MarkerFunc`.
- To handle only local files, get the local path with `plugins.LocalPath(b, p)`.

```go
// big marks files over 100 MB as "big" (wrap it in plugins.Late for slow backends).
var big = plugins.MarkerFunc(func(ctx context.Context, b backend.Backend, dir string, names []string) (map[string]backend.Mark, error) {
	marks := map[string]backend.Mark{}
	for _, name := range names {
		e, err := b.Stat(ctx, backend.Join(dir, name))
		if err == nil && e.Type == backend.File && e.Size > 100<<20 {
			marks[name] = backend.Mark{Text: "big", Group: "WarningMsg"}
		}
	}
	return marks, nil
})
```

### The configuration module

```go
func main() {
	opts := godafiler.Options{
		Backends: map[string]backend.Opener{"local": local.Opener()},
		Trashes:  []plugins.Trash{trash.New()},
		Markers:  []plugins.Marker{big},
	}
	host.Main(godafiler.Plugin(opts))
}
```

- `godafiler.Plugin(opts)` makes the goda.vim plugin "filer", and goda.vim's `host.Main` runs it.
- Marks from `Markers` are used after the marks of the backend's `SelfMarker`.
- To use mounts (`plugins/mount`), call `mount.Run(opts.Backends, opts.Trashes...)` before `host.Main` (`:help goda-filer-mount`).

### Helper functions

| Function                                     | What it does                                                                                               |
| -------------------------------------------- | ---------------------------------------------------------------------------------------------------------- |
| `backend.Join(elem...)`                      | Joins paths (skipping `""`)                                                                                |
| `backend.Clean(p)`                           | Removes leading and trailing `/` and `.`, and resolves `..`. Never goes above the root (`"../a"` is `"a"`) |
| `backend.Parent(p)`, `backend.Base(p)`       | The parent and the last element                                                                            |
| `backend.Within(p, dir)`                     | Whether `p` is `dir` or inside it                                                                          |
| `backend.Sort(es)`                           | The filer's order (directories first, then by name)                                                        |
| `backend.FirstLine(label)`                   | The first line of a label                                                                                  |
| `backend.Writable(b)`                        | The `Writer`, if it can be written line by line (false for an `Editor`-only backend)                       |
| `backend.ListPages(ctx, b, dir, page)`       | Lists in parts with a `Pager`, or the whole listing with `List` otherwise                                  |
| `backend.Fresh(ctx)`, `backend.IsFresh(ctx)` | A ctx that forbids remembered listings, and the check for it                                               |

## Testing

A backend is ordinary Go code, so test it by calling its methods directly.

```go
func TestList(t *testing.T) {
	ctx := context.Background()
	root, err := Opener().OpenRoot(ctx, "/tmp/a.zip:docs")
	if err != nil {
		t.Fatal(err)
	}
	es, err := root.B.List(ctx, root.Dir)
	// ...
}
```

Things worth checking:

- Passing `Key` + a path to `OpenRoot` gives back the same `Key` and path.
- `Stat("")` returns a directory.
- `backend.Writable` is false for what should be read-only.
- Capabilities can be taken out with `backend.As` (through wrappers too).
- Calling methods concurrently does not break anything (`go test -race`).

To try it in the editor, add it to the configuration module and build ([Your first backend](#your-first-backend)).

## Examples

| Example                                                             | What to look at                                                                                                                |
| ------------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------ |
| [plugins/local](plugins/local)                                      | A file system. `Writer`, `Mover`, `Copier`, `Purger`, `Linker`, `Symlinker`, `Localizer`, `LocalOpener`                        |
| [plugins/rclonefs](plugins/rclonefs)                                | Remote storage. `Pager`, `Fresh`, `Mover`, `Copier`                                                                            |
| [plugins/gitstatus](plugins/gitstatus)                              | `Labeled` with `Editor`, `Guide`                                                                                               |
| [plugins/gitlog](plugins/gitlog)                                    | `Labeled`, `Ordered`, `Editor`, `Guide`, `Neighbor`, `SelfMarker`, `Linker`. Makes 3 domains (`gitlog.Domains{...}.Openers()`) |
| [plugins/mount](plugins/mount)                                      | The list of mounts (`mount.ListOpener()`). `Nester`, `Editor`, `Labeled`, `Ordered`, `SelfMarker`                              |
| [plugins/trash](plugins/trash)                                      | `TrashFunc` and `plugins.LocalPath`                                                                                            |
| [plugins/git](plugins/git)                                          | A `plugins.Late` marker                                                                                                        |
| [gw31415/goda-filer-ghq](https://github.com/gw31415/goda-filer-ghq) | An external plugin. `Editor`, `Guide`, `Completer`, `LocalNester`, `MultiLocalizer`, a marker                                  |

The notes for AI agents, [docs/plugins.md](docs/plugins.md), have more detail on the internals, such as save plans and nesting.

## About API changes

As the top of this document says, this API changes without notice.

- There are no versions and no release tags. `go get github.com/gw31415/goda-filer.vim@latest` takes the latest commit on `main`.
- Required methods may be added and meanings may change. New capabilities such as nesting (`Nester`, `LocalNester`) and listing in parts (`Pager`) have been added at short intervals, and names and structures have been reworked.
- Even if you pin a version in `go.mod`, a build that uses the goda-filer.vim code installed by your plugin manager through goda.vim (`:help g:goda#workspace`) uses that installed code.
- This document can also lag behind changes. When the code, the help and this document disagree, the code is right, then the help, then this document.
