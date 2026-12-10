# goda-filer in Vim

For AI agents. Vim 9.2+ with `+lua` (tested with LuaJIT and Lua 5.4) is
supported through an adapter. The Lua side reaches the editor only through
`require('goda_filer.host')`: an interface of its own
(`lua/goda_filer/host/meta.lua`), in the words of neither editor, with an
adapter for each (`host/nvim.lua`, `host/vim.lua`; `host/init.lua` picks
one). Where both editors have a way to say something, the one Vim script
and Ex commands share is taken: buffers and windows by number (0 the
current), lines from 1 with both ends included, columns as byte offsets
from 0. `go test ./test` checks every adapter field against each editor's
Lua API (`TestLuaNvimAdapter`, `TestLuaVimAdapter`) and that nothing else
names the global `vim` (`TestLuaEditorBoundary`).

In Vim, `plugin/goda_filer.vim` and `autoload/goda_filer.vim` route the
`luaeval()` calls through `autoload/goda_filer/internal/host.vim`.
`'encoding'` must be `utf-8`.

## Differences from Neovim (user-visible)

- No language client of its own (by decision: LSP only, no UI of the
  adapter's own). With `g:goda_filer_lsp` true (default) the server runs
  and the user connects a client: coc.nvim with `additionalSchemes`
  (`:help goda-filer-lsp-clients`); yegappan/lsp, vim-lsp and ALE treat a
  name with a scheme as remote and do not connect. With it false, the
  problems are text properties after their lines (the fallback, as
  `vim.diagnostic` is in Neovim). `test/vim/lsp_client.vim` is a client
  of Vim's LSP channels used by the e2e test.
- The hidden IDs are hidden by the syntax only: with `'syntax'` off they
  show.
- `ZZ` is not detected (no `on_typed` in the Vim adapter), so `ZZ` in a
  filer buffer saves, and the window stays. `:wq` and `:x` do close (see
  `behavior.md`).
- The window that asks before a save (and the one that reports a failure)
  is a popup whose long lines wrap. Its keys are the one-key maps of its
  buffer (ftplugin `goda_filer_confirm`), plus `j`, `k`, `CTRL-E`,
  `CTRL-Y`, `CTRL-D`, `CTRL-U`, `CTRL-F`, `CTRL-B`, `G` to scroll. Any
  other key is eaten (no `:`); `CTRL-C` closes it, which is "no". The one
  that reports a failure of a background save takes Normal-mode keys only.
  Without `:filetype plugin on` its buffer has no maps: only `CTRL-C`.
- Without LuaJIT (its ffi), whether a mount is alive is told by its
  process id, not its lock.
- A global variable holds a Funcref only under a capitalized name (E704):
  set `g:Goda_filer_bufname` or `g:Goda_filer_confirm` instead of
  `g:goda_filer_bufname` / `g:goda_filer_confirm`, or set those from Lua:
  `require('goda_filer.host').g.goda_filer_bufname = function(t) ... end`.
- The messages of the filer (a long save started and ended, a directory
  that changed under a buffer with edits) are `:echomsg` lines (the
  adapter's `notify`); in Neovim they go to `vim.notify()`. The timer of
  `host.defer` is `timer_start()`.
- The data of the User events reaches only callbacks added with
  `require('goda_filer.host').autocmd()`.
- Lua examples in the help use Neovim's API. In Vim, write them with
  `require('goda_filer.host')`, which both editors have: `buf_name(buf)` for
  `nvim_buf_get_name()`, `autocmd()` for `nvim_create_autocmd()` (a group
  by name, from `augroup()`), `get_lines(buf, first, last)` with lines from
  1, and `vim.bo`, `vim.g` and the rest as `bo`, `g`, … (see
  `host/meta.lua`).
- The configuration module is looked for in `~/.vim/goda-filer` instead
  of `stdpath('config')`.
- The binary is built in `$XDG_CACHE_HOME/vim/goda-filer/`, else
  `~/.cache/vim/goda-filer/`.

## Notes for the code

- `watch_lines` is `listener_add()`, which Vim calls late (before a
  redraw); `get_lines` flushes it first. So a change the filer makes out of
  the user's edits (a directory opened, the lines of a listing put in:
  `reconcile`) ends with `settle()`, whose `lines_of()` flushes the
  listener into the old rows before they are dropped: the merge is never
  taken for an edit of the user's.
- `mode()` of Vim is what `host.mode()` gives; the merges of a listing
  wait for `n` (and no command-line window), as in Neovim.
