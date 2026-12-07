if exists('g:loaded_goda_filer') || !has('nvim-0.11')
  finish
endif
let g:loaded_goda_filer = 1

" :GodaFiler [dir]   open a directory (the current one by default)
" :GodaFiler! [dir]  in a new buffer even when it is open
command! -bang -nargs=? -complete=dir GodaFiler
      \ lua require('goda_filer').open(<q-args>, { new = ('<bang>' == '!') })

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

" g:goda_filer_default_explorer: open a directory buffer (":edit .",
" "nvim dir") in the filer, in place of netrw. Set it before this file is
" sourced. The other options are read when used (lua/goda_filer/config.lua).
if get(g:, 'goda_filer_default_explorer', 0)
  if exists('g:loaded_netrwPlugin')
    " netrw is loaded (or turned off): stop it opening directories.
    silent! autocmd! FileExplorer
  else
    let g:loaded_netrw = 1
    let g:loaded_netrwPlugin = 1
  endif
  augroup goda_filer_explorer
    autocmd!
    autocmd BufEnter * if isdirectory(expand('<afile>')) && &buftype ==# ''
          \ | execute 'lua require(''goda_filer'')._hijack(' . expand('<abuf>') . ')'
          \ | endif
    autocmd VimEnter * ++once if isdirectory(expand('%')) && &buftype ==# ''
          \ | execute 'lua require(''goda_filer'')._hijack(' . bufnr() . ')'
          \ | endif
  augroup END
  " Sourced late (lazy loading): the current buffer was entered before.
  if v:vim_did_enter && isdirectory(expand('%')) && &buftype ==# ''
    lua require('goda_filer')._hijack(vim.api.nvim_get_current_buf())
  endif
endif
