# goda-filer: detailed behavior

For AI agents working on this repository. This file keeps the fine-grained
behavior and the reasons behind it that the user-facing help
(`doc/goda-filer.txt`, `doc/goda-filer.jax`) does not spell out. Where this
file and the help disagree, the code wins, then the help; fix this file.

The UI follows [fyler.nvim](https://github.com/A7Lavinraj/fyler.nvim); the
editing and saving model follows [oil.nvim](https://github.com/stevearc/oil.nvim).

## Editing and saving

- As in oil.nvim, each buffer keeps its own edits. `'modified'` (`[+]`) is
  set only on the buffers that were edited.
- `:write`, `:update`, `ZZ` in any filer buffer gather the edits of every
  filer buffer that has edits into one save, listed in one confirmation
  window. A line cut in one buffer and put in another is a move, also
  between a local directory and an rclone remote.
- `:wq`, `:x`, `:exit`, `:w | q`, `ZZ` (`:wqa`, `:xa`) close the window
  (quit) only after the save is done. Declined in the confirmation window:
  nothing closes. The command is read on `CmdlineLeave` (parsed as Vim
  parses it) and `ZZ` from the typed keys (`on_typed`), because Vim refuses
  the quit while the save is still pending; the quit runs in `finish_save`.
  An error from the quit is reported as `saved; <error>`. The save is done
  but the window stays when:
  - it is the last window (always for `:wqa`, `:xa`) and another buffer has
    unsaved changes: the quit would fail with E162, so it is not tried
    (a failed `:quit` waits for a key in Neovim) and the user is told
    `saved; E162: No write since last change for buffer "..."`. Counted:
    other modified buffers with `'buftype'` empty or `acwrite`. Help,
    preview and popup windows do not count as windows, as in Vim's
    `only_one_window()`. With `'confirm'` the quit is run (it asks); with
    `'autowriteall'` only a buffer with no name stops it (the others are
    written by `:quit`).
  - the current window is no longer the one the save started in;
  - the `:wq` came from a mapping or a script (not seen on the command
    line);
  - in Vim, `ZZ`: the Vim adapter has no `on_typed`, so `ZZ` is not
    detected (see `vim.md`).
- Line colors say what the save will do: created (`GodaFilerNew`), copied
  (`GodaFilerCopy`), moved or renamed (`GodaFilerMoved`). They are computed
  from the edits of the other buffers too.
- A buffer with edits needs `!` to be deleted (`:bdelete!`). Its edits are
  dropped; a line cut from it and put in another buffer becomes a copy and
  the original stays.
- The text of a line is the entry's label; normally the label is the name,
  so rewriting it renames. A backend whose labels differ from names
  (`gitstatus:` shows the two status letters, see `gitstatus.md`) shows the
  name after the line as virtual text; editing the line text is an
  operation of that backend. In such a buffer lines cannot be added, moved
  or duplicated (a diagnostic stops the save), and deleting a line is that
  backend's delete. Directories start closed there too (open them from
  `User GodaFilerRead`).
- A name ending in `/` is a directory. `a/b/c.txt` creates the directories
  between.
- A confirmation window comes before the save: `y` runs it, `n`, `q`,
  `<Esc>` cancel (filetype `goda_filer_confirm`, maps
  `<Plug>(goda-filer-confirm-yes)` and `<Plug>(goda-filer-confirm-no)`).
  `g:goda_filer_confirm` false, or a Lua function that receives the plan
  and returns whether to ask, skips it. Changes that cannot be undone
  (discarding changes in `gitstatus:`) and backend warnings (rewriting
  pushed commits) are always asked.
- The save runs in the background. Meanwhile the filer buffers cannot be
  changed; `require('goda_filer').cancel()` stops it before its next step.
  When done, `User GodaFilerSaved` fires (`data`: `{ok, ops, left}`).
- On a failure the save stops there and reports what was done and what was
  not.
- A file of an rclone remote (no local path) is opened in a buffer named
  `goda-filer:///{spec}`; `:write` writes it back (with `BufWritePre` and
  `BufWritePost`).
- Nothing the buffers do not show is ever overwritten: a target name that
  exists and is on no line is an error (`exists`). A line put in place of
  another line and given its name replaces it: the old one is deleted
  first (to the trash, when one is configured).

### Put (paste)

Lines inserted with `p`, `P`, `:put` and the like are re-indented to the
depth where they land. The indent says which directory a line is in, so
lines taken from another depth or another buffer are re-indented to fit.
The re-indent is part of the same undo step as the put.

- `p` (after the line): beside the line; if the line is an open directory,
  first inside it.
- `P` (before the line): beside the line.
- At the end of an open directory: `p` on its last line puts inside, `P`
  on the line after it puts outside (beside the directory).
- `p` and `P` are told apart by the cursor line before the put.
- The shape of the put lines is kept: a line deeper than the previous one
  goes one level below (when the previous one is a directory), a line at
  or above the depth of an earlier one goes beside it. Mixed spaces and
  tabs (a tab is two spaces) are normalized to two spaces a level. Nothing
  goes below a file; it goes beside it.
- Only a fresh change that only adds lines is re-indented. Lines that come
  back by undo or redo, and lines typed in Insert mode, are left alone.

### Open directories and new lines

- Below an open empty directory, `(empty)` is shown instead of a line
  (`GodaFilerEmpty`). When it holds only hidden entries that are not shown,
  their count is shown, as `(2 hidden)`. An open root that is empty shows
  the same on its one line. Typing a line inside makes it go away. Empty
  directories close normally with `za`, `zc`, `zM`.
- The filer's indent script (`indent/goda_filer.vim`) puts a line opened
  with `o` below an open directory inside it, as its first line, with the
  same rule as `p`; so a file can be created inside an empty directory
  this way. `O`, and `o` on other lines, keep `'autoindent'` (same depth
  as the line).
- One level is two spaces. The indent script sets `expandtab` and
  `shiftwidth=2` (a tab is read as one level). To opt out:
  `filetype indent off`, or another `indentexpr` in
  `after/indent/goda_filer.vim`.

### Edits that cannot be saved

Two lines at one place (same directory, same name; two entries of one
name that are there already and stay are no error, `plugins.md` Entry.Ref),
a line below a file,
an invalid name (containing `/`, or `.`, `..`), moving a directory into
itself and the like stop the save. All of them are found at once and shown
on their lines while editing. `:write` refuses whatever way they are
shown, and reports the first and how many more. `exists` (the name is
already taken by something not shown) and `read-only` are only found when
saving and stay shown until that buffer changes.

The Go side finds them; the built-in language server sends them as LSP
diagnostics (`textDocument/publishDiagnostics`). The editor side has no
diagnostic logic of its own.

### Built-in language server

When a filer buffer opens, goda-filer starts its own language server
(client name `goda-filer`) inside the host process and attaches the buffer
with Neovim's LSP client (`vim.lsp.start`). Nothing to configure. The
server starts with the first filer buffer and listens on a Unix socket
(`$TMPDIR/goda-filer-<uid>/lsp-<pid>.sock`; TCP on `127.0.0.1` on Windows).
`goda-filer-<uid>` is used only if it is the user's own and mode 0700
(one created first by someone else is refused).

- Diagnostics: edits that cannot be saved (`duplicate`, `exists`,
  `read-only`, `bad-edit`, ...; the other line of a duplicate is in
  `relatedInformation`) and things worth knowing that do not stop the save
  (`edit-warning`, severity Warning). Signs, virtual text, floats,
  `setloclist`, Trouble follow `vim.diagnostic.config()`.
- Completion (`textDocument/completion`): in a buffer whose backend is a
  `backend.Guide` (`gitstatus:` and others), the labels a line can take,
  what each does (`detail`) and what it means (`documentation`). A
  candidate replaces the whole label (`textEdit`).
- Completion of a new line (a line with no ID): in a buffer whose backend
  is a `backend.Completer` and can be saved, the texts the backend offers
  for the line, each replacing its whole text after the indent. The
  backend is given the directory of the line (the path, as read, of the
  nearest entry line above it with less indent, joined with the names of
  the new directories between) and the text up to the cursor. Its `more`
  is `isIncomplete` (the client asks again as you type), "/" is a trigger
  character, and `$/cancelRequest` ends the backend's context. The Lua
  side tells the Go side the URI of each buffer as it attaches it
  (`lsp(buf, uri)`), so a buffer renamed is followed.
- Hover (`textDocument/hover`): a description of the entry of the cursor
  line (`Describe` of `backend.Guide`; for a commit, `git show`).

No keys are mapped: use the client's own (built-in `vim.lsp.completion`,
`<C-x><C-o>`, ddc or nvim-cmp LSP sources, `K`). To style only
goda-filer's diagnostics, call `vim.diagnostic.config(opts, ns)` with the
namespace of the `goda-filer` client
(`vim.lsp.diagnostic.get_namespace(client.id)`). Positions are sent in
bytes to a client that lists utf-8 in `positionEncoding` (Neovim) and in
UTF-16 to others. `g:goda_filer_lsp = v:false` does not attach the client:
diagnostics are shown with `vim.diagnostic` only, without completion and
hover.

Vim 9 has no built-in LSP client; there the problems are shown after their
lines. Planned (not done): let vim-lsp or yegappan/lsp connect to the same
server over stdio (`nc -U`).

## Undo

Undo is for edits only. As in oil.nvim, undo does not cross a save. Each
time a buffer reads the disk (opened, re-read with
`<Plug>(goda-filer-refresh)` or `:edit`, hidden files toggled, after a
save) its undo history is cleared.

- Edits before a save can be undone with `u`. A save cannot. Deleted
  entries are in the trash when the trash plugin is in (it is by default),
  to be restored by hand.
- After a save, every filer buffer re-reads the disk, also those without
  changes.
- Opening and closing a directory is not a file operation: it is not in
  the undo history and `u` does not reopen or close. It does not make the
  buffer modified (`'modified'` is the difference from "the disk as read,
  shown with the current open/closed state").
- Edits made before an open or close can still be undone. Vim cannot
  change lines inside its history, so the history of the current branch is
  rebuilt with the same open/close applied at each state (the redo part
  ahead of the current position is kept). Side branches and undo numbers
  and times (`:earlier 10m`) are lost. After `u` or `<C-r>` the cursor
  goes to the first changed line of that state. With a long history, 500
  states before and after the current one are kept.
- A state that changed lines inside a closed directory keeps those
  contents outside the history; when undo or redo reaches that state, the
  directory opens by itself so the edit shows, and the cursor goes to it.
  Closing does not lose edits in the history.
- A save deletes only what was visible when the buffer read the disk and
  is no longer on a line. A file created outside after the read is never
  deleted.
- A deleted line typed again (same place, same name, same kind) is the
  original entry: nothing happens. Of two entries of one name, a line
  typed again with the name is the deleted one when only one of them was
  deleted; with both deleted it is a new entry, as it cannot tell which
  one it would be.
- Entries of one name (Google Drive) are each a line and an entry of their
  own (`plugins.md`, Entry.Ref). A line of an entry that stays in its
  directory with its name ends at its own path (`a.txt@ID`); a line moved,
  renamed or new ends at its plain name. Lines are checked against each
  other by their real names: a save that ends with two
  entries of one name in one directory is a `duplicate` (two lines) or
  `exists` (a name taken by entries not shown). A line given the path of
  one of them (`a.txt@ID`) as a name is a `bad-name`. A folder of a
  repeated name that the backend cannot rename, move or delete
  (Entry.Fixed: rclone) is refused as `fixed` as soon as its line is
  renamed, moved or deleted.
- In a backend that gives IDs (Entry.ID: rclone), a line is of the entry
  it showed, by its ID: a path that another entry has when the buffer of
  another reads it again gets a node of its own, and a line whose path is
  another entry's when saved is not renamed, moved or deleted (`changed`,
  checked at the plan and again just before the step).
- A buffer of a file of a backend that gives IDs writes only over the
  entry it read. When the file at the buffer's name is another entry now
  (the entry renamed or moved by another buffer of the name, or
  elsewhere, and another of its name there), its name two entries', or
  none, `:write` is refused, and the error says the way out: open the
  entry from the filer by its line (`:edit!` while the name is of one
  entry), `:saveas`, or, for a file deleted while the buffer's name is
  its name (not `a.txt@ID`), `:write!`, which makes it anew. A save that
  renames or moves the entry renames the buffer, found by that ID in its
  backend whatever name it has (`a.txt` or `a.txt@ID`), and then holds
  the ID where it went (`dst_id`); a buffer of a file in a folder moved
  follows it by the folder's spec or another the session knew it by
  (`src_also`).
- A line emptied in Insert mode (`cc<Esc>`, `S<Esc>`) keeps its hidden ID:
  it is still the line of its entry, with no name, and the save stops with
  `empty name` (or the backend's problem with an empty label) until a name
  is typed or the line is deleted with `dd`. A line yanked and put back in
  the same directory with its name unchanged (`yyp`) is a `duplicate`.
- A directory with edits inside cannot be closed. `zM` closes only the
  directories without edits and reports the rest.
- A buffer with edits can still go to `-` or another directory. There is
  one buffer per directory (open root); the old one stays hidden. Each
  buffer keeps its own history; coming back finds the edits and history as
  they were. A buffer without edits re-reads the disk when shown again (its
  history is cleared).
- Moving inside the filer (`<CR>` into a directory, the parent) reads the
  target into the same buffer when it has no edits; with edits, when
  another window shows it, or when the target is already open in another
  buffer, a new buffer. `open()` from outside always uses a buffer of its
  own (the existing one if open), so directories opened that way can be
  switched with `<C-^>`. Hidden buffers are not removed by a timer.
  (The user wanted oil.nvim's "remove hidden unchanged filer buffers after
  2 seconds"; the code does not do it now. Check the code before relying
  on either.)
- Refresh (`<Plug>(goda-filer-refresh)`) and toggling hidden files require
  the edits to be saved or undone first.
- The history is not kept in a file (`undofile` is not used).

## Opening and keys

No user command and no key to open. Open with
`goda_filer#open(spec [, opts])` (Lua: `require('goda_filer').open(spec,
opts)`) or `:edit goda-filer:///{spec}`.

A spec is `{domain}:{path}`; the domain cannot be left out.

| spec                                                       | opens                                                    |
| ---------------------------------------------------------- | -------------------------------------------------------- |
| `local:/home/me`, `local:~/src`                            | a local directory (absolute or from `~`)                 |
| `rclone:gdrive:docs`, `rclone::sftp,host=example.com:/srv` | an rclone remote (after `rclone:`, rclone's path syntax) |

Domain names are given by the configuration's `main.go` when it lists the
backends (see "Choosing domains and backends"). A spec with no domain, or
with a domain the configuration does not have, is an error and nothing
opens. Specs are normalized (`~` expanded, `.` and a trailing `/`
removed). `entry()` and `info()` return a spec split into domain, key (what
the backend keeps for the root: an rclone remote, a Git repository) and
path.

`opts.new` true opens a new buffer even if the spec is open
(`call goda_filer#open('local:~/src', #{new: v:true})`).

Keys inside the filer use Vim's normal mechanism. Every action has a
`<Plug>(goda-filer-…)` map; the default keys are only buffer-local `nmap`s
in `ftplugin/goda_filer.vim`, and only keys whose meaning Vim already has.
`let g:no_goda_filer_maps = 1` (or `g:no_plugin_maps`) turns them off. Add
or change keys in `after/ftplugin/goda_filer.vim` or a `FileType
goda_filer` autocmd with `nmap <buffer>`:

```vim
" ~/.config/nvim/after/ftplugin/goda_filer.vim
nmap <buffer> g. <Plug>(goda-filer-toggle-hidden)
nmap <buffer> <C-l> <Plug>(goda-filer-refresh)
```

`g.` toggles hidden files and `<C-g>` is the prefix of Git operations in
the author's own config: consistency of meaning over memorability.

| `<Plug>`                                                                                              | action                                                                                                |
| ----------------------------------------------------------------------------------------------------- | ----------------------------------------------------------------------------------------------------- |
| `(goda-filer-open)`                                                                                   | enter a directory (same buffer if no edits) or open a file                                            |
| `(goda-filer-toggle-or-open)`                                                                         | open/close a directory in place, or open a file                                                       |
| `(goda-filer-parent)`                                                                                 | go to the parent directory                                                                            |
| `(goda-filer-toggle)` / `(goda-filer-expand)` / `(goda-filer-collapse)` / `(goda-filer-collapse-all)` | toggle / open / close / close all                                                                     |
| `(goda-filer-expand-recursive)` / `(goda-filer-collapse-recursive)` / `(goda-filer-expand-all)`       | open all below / close all below / open all                                                           |
| `(goda-filer-system-open)`                                                                            | open with the OS default application                                                                  |
| `(goda-filer-refresh)`                                                                                | read again                                                                                            |
| `(goda-filer-toggle-hidden)`                                                                          | toggle hidden entries (the backend decides what is hidden; local and rclone: names starting with `.`) |

From Lua: `require('goda_filer').run('expand_all', buf)`: the `<Plug>`
name with `-` turned into `_`.

Directories all start closed. Each time a buffer reads the disk,
`User GodaFilerRead` fires (`data`: `{buf, spec, reason}`; reason `open`,
`reload`, `hidden`, `save`). Things to show open from the start (the Git
change list) are opened there by the user's config.

```lua
vim.api.nvim_create_autocmd('User', {
  pattern = 'GodaFilerRead',
  callback = function(a)
    if a.data.spec:match('^gitstatus:') then
      require('goda_filer').run('expand_all', a.data.buf)
    end
  end,
})
```

## Windows and appearance

The filer opens in the current window, and files open in the same window
(as netrw). Splits, tabs, floats are not this plugin's business: compose
them with Vim (`:vsplit | call goda_filer#open('local:' .. getcwd())`).
Go back with `<C-^>` or `:b#`. Window management is outside the project's
focus.

The filetype is `goda_filer`. The plugin sets on the window, only for that
buffer, `conceallevel` and `concealcursor` (to hide the IDs) and
`nofoldenable` (directories open and close as lines). Everything else
(`cursorline`, `wrap`) is the user's, in `after/ftplugin/goda_filer.lua`.

## Buffer names

A directory buffer is `goda-filer:///{spec}` (the second buffer of the same
spec `goda-filer:///2/{spec}`; a spec starts with a letter of the domain,
so digits are unambiguous). The empty authority makes every name a URI,
which LSP clients take as the document's URI. A file with no local path (a
remote file) is `goda-filer:///{spec}`; a file with a local path opens by
that path, even through `goda-filer://`. The plugin's `BufReadCmd` reads
`goda-filer://` names (both forms), so `:edit`, `:split` and sessions
(`:mksession`) work; an old-form directory name (`goda-filer://{spec}`)
gets the buffer of the new name.

`g:goda_filer_bufname` takes a Lua function receiving
`{spec, dir, local_path, n}` and returning a name (nil: default). A name
not starting with `goda-filer://` is not read by the plugin's
`BufReadCmd`: read it from your own `BufReadCmd` with
`open(spec, {buf = buf})` / `open_file(spec, {buf = buf})` (and after
`SessionLoadPost` for sessions, which name buffers without reading them).

```lua
-- Local files named relative to the working directory
vim.g.goda_filer_bufname = function(t)
  if not t.dir and t.local_path then
    return vim.fn.fnamemodify(t.local_path, ':.')
  end
end
```

`:read goda-filer:///{spec}` reads the file's contents. `:edit` of a remote
file that does not exist yet gives an empty buffer that `:write` creates
(as `:edit` of a new file). A filer buffer is saved under its own name
only (`:saveas` and `:write {other}` are refused). As file names, these
names work with the writing commands from any buffer: `:write
goda-filer:///{spec}`, `:{range}write`, `:write >>`, `:saveas` (the buffer
then edits that file), with `++opt`. `:saveas` or `:file` of a backend
file to a path makes it an ordinary buffer of that path. A backend file
moved by a save keeps its buffer under the new name; so do directory
buffers (before `GodaFilerRead` tells the new spec). A filer buffer of a
directory that is gone after a save is left as a scratch buffer
(`'buftype'` nofile); `:edit` reads it again once it exists. One save
cannot both move or delete a directory and change a buffer of it (or of a
directory inside): undo one buffer's changes, save, redo them.

A session restores one window for each filer buffer: Vim cannot give two
windows one buffer that it does not read itself. For a second window, open
a second buffer (`open()` with `new`).

A buffer the filer read can always be re-read with `:edit` and saved with
`:write`, whatever its name. A filer buffer without edits re-reads the
disk when `open()` shows it again.

### Opening from the directory buffer (`opts.replace`)

`:edit dir` first makes an empty buffer (the stand-in). To open it with
the filer instead of netrw (hijacking from `BufEnter`, `FileType`,
`BufReadCmd`), use `open(spec, {replace = that buffer})`. Netrw and, from
Neovim 0.13, the built-in directory listing nvim.dir (`runtime/plugin/dir.lua`,
`g:loaded_nvim_dir_plugin`) must be stopped by the configuration: nvim.dir
makes the stand-in its own listing (`buftype=nowrite`, `b:nvim_dir`), which
is not a stand-in any more (issue #16; the author chose to stop it in the
configuration, not to take such buffers). Replacing the
stand-in with `:edit` of another filer buffer and deleting it would leave
the window's `#` pointing at a deleted buffer, so `<C-^>` could not go
back to the buffer before `:edit dir`.

- The filer is read into the stand-in. The window's buffer does not
  change, so `#` and the jumplist stay.
- If the directory is already open in another buffer, that one is shown,
  the stand-in deleted and the window's `#` set back to the buffer before
  `:edit dir`.
- A buffer that is not the current window's, has edits, is shown in other
  windows, or is a filer buffer is not used as a stand-in (opened as
  without `replace`, and left alone).

```lua
-- Directories (nvim ., :edit dir) open in goda-filer, not netrw.
vim.g.loaded_netrwPlugin = 1
-- Neovim 0.13+: its own directory listing (nvim.dir) too.
vim.g.loaded_nvim_dir_plugin = 1
-- .zip and .sqfs open as folders, through rclone's archive backend
-- (needs the rclonefs plugin and rclone's archive backend).
vim.g.loaded_zipPlugin = 1

local function filer_spec(file)
  local path = vim.fn.fnamemodify(file, ':p')
  if vim.fn.isdirectory(path) == 1 then
    return 'local:' .. path
  end
  local ext = (path:match('%.(%w+)$') or ''):lower()
  local archive = ext == 'zip' or ext == 'sqfs'
  if archive and vim.fn.filereadable(path) == 1 then
    return "rclone::archive,remote='" .. path:gsub("'", "''") .. "':"
  end
end

local group = vim.api.nvim_create_augroup('goda_filer_hijack', {})
-- Leave the archive's bytes unread; BufEnter opens it in the filer.
vim.api.nvim_create_autocmd('BufReadCmd', {
  group = group,
  pattern = { '*.zip', '*.ZIP', '*.sqfs', '*.SQFS' },
  callback = function() end,
})
-- Read the filer into the buffer :edit made (replace), so <C-^>
-- and the jump list still work.
vim.api.nvim_create_autocmd('BufEnter', {
  group = group,
  callback = function(a)
    if vim.bo[a.buf].buftype ~= '' or a.file == '' then
      return
    end
    local spec = filer_spec(a.file)
    if not spec then
      return
    end
    vim.schedule(function()
      if vim.api.nvim_get_current_buf() == a.buf then
        require('goda_filer').open(spec, { replace = a.buf })
      end
    end)
  end,
})
```

The archive part needs the rclonefs plugin with rclone's `archive`
backend imported (`plugins/rclonefs/README.md`); without it, leave out
the archive lines. This is the setup of the README's demo, taken from the
author's dotfiles; `demo/vim/vimrc` has the directory part for Vim.

## Not bundled

Not in goda-filer; write them in your own config if needed (see
`design.md` for why):

- **Default file manager:** opening directories (`:edit .`) with
  goda-filer, and archives as directories. The `replace` example above.
- **A key to open:** `nnoremap <Leader>e <Cmd>call goda_filer#open('local:' .. getcwd())<CR>`.

## Lazy loading

Lazy loading is fine (`goda_filer#open()` loads it). With a plugin manager
where goda.vim cannot find the Go code of a plugin not loaded yet (plugins
kept in separate places, old versions kept), set goda.vim's
`g:goda#workspace` to the plugin locations; otherwise the plugin is built
with the version written in go.mod.

Loading through `require('goda_filer')` may leave goda.vim unloaded with
some managers (rsplug): open with `goda_filer#open()` there (rsplug:
`on_func`).

The binary is built in `stdpath('cache')/goda-filer/` (Vim:
`$XDG_CACHE_HOME/vim/goda-filer/`, else `~/.cache/vim/goda-filer/`). By
default the plugin's `config/` is the configuration. goda.vim rebuilds when
the sources change. An older editor is told so when the plugin loads, and
the Lua side refuses to start in it.

## Choosing domains and backends

The default `config/main.go` has only the domain `local` and the trash
(the author's decision, 2026-12-09): no rclone, no Git marks, no mounts. Every other built-in plugin is added by the user, as the
SETUP section of its help says. A configuration with all of them (the
rclone backends are whatever `main.go` imports):

```go
func main() {
	opts := godafiler.Options{
		Backends: map[string]backend.Opener{
			"local":     local.Opener(),     // spec local:/home/me
			"rclone":    rclonefs.Opener(),  // spec rclone:drive:photos
			"gitstatus": gitstatus.Opener(), // spec gitstatus:~/src/proj
			"mounts":    mount.ListOpener(), // spec mounts:
		},
		Trashes: []plugins.Trash{trash.New()},
		Markers: []plugins.Marker{git.New()},
	}
	maps.Copy(opts.Backends, gitlog.Domains{Log: "gitlog", Tree: "gittree", Changes: "gitdiff"}.Openers())
	mount.Run(opts.Backends, opts.Trashes...)
	host.Main(godafiler.Plugin(opts))
}
```

To add plugins or change domain names, copy `config/` to
`stdpath('config')/goda-filer` (or `g:goda_filer#config_dir`) and edit
`main.go`. `"gd": rclonefs.Opener()` makes the spec `gd:gdrive:docs`.
goda.vim's build runs `go mod tidy` first, so new imports (rclone) are
fetched without a manual `go get`. Backends of your own are added the same
way (`plugins.md`).

Lua parts of the plugins stay in the core repository and load whatever the
binary has: `lua/goda_filer/plugins/git.lua` (the `GodaFilerGit*` links)
is always found, and `require('goda_filer.mount')` without `mount.Run` in
the binary fails with "does not mount: add plugins/mount" (the binary then
starts as the filer and goda's host exits with "--transport is required",
which `mount.lua` recognizes).

In the copied `go.mod`, delete the last `replace` line (it is for building
inside this plugin) and run `go get github.com/gw31415/goda-filer.vim@latest`
there. With goda.vim's `g:goda#workspace` set (plugin managers that know
goda.vim set it), the plugin's installed Go code is used, whatever version
go.mod says.

The combination of backends can only be written in Go, so the default
combination lives in this plugin's `config/` as a Go module.

## Old README facts (kept here when the README was rewritten)

- One-line pitch used before: "A Neovim file manager that edits directories
  as buffers: rename, create, delete, move and copy by editing lines and
  `:write`, for local files and any rclone remote alike, through backends
  written in Go (on goda.vim)."
- Requirements stated: Neovim 0.11+ or Vim 9.2+ with `+lua`, Go 1.26+,
  goda.vim; Linux and macOS (Windows not tested).
- Install with lazy.nvim:
  `{ 'gw31415/goda-filer.vim', dependencies = { 'Shougo/goda.vim' }, build = ':call goda_filer#build()' }`;
  with other managers run `:call goda_filer#build()` once after install and update.
- The demo is `assets/demo.gif` and `assets/demo.mp4` (English subtitles,
  README.md) and `assets/demo.ja.gif`, `assets/demo.ja.mp4` (Japanese,
  README.ja.md), recorded with VHS and cut with ffmpeg by
  `demo/director.py` (the sections and how to re-record are in
  `demo/README.md`).
