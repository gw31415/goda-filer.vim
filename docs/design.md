# goda-filer: design principles

For AI agents. These are the decisions the author (gw31415) made and the
reasons, which the user-facing help does not argue for. Follow them when
changing code or documentation; do not "improve" them away. When a request
seems to conflict with one of them, ask the author.

## What goda-filer is

A file manager for Neovim (and Vim) that shows a directory as a buffer of
lines and turns edits of those lines into file operations on `:write`, in
the manner of oil.nvim, with the tree UI of fyler.nvim. The Go side runs on
[goda.vim](https://github.com/Shougo/goda.vim); file systems are backends
written in Go (local files and rclone are only two of them), so the core is
the greatest common divisor of what those backends can do.

## Configuration surface

- **No `setup()`.** It is an anti-pattern. Options are global variables
  (`g:goda_filer_*`) read when used, so a change takes effect at once and
  lazy loading needs no call at startup.
- **No `mappings` option.** Keys are set with Vim's own mechanism
  (`<Plug>` maps, ftplugin, `nmap <buffer>`). Never add an option table of
  keys.
- **No user commands.** Opening is `goda_filer#open()`,
  `require('goda_filer').open()` or `:edit goda-filer:///{spec}`.
- **Default keys only where Vim already gives the key that meaning:**
  netrw's `<CR>` and `-`, the `z` fold commands (a directory opens and
  closes like a fold), `gx`. Everything else is a `<Plug>` map without a
  key. `g:no_goda_filer_maps` / `g:no_plugin_maps` turn the defaults off.
- **Consistency over memorability** for the keys the author binds in their
  own config (`g.` hidden files, `<C-g>` prefix for Git operations).
- **Plugins are registered declaratively.** Go plugins are values listed
  in `godafiler.Options` in the configuration module's `main.go`; Lua
  plugins are files found on `'runtimepath'`. Nothing is registered by
  calling a function at startup.
- **Lazy loading is the norm** for the author's goda plugins
  (`g:goda#workspace`). The build must not need extra commands, mise tasks
  or changes to the author's plugin manager (rsplug).

## Scope: what is not in the plugin

- **No default explorer, no hijacking.** Replacing netrw on `:edit dir`,
  opening zip files in the filer, mapping file names to URL-like specs:
  all of it is the user's config (the author's dotfiles Lua config). The
  plugin offers `open(spec, {replace = buf})` so a hijack can keep `#` and
  the jumplist. A router plugin may unify this later; not now.
- **The core never special-cases a format.** No zip handling and no
  built-in zip plugin; formats are backends.
- **Window management is out of focus.** The filer opens in the current
  window as netrw does; splits, tabs, floats are composed by the user.
- **Domains are explicit.** Each backend gets its domain when registered,
  and a spec always has its domain. A spec without one is an error, never
  sent to `local` by default. Plugins that are not opened as roots (trash,
  markers) have no name.
- **Icons and trash are plugins** behind general APIs (Lua `icon`
  capability, Go `plugins.Trash`), not core options.

## Editing model (same as oil.nvim)

- Each buffer keeps its own unsaved edits (changed on 2026-12-07 from an
  earlier plan where goda-filer held them and shared them across buffers
  immediately). `:update` and `ZZ` should work.
- Saving in any filer buffer saves every filer buffer with edits at once
  (applying only related lines was rejected).
- Undo does not cross a save and there is no undo sync across buffers.
- Opening and closing a directory is not a file operation and is outside
  undo.
- The author wanted hidden unchanged filer buffers removed after 2
  seconds as oil.nvim does; the current code does not (see
  `behavior.md`).
- A file of a read-only backend opens in a read-only buffer.
- Multiple buffers are supported.
- Hidden IDs at the start of lines identify entries; changes that rewrite
  them repair them, so a retyped name is a rename.

## Nests

A backend whose entry holds another backend's root (ghq's repository and
its local files, a mount and what was mounted) nests it in place
(`backend.Nester`) instead of jumping to it (`Neighbor.Enter`), so the
user edits both in one buffer and one save (2026-12-10). The spec grammar
does not change: a nest is a way to show and resolve, and the spec of the
entry opens the nested root in the root's own buffer (one buffer for a
root however it is reached, 2026-12-11).
Jumps stay where the other root is another view of the entry rather than
its contents (gitlog's commit and its whole tree). Details: `plugins.md`.
Opening the nested root is part of the listing of the expand (or of the
open, for the entry's spec), so it runs in the background like any
listing (below): a slow opener never holds the editor. `Resolve` only
names the root (`Resolved.Nest`) without opening it; the buffer takes
the root's spec once the open has read it. The root's listing is the one
that pages (`partDir` is the nested root, not the entry). The e2e test uses `nest:` of test/goda, whose `*.nest`
directories hold `slowopen:` (slow to open and to list) of themselves.

## Errors and the language server

- Problems with an edit are found on the Go side and published as LSP
  diagnostics by a language server built into the Go side; the editor side
  has no diagnostic logic.
- The author's decision (2026-12-10, Issue #17): the filer supports LSP,
  the standard protocol, and nothing of its own. The Vim adapter adds no
  UI (no omnifunc, no hover popup of its own); a Vim user connects a
  client (coc.nvim, the only one that keeps the `goda-filer:///` URI).
  `g:goda_filer_lsp` means the same in both editors: true (default) starts
  the server and the problems go only through it; false is the fallback
  where the editor shows them itself (`vim.diagnostic` in Neovim, text
  properties in Vim; the two are equals).
- A client reaches the server through `<binary> goda-filer-lsp ADDR`, a
  stdio relay (the server lives in the plugin process, with the filer's
  state; there is no separate `--stdio` server). `lsp(buf, uri, owner)`
  returns `{pipe or host/port, cmd}`; the socket is
  `lsp-e<editor pid>.sock`, so it stays across a restart of the Go side
  and clients never guess paths (per-session `$TMPDIR` broke guessing).
  `User GodaFilerLspAttach`/`Detach` and `lsp_info()` hand it to the user.
- Buffer names are `goda-filer:///{spec}` (empty authority) so that every
  spec is a valid URI (`rclone:drive:x` is not as an authority). coc.nvim
  (vscode-uri) sends it back as `goda-filer:/{spec}`; the server's `key()`
  drops an empty authority so both are one document. The old
  `goda-filer://{spec}` names are still read, renamed on read, and never
  attached to the server (their URI may be invalid).
- The server never waits for a client: it queues per connection and keeps
  only the last diagnostics per document; a didClose sends empty
  diagnostics back.

## Reading in the background (2026-12-10)

The author asked for loading indicators, notifications of long tasks and
listings updated in the background, because rclone remotes froze the
editor. The decisions, and why:

- **One mechanism for every backend, in the core.** The Go request `list`
  (godafiler.go) lists in a goroutine and answers with the result if it is
  done within the `wait` the Lua side gives (100 ms), else `{pending}`
  and later `goda_filer#internal#goda#listed`. So a local listing is
  shown in the same tick as before (no flicker, no change for the e2e
  tests that read a buffer right after `open()`), and the delay before
  the indicator needs no timer in the editor. Resolving a spec (`resolve`)
  and reading a file still wait: the name of the buffer and file vs
  directory depend on them.
- **Each listing of a buffer has a number, and the last one wins** on
  both sides: the Go side cancels the one before and runs the next after
  it (so the view of the buffer is the last one's), `close` waits for it,
  and only the last one is notified. In Vim a notification may arrive
  while the request that started it is still waiting; the Lua side keeps
  it (`early`).
- **A buffer being read can be edited** (changed 2026-12-10, below: it
  was `nomodifiable`). It is left out of a save's `edits()` and of the
  after-save reload; a `:write` in it waits for it.
- **The indicator is virtual text** (`mark_after` in its own namespace),
  never a line of the buffer: lines are entries (IDs).
- **Revalidation, not a cache the user edits blindly.** The session keeps
  the last listing of each directory (`Session.listed`, dropped by every
  save); a rendering with `Kept` shows it at once, and the Lua side reads
  the buffer again (`backend.Fresh`) and puts what changed in among the
  edits (`reconcile`, below) when its base did not change meanwhile
  (`st.gen`: a directory opened or closed). A stale listing cannot make a
  save write over something: the plan's own checks stat the destinations.
- **The reload after a save stays synchronous** (`:wq` and the renames of buffers depend on it). A
  save longer than a second is told by `host.notify` at its start and end
  (not a progress bar: `vim.notify` is what nvim-notify, fidget and noice
  take in both editors' adapters); the steps go to `User
  GodaFilerProgress` and `status()` for a statusline.

rclonefs keeps listings for 5 s (dropped by its own writes, for every
directory above the path too, since a bucket remote makes and removes
directories implicitly; a paged listing only once whole), answers `Stat`
from the parent's listing, and never trusts a kept listing for a write:
`Put` without `Overwrite`,
`Move` and `Copy` ask the remote whether the destination is free (a file
by `NewObject`, a directory by a fresh listing of its parent, since
rclone would merge directories). Measured with a counting Fs
(`plugins/rclonefs/count_test.go`): opening a directory 5 → 3 calls,
entering one 5 → 1, a save that renames, copies a directory of 3 files
and makes a file 73 → 15. A copy no other step of the save touches goes
straight to its place (not to a hidden name and moved: two copies on a
remote that cannot move on the server); directory copies run several
files at once (rclone `--transfers` within a remote, 4 in the core
across backends).

### Listings in parts (2026-12-10)

The author asked for a large directory or a slow remote to show what has
come before the whole is there. The decisions (agreed with the author):

- **An optional capability, not a format special case.** `backend.Pager`
  (`ListPages(ctx, dir, page)`); a backend without it is listed with `List`
  as before. `backend.ListPages` takes the Pager through `As`. rclonefs
  implements it with the remote's `Features().ListP`, else `List` as one
  part (the unexported `listP` of rclone v1.76's `fs/list`, copied).
  Only the first directory of a rendering pages (the root opened or read
  again, the directory expanded): the directories open inside it come with
  the whole. A FUSE mount keeps using `List` (whole listings).
- **Parts are only for a listing already pending**, asked with
  `parts = true` by the Lua side (not by revalidate, which reads behind a
  buffer the user may edit). The Go side (`parts` in godafiler.go) batches
  them every 100 ms, sends none before the request answered `{pending}`
  (so a local listing has none, and in Vim none races the answer: the Lua
  side still queues them while asking), stops before the final `listed`
  (which always follows the last part), and sends none for a listing that
  is no longer the buffer's last. Each part is sorted and each line carries
  `sort` (Go's `strings.ToLower` of the name), so the Lua side orders lines
  exactly as `backend.Sort` does; lines already in the buffer use
  `string.lower` of the name (ASCII only), so a non-ASCII name may land in
  a slightly wrong place until the whole replaces it. A backend with
  `Info.Ordered` sends `ordered`: its lines go after the others, as they
  come.
- **Tests**: `plugins/rclonefs/pages_test.go` (a Fs with and without
  ListP, a listing stopped halfway not kept), `godafiler/list_test.go`
  (parts, none for a quick listing, none after a drop or a close), and the
  e2e tests on `slow:` of test/goda, whose `ListPages` gives one entry at a
  time, the last name first, and fails halfway in a directory with an entry
  `fail-halfway`.
- **Part lines are real lines**, in the base as soon as they come (see
  the next section). A line whose entry is shown already is not put again
  (a buffer read again keeps its lines; only new names come in). The parts
  that came before they could be put in go in together (`l.parts`, sorted
  again).
- **The root comes first**: a listing of kind `open` sends `root`
  (`RootInfo`) with its first part, or alone as soon as the root is open,
  so that the buffer being opened can be edited (or stays read-only)
  before the whole comes. ScriptVersion 11.

### Editing while reading (2026-12-10)

The author (Ama) asked for buffers that can be written while they are
read. The decisions:

- **What comes is merged, never replaces.** `merge.lua` is pure: a text
  and a change (`under`, `add` = lines of the Go side in display order,
  `new`, `gone`, `texts`, the old base's `btext`/`bparent`) give a text
  and a map of old to new line numbers. A line is "the base's" while its
  text and the ID of the line it is under are those of the base; only such
  lines are taken out (entries gone) or rewritten (labels changed). A new
  entry goes under its parent's line (when that is on exactly one line),
  before the first sibling whose key is greater (as `backend.Sort`), or
  for an ordered backend after the others (a part) or after its previous
  sibling (the whole); the user's lines never move. No ID is put on a
  second line, and nothing deleted or moved by the user comes back (it is
  in the base already).
- **The same change to the base, the text and every undo state**
  (`reconcile` in init.lua): through `history.rebuild`, as opening a
  directory does, so an undo never takes the lines out and no step is
  lost (the branches and the undo numbers are, as with any rebuild).
  Without a history the text is set out of it (`view.unrecorded`). The
  `:wundo`/`:rundo` way of the parts before was dropped: the text no
  longer comes back to what the saved history hashes.
- **An entry gone but edited stays**, in the base too (so its line keeps
  its meaning: the save then fails on the missing source), and the user is
  told. A failed listing takes out, the same way, the untouched lines its
  parts put in (`loading.added`).
- **Normal mode only.** A merge rebuilds the undo history with `:undo N`,
  which cannot be done in the middle of an insert (the change being typed
  is an open undo step) and would change the text under Visual or an
  operator. So parts and results wait (`when_normal`, polled every 50 ms,
  in order) until `mode()` is `n` and no command-line window is open. A
  user typing in another buffer also holds them: simple, and safe.
- **Views**: every window's cursor goes to the new number of its line
  (`map`); the top line too, unless it is 1 (at the top new lines are
  shown rather than scrolled away).
- **A reading again starts at once**: a pending `render` resets the text
  to the base and drops the history then (`:edit!` drops the edits as it
  should, an unloaded buffer gets its lines back), so what is typed while
  it is read is kept. A quick one is the same as before.
- **What the user can do meanwhile**: `entry()`, `entries()`, and the
  actions on lines (`open`, `toggle_or_open` on a file, `parent`,
  `system_open`). Opening, closing, `toggle_hidden` and `refresh` wait:
  the listing in flight was asked with the directories open then, and the
  Go side runs one listing per buffer (a second cancels the first).
- **`:write` in a buffer being read waits** (`waiting`, `save_waited`)
  and saves everything once it is read (told; `cancel()` takes it back;
  not after a failed reading). A `:write` elsewhere saves at once without
  it, as before. A buffer being opened is `nomodifiable` until its root is
  known (`read_only`).
- **Tests**: test/run.lua "edits made while a directory comes in parts…",
  "a reading again with edits…", "an undo does not take out what came",
  "what comes in Insert mode waits…" (a `<Cmd>` map holds Insert mode while
  `vim.wait` lets the parts come: a headless editor has no keys to wait
  for), "a save asked while a directory is read waits for it", and the
  nest test.

## Git

- Git status is a backend to look at changes (`gitstatus:`), not sign
  column marks. It is designed to feel natural as a file operation, not to
  copy GinStatus habits. One file per line; lines never move between
  groups when staged. The file name is non-editable virtual text; only the
  two XY letters are editable; editing them stages, unstages, restores;
  deleting a line goes back to HEAD (deletes untracked); `:w` applies.
- The Git plugins (status, log) and the language server are built-in
  plugins of goda-filer, not separate repositories.
- The first Git views were read-only; `gitlog:` now rewrites history.

## Compatibility constraints

- Neovim now, Vim later (Vim 9.2+ with `+lua` is supported through an
  adapter, `lua/goda_filer/host/`). The Lua side reaches the editor only
  through `require('goda_filer.host')`.
- A change to the core that breaks compatibility with the FUSE mount
  (`plugins/mount`) is rejected.
- Personal values (home location and the like) never go into the
  repository.

## Documentation layout

See `doc-conventions.md`.
