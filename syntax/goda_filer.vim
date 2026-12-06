if exists('b:current_syntax')
  finish
endif
" The ID of a line ("/12 "), hidden.
syntax match GodaFilerId /^\s*\zs\/\d\+ / conceal
syntax match GodaFilerDirectory /[^/ ][^/]*\/$/
highlight default link GodaFilerDirectory Directory
let b:current_syntax = 'goda_filer'
