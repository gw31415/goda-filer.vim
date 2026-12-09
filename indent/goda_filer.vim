" The indent of a filer buffer: one level is two spaces, and a line opened
" with o on an open directory goes into it (even an empty one), as p puts
" lines there. Other new lines keep the indent ('autoindent').
if exists('b:did_indent')
  finish
endif
let b:did_indent = 1

if has('nvim')
  setlocal indentexpr=v:lua.require'goda_filer'._indent()
else
  setlocal indentexpr=luaeval(\"require'goda_filer'._indent()\")
endif
setlocal indentkeys=o,O
" A tab is read as one level: keep the indent in spaces.
setlocal expandtab shiftwidth=2 autoindent

let b:undo_indent = 'setlocal indentexpr< indentkeys< expandtab< shiftwidth< autoindent<'
