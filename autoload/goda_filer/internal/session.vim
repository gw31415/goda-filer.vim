" Internal: the lines that a session written ends with
" (plugin/goda_filer.vim) call this as the session is restored.

let s:vias = "require('goda_filer')._vias(_A)"
if !has('nvim')
  call goda_filer#internal#host#for_vim(s:, ['vias'])
endif

" vias: {name of a filer buffer: spec of the entry its root was entered by}.
function! goda_filer#internal#session#vias(vias) abort
  call luaeval(s:vias, a:vias)
endfunction
