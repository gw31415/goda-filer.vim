" The default maps of the window that confirms a save: y to save, n, q and
" <Esc> not to. Turn them off with g:no_goda_filer_maps (or
" g:no_plugin_maps), and map <Plug>(goda-filer-confirm-yes) and
" <Plug>(goda-filer-confirm-no) yourself (:help goda-filer-confirm).
if exists('b:did_ftplugin')
  finish
endif
let b:did_ftplugin = 1

let b:undo_ftplugin = ''

if exists('g:no_plugin_maps') || exists('g:no_goda_filer_maps')
  finish
endif

nmap <buffer> <nowait> y <Plug>(goda-filer-confirm-yes)
nmap <buffer> <nowait> n <Plug>(goda-filer-confirm-no)
nmap <buffer> <nowait> q <Plug>(goda-filer-confirm-no)
nmap <buffer> <nowait> <Esc> <Plug>(goda-filer-confirm-no)

let b:undo_ftplugin = 'silent! nunmap <buffer> y'
      \ . '| silent! nunmap <buffer> n'
      \ . '| silent! nunmap <buffer> q'
      \ . '| silent! nunmap <buffer> <Esc>'
