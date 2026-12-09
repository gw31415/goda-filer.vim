" Internal: what the adapter of Vim (lua/goda_filer/host/vim.lua) needs of
" Vim script. The Lua interface of Vim loses the message of an error of a
" function or a command ("call_vim_function failed"): these catch it.

" '' when this editor can run goda-filer, else why not: Neovim 0.11 or
" later, or Vim 9.2 or later with +lua (the plugin checks it before it does
" anything, and lua/goda_filer/host/init.lua the same versions).
function! goda_filer#internal#host#unsupported() abort
  if has('nvim')
    return has('nvim-0.11') ? '' : 'Neovim 0.11 or later is needed'
  endif
  if !has('patch-9.2.0')
    return 'Vim 9.2 or later is needed (this is ' . (v:version / 100) . '.' . (v:version % 100) . ')'
  endif
  if !has('lua')
    return 'Vim with +lua is needed'
  endif
  return ''
endfunction

" The expressions of luaeval() in the variables names of the dict vars (s:
" of a script) made for Vim: _A and the result converted between the values
" of Vim script and those of Lua (from_vim(), to_vim()). Neovim takes them as
" they are (this script is not loaded there).
function! goda_filer#internal#host#for_vim(vars, names) abort
  for name in a:names
    let a:vars[name] = printf('require("goda_filer.host.vim")._luaeval(function(_A) return %s end, _A)', a:vars[name])
  endfor
endfunction

" [1, the result of f(args)] or [0, the error].
function! goda_filer#internal#host#call(f, args) abort
  try
    return [1, call(a:f, a:args)]
  catch
    return [0, v:exception]
  endtry
endfunction

" '' after :execute cmd, or the error.
function! goda_filer#internal#host#exe(cmd) abort
  try
    execute a:cmd
    return ''
  catch
    return v:exception
  endtry
endfunction

" Set a variable of Vim script (v:char, a global) to the value val: '' or
" the error.
function! goda_filer#internal#host#let(name, val) abort
  try
    execute 'let ' . a:name . ' = a:val'
    return ''
  catch
    return v:exception
  endtry
endfunction

" Whether the option name is a boolean (:set name? says "name" or
" "noname").
function! goda_filer#internal#host#is_bool(name) abort
  return execute('set ' . a:name . '?') =~# '^\_s*\(no\)\=' . a:name . '\_s*$'
endfunction

" A key typed in a popup (the window that asks before a save): a map of
" its buffer runs in it, as it would in a window that is entered (a map of
" one key: the keys come one by one), a key that scrolls scrolls, and any
" other key is eaten. ('mapping' of the popup is off, so that the maps of
" the user do not take its keys; it is on for the map, as :normal follows
" it too.)
let s:scroll = ["j", "k", "\<Down>", "\<Up>", "\<C-E>", "\<C-Y>", "\<C-D>",
      \ "\<C-U>", "\<C-F>", "\<C-B>", "\<PageDown>", "\<PageUp>", "G"]
function! goda_filer#internal#host#popup_key(win, key) abort
  let m = {}
  call win_execute(a:win, 'let m = maparg(keytrans(a:key), "n", 0, 1)')
  if get(m, 'buffer', 0)
    call popup_setoptions(a:win, #{mapping: 1})
    try
      call win_execute(a:win, 'normal ' . a:key)
    finally
      if !empty(popup_getpos(a:win))
        call popup_setoptions(a:win, #{mapping: 0})
      endif
    endtry
  elseif index(s:scroll, a:key) >= 0
    call win_execute(a:win, 'normal! ' . a:key)
  endif
  return 1
endfunction

" The jobs of spawn_detached(), by number: a Job does not reach Lua.
let s:jobs = {}
let s:next_job = 0

" Start the job argv with opts (job_start()): its number, or -1.
function! goda_filer#internal#host#job_start(argv, opts) abort
  try
    let job = job_start(a:argv, a:opts)
  catch
    return -1
  endtry
  if job_status(job) ==# 'fail'
    return -1
  endif
  let s:next_job += 1
  let s:jobs[s:next_job] = job
  return s:next_job
endfunction

" Stop reading the output of the job n.
function! goda_filer#internal#host#job_stop_reading(n) abort
  if has_key(s:jobs, a:n)
    silent! call job_setoptions(s:jobs[a:n], #{out_cb: '', err_cb: ''})
  endif
endfunction

" The job n is done.
function! goda_filer#internal#host#job_done(n) abort
  silent! call remove(s:jobs, a:n)
endfunction
