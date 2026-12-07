-- The options, from g:goda_filer_* variables, read when they are used: no
-- setup() call, and a change takes effect at once.
--
--   g:goda_filer_hidden               show dot files at first (false)
--   g:goda_filer_auto_confirm_simple  apply small local changes without
--                                     asking: up to 5 creates, 1 move and
--                                     1 copy, no delete (true)
--   g:goda_filer_diagnostics          how the problems that keep the edits
--                                     from being saved (two lines of one
--                                     path, ...) are shown while you edit:
--                                     'diagnostic' (vim.diagnostic) or
--                                     'none' (show them yourself:
--                                     goda_filer#problems() and User
--                                     GodaFilerProblems, or a Reporter of
--                                     the Go side, an LSP server).
--                                     'diagnostic' in Neovim; Vim will
--                                     have 'none'. :write refuses them in
--                                     both.
--
-- The icons, the trash and the Git status are not options but plugins
-- (lua/goda_filer/plugin.lua, and the Go package plugins).
local M = {}

local defaults = {
  hidden = false,
  auto_confirm_simple = true,
  diagnostics = 'diagnostic',
}

-- The choices of the options that are not true or false.
local choices = {
  diagnostics = { diagnostic = true, none = true },
}

-- The option name: v:false and 0 are false, any other value set is true.
-- An option of choices: its value, or the default when it is none of them.
function M.get(name)
  local v = vim.g['goda_filer_' .. name]
  if choices[name] then
    return choices[name][v] and v or defaults[name]
  end
  if v == nil then
    return defaults[name]
  end
  return v ~= false and v ~= 0
end

return M
