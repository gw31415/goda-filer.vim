-- The editor (lua/goda_filer/host/meta.lua): the adapter of Neovim, or of
-- Vim.
---@type goda_filer.Host
local host = require(vim.fn.has('nvim') == 1 and 'goda_filer.host.nvim' or 'goda_filer.host.vim')
return host
