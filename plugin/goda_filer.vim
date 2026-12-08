" goda-filer.vim: edit directories as buffers. :help goda-filer
if exists('g:loaded_goda_filer')
  finish
endif
let g:loaded_goda_filer = 1
if !has('nvim-0.11')
  echohl WarningMsg
  echomsg 'goda-filer.vim: Neovim 0.11 or later is needed'
  echohl None
  finish
endif

" No user commands and no global maps: open with goda_filer#open(spec)
" (Vim) or require('goda_filer').open(spec) (Lua), or :edit
" goda-filer://{spec}, from a map of your own:
"   nnoremap <Leader>e <Cmd>call goda_filer#open('local:' .. getcwd())<CR>

" The buffers named goda-filer://{spec}: the filer reads them (a directory
" or a file of a backend with no local path), when :edit opens one and
" when a session restores them (only then is lua/goda_filer loaded);
" :read reads such a file, and :write, :saveas and :write >> write one.
augroup goda_filer
  autocmd!
  autocmd BufReadCmd goda-filer://* ++nested
        \ call luaeval("require('goda_filer')._read(_A)", str2nr(expand('<abuf>')))
  autocmd FileReadCmd goda-filer://* ++nested
        \ call luaeval("require('goda_filer')._file_read(_A[1], _A[2])", [expand('<amatch>'), v:cmdarg])
  autocmd BufWriteCmd goda-filer://* ++nested
        \ call luaeval("require('goda_filer')._write(_A[1], _A[2], 1, _A[3])",
        \ [str2nr(expand('<abuf>')), expand('<amatch>'), line('$')])
  autocmd FileWriteCmd goda-filer://* ++nested
        \ call luaeval("require('goda_filer')._write(_A[1], _A[2], _A[3], _A[4])",
        \ [str2nr(expand('<abuf>')), expand('<amatch>'), line("'["), line("']")])
  autocmd FileAppendCmd goda-filer://* ++nested
        \ call luaeval("require('goda_filer')._write(_A[1], _A[2], _A[3], _A[4], true)",
        \ [str2nr(expand('<abuf>')), expand('<amatch>'), line("'["), line("']")])
  " The name a buffer had before a :file or :saveas of this command, to
  " give it back when :saveas is refused (E13): cleared once the command
  " is done.
  autocmd BufFilePre * call s:renamed(str2nr(expand('<abuf>')))
  autocmd SessionLoadPost * ++nested
        \ if !empty(filter(getwininfo(), {_, w -> bufname(w.bufnr) =~# '^goda-filer://'}))
        \ | call luaeval("require('goda_filer')._restore()") | endif
augroup END

function s:renamed(buf) abort
  if !exists('g:goda_filer#internal#renamed')
    let g:goda_filer#internal#renamed = {}
    call timer_start(0, {-> execute('unlet! g:goda_filer#internal#renamed')})
  endif
  let g:goda_filer#internal#renamed[a:buf] = bufname(a:buf)
  " Renamed by a command (not by 'cpoptions' F, which has no BufFilePre).
  call setbufvar(a:buf, 'goda_filer_renamed', 1)
endfunction

" The actions, for the maps of the filer buffers (ftplugin/goda_filer.vim):
"   nmap <buffer> g. <Plug>(goda-filer-toggle-hidden)
for s:action in ['open', 'toggle_or_open', 'parent', 'toggle', 'expand', 'expand_recursive',
      \ 'expand_all', 'collapse', 'collapse_recursive', 'collapse_all', 'system_open', 'refresh',
      \ 'toggle_hidden']
  execute printf('nnoremap <silent> <Plug>(goda-filer-%s) <Cmd>lua require(''goda_filer'').run(''%s'')<CR>',
        \ substitute(s:action, '_', '-', 'g'), s:action)
endfor
unlet s:action

" The answers of the window that confirms a save
" (ftplugin/goda_filer_confirm.vim).
nnoremap <silent> <Plug>(goda-filer-confirm-yes) <Cmd>lua require('goda_filer.confirm').answer(true)<CR>
nnoremap <silent> <Plug>(goda-filer-confirm-no) <Cmd>lua require('goda_filer.confirm').answer(false)<CR>
