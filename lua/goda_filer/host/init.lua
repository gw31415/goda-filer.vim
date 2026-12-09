-- The editor (lua/goda_filer/host/meta.lua): the adapter of Neovim. An
-- adapter of another editor is picked here.
---@type goda_filer.Host
local host = require('goda_filer.host.nvim')
return host
