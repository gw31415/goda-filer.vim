" Internal: the line that a session written ends with
" (plugin/goda_filer.vim) calls restore() as the session is restored; vias()
" is kept for sessions written by earlier versions. Their names are kept, as
" sessions written already call them.

let s:restore = "require('goda_filer')._restore(_A)"
if !has('nvim')
  call goda_filer#internal#host#for_vim(s:, ['restore'])
endif

" state: what the session kept of the filer (M._session_state).
function! goda_filer#internal#session#restore(state) abort
  " (Not in an editor that the plugin does not start in.)
  if !exists('#goda_filer') || type(a:state) != v:t_dict
    return
  endif
  call luaeval(s:restore, a:state)
endfunction

" What the line of a session written by an earlier version calls: vias,
" {name of a filer buffer: spec of the entry its root was entered by}.
function! goda_filer#internal#session#vias(vias) abort
  call goda_filer#internal#session#restore({'vias': a:vias})
endfunction
