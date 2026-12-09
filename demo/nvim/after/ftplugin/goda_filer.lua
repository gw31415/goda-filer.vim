-- The keys of a filer buffer in the demo: the author's own, taken from
-- github.com/gw31415/dotfiles (nvim/after/ftplugin/goda_filer.lua) without
-- the floating window. goda-filer maps only keys Vim already has (<CR>, -,
-- the z commands); everything below is user config on top of its <Plug>
-- maps and Lua API.
local function map(lhs, rhs, desc)
  vim.keymap.set('n', lhs, rhs, { buffer = true, nowait = true, desc = desc })
end

map('<C-l>', '<Plug>(goda-filer-refresh)', 'goda-filer: read again')
map('g.', '<Plug>(goda-filer-toggle-hidden)', 'goda-filer: hidden files')
-- local: <-> gitstatus:, gittree: <-> gitdiff: (lua/filer_git.lua)
map('gs', function() require('filer_git').toggle() end, 'goda-filer: Git view')
-- the whole commit message in a split (lua/filer_message.lua)
map('cm', function() require('filer_message').edit() end, 'goda-filer: edit the message')

-- In a Git change list, < stages and > unstages (operators; << and >> for
-- one line). They only rewrite the two status letters; :w runs git.
if require('filer_git').is_git(vim.api.nvim_get_current_buf()) then
  local git = require('filer_git')
  local function op(lhs, fn, desc)
    vim.keymap.set({ 'n', 'x' }, lhs, fn, { buffer = true, expr = true, desc = desc })
    vim.keymap.set('n', lhs .. lhs, function() return fn() .. '_' end, { buffer = true, expr = true, desc = desc })
  end
  op('<', git.stage, 'goda-filer: stage')
  op('>', git.unstage, 'goda-filer: unstage')
end
