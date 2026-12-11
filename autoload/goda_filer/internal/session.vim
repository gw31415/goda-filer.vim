" Internal: the line that a session written by an earlier version ended
" with called this (plugin/goda_filer.vim writes another line now). Kept,
" as those sessions call it: what it gives is kept for SessionLoadPost, as
" the line written now keeps it.

" vias: {name of a filer buffer: spec of the entry its root was entered by}.
function! goda_filer#internal#session#vias(vias) abort
  let g:goda_filer#internal#session = {'vias': a:vias}
endfunction
