" The default maps of a filer buffer: only keys whose meaning Vim already
" has (netrw, folds, gx). Turn them off with g:no_goda_filer_maps (or
" g:no_plugin_maps), and map the <Plug>(goda-filer-...) maps of
" plugin/goda_filer.vim yourself, in after/ftplugin/goda_filer.vim or a
" FileType autocmd.
if exists('b:did_ftplugin')
  finish
endif
let b:did_ftplugin = 1

let b:undo_ftplugin = ''

if exists('g:no_plugin_maps') || exists('g:no_goda_filer_maps')
  finish
endif

nmap <buffer> <nowait> <CR> <Plug>(goda-filer-select)
nmap <buffer> <nowait> - <Plug>(goda-filer-parent)
nmap <buffer> <nowait> za <Plug>(goda-filer-toggle)
nmap <buffer> <nowait> zo <Plug>(goda-filer-expand)
nmap <buffer> <nowait> zO <Plug>(goda-filer-expand-recursive)
nmap <buffer> <nowait> zR <Plug>(goda-filer-expand-all)
nmap <buffer> <nowait> zc <Plug>(goda-filer-collapse)
nmap <buffer> <nowait> zM <Plug>(goda-filer-collapse-all)
nmap <buffer> <nowait> gx <Plug>(goda-filer-system-open)
nmap <buffer> <nowait> <C-l> <Plug>(goda-filer-refresh)

let b:undo_ftplugin = 'silent! nunmap <buffer> <CR>'
      \ . '| silent! nunmap <buffer> -'
      \ . '| silent! nunmap <buffer> za'
      \ . '| silent! nunmap <buffer> zo'
      \ . '| silent! nunmap <buffer> zO'
      \ . '| silent! nunmap <buffer> zR'
      \ . '| silent! nunmap <buffer> zc'
      \ . '| silent! nunmap <buffer> zM'
      \ . '| silent! nunmap <buffer> gx'
      \ . '| silent! nunmap <buffer> <C-l>'
