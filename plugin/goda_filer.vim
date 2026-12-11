" goda-filer.vim: edit directories as buffers. :help goda-filer
if exists('g:loaded_goda_filer')
  finish
endif
let g:loaded_goda_filer = 1
" The versions: here and in lua/goda_filer/host/init.lua, which refuses to
" start the Lua side in an older editor.
let s:unsupported = has('nvim') ? (has('nvim-0.11') ? '' : 'Neovim 0.11 or later is needed')
      \ : !has('patch-9.2.0') ? 'Vim 9.2 or later is needed (this is ' . v:version / 100 . '.' . v:version % 100 . ')'
      \ : !has('lua') ? 'Vim with +lua is needed' : ''
if s:unsupported !=# ''
  echohl WarningMsg
  echomsg 'goda-filer.vim: ' . s:unsupported
  echohl None
  finish
endif

" No user commands and no global maps: open with goda_filer#open(spec)
" (Vim) or require('goda_filer').open(spec) (Lua), or :edit
" goda-filer://{spec}, from a map of your own:
"   nnoremap <Leader>e <Cmd>call goda_filer#open('local:' .. getcwd())<CR>

" The calls of the Lua side (in Vim, made by
" autoload/goda_filer/internal/host.vim).
let s:read = "require('goda_filer')._read(_A)"
let s:file_read = "require('goda_filer')._file_read(_A[1], _A[2])"
let s:write_buf = "require('goda_filer')._write(_A[1], _A[2], 1, _A[3])"
let s:write = "require('goda_filer')._write(_A[1], _A[2], _A[3], _A[4])"
let s:write_append = "require('goda_filer')._write(_A[1], _A[2], _A[3], _A[4], true)"
let s:restore = "require('goda_filer')._restore(_A)"
let s:session = "require('goda_filer')._session_state()"
if !has('nvim')
  call goda_filer#internal#host#for_vim(s:, ['read', 'file_read', 'write_buf', 'write', 'write_append', 'restore', 'session'])
endif

" The buffers named goda-filer://{spec}: the filer reads them (a directory
" or a file of a backend with no local path), when :edit opens one and
" when a session restores them (only then is lua/goda_filer loaded);
" :read reads such a file, and :write, :saveas and :write >> write one.

augroup goda_filer
  autocmd!
  autocmd BufReadCmd goda-filer://* ++nested
        \ call luaeval(s:read, str2nr(expand('<abuf>')))
  autocmd FileReadCmd goda-filer://* ++nested
        \ call luaeval(s:file_read, [expand('<amatch>'), v:cmdarg])
  autocmd BufWriteCmd goda-filer://* ++nested
        \ call luaeval(s:write_buf,
        \ [str2nr(expand('<abuf>')), expand('<amatch>'), line('$')])
  autocmd FileWriteCmd goda-filer://* ++nested
        \ call luaeval(s:write,
        \ [str2nr(expand('<abuf>')), expand('<amatch>'), line("'["), line("']")])
  autocmd FileAppendCmd goda-filer://* ++nested
        \ call luaeval(s:write_append,
        \ [str2nr(expand('<abuf>')), expand('<amatch>'), line("'["), line("']")])
  " The name a buffer had before a :file or :saveas of this command, to
  " give it back when :saveas is refused (E13): cleared once the command
  " is done.
  autocmd BufFilePre * call s:renamed(str2nr(expand('<abuf>')))
  autocmd SessionLoadPost * ++nested call s:session_loaded()
  " A session written (:mksession): what it does not keep of the filer
  " goes at its end (the entries the roots of its filer buffers were
  " entered by, |goda-filer-nest|, and the cursor and the view of their
  " windows), given back as it is restored.
  if exists('##SessionWritePre')
    autocmd SessionWritePre * let s:session_pre = 1
  endif
  autocmd SessionWritePost * call s:session_written()
augroup END

function s:session_written() abort
  " Vim gives SessionWritePost after :mkview, :mkvimrc and a :mksession
  " that failed too (Neovim gives SessionWritePre only before a session is
  " written), and sets v:this_session only when it writes one: only a
  " session file just written, which ends with its modeline, is added to.
  let pre = !exists('##SessionWritePre') || get(s:, 'session_pre', 0)
  let s:session_pre = 0
  let file = v:this_session
  if !pre || file ==# '' || !filewritable(file) || getftime(file) < localtime() - 2
        \ || get(readfile(file, '', -1), 0, '') !~# '^["#] vim: set ft=vim :$'
        \ || !luaeval("package.loaded['goda_filer'] ~= nil")
    return
  endif
  let state = luaeval(s:session)
  if empty(state)
    return
  endif
  " One line, of both legacy Vim script and Vim9 script (a session of Vim
  " may be either), that only keeps it, for SessionLoadPost: the plugin
  " may be loaded only then (lazily, on SessionLoadPost), and the windows
  " of the session are all made by then.
  call writefile(['silent! call extend(g:, {"goda_filer#internal#session": json_decode('
        \ . string(json_encode(state)) . ')})'], file, 'a')
endfunction

" A session restored: what it kept of the filer given back, and the filer
" buffers of its windows read.
function s:session_loaded() abort
  let state = get(g:, 'goda_filer#internal#session', {})
  unlet! g:goda_filer#internal#session
  if type(state) != v:t_dict
    let state = {}
  endif
  if empty(state) && empty(filter(getwininfo(), {_, w -> bufname(w.bufnr) =~# '^goda-filer://'}))
    return
  endif
  call luaeval(s:restore, state)
endfunction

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
