if exists('g:loaded_goda_filer') || !has('nvim-0.11')
  finish
endif
let g:loaded_goda_filer = 1

" :GodaFiler [dir]   open a directory (the current one by default)
" :GodaFiler! [dir]  in a new buffer even when it is open
command! -bang -nargs=? -complete=dir GodaFiler
      \ lua require('goda_filer').open(<q-args>, { new = ('<bang>' == '!') })

" :GodaFilerUndoWrite  undo the last save: u in each buffer it saved, then
"                     :write
command! GodaFilerUndoWrite lua require('goda_filer').undo_write()

augroup goda_filer
  autocmd!
  autocmd BufReadCmd goda-filer://* lua require('goda_filer')._reopen(tonumber(vim.fn.expand('<abuf>')))
  autocmd BufReadCmd goda-filer-file://* lua require('goda_filer')._read_file(tonumber(vim.fn.expand('<abuf>')))
  autocmd BufWriteCmd goda-filer-file://* lua require('goda_filer')._write_file(tonumber(vim.fn.expand('<abuf>')))
augroup END
