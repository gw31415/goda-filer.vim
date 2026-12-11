" Internal: the line that a session written ends with
" (plugin/goda_filer.vim) calls this as the session is restored. Its name
" is kept, as sessions written already call it.

let s:vias = "require('goda_filer')._vias(_A)"
if !has('nvim')
  call goda_filer#internal#host#for_vim(s:, ['vias'])
endif

" vias: {name of a filer buffer: spec of the entry its root was entered by}.
function! goda_filer#internal#session#vias(vias) abort
  " (Not in an editor that the plugin does not start in.)
  if !exists('#goda_filer')
    return
  endif
  call luaeval(s:vias, a:vias)
endfunction
