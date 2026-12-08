" goda-filer.vim: edit directories as buffers (Neovim). The Lua side is
" lua/goda_filer; this is the goda.vim side. :help goda-filer

" Build the binary from g:goda_filer#config_dir (by default "goda-filer" in
" stdpath('config'), else the config/ of this plugin).
function! goda_filer#build() abort
  call goda_filer#internal#goda#build()
endfunction

" The path of the binary built from the configuration, for a plugin that
" starts it for something else (as lua/goda_filer/mount.lua does).
function! goda_filer#binary() abort
  return goda_filer#internal#goda#binary()
endfunction

" Open the directory spec in the current window: "local:/home/me",
" "local:~/src", "rclone:drive:photos". Returns the buffer, or v:null.
" Same as require('goda_filer').open() (:help goda_filer.open()).
function! goda_filer#open(spec, opts = {}) abort
  return luaeval("require('goda_filer').open(_A[1], _A[2])", [a:spec, a:opts])
endfunction

" Open the file spec of a backend with no local path ("rclone:drive:a.txt").
" Returns the buffer, or v:null. Same as require('goda_filer').open_file().
function! goda_filer#open_file(spec, opts = {}) abort
  return luaeval("require('goda_filer').open_file(_A[1], _A[2])", [a:spec, a:opts])
endfunction
