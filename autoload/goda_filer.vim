" goda-filer.vim: edit directories as buffers (Neovim). The Lua side is
" lua/goda_filer; this is the goda.vim side.

" Build the binary from g:goda_filer#config_dir (by default "goda-filer" in
" stdpath('config'), else the config/ of this plugin).
function! goda_filer#build() abort
  call goda_filer#internal#goda#build()
endfunction

" Open the directory spec in the current window, in the buffer your config
" opens for it (User GodaFilerOpen). A spec names its backend:
" "local:/home/me", "local:~/src", "rclone:drive:photos". opts: new (ask for
" a new buffer even when spec is open); buf (load into this buffer, for a
" BufReadCmd of your own). Same as require('goda_filer').open().
function! goda_filer#open(spec, opts = {}) abort
  call luaeval("require('goda_filer').open(_A[1], _A[2])", [a:spec, a:opts])
endfunction

" Read the file spec of a backend with no local path ("rclone:drive:a.txt")
" into opts.buf (for a BufReadCmd of your own); :edit reads it again and
" :write writes it back. Without opts.buf, your config opens it (User
" GodaFilerOpen). Same as require('goda_filer').open_file().
function! goda_filer#open_file(spec, opts = {}) abort
  call luaeval("require('goda_filer').open_file(_A[1], _A[2])", [a:spec, a:opts])
endfunction

" The problems that keep the edits of buffer buf (0: the current one) from
" being saved, as goda-filer last checked them: a list of dicts in the shape
" of LSP diagnostics (line, col, end_col: 0-based, bytes; severity, code,
" message, related). Without buf, those of every filer buffer, by buffer
" number. User GodaFilerProblems says they changed. Same as
" require('goda_filer').problems().
function! goda_filer#problems(...) abort
  if a:0
    return luaeval("require('goda_filer').problems(_A)", a:1)
  endif
  " (A dict has string keys.)
  let all = {}
  for [buf, list] in luaeval("vim.tbl_map(function(b) return {b, require('goda_filer').problems(b)} end, vim.tbl_keys(require('goda_filer').problems()))")
    let all[buf] = list
  endfor
  return all
endfunction
