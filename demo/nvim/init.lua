-- The Neovim configuration the demo is recorded with (director.py makes
-- this directory XDG_CONFIG_HOME). A plain setup: TokyoNight, mini.icons,
-- nvzone/showkeys for the keys typed, directories opened in the filer
-- (:help goda-filer-netrw), and the author's own filer keys
-- (after/ftplugin/goda_filer.lua, lua/filer_*.lua).
vim.opt.number = false
vim.opt.termguicolors = true
vim.opt.cursorline = true
vim.opt.laststatus = 3
vim.opt.cmdheight = 1
vim.opt.signcolumn = 'yes:1'
vim.opt.showmode = false
vim.opt.ruler = false
vim.opt.showcmd = false
vim.opt.shortmess:append('IcsFWS')
vim.opt.fillchars = { eob = ' ', vert = '│' }
vim.opt.splitright = true
vim.opt.splitbelow = true
vim.opt.shadafile = 'NONE'
vim.opt.swapfile = false
vim.opt.completeopt = { 'menuone', 'noinsert', 'popup' }
vim.opt.pumheight = 10
vim.opt.hlsearch = false
vim.opt.timeoutlen = 600
vim.g.mapleader = ' '

-- Plugins live in ../plugins (demo/plugins/, see README.md).
local demo_dir = vim.fn.fnamemodify(debug.getinfo(1, 'S').source:sub(2), ':h:h')
for _, p in ipairs({ 'goda.vim', 'tokyonight.nvim', 'mini.icons', 'showkeys', 'goda-filer.vim' }) do
  vim.opt.runtimepath:append(demo_dir .. '/plugins/' .. p)
end

-- The configuration module with every plugin the demo shows
-- (demo/goda-filer/main.go).
vim.g['goda_filer#config_dir'] = demo_dir .. '/goda-filer'

require('mini.icons').setup()
require('tokyonight').setup({ style = 'night' })
vim.cmd.colorscheme('tokyonight-night')

-- Completion items without their kind ("EnumMember") in the menu.
for i in pairs(vim.lsp.protocol.CompletionItemKind) do
  if type(i) == 'number' then
    vim.lsp.protocol.CompletionItemKind[i] = ''
  end
end

vim.diagnostic.config({
  virtual_text = { prefix = '●', spacing = 2 },
  underline = true,
  severity_sort = true,
})

-- Flat: no borders, one quiet status line.
vim.o.winborder = 'none'
local hl = vim.api.nvim_set_hl
hl(0, 'StatusLine', { fg = '#565f89', bg = 'NONE' })
hl(0, 'StatusLineNC', { fg = '#3b4261', bg = 'NONE' })
hl(0, 'NormalFloat', { bg = '#1f2335' })
hl(0, 'SkInactive', { fg = '#a9b1d6', bg = '#292e42' })
hl(0, 'SkActive', { fg = '#1a1b26', bg = '#7aa2f7', bold = true })

-- The keys typed, top right (NVChad's showkeys). Insert and
-- command-line keys are left out: the text shows on screen anyway.
require('showkeys').setup({
  position = 'top-right',
  maxkeys = 6,
  timeout = 2,
  show_count = false,
  keyformat = { ['<lt>'] = '<', ['<Esc>'] = 'Esc', ['<C>'] = 'Ctrl' },
  excluded_modes = { 'i', 'c' },
  winopts = { border = 'none', focusable = false, zindex = 250 },
  winhl = 'Normal:Normal',
})
-- Its timer closes a window that an excluded mode closed already: skip
-- that.
local sk_utils, sk_state = require('showkeys.utils'), require('showkeys.state')
local sk_close = sk_utils.clear_and_close
sk_utils.clear_and_close = function()
  if sk_state.win then
    sk_close()
  else
    sk_state.keys = {}
  end
end
-- Keys that arrive together ("<<" typed fast) come as one string: show
-- them one by one.
local sk_parse = sk_utils.parse_key
sk_utils.parse_key = function(char)
  if #char > 1 and char:match('^[%w%p ]+$') then
    for c in char:gmatch('.') do
      sk_parse(c)
    end
  else
    sk_parse(char)
  end
end
require('showkeys').open()

-- Directories open in the filer (:help goda-filer-netrw), and so do .zip
-- files, through rclone's archive backend (read-only; as in the author's
-- dotfiles, nvim_rsplug/filer.toml).
vim.g.loaded_netrwPlugin = 1
vim.g.loaded_nvim_dir_plugin = 1 -- Neovim 0.13+: its own directory listing
vim.g.loaded_zipPlugin = 1
local function filer_spec(file)
  local path = vim.fn.fnamemodify(file, ':p')
  if vim.fn.isdirectory(path) == 1 then
    return 'local:' .. path
  end
  if path:lower():match('%.zip$') and vim.fn.filereadable(path) == 1 then
    return "rclone::archive,remote='" .. path:gsub("'", "''") .. "':"
  end
end
vim.api.nvim_create_autocmd('BufReadCmd', { pattern = '*.zip', callback = function() end })
vim.api.nvim_create_autocmd('BufEnter', {
  callback = function(a)
    local spec = vim.bo[a.buf].buftype == '' and a.file ~= '' and filer_spec(a.file)
    if not spec then
      return
    end
    vim.schedule(function()
      if vim.api.nvim_get_current_buf() == a.buf then
        require('goda_filer').open(spec, { replace = a.buf })
      end
    end)
  end,
})

-- The Git change list opens with every directory open.
vim.api.nvim_create_autocmd('User', {
  pattern = 'GodaFilerRead',
  callback = function(a)
    if a.data.spec:match('^gitstatus:') then
      require('goda_filer').run('expand_all', a.data.buf)
    end
  end,
})

-- For the recording: :DemoClear clears the screen and the keys shown,
-- run hidden before a take starts.
vim.api.nvim_create_user_command('DemoClear', function()
  sk_utils.clear_and_close()
  vim.cmd('echo "" | redraw!')
end, {})
