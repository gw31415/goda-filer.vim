" goda-filer.vim: edit directories as buffers (Neovim). The Lua side is
" lua/goda_filer; this is the goda.vim side.

" Build the binary from g:goda_filer#config_dir (by default "goda-filer" in
" stdpath('config'), else the config/ of this plugin).
function! goda_filer#build() abort
  call goda_filer#internal#goda#build()
endfunction

" Open the directory spec in the current window. A spec names its backend:
" "local:/home/me", "local:~/src", "rclone:drive:photos". opts: new (a new
" buffer even when spec is open); buf (load into this buffer, for a
" BufReadCmd of your own). Same as require('goda_filer').open().
function! goda_filer#open(spec, opts = {}) abort
  call luaeval("require('goda_filer').open(_A[1], _A[2])", [a:spec, a:opts])
endfunction

" Open the file spec of a backend with no local path ("rclone:drive:a.txt")
" in the current
" window; :edit reads it again and :write writes it back. opts: buf (read into
" this buffer, for a BufReadCmd of your own). Same as
" require('goda_filer').open_file().
function! goda_filer#open_file(spec, opts = {}) abort
  call luaeval("require('goda_filer').open_file(_A[1], _A[2])", [a:spec, a:opts])
endfunction
