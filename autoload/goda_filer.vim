" goda-filer.vim: edit directories as buffers (Neovim). The Lua side is
" lua/goda_filer; this is the goda.vim side.

" Build the binary from g:goda_filer#config_dir (by default "goda-filer" in
" stdpath('config'), else the config/ of this plugin).
function! goda_filer#build() abort
  call goda_filer#internal#goda#build()
endfunction
