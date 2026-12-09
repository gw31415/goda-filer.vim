vim.opt.number = true
vim.opt.relativenumber = false
vim.opt.termguicolors = true
vim.opt.cursorline = true
vim.opt.expandtab = true
vim.opt.shiftwidth = 2
vim.opt.tabstop = 2
vim.opt.laststatus = 3
vim.opt.signcolumn = 'yes'
vim.g.mapleader = ' '

-- Plugins live in ../plugins relative to this file (demo/plugins/).
local demo_dir = vim.fn.fnamemodify(debug.getinfo(1, 'S').source:sub(2), ':h:h')
local base = demo_dir .. '/plugins'
for _, p in ipairs({ 'goda.vim', 'tokyonight.nvim', 'mini.icons', 'goda-filer.vim' }) do
  vim.opt.runtimepath:append(base .. '/' .. p)
end

require('mini.icons').setup()
vim.cmd.colorscheme('tokyonight-night')

vim.keymap.set('n', '<leader>e', function ()
  require('goda_filer').open('local:' .. vim.fn.getcwd())
end, { desc = 'Open goda-filer' }
)

vim.opt.shadafile = 'NONE'

local function open_spec(domain)
  require('goda_filer').open(domain .. ':' .. vim.fn.getcwd())
end
vim.keymap.set('n', '<leader>r', function ()
  require('goda_filer').open('rclone:minio:goda-filer-demo/shared')
end, { desc = 'goda-filer rclone demo remote' }
)
vim.keymap.set('n', '<leader>gs', function () open_spec('gitstatus') end, { desc = 'goda-filer gitstatus' })
vim.keymap.set('n', '<leader>gl', function () open_spec('gitlog') end, { desc = 'goda-filer gitlog' })

if vim.env.GODA_DEMO_AUTOFILER then
  vim.api.nvim_create_autocmd('VimEnter', {
    callback = function ()
      if vim.fn.argc() == 0 then
        require('goda_filer').open('local:' .. vim.fn.getcwd())
      end
    end
  })
end

vim.api.nvim_create_autocmd('User', {
  pattern = 'GodaFilerRead',
  callback = function (a)
    if a.data.spec:match('^gitstatus:') then
      require('goda_filer').run('expand_all', a.data.buf)
    end
  end
})
