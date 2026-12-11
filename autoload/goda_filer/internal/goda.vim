" Internal: the plugin "filer" of the binary built from the configuration.

" Bump with godafiler.ScriptVersion (Go) when the requests change.
let s:version = 11
let s:goda = v:null
let s:root = expand('<sfile>:p:h:h:h:h')
" The calls of the Lua side (in Vim, made by host.vim).
let s:marks = "require('goda_filer')._marks(_A)"
let s:adopted = "require('goda_filer')._adopted(_A[1], _A[2])"
let s:applied = "require('goda_filer')._applied(_A[1], _A[2], _A[3])"
let s:progress = "require('goda_filer')._progress(_A[1], _A[2], _A[3], _A[4])"
let s:listed = "require('goda_filer')._listed(_A[1], _A[2], _A[3])"
let s:listed_part = "require('goda_filer')._listed_part(_A[1], _A[2])"
if !has('nvim')
  call goda_filer#internal#host#for_vim(s:, ['marks', 'adopted', 'applied', 'progress', 'listed', 'listed_part'])
endif

function! s:goda() abort
  if s:goda is v:null
    let opts = #{
          \ version: s:version,
          \ module: 'github.com/gw31415/goda-filer.vim',
          \ status: v:false,
          \ }
    " The configuration of the user when there is one, else that of this
    " plugin (the local files and the trash).
    if !has_key(g:, 'goda_filer#config_dir')
          \ && !isdirectory((has('nvim') ? stdpath('config') : expand('~/.vim')) . '/goda-filer')
      let opts.dir = s:root . '/config'
    endif
    if !exists('*goda#configured#new')
      runtime autoload/goda/configured.vim
    endif
    if !exists('*goda#configured#new')
      throw 'goda.vim is not installed or not on ''runtimepath'' (https://github.com/Shougo/goda.vim)'
    endif
    let s:goda = goda#configured#new('filer', opts)
    call s:goda.register()
  endif
  return s:goda
endfunction

function! goda_filer#internal#goda#build() abort
  call s:goda().build()
  call s:goda().register()
endfunction

" The binary built from the configuration (goda_filer#binary()).
function! goda_filer#internal#goda#binary() abort
  return s:goda().binary()
endfunction

" A request of the Lua side; with wait, no g:goda#request_timeout (it reads
" or writes a backend, which may be a slow remote).
function! goda_filer#internal#goda#request(method, args, wait = v:false) abort
  call s:goda()
  return call(a:wait ? 'goda#request_wait' : 'goda#request', ['filer', a:method] + a:args)
endfunction

" How far the plan being applied is (filer.Options.Progress).
function! goda_filer#internal#goda#progress(plan, done, total, op) abort
  call luaeval(s:progress, [a:plan, a:done, a:total, a:op])
endfunction

" The plan is applied: what it did, or an error.
function! goda_filer#internal#goda#applied(plan, result, error) abort
  call luaeval(s:applied, [a:plan, a:result, a:error])
endfunction

" A listing done in the background (the request list answered that it was
" pending): its result, or an error.
function! goda_filer#internal#goda#listed(seq, result, error) abort
  call luaeval(s:listed, [a:seq, a:result, a:error])
endfunction

" A part of a listing pending, as it came: {lines, ordered, root} (root:
" the root opened, once, for a listing of kind "open"). The listing
" itself comes after its parts, by listed().
function! goda_filer#internal#goda#listed_part(seq, part) abort
  call luaeval(s:listed_part, [a:seq, a:part])
endfunction

" An entry made the host of the root that buf shows (adopt): the root as it
" is now, with its new parent.
function! goda_filer#internal#goda#adopted(buf, root) abort
  call luaeval(s:adopted, [a:buf, a:root])
endfunction

" The marks that a late marker of the Go side gave after the listing
" (filer.MarkUpdate: [{id, mark}]), sent with Host.Notify.
function! goda_filer#internal#goda#marks(updates) abort
  call luaeval(s:marks, a:updates)
endfunction
