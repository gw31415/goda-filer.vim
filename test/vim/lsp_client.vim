" A language client made of Vim's channels in LSP mode, for the tests of a
" client of the user's own in Vim (test/run.lua): it starts the relay cmd,
" opens the document uri with the lines of buf, and keeps the diagnostics
" it gets in g:lsp_test_diags (by URI).
let g:lsp_test_diags = {}
let g:lsp_test_ready = 0

function! s:on_message(ch, msg) abort
  if get(a:msg, 'method', '') ==# 'textDocument/publishDiagnostics'
    let g:lsp_test_diags[a:msg.params.uri] = a:msg.params.diagnostics
  endif
endfunction

function! s:on_init(ch, msg) abort
  call ch_sendexpr(a:ch, #{method: 'initialized', params: {}})
  call ch_sendexpr(a:ch, #{method: 'textDocument/didOpen', params: #{textDocument: #{
        \ uri: s:uri, languageId: 'goda_filer', version: 1,
        \ text: join(getbufline(s:buf, 1, '$'), "\n") .. "\n"}}})
  let g:lsp_test_ready = 1
endfunction

function! LspTestStart(cmd, buf, uri) abort
  let s:buf = a:buf
  let s:uri = a:uri
  let s:job = job_start(a:cmd, #{in_mode: 'lsp', out_mode: 'lsp', err_mode: 'nl',
        \ out_cb: function('s:on_message')})
  let s:ch = job_getchannel(s:job)
  call ch_sendexpr(s:ch, #{method: 'initialize', params: #{processId: getpid(),
        \ rootUri: v:null, capabilities: #{general: #{positionEncodings: ['utf-8']}}}},
        \ #{callback: function('s:on_init')})
endfunction

function! LspTestChange(version) abort
  call ch_sendexpr(s:ch, #{method: 'textDocument/didChange', params: #{
        \ textDocument: #{uri: s:uri, version: a:version},
        \ contentChanges: [#{text: join(getbufline(s:buf, 1, '$'), "\n") .. "\n"}]}})
endfunction

function! LspTestStop() abort
  call job_stop(s:job)
endfunction
