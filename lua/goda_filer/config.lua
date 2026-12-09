-- The options, from g:goda_filer_* variables, read when they are used: no
-- setup() call, and a change takes effect at once (:help goda-filer-options).
--
--   g:goda_filer_show_hidden  show dot files when a directory is opened
--                             (false)
--   g:goda_filer_confirm      ask before saving: true (the default), false
--                             (never, but for a change that cannot be
--                             undone), or a function(plan) -> boolean
--                             that says whether to ask
--   g:goda_filer_lsp          attach the filer buffers to the language
--                             server of the filer (true); false shows the
--                             problems with vim.diagnostic only
--   g:goda_filer_bufname      a function(target) -> name or nil: the name
--                             of the buffer a spec is opened in (nil: the
--                             default, goda-filer://{spec})
--
-- The icons, the trash and the Git status are not options but plugins
-- (lua/goda_filer/plugin.lua, and the Go package plugins).
local host = require('goda_filer.host')

local M = {}

local defaults = {
  show_hidden = false,
  confirm = true,
  lsp = true,
}

-- The value of the option name, as it was set: nil when it is not set and
-- has no default.
function M.raw(name)
  local v = host.g['goda_filer_' .. name]
  if v == nil then
    return defaults[name]
  end
  return v
end

-- The option name as a boolean: v:false and 0 are false, any other value
-- set is true.
function M.get(name)
  local v = M.raw(name)
  if v == nil then
    return false
  end
  return v ~= false and v ~= 0
end

return M
