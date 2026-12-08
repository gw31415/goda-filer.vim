if exists('g:loaded_goda_filer') || !has('nvim-0.11')
  finish
endif
let g:loaded_goda_filer = 1

" No user commands, no default place to open and no buffer names: your config
" opens the buffer for a spec (User GodaFilerOpen, docs/details.md). Open with
" goda_filer#open(spec) (Vim) or require('goda_filer').open(spec) (Lua), from a
" map of your own:
"   nnoremap <Leader>e <Cmd>call goda_filer#open('local:' .. getcwd())<CR>

" The actions, for the maps of the filer buffers (see ftplugin/goda_filer.vim):
"   nmap <buffer> <Leader>. <Plug>(goda-filer-toggle-hidden)
for s:action in ['select', 'parent', 'toggle', 'expand', 'expand_recursive', 'expand_all', 'collapse', 'collapse_all',
      \ 'system_open', 'refresh', 'enter', 'toggle_hidden']
  execute printf('nnoremap <silent> <Plug>(goda-filer-%s) <Cmd>lua require(''goda_filer'').run(''%s'')<CR>',
        \ substitute(s:action, '_', '-', 'g'), s:action)
endfor
unlet s:action
