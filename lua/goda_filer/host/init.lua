-- The editor (lua/goda_filer/host/meta.lua): the adapter of Neovim, or of
-- Vim. An editor too old is refused here, before anything else is done (as
-- goda_filer#internal#host#unsupported() does for the plugin).
local nvim = vim.fn.has('nvim') == 1
if nvim and vim.fn.has('nvim-0.11') == 0 then
  error('goda-filer.vim: Neovim 0.11 or later is needed', 0)
elseif not nvim and vim.fn.has('patch-9.2.0') == 0 then
  error('goda-filer.vim: Vim 9.2 or later is needed', 0)
end
---@type goda_filer.Host
local host = require(nvim and 'goda_filer.host.nvim' or 'goda_filer.host.vim')
return host
