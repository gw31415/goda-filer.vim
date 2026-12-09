-- The Neovim configuration the demo GIF is recorded with (record.sh makes
-- this directory XDG_CONFIG_HOME). It is a plain setup plus three things
-- for the viewer:
--   - the statusline is a HUD: the caption of the scene on the left (set by
--     :Caption from the tape) and the keys just typed on the right
--   - each window's winbar shows the spec of its filer buffer
--   - directories open in goda-filer (`nvim .`), as :help goda-filer-netrw
-- goda-filer itself maps no keys but its defaults (<CR>, -, the z
-- commands); every other key in the demo is plain Vim.
vim.opt.number = false
vim.opt.termguicolors = true
vim.opt.cursorline = true
vim.opt.laststatus = 3
vim.opt.cmdheight = 1
vim.opt.signcolumn = 'yes:1'
vim.opt.showmode = false
vim.opt.ruler = false
vim.opt.showcmd = false
vim.opt.shortmess:append('IcsFW')
vim.opt.fillchars = { eob = ' ', vert = '│' }
vim.opt.splitright = true
vim.opt.shadafile = 'NONE'
vim.opt.swapfile = false
vim.opt.completeopt = { 'menuone', 'noinsert', 'popup' }
vim.opt.pumheight = 8
vim.opt.hlsearch = false
vim.g.mapleader = ' '

-- Plugins live in ../plugins (demo/plugins/, see README.md).
local demo_dir = vim.fn.fnamemodify(debug.getinfo(1, 'S').source:sub(2), ':h:h')
for _, p in ipairs({ 'goda.vim', 'tokyonight.nvim', 'mini.icons', 'goda-filer.vim' }) do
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

-- Directories open in the filer (:help goda-filer-netrw).
vim.g.loaded_netrwPlugin = 1
vim.api.nvim_create_autocmd('BufEnter', {
  callback = function(a)
    if vim.bo[a.buf].buftype ~= '' or vim.fn.isdirectory(a.file) ~= 1 then
      return
    end
    vim.schedule(function()
      if vim.api.nvim_get_current_buf() == a.buf then
        local spec = 'local:' .. vim.fn.fnamemodify(a.file, ':p')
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

------------------------------------------------------------------------------
-- HUD

local hl = vim.api.nvim_set_hl
hl(0, 'DemoCaption', { fg = '#1a1b26', bg = '#7aa2f7', bold = true })
hl(0, 'DemoCaptionNum', { fg = '#7aa2f7', bg = '#283457', bold = true })
hl(0, 'DemoKeys', { fg = '#1a1b26', bg = '#e0af68', bold = true })
hl(0, 'DemoKeysDim', { fg = '#565f89', bg = '#16161e' })
hl(0, 'DemoBar', { fg = '#a9b1d6', bg = '#16161e' })
hl(0, 'DemoEndBg', { bg = '#16161e' })
hl(0, 'DemoEndTitle', { fg = '#7aa2f7', bold = true })
hl(0, 'DemoEndSub', { fg = '#c0caf5' })
hl(0, 'DemoEndBody', { fg = '#9aa5ce' })
hl(0, 'DemoEndAccent', { fg = '#e0af68', bold = true })
hl(0, 'DemoEndLink', { fg = '#7dcfff', underline = true })
hl(0, 'StatusLine', { fg = '#a9b1d6', bg = '#16161e' })
hl(0, 'WinBar', { fg = '#7dcfff', bg = 'NONE', bold = true })
hl(0, 'WinBarNC', { fg = '#565f89', bg = 'NONE' })

local caption, step = '', ''
local tokens = {} -- the keys typed lately, grouped
local clear_timer = vim.uv.new_timer()

local function esc(s)
  return (s:gsub('%%', '%%%%'))
end

function _G.DemoStatus()
  local s = '%#DemoBar# '
  if caption ~= '' then
    if step ~= '' then
      s = s .. '%#DemoCaptionNum# ' .. esc(step) .. ' '
    end
    s = s .. '%#DemoCaption# ' .. esc(caption) .. ' '
  end
  s = s .. '%#DemoBar#%='
  if #tokens > 0 then
    s = s .. '%#DemoKeysDim# keys %#DemoKeys# ' .. esc(table.concat(tokens, '  ')) .. ' '
  end
  return s .. '%#DemoBar# '
end
vim.o.statusline = '%!v:lua.DemoStatus()'

-- :Caption [n] text   sets the caption ("-" clears it); used by the tape.
vim.api.nvim_create_user_command('Caption', function(o)
  local n, text = o.args:match('^(%d+/%d+)%s+(.*)$')
  step, caption = n or '', text or o.args
  if caption == '-' then
    step, caption = '', ''
  end
  tokens = {}
  vim.cmd('echo "" | redraw!')
end, { nargs = 1 })

local max_width = 50
local last = 0 -- when the last key came (ms)

-- Keys typed within a moment of each other form one group ("dd",
-- "ciwtypo<Esc>"); a pause, or ":" "/" in Normal mode, starts the next.
vim.on_key(function(_, typed)
  if not typed or typed == '' then
    return
  end
  local key = vim.fn.keytrans(typed)
  if (tokens[#tokens] or ''):match('^:Ca') then
    return
  end
  local now = vim.uv.now()
  local normal = vim.api.nvim_get_mode().mode:match('^n') ~= nil
  -- Vim's own notation (<CR>, <Esc>, <C-X>)
  local shown = (key == '<lt>' and '<') or (key == '<Space>' and ' ') or key
  local new = #tokens == 0 or now - last > 450 or (normal and (key == ':' or key == '/'))
  last = now
  if new then
    table.insert(tokens, shown)
  else
    tokens[#tokens] = tokens[#tokens] .. shown
  end
  -- keep what fits
  while #tokens > 1 and vim.fn.strdisplaywidth(table.concat(tokens, '  ')) > max_width do
    table.remove(tokens, 1)
  end
  if vim.fn.strdisplaywidth(tokens[1] or '') > max_width then
    tokens[1] = '…' .. vim.fn.strcharpart(tokens[1], vim.fn.strchars(tokens[1]) - max_width + 1)
  end
  clear_timer:stop()
  clear_timer:start(2400, 0, vim.schedule_wrap(function()
    tokens = {}
    vim.cmd('redrawstatus')
  end))
  vim.schedule(function() vim.cmd('redrawstatus') end)
end)

-- :DemoEnd   the closing card: a float over the whole screen.
vim.api.nvim_create_user_command('DemoEnd', function()
  local lines = {
    { '╭──────────────────────╮', 'DemoEndTitle' },
    { '│    goda-filer.vim    │', 'DemoEndTitle' },
    { '╰──────────────────────╯', 'DemoEndTitle' },
    { 'An editable filer for Neovim and Vim', 'DemoEndSub' },
    { '' },
    { 'local files · S3, Google Drive, SFTP… (rclone) · git status · git log', 'DemoEndBody' },
    { 'rename · create · move · copy · stage · rewrite history', 'DemoEndBody' },
    { 'all by editing text, then :w', 'DemoEndAccent' },
    { '' },
    { 'github.com/gw31415/goda-filer.vim', 'DemoEndLink' },
  }
  local width, height = vim.o.columns, vim.o.lines - 1
  local text = {}
  local top = math.floor((height - #lines) / 2)
  for _ = 1, top do
    table.insert(text, '')
  end
  for _, l in ipairs(lines) do
    local pad = math.floor((width - vim.fn.strdisplaywidth(l[1])) / 2)
    table.insert(text, string.rep(' ', math.max(pad, 0)) .. l[1])
  end
  local buf = vim.api.nvim_create_buf(false, true)
  vim.api.nvim_buf_set_lines(buf, 0, -1, false, text)
  for i, l in ipairs(lines) do
    if l[2] then
      local row = top + i - 1
      local col = #text[row + 1] - #l[1]
      vim.hl.range(buf, vim.api.nvim_create_namespace('demo_end'), l[2], { row, col }, { row, #text[row + 1] })
    end
  end
  caption, step, tokens = '', '', {}
  local win = vim.api.nvim_open_win(buf, true, {
    relative = 'editor', row = 0, col = 0, width = width, height = height,
    style = 'minimal', focusable = true, zindex = 300,
  })
  vim.wo[win].winhighlight = 'Normal:DemoEndBg'
  -- no cursor on the card
  hl(0, 'DemoHiddenCursor', { blend = 100, nocombine = true })
  vim.o.guicursor = 'a:DemoHiddenCursor'
  vim.api.nvim_win_set_cursor(win, { #text, 0 })
  vim.cmd('redrawstatus | echo ""')
end, {})

-- The winbar of each window shows where its filer buffer is.
function _G.DemoWinbar()
  local buf = vim.api.nvim_get_current_buf()
  local name = vim.api.nvim_buf_get_name(buf)
  if vim.bo[buf].filetype == 'goda_filer' then
    local ok, info = pcall(require('goda_filer').info, buf)
    if ok and info and info.spec then
      name = info.spec
    end
    return ' 󰉋 ' .. esc(name)
  end
  if name == '' then
    return ''
  end
  return ' 󰈔 ' .. esc(vim.fn.fnamemodify(name, ':~:.'))
end
vim.api.nvim_create_autocmd({ 'BufWinEnter', 'WinNew', 'FileType' }, {
  callback = function()
    local win = vim.api.nvim_get_current_win()
    if vim.api.nvim_win_get_config(win).relative == '' then
      vim.wo[win].winbar = '%{%v:lua.DemoWinbar()%}'
    end
  end,
})
