-- The options, from g:goda_filer_* variables, read when they are used: no
-- setup() call, and a change takes effect at once.
--
--   g:goda_filer_hidden               show dot files at first (false)
--   g:goda_filer_trash                delete to the trash when the backend
--                                     has one, local files (true)
--   g:goda_filer_auto_confirm_simple  apply small local changes without
--                                     asking: up to 5 creates, 1 move and
--                                     1 copy, no delete (true)
--   g:goda_filer_icons                icons from mini.icons or
--                                     nvim-web-devicons when either is
--                                     there (true)
--
-- g:goda_filer_default_explorer is read by plugin/goda_filer.vim.
local M = {}

local defaults = {
  hidden = false,
  trash = true,
  auto_confirm_simple = true,
  icons = true,
}

-- The option name: v:false and 0 are false, any other value set is true.
function M.get(name)
  local v = vim.g['goda_filer_' .. name]
  if v == nil then
    return defaults[name]
  end
  return v ~= false and v ~= 0
end

return M
