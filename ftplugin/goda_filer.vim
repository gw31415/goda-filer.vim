" The default maps of a filer buffer: only keys whose meaning Vim already
" has (netrw's <CR> and -, the z commands of folds, gx). Turn them off with
" g:no_goda_filer_maps (or g:no_plugin_maps), and map the
" <Plug>(goda-filer-...) maps of plugin/goda_filer.vim yourself, in
" after/ftplugin/goda_filer.vim or a FileType autocmd (:help
" goda-filer-maps).
if exists('b:did_ftplugin')
  finish
endif
let b:did_ftplugin = 1

" A line is one entry: it is not broken as it is typed.
setlocal textwidth=0 wrapmargin=0
let b:undo_ftplugin = 'setlocal textwidth< wrapmargin<'

if exists('g:no_plugin_maps') || exists('g:no_goda_filer_maps')
  finish
endif

nmap <buffer> <nowait> <CR> <Plug>(goda-filer-open)
nmap <buffer> <nowait> - <Plug>(goda-filer-parent)
nmap <buffer> <nowait> za <Plug>(goda-filer-toggle)
nmap <buffer> <nowait> zo <Plug>(goda-filer-expand)
nmap <buffer> <nowait> zO <Plug>(goda-filer-expand-recursive)
nmap <buffer> <nowait> zR <Plug>(goda-filer-expand-all)
nmap <buffer> <nowait> zc <Plug>(goda-filer-collapse)
nmap <buffer> <nowait> zC <Plug>(goda-filer-collapse-recursive)
nmap <buffer> <nowait> zM <Plug>(goda-filer-collapse-all)
nmap <buffer> <nowait> gx <Plug>(goda-filer-system-open)

let b:undo_ftplugin .= '| silent! nunmap <buffer> <CR>'
      \ . '| silent! nunmap <buffer> -'
      \ . '| silent! nunmap <buffer> za'
      \ . '| silent! nunmap <buffer> zo'
      \ . '| silent! nunmap <buffer> zO'
      \ . '| silent! nunmap <buffer> zR'
      \ . '| silent! nunmap <buffer> zc'
      \ . '| silent! nunmap <buffer> zC'
      \ . '| silent! nunmap <buffer> zM'
      \ . '| silent! nunmap <buffer> gx'
