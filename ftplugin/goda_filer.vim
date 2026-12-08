" The filer buffers map no key: every action is a <Plug>(goda-filer-...) map
" of plugin/goda_filer.vim, mapped by the user in
" after/ftplugin/goda_filer.vim or a FileType autocmd (:help
" goda-filer-maps, which has a set to copy).
if exists('b:did_ftplugin')
  finish
endif
let b:did_ftplugin = 1

let b:undo_ftplugin = ''
