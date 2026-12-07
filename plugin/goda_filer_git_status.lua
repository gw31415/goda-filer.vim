-- The built-in plugin git_status (lua/goda_filer/git_status): the Git status
-- of the entries in the sign column, when g:goda_filer_git_status is true.
-- Nothing to call: it follows every goda_filer buffer.
if vim.g.loaded_goda_filer_git_status or vim.fn.has('nvim-0.11') == 0 then
  return
end
vim.g.loaded_goda_filer_git_status = 1

local group = vim.api.nvim_create_augroup('goda_filer_git_status', {})

local function attach(buf)
  require('goda_filer.git_status').attach(buf)
end

vim.api.nvim_create_autocmd('FileType', {
  group = group,
  pattern = 'goda_filer',
  callback = function(args)
    attach(args.buf)
  end,
})

-- What changes the status outside the filer: a file written, a shell
-- command, a terminal, coming back to Neovim. (git run from elsewhere is
-- also seen from the .git directory.)
vim.api.nvim_create_autocmd({ 'BufWritePost', 'ShellCmdPost', 'TermLeave', 'TermClose', 'FocusGained', 'VimResume' }, {
  group = group,
  callback = function()
    if package.loaded['goda_filer.git_status'] then
      require('goda_filer.git_status').refresh()
    end
  end,
})

-- Filer buffers made before this was loaded.
for _, buf in ipairs(vim.api.nvim_list_bufs()) do
  if vim.api.nvim_buf_is_loaded(buf) and vim.bo[buf].filetype == 'goda_filer' then
    attach(buf)
  end
end
