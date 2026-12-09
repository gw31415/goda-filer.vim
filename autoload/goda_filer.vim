" goda-filer.vim: edit directories as buffers (Neovim, Vim). The Lua side is
" lua/goda_filer; this is the goda.vim side. :help goda-filer

" The calls of the Lua side (in Vim, made by
" autoload/goda_filer/internal/host.vim).
let s:open = "require('goda_filer')._both('open', _A[1], _A[2])"
let s:open_file = "require('goda_filer')._both('open_file', _A[1], _A[2])"
if !has('nvim')
  call goda_filer#internal#host#for_vim(s:, ['open', 'open_file'])
endif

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
" "local:~/src", "rclone:drive:photos". Returns the buffer, or v:null after
" an error message, as a command would. require('goda_filer').open() is the
" same, but returns the error (:help goda_filer.open()).
function! goda_filer#open(spec, opts = {}) abort
  return s:told(luaeval(s:open, [a:spec, a:opts]))
endfunction

" Open the file spec of a backend with no local path ("rclone:drive:a.txt").
" Returns the buffer, or v:null after an error message.
function! goda_filer#open_file(spec, opts = {}) abort
  return s:told(luaeval(s:open_file, [a:spec, a:opts]))
endfunction

" The buffer of [buf] or [v:null, error]: the error is told.
function! s:told(res) abort
  if a:res[0] is v:null
    echohl ErrorMsg
    echomsg 'goda-filer: ' .. a:res[1]
    echohl None
  endif
  return get(a:res, 0, v:null)
endfunction
