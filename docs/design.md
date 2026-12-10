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
and the buffer names do not change: a nest is a way to show and resolve,
and the spec of the entry opens the nested root under the entry's name.
Jumps stay where the other root is another view of the entry rather than
its contents (gitlog's commit and its whole tree). Details: `plugins.md`.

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
