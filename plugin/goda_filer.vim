if exists('g:loaded_goda_filer') || !has('nvim-0.11')
  finish
endif
let g:loaded_goda_filer = 1

" No user commands. Open with goda_filer#open() (Vim), require('goda_filer').open()
" (Lua), or a map of your own to this one (the current directory):
"   nmap <Leader>e <Plug>(goda-filer-open)
nnoremap <silent> <Plug>(goda-filer-open) <Cmd>call goda_filer#open()<CR>

" The actions, for the maps of the filer buffers (see ftplugin/goda_filer.vim):
"   nmap <buffer> <Leader>. <Plug>(goda-filer-toggle-hidden)
for s:action in ['select', 'parent', 'toggle', 'collapse', 'collapse_all',
      \ 'system_open', 'refresh', 'enter', 'toggle_hidden']
  execute printf('nnoremap <silent> <Plug>(goda-filer-%s) <Cmd>lua require(''goda_filer'').run(''%s'')<CR>',
        \ substitute(s:action, '_', '-', 'g'), s:action)
endfor
unlet s:action

augroup goda_filer
  autocmd!
  autocmd BufReadCmd goda-filer://* lua require('goda_filer')._reopen(tonumber(vim.fn.expand('<abuf>')))
  autocmd BufReadCmd goda-filer-file://* lua require('goda_filer')._read_file(tonumber(vim.fn.expand('<abuf>')))
  autocmd BufWriteCmd goda-filer-file://* lua require('goda_filer')._write_file(tonumber(vim.fn.expand('<abuf>')))
augroup END
