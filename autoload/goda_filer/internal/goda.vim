" Internal: the plugin "filer" of the binary built from the configuration.

" Bump with godafiler.ScriptVersion (Go) when the requests change.
let s:version = 3
let s:goda = v:null
let s:root = expand('<sfile>:p:h:h:h:h')

function! s:goda() abort
  if s:goda is v:null
    let opts = #{
          \ version: s:version,
          \ module: 'github.com/gw31415/goda-filer.vim',
          \ status: v:false,
          \ }
    " The configuration of the user when there is one, else that of this
    " plugin (local files and the rclone backends it imports).
    if !has_key(g:, 'goda_filer#config_dir')
          \ && !isdirectory(stdpath('config') . '/goda-filer')
      let opts.dir = s:root . '/config'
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

function! goda_filer#internal#goda#request(method, args) abort
  call s:goda()
  return call('goda#request', ['filer', a:method] + a:args)
endfunction

" The marks that a late marker of the Go side gave after the listing
" (filer.MarkUpdate: [{id, mark}]), sent with Host.Notify.
function! goda_filer#internal#goda#marks(updates) abort
  call luaeval("require('goda_filer')._marks(_A)", a:updates)
endfunction
