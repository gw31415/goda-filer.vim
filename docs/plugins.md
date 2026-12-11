# goda-filer: plugins

For AI agents. The core holds only editing, planning and applying a save,
and drawing. Local files, rclone, the trash, Git status and icons are all
plugins; built-in and external plugins use the same API.

A plugin is made of capabilities: kinds of work the core hands to plugins.

| side | capability                    | how the core asks                                                                                        | built in                                                   |
| ---- | ----------------------------- | -------------------------------------------------------------------------------------------------------- | ---------------------------------------------------------- |
| Go   | backend (opens a root)        | chosen by the spec's domain                                                                              | local, rclone, gitstatus, gitlog, gittree, gitdiff, mounts |
| Go   | trash (deletes go to a trash) | asked in list order; the first that accepts. None: permanent delete                                      | trash                                                      |
| Go   | marker (marks on entries)     | all of them; for one entry the earlier one wins; a backend's own marks (`backend.SelfMarker`) come first | git                                                        |
| Lua  | `icon`                        | by `order` ascending; the first that returns one. None: ▸ / ▾ and a space                                | none (example below)                                       |

## Go plugins

A Go plugin only has functions that make values; it does not register
itself. The configuration module's `main.go` lists them by role in
`godafiler.Options`. The default `config/main.go` lists only `local` and the trash; this
one has every built-in plugin:

```go
func main() {
	opts := godafiler.Options{
		Backends: map[string]backend.Opener{
			"local":     local.Opener(),     // spec local:/home/me
			"rclone":    rclonefs.Opener(),  // spec rclone:drive:photos
			"gitstatus": gitstatus.Opener(), // spec gitstatus:~/src/proj
		},
		Trashes: []plugins.Trash{trash.New()},
		Markers: []plugins.Marker{git.New()},
	}
	// three domains: gitlog:, gittree:, gitdiff:
	maps.Copy(opts.Backends, gitlog.Domains{Log: "gitlog", Tree: "gittree", Changes: "gitdiff"}.Openers())
	mount.Run(opts.Backends, opts.Trashes...) // started as the mount process: does not return
	host.Main(godafiler.Plugin(opts))
}
```

- `Backends`: backends by domain name. The part of the spec after
  `domain:` goes to the backend. Names start with a lowercase letter and
  use lowercase letters, digits, `-`, `_` only. An invalid name makes every
  spec open with an error saying so.
- `Trashes`: trashes, in order. No names.
- `Markers`: markers, in order. No names. Slow markers (running a command)
  are wrapped in `plugins.Late(m)`: the listing waits only 50 ms for them;
  if late, it shows the previous marks and adds the new ones when they
  arrive (`git.New()` is such a marker, so a busy machine does not slow
  opening).

| function                          | package             | what it does                                                                                                                                                                                       |
| --------------------------------- | ------------------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `local.Opener()`                  | `plugins/local`     | local files (absolute path, `~`, `~/…`)                                                                                                                                                            |
| `rclonefs.Opener()`               | `plugins/rclonefs`  | rclone remotes (`remote:path`, `:backend,opt=val:path`); the kinds of remote are the rclone backends `main.go` imports                                                                             |
| `trash.New()`                     | `plugins/trash`     | deletes of local files go to the trash (macOS `~/.Trash`, else the freedesktop.org trash)                                                                                                          |
| `git.New()`                       | `plugins/git`       | in a local Git work tree, shows the status (M, A, ?, ! …) after the name; does not wait for git (`plugins.Late`)                                                                                   |
| `gitstatus.Opener()`              | `plugins/gitstatus` | the Git change list; the line text is the two status letters (`M.`, `.M`, `??` …); editing them stages, unstages, discards (`gitstatus.md`)                                                        |
| `gitlog.Domains{…}.Openers()`     | `plugins/gitlog`    | Git history: the commit list (editing rewrites history), a commit's whole tree, only the files a commit changed (`gitlog.md`)                                                                      |
| `mount.Run(backends, trashes...)` | `plugins/mount`     | not a backend; called before `host.Main` (does not return when started as the mount process). Makes the binary a mount server so entries without a local path open in OS applications (`mount.md`) |
| `mount.ListOpener()`              | `plugins/mount`     | the mount list; delete a line and save to unmount; a line nests the mounted spec (`mount.md`)                                                                                                      |

To write a backend, implement `backend.Opener`. `OpenRoot(ctx, path)`
receives the path after the domain and returns `backend.Root{B, Key, Dir}`.
`Key` is the part of the spec before `Dir` (local `/`, rclone `gdrive:`);
the buffer name is `domain:` + `Key` + `Dir`. Return an error for a path
that cannot be opened.

`backend.Backend` has only four read methods (`Info`, `Stat`, `List`,
`Open`); everything else is an optional capability found with
`backend.As[T](b)`. If b lacks it, `As` looks through the backends b wraps
(`Unwrap()` of `backend.Wrapper`) in turn. So a wrapper that changes no
entries or paths (logging, counting) only writes `Unwrap` and forwards no
capability (its own capability interfaces are found the same way). A
wrapper that changes paths or entries (a subdirectory view, a filtered
list) implements the capabilities it keeps and hides the others with
`Hides(c)` of `backend.Hider` (`ReadOnly` hides `backend.Changing`). Use
`As`, never a type assertion, when taking a capability. The core has no
special case per format; every backend is handled by these capabilities
only. A read-only backend writes only the four methods.

| capability                               | what it does                                                                                                                                                                                                                                                                                                                          |
| ---------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `Writer`                                 | `Put`, `Mkdir`, `Remove`. Without it (or `Editor`) the backend is read-only. `backend.Writable(b)` takes it out; `backend.ReadOnly(b)` makes a writable backend read-only (changing capabilities hidden from `As`, others kept)                                                                                                       |
| `Mover`, `Copier`, `Purger`, `Localizer` | move, copy, recursive delete, local path. Without them the core falls back to `Writer` (copy is `Open` + `Put`)                                                                                                                                                                                                                       |
| `Linker`, `Symlinker`                    | read and create symlink targets                                                                                                                                                                                                                                                                                                       |
| `Editor`                                 | the backend saves the buffer itself (below)                                                                                                                                                                                                                                                                                           |
| `SelfMarker`                             | marks of its own entries (`backend.Mark`), before the plugins' marks                                                                                                                                                                                                                                                                  |
| `Guide`                                  | the labels an entry can take and their meaning; the built-in language server's completion and hover (`behavior.md`)                                                                                                                                                                                                                   |
| `Completer`                              | the texts a new line can take (`Complete(ctx, dir, text)`: the directory of the line, its text up to the cursor; `more` asks the editor to ask again); the built-in language server's completion of new lines (`behavior.md`)                                                                                                         |
| `Neighbor`                               | entries or the root lead to another backend's root (spec). `Enter(p)` returns the spec to open instead when entering that entry and `ok` (`(goda-filer-open)`, `<CR>` by default); `Parent()` returns the spec of the root's parent, the entry's name there and `ok` (`(goda-filer-parent)` goes there with the cursor on that entry) |
| `Pager`                                  | lists a directory in parts as they come (`ListPages(ctx, dir, page)`); a pending listing of the filer shows each part (`design.md`). Without it the filer waits for `List`; a mount always uses `List`                                                                                                                                |
| `Nester`                                 | a directory holds another backend's root in place: `Nest(p)` returns its spec and `ok`; the root's entries are shown under the entry, edited and saved with the rest (below)                                                                                                                                                    |
| `LocalNester`                            | as `Nester`, for a directory that holds a local directory: `NestLocal(p)` returns its absolute path and `ok`; the core opens it with the `LocalOpener` of the options, so the backend never names the domain of the local files (below)                                                                                         |

`Info` states the backend's nature: `ReadOnly` (cannot write), `Cheap`
(changes are cheap to undo by hand, as local files; feeds `simple` of the
save plan, which a user's `g:goda_filer_confirm` function uses), `Labeled`,
`Ordered` (show in `List` order; others are sorted directories first, by
name, `backend.Sort`). `Entry.ReadOnly` is a read-only file inside a
writable backend.

### Entries of one name (Entry.Ref)

A path is the address of one entry: every edit, spec and buffer name is of
a path. A backend whose directory can hold two entries of one `Name`
(Google Drive) gives each of them `Entry.Ref`, the element that stands for
that entry in paths (rclonefs: `name@ID`), and the filer shows them all
and edits each as any entry. `Entry.Elem()` is the element of an entry in
a path (`Ref`, else `Name`): a path below a directory is
`backend.Join(dir, e.Elem())`, never `Join(dir, e.Name)`. The line shows
`Name`; a new line's name and the destination of a move or copy are plain
names. Without Refs the filer leaves every entry of a repeated name out
(counted in `bad_names`), as before.

The contract:

- A `Ref` is unlike every `Name` and every other `Ref` of the directory,
  and keeps reaching its entry while the entry is there (also after the
  other entry of the name is renamed and the name is the entry's alone).
- `Stat` of a path whose last element is a name two or more entries have
  returns an error wrapping `fs.ErrExist`. The core reads it as "taken by
  those entries": it lists the parent to find them (a save that would put
  a third entry there is refused as `exists`, or replaces them when their
  lines moved away).
- A `Writer`, `Mover` or `Copier` given such a name as a destination or a
  source fails with `fs.ErrExist` and touches neither entry.
- A step on a path acts on the entry that the path named when the core
  looked (its listing), not on whatever another entry of the name, come
  since, the remote finds there when the step runs. A backend that keeps
  listings a while acts by the entry's own handle (rclonefs: the object
  listed, by its ID) and checks what it can only reach by path (rclonefs:
  a folder, against its parent listed again just before), failing with
  `fs.ErrExist` when the name has changed hands.
- A `Pager` part may lack the `Ref` of an entry whose name a later part
  repeats; `backend.ListPages` then lists the directory whole with `List`.
- A `Copier` copies a directory holding entries of one name with both, or
  refuses with `ErrNotSupported` (the core's entry by entry copy refuses
  such a directory too).
- `Entry.ID` (optional, opaque; rclonefs: the remote's ID, for every
  entry of a remote whose directories can hold two entries of one name;
  none on other remotes, whose ID may be a version's): what tells an
  entry from every other, kept through a rename or a move, and of its backend alone (`filer.File.Key`, `Op.SrcKey`). With
  it, `filer.File.ID` is what a buffer of the file read, and
  `Session.Write` (`WriteOpts.ID`) refuses (`filer.ErrChanged`, the
  backend asked with `backend.Fresh`) to write when the entry at the
  spec is another or none, but makes it anew with `WriteOpts.Anew` when
  it is none and the spec ends with its name; `Op.SrcID` is the ID of a
  step's source, by which a buffer follows a move whatever path it was
  read by (the name, or the Ref while the name had two entries),
  `Op.DstID` the ID where it went, and `Op.SrcAlso` the entry's other
  specs the core knew. A node of the core keeps it (`Node.EntryID`), by
  which a filer buffer shown from the entry's other path follows it; a
  path whose entry has another ID when read again gets a new node, and
  a step that renames, moves or deletes a node by its path first checks
  that the entry there has the node's ID (`changed`).
- An entry that the backend cannot rename, move or remove itself has
  `Entry.Fixed` (rclonefs: a Drive folder of a repeated name, which
  rclone reaches only as a root and does not move nor remove; what it
  holds can be changed). The core refuses a line that renames, moves
  (into another backend too: a copy, then a remove) or deletes it when
  the edit is made, as the diagnostic `fixed`, never in the middle of a
  save; a copy of it is made. If the step is asked all the same, it
  fails with an error that does not wrap `ErrNotSupported`, so the core
  does not fall back to copy and remove.

`Node.Name` in the core keeps the real name; `Base(Node.Path)` is the
element. `info().parent_id` lets `(goda-filer-parent)` find the right one
of two entries of one name. Tests: `internal/filer/samename_test.go`
(a backend with and without Refs), `plugins/rclonefs/twins_test.go` (an
rclone backend registered in the test that keeps entries by ID, as Drive).

### Labels and Editor

A line's text is the entry's label; usually the label is the name
(rewriting renames). In an `Info.Labeled` backend the entry has a label
other than its name (`Entry.Label`: two status letters, a commit message)
and the line shows the label; the name is shown after the line as virtual
text. A label can have several lines: the line shows the first, and
rewriting the line changes the first line. The whole label is read with
Lua `label(buf, lnum)` and written with `set_label(buf, lnum, text)` (the
editing UI is the user's; see `gitlog.md`).

A `Labeled` buffer can be saved only if the backend is a `backend.Editor`
(otherwise read-only). Instead of the core turning each line into `Put`,
`Move`, `Remove`, an `Editor` receives the whole buffer at once
(`backend.Edit`: each line's original path, its position `At`, its parent
line, the whole label and the original label, the entries whose lines are
gone, the trash).

- `Check(ctx, e, quick)`: what the save will do (`Change`: line,
  description, undoable; shown in the confirmation window) and reasons to
  stop or warnings (`Problem`: line, description, `Warning`; shown as
  diagnostics; warnings do not stop the save and are also shown in the
  confirmation window). `quick` means while editing (called on every
  change); slow work may be skipped. Changes nothing.
- `Apply(ctx, e)`: saves.

What moving, adding or deleting lines means is the backend's choice.
`gitstatus` (stage, discard) and `gitlog` (reorder, reword, fixup, move
changes) are examples. The core never looks into labels.

### Nests (Nester) and jumps (Neighbor)

An entry that leads to another backend's root does it one of two ways.

- A nest (`backend.Nester`): the entry is a directory whose contents are
  the root of `Nest(p)` (a mount and what was mounted, a ghq repository
  and its local files). Expanding the entry opens the root (lazily, the
  first time; then kept per host node while `Nest(p)` gives the same spec)
  and lists it under the entry's line, in the same buffer. Its lines are
  nodes of the other backend (their own key and path), so node identity is
  the same as for any root: the same file seen through a nest and in a
  buffer of its own is one node, and a line moved between them is a move.
- A local nest (`backend.LocalNester`): the same, for a directory whose
  contents are a local directory (a ghq repository and its clone).
  `NestLocal(p)` gives the absolute path only, and the core builds the
  spec: the domain is that of the opener of the options that is a
  `backend.LocalOpener` (`local.Opener()`, under whatever name it is
  registered, that serves the path: `LocalRoot(dir)`). Without one, or
  with more than one (which is meant cannot be told), the entry holds a
  root that cannot be opened, and its line says so. An opener that wraps
  `local.Opener()` is found only if it is a `backend.LocalOpener` itself. A plugin so needs no argument naming the domain of the local
  files, and a user no configuration for it.
- A jump (`backend.Neighbor.Enter`): entering the entry replaces the
  buffer with the other root. Keep it for a root that is another view of
  the entry rather than what it holds: gitlog's commit enters its whole
  tree, because what a commit holds in the log is its changes, which the
  history rewrite edits as the log's own lines (`gitlog.md`). gitstatus
  has neither: its lines are work-tree files opened as files, and the work
  tree itself is the same place seen whole (`gitstatus.md`).

How the core treats a nest (`internal/filer/nest.go`, `parse.go`):

- Each parsed line knows the backend and directory it is in (`pline.key`,
  `cdir`); a line under a host is in the nested root, at any depth. The
  plan, the identity of lines (moved, carried, copied), the checks and the
  apply all use that location, so a nest is saved by the same rules as
  lines across buffers: one plan for every buffer, a move between backends
  is a copy and a remove (`run.move`), never overwriting.
- In the buffer of an `Editor` (the mount list, ghq), the Editor gets only
  its own lines (`Edit.Items`, `Edit.Gone`); the nested lines are planned
  line by line beside its edit. An entry of the Editor's backend that is
  still on any line of the buffer (put into a nest: a copy) is not in
  `Gone`.
- Nested lines of a `Labeled` backend or of an `Editor` are frozen: shown,
  refused (`read-only`) if changed, moved or deleted there.
- A nested node whose host was shown in a saved buffer and left its
  place (its line is gone, or is put elsewhere) is not deleted by itself:
  it goes with the host, whose backend says what deleting it does. The
  root is the one the host was opened with, whether
  its spec answers still or not: a mount that ended meanwhile is not a
  reason to delete what was mounted. A host opened once whose spec
  answers no more is not copied either (`nest`: read the buffer again).
- Copying an entry copies what it holds, opened or not: `Nest` is asked
  of every entry a save copies (a tree holds hosts that were never
  shown), and the root is opened then when its nest was not. One that
  cannot be opened fails the copy, never an empty directory. Moving or
  copying a host into its own nested root is `into-itself`; a copy whose
  entries hold each other (a cycle) fails too.
- The edits of the Editors run before the lines (`Apply`, step 3 before
  step 4). A line that copies or moves what such an edit deletes (the
  line of a repository deleted in the tree of ghq and put in a local
  buffer: the way to move it out of ghq) is served from a copy made first,
  under a hidden name in the backend it goes to (`aside`); the source is
  left to the edit, which does what deleting the host means (ghq trashes
  the clone, the mount list unmounts). A move of one entry from under a
  deleted host removes it from the root when the edit left it there. A
  line whose place is in the nest of a host the same save deletes is
  refused (`nest-gone`), the nest opened or not: the roots that a deleted
  entry holds, and those held under a deleted directory, are asked of its
  backend (a buffer of the clone opened as a local directory is in one).
  So is a move of a directory one is in, and a deletion of a line in
  one, or of a directory one is in (refused in the buffers that showed
  it). A root is known by its spec and by its local
  directory (`Localizer`), so through any domain that serves it. A copy
  of what has such a root in it, or a line the edit deletes, is made
  first too (`aside`): the copy is of the entry as it is. A copy made
  first is made where nothing of the save takes it along: not in a
  directory an Editor's edit deletes (whose contents the Editor finds when
  it makes the edit; in each local directory it is, `MultiLocalizer`), a
  root that goes, a delete, or what a line moves or step 1 copies. It is
  made in the nearest directory above that stays.
- The lines a buffer showed under a host that leaves its place go with
  it (they are not deleted one by one), but a line deleted under a host
  renamed or moved in its own backend is refused (`nest-moved`): save the
  deletion apart. A line deleted in a buffer that did not show the host
  (a buffer of the root itself) is a deletion of its own.
- Cycles: a nested root that is (or contains) a container shown above it
  (the view's root, the directories and nested roots on the way down) is
  not opened; the host line gets the error as its mark
  (`DiagnosticError`), as does a root that cannot be opened. `Expand`
  returns the error (the Lua side notifies), as it does for an entry that
  is not of the buffer's tree (`inView`: a stale ID, one of another
  buffer). Deep expands do not open hosts.
- Opening the spec of a host opens the nested root itself (`Open`, in
  the background), and `RootInfo.spec` is the root's: the Lua side names
  the buffer by it once it is read, so one buffer shows a root however it
  was reached (`<CR>` on the host, `:edit` of the host's spec). `Resolve`
  gives the spec of the root the host holds itself (`Resolved.Nest`, not
  opened): the Lua side finds a buffer that shows it already by it, and
  names a new buffer by it from the start, taking the place of a buffer
  that only holds that name (a session's `:badd`). So `Nester.Nest` gives
  the spec as `Resolve` writes it. A host is a directory whatever its own
  type, even one whose root cannot be opened (`Open` says why). Nests of
  nests are followed (`unnest`, at most 32 deep; a ring stops at the first
  root reached again); `Resolved.Nest` names only the first, so a root
  reached through two hosts may get a second buffer (`goda-filer:///2/…`).
  The Lua side keeps the host's spec (`via`) and gives it with the open
  of a new Go side, and in the request `adopt` (in the background, not a
  listing) when the host is entered while a buffer shows its root
  already; `Session.Adopt` then makes the host the root's (its parent),
  only when it still holds that root, and tells the Lua side the root's
  new parent (`adopted`, so `info()` has it). The parent action asks the Go side
  for the parent at the press (`root`), so a host entered or expanded
  since the buffer was read counts. A session restores the buffer by the
  root's spec; the hosts go at the end of the session file (see the
  session below) and are adopted again as it is restored (`M._vias`, by
  buffer number: a buffer read already now, one being read once it is
  read, a hidden one when it is read, by the asynchronous `adopt` after
  its listing).
- A session keeps no cursor for a filer buffer (`buftype=acwrite`, made
  with `:file`), nor the entry a root was entered by. What the filer
  needs of a session goes in one line at its end, written on
  `SessionWritePost` after a session just written (`M._session_state`:
  `{vias: {name: spec}, views: [{tab, nth, name, view, entry}]}`: the
  views of the windows that 'sessionoptions' keeps (none without "blank";
  every tab with "tabpages", else the current one as tab 0), each window
  by its place (`nth`) among the non-float windows of its tab that show
  its buffer, as a session skips help, terminal and float windows and
  numbers the others anew; `entry` is the path of the entry under the
  cursor, as the buffer is read collapsed; a buffer or window restored
  and not read yet keeps its own). The line, read by both legacy and
  Vim9 script, calls `goda_filer#internal#session#restore(state)`; it
  runs after the session's own `doautoall SessionLoadPost`, so a plugin
  loaded lazily on SessionLoadPost is loaded by then, and
  `M._restore(state)` reads itself the windows' buffers that are not read
  yet. It gives the entries, and each window its view once its buffer is
  read (`show_opened`). More state of a session goes in that
  table; keep the function's name. Sessions written by an earlier version
  call `goda_filer#internal#session#vias({name: spec})`: keep it
  accepted.
- The parent of a nested root is the host's parent (`Session.parentOf`),
  also when the root is opened by its own spec: the host that opened it
  last in the session (a listing, an expand or an open), when two hold the
  same root. Where roots nest each other, it goes up no further than
  once.
- `Line.labeled` says, per line, whether its text is a label (a nest of a
  non-labeled backend in a labeled buffer, the mount list, has names);
  `Line.nest` and `EntryInfo.nest` mark hosts.

### Marks

A mark (`backend.Mark`) decorates an entry: `Text`, `Group` (text after the
line); `Prefix`, `PrefixGroup` (before the line text; a commit's date);
`Spans` (byte ranges of the line text with highlights); `NameGroup` (the
color of the name shown after the line in a `Labeled` buffer); `Kind`
(the kind of entry, e.g. `"commit"`; Lua icon plugins receive it as
`e.kind` to choose an icon).

Highlight groups a plugin's marks use are declared as default links in the
`highlights` of its Lua plugin (`lua/goda_filer/plugins/git.lua` does this
for `GodaFilerGit*`).

## Lua plugins

A plugin is `lua/goda_filer/plugins/{name}.lua` anywhere on
`'runtimepath'`, returning a table of capabilities. It may live in a plugin
repository or in the user's config (`~/.config/nvim/lua/goda_filer/plugins/`).
The core looks for plugins when it needs them and again when
`'runtimepath'` changes (a lazily loaded plugin). No `setup()`, nothing to
call at startup. Of two files with one name, the first on `'runtimepath'`
wins. An error from a capability is told once.

- `order`: a number, lower asked first (default 0; then by name).
- `icon`: `function(entry) -> text, highlight group`; entry is
  `{name, dir, open, type, kind, link, exec, label, root}`; nil or `''`
  leaves it to the next plugin.
- `highlights`: `{group = group to link to}`, defined as defaults
  (`:highlight default link`), again after `:colorscheme`.

```lua
-- lua/goda_filer/plugins/mini_icons.lua
return {
  order = 0,
  icon = function(e)
    if e.kind == 'commit' then
      return '', 'MiniIconsOrange'
    end
    return require('mini.icons').get(e.dir and 'directory' or 'file', e.name)
  end,
  highlights = {},
}
```

What a plugin does per buffer (keys, previews) is not a capability: use a
`FileType goda_filer` autocmd or an ftplugin with the public functions
(`:help goda-filer-functions`): `open`, `open_file`, `resolve`, `info`,
`entry`, `entries`, `label`, `set_label`, `run`, `saving`, `cancel`, and
the events `User GodaFilerRead` and `User GodaFilerSaved`. From Vim script,
`goda_filer#open()` and `goda_filer#open_file()` call the same.

## Architecture

- Go (`backend`): the minimal API common to backends, and optional
  capabilities such as move and copy.
- Go (`plugins`) and Lua (`lua/goda_filer/plugin.lua`): the plugin API.
- Go (`internal/filer`, not importable from outside the module): plans
  operations from the difference between the buffer lines and the last
  view, and applies them in an order that never overwrites.
- Go (`internal/lsp`): the built-in language server.
- Go (`godafiler`): `Options`, `Plugin(opts)`; the entry of the
  configuration module.
- Lua: drawing and editing, the save flow, each buffer's baseline (the
  disk as read, shown with the current open/closed state).
- Lua (`lua/goda_filer/host/`): the only way the Lua side reaches the
  editor; `meta.lua` is the interface, `nvim.lua` and `vim.lua` adapters
  (`vim.md`).

## Tests

```sh
go test ./...
```

With `nvim` on `PATH`, `test/` also starts a real Neovim and drives it.
`go test ./test` also checks that each host adapter has every field with
its type, and that nothing else in `lua/goda_filer` names the global `vim`.
