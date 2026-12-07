-- goda-filer.vim: edit directories as buffers, on goda.vim.
--
-- A buffer shows a root (a directory of the local file system or of an
-- rclone remote). Its lines are "/ID name", the ID hidden: edit them as
-- text and :write. Every modified filer buffer is saved together, so a line
-- cut in one buffer and put in another is a move.
--
-- The Go side (the plugin "filer" of goda.vim) lists, plans and applies;
-- this side shows and edits.
local view = require('goda_filer.view')
local confirm = require('goda_filer.confirm')

local M = {}

local defaults = {
  -- How :GodaFiler and open() show the filer: 'float', 'split' (on the
  -- left) or 'replace' (the current window).
  kind = 'replace',
  float = { width = 0.6, height = 0.7, border = 'rounded' },
  split = { width = 32 },
  -- Show dot files at first (g. flips it in a buffer).
  hidden = false,
  -- Delete to the trash when the backend has one (local files).
  trash = true,
  -- Apply small local changes without asking: up to 5 creates, 1 move
  -- and 1 copy, and no delete.
  auto_confirm_simple = true,
  -- Open a directory buffer (":edit .", nvim dir) in the filer.
  default_explorer = false,
  -- Icons from mini.icons or nvim-web-devicons when either is there.
  icons = true,
  -- Keys of the filer buffers: a key = the name of an action (or false).
  -- Only keys whose meaning Vim already has (netrw, folds, gx) are mapped;
  -- the other actions (enter, toggle_hidden, close) have no key unless one
  -- is given here.
  mappings = {
    ['<CR>'] = 'select',
    ['-'] = 'parent',
    ['za'] = 'toggle',
    ['zc'] = 'collapse',
    ['zM'] = 'collapse_all',
    ['gx'] = 'system_open',
    ['<C-l>'] = 'refresh',
  },
}

M.config = vim.deepcopy(defaults)

local trash_sent = false

local function req(method, ...)
  local call = vim.fn['goda_filer#internal#goda#request']
  if not trash_sent then
    -- The first request starts the binary: tell it the options first.
    trash_sent = true
    pcall(call, 'set_trash', { M.config.trash })
  end
  return call(method, { ... })
end
M._req = req

local function notify(msg, level)
  vim.notify('goda-filer: ' .. msg, level or vim.log.levels.INFO)
end

local function errmsg(e)
  e = tostring(e)
  return (e:gsub('^Vim:', ''):gsub('^vim/_editor%.lua:%d+: ', ''))
end

-- The state of the filer buffers: buf -> {spec, root, meta (id -> line),
-- win_kind}.
M.bufs = {}

local function is_filer(buf)
  return M.bufs[buf] ~= nil and vim.api.nvim_buf_is_valid(buf)
end

local function render(buf, page)
  local st = M.bufs[buf]
  st.root = page.root
  st.meta = {}
  view.set_lines(buf, page.lines, st)
  vim.bo[buf].modifiable = not page.root.read_only
end

-- Render buf again from the backend (edits are dropped).
local function refresh(buf)
  local ok, page = pcall(req, 'render', buf)
  if not ok then
    notify(errmsg(page), vim.log.levels.ERROR)
    return false
  end
  render(buf, page)
  return true
end

local function setup_buffer(buf)
  vim.bo[buf].buftype = 'acwrite'
  vim.bo[buf].bufhidden = 'hide'
  vim.bo[buf].swapfile = false
  vim.bo[buf].filetype = 'goda_filer'
  local group = vim.api.nvim_create_augroup('goda_filer_buf_' .. buf, { clear = true })
  vim.api.nvim_create_autocmd('BufWriteCmd', {
    group = group, buffer = buf,
    callback = function() M.save() end,
  })
  vim.api.nvim_create_autocmd({ 'TextChanged', 'TextChangedI', 'TextChangedP' }, {
    group = group, buffer = buf,
    callback = function() view.decorate_later(buf, M.bufs[buf]) end,
  })
  -- Keep the cursor off the hidden ID, so that an edit starts at the name.
  vim.api.nvim_create_autocmd({ 'CursorMoved', 'CursorMovedI' }, {
    group = group, buffer = buf,
    callback = function()
      local c = vim.api.nvim_win_get_cursor(0)
      local line = vim.api.nvim_get_current_line()
      local p = view.parse(line)
      if p.id and c[2] < p.col then
        vim.api.nvim_win_set_cursor(0, { c[1], p.col })
      end
    end,
  })
  vim.api.nvim_create_autocmd('BufWipeout', {
    group = group, buffer = buf,
    callback = function()
      M.bufs[buf] = nil
      pcall(req, 'close', buf)
    end,
  })
  vim.api.nvim_create_autocmd('BufWinEnter', {
    group = group, buffer = buf,
    callback = function() view.window_options(vim.api.nvim_get_current_win()) end,
  })
  for key, action in pairs(M.config.mappings) do
    if action then
      vim.keymap.set('n', key, function() M.actions[action]() end,
        { buffer = buf, nowait = true, desc = 'goda-filer: ' .. action })
    end
  end
end

-- Open spec in buf (a new buffer when nil). Returns the buffer or nil.
local function load(buf, spec)
  local new = buf == nil
  buf = buf or vim.api.nvim_create_buf(true, false)
  M.bufs[buf] = M.bufs[buf] or { meta = {} }
  local ok, page = pcall(req, 'open', buf, spec, { hidden = M.config.hidden })
  if not ok then
    M.bufs[buf] = nil
    if new then
      vim.api.nvim_buf_delete(buf, { force = true })
    end
    notify(errmsg(page), vim.log.levels.ERROR)
    return nil
  end
  M.bufs[buf].spec = spec
  setup_buffer(buf)
  render(buf, page)
  return buf
end

local function name_of(spec, n)
  return 'goda-filer://' .. spec .. (n > 1 and (' (' .. n .. ')') or '')
end

local function normalize(spec)
  if spec == nil or spec == '' then
    spec = vim.fn.getcwd()
  end
  if not spec:find(':', 1, true) or vim.fn.isdirectory(spec) == 1 then
    spec = vim.fn.fnamemodify(vim.fn.expand(spec), ':p')
    if #spec > 1 then
      spec = spec:gsub('/$', '')
    end
  end
  return spec
end

local float_win = nil

local function show(buf, kind)
  if kind == 'float' then
    local c = M.config.float
    local w = math.floor(vim.o.columns * c.width)
    local h = math.floor((vim.o.lines - vim.o.cmdheight) * c.height)
    if float_win and vim.api.nvim_win_is_valid(float_win) then
      vim.api.nvim_win_set_buf(float_win, buf)
    else
      float_win = vim.api.nvim_open_win(buf, true, {
        relative = 'editor', width = w, height = h,
        row = math.floor((vim.o.lines - h) / 2) - 1, col = math.floor((vim.o.columns - w) / 2),
        border = c.border, style = 'minimal',
      })
    end
    M.bufs[buf].kind = 'float'
  elseif kind == 'split' then
    vim.cmd('topleft vertical ' .. M.config.split.width .. 'split')
    vim.api.nvim_win_set_buf(0, buf)
    vim.wo.winfixwidth = true
    M.bufs[buf].kind = 'split'
  else
    vim.api.nvim_win_set_buf(0, buf)
    M.bufs[buf].kind = 'replace'
  end
  view.window_options(vim.api.nvim_get_current_win())
end

-- Open the directory spec ("" for the current directory). opts: kind,
-- new (a new buffer even when spec is open).
function M.open(spec, opts)
  opts = opts or {}
  spec = normalize(spec)
  local name, n = name_of(spec, 1), 1
  local buf = vim.fn.bufnr('^' .. vim.fn.escape(name, '\\^$.*~[]') .. '$')
  if opts.new then
    while buf ~= -1 do
      n = n + 1
      name = name_of(spec, n)
      buf = vim.fn.bufnr('^' .. vim.fn.escape(name, '\\^$.*~[]') .. '$')
    end
  end
  if buf == -1 or not is_filer(buf) then
    if buf ~= -1 then
      vim.api.nvim_buf_delete(buf, { force = true })
    end
    buf = load(nil, spec)
    if not buf then
      return
    end
    vim.api.nvim_buf_set_name(buf, name)
  elseif not vim.bo[buf].modified then
    refresh(buf)
  end
  show(buf, opts.kind or M.config.kind)
  return buf
end

-- Open or close the floating filer.
function M.toggle(spec)
  if float_win and vim.api.nvim_win_is_valid(float_win) then
    vim.api.nvim_win_close(float_win, false)
    float_win = nil
    return
  end
  M.open(spec, { kind = 'float' })
end

-- :edit of a goda-filer:// buffer.
function M._reopen(buf)
  local name = vim.api.nvim_buf_get_name(buf)
  local spec = name:gsub('^goda%-filer://', ''):gsub(' %(%d+%)$', '')
  if is_filer(buf) then
    if vim.bo[buf].modified then
      return
    end
    refresh(buf)
  else
    load(buf, spec)
  end
end

-- The entry of the cursor line: {id, depth, line} or nil.
local function cursor_entry()
  local buf = vim.api.nvim_get_current_buf()
  local lnum = vim.api.nvim_win_get_cursor(0)[1]
  local line = vim.api.nvim_buf_get_lines(buf, lnum - 1, lnum, false)[1] or ''
  local p = view.parse(line)
  return buf, lnum, p
end

local function next_is_child(buf, lnum, indent)
  local next = vim.api.nvim_buf_get_lines(buf, lnum, lnum + 1, false)[1]
  if not next or vim.trim(next) == '' then
    return false
  end
  return view.parse(next).indent > indent
end

local function expand(buf, lnum, p)
  local depth = math.floor(p.indent / 2) + 1
  local ok, lines = pcall(req, 'expand', buf, p.id, depth)
  if not ok then
    notify(errmsg(lines), vim.log.levels.ERROR)
    return
  end
  view.insert_lines(buf, lnum, lines, M.bufs[buf])
end

local function collapse(buf, lnum, p)
  local all = vim.api.nvim_buf_get_lines(buf, lnum, -1, false)
  local ids, n = {}, 0
  for _, l in ipairs(all) do
    if vim.trim(l) ~= '' then
      local c = view.parse(l)
      if c.indent <= p.indent then
        break
      end
      if c.id then
        table.insert(ids, c.id)
      end
    end
    n = n + 1
  end
  local ok, err = pcall(req, 'collapse', buf, p.id, ids)
  if not ok then
    notify(errmsg(err), vim.log.levels.WARN)
    return
  end
  view.delete_lines(buf, lnum, lnum + n, M.bufs[buf])
end

-- The window to open a file in, from a filer window.
local function target_window()
  local st = M.bufs[vim.api.nvim_get_current_buf()]
  if st and st.kind == 'float' then
    vim.api.nvim_win_close(0, false)
    float_win = nil
    return
  end
  if st and st.kind == 'split' then
    vim.cmd('wincmd p')
    if M.bufs[vim.api.nvim_get_current_buf()] then
      vim.cmd('rightbelow vnew')
    end
  end
end

local function open_entry(e)
  if e.dir then
    return M.open(e.spec, { kind = 'replace' })
  end
  target_window()
  if e.local_path then
    vim.cmd.edit(vim.fn.fnameescape(e.local_path))
  else
    vim.cmd.edit(vim.fn.fnameescape('goda-filer-file://' .. e.spec))
  end
end

local function entry(id)
  local ok, e = pcall(req, 'entry', id)
  if not ok then
    notify(errmsg(e), vim.log.levels.ERROR)
    return nil
  end
  return e
end

local function guard_modified(buf, what)
  if vim.bo[buf].modified then
    notify('save or undo the changes before ' .. what, vim.log.levels.WARN)
    return true
  end
  return false
end

M.actions = {}

function M.actions.select()
  local buf, lnum, p = cursor_entry()
  if not p.id then
    return
  end
  local st = M.bufs[buf]
  local meta = st.meta[p.id]
  if meta and (meta.type == 'dir' or meta.linkdir) then
    if next_is_child(buf, lnum, p.indent) then
      collapse(buf, lnum, p)
    else
      expand(buf, lnum, p)
    end
    return
  end
  local e = entry(p.id)
  if e then
    open_entry(e)
  end
end

function M.actions.toggle()
  local buf, lnum, p = cursor_entry()
  local meta = p.id and M.bufs[buf].meta[p.id]
  if not (meta and (meta.type == 'dir' or meta.linkdir)) then
    return M.actions.collapse()
  end
  if next_is_child(buf, lnum, p.indent) then
    collapse(buf, lnum, p)
  else
    expand(buf, lnum, p)
  end
end

-- Close the directory of the cursor line, or the one it is in.
function M.actions.collapse()
  local buf, lnum, p = cursor_entry()
  if p.id and next_is_child(buf, lnum, p.indent) then
    return collapse(buf, lnum, p)
  end
  for l = lnum - 1, 1, -1 do
    local q = view.parse(vim.api.nvim_buf_get_lines(buf, l - 1, l, false)[1])
    if q.indent < p.indent and q.id then
      vim.api.nvim_win_set_cursor(0, { l, 0 })
      return collapse(buf, l, q)
    end
  end
end

function M.actions.collapse_all()
  local buf = vim.api.nvim_get_current_buf()
  if guard_modified(buf, 'closing every directory') then
    return
  end
  local lnum = 1
  while lnum <= vim.api.nvim_buf_line_count(buf) do
    local p = view.parse(vim.api.nvim_buf_get_lines(buf, lnum - 1, lnum, false)[1])
    if p.id and p.indent == 0 and next_is_child(buf, lnum, p.indent) then
      collapse(buf, lnum, p)
    end
    lnum = lnum + 1
  end
end

function M.actions.parent()
  local buf = vim.api.nvim_get_current_buf()
  local st = M.bufs[buf]
  if not st.root.parent or guard_modified(buf, 'leaving this directory') then
    return
  end
  local from = st.root.spec
  local nb = M.open(st.root.parent, { kind = 'replace' })
  if nb then
    view.cursor_to_name(nb, vim.fn.fnamemodify(from, ':t'))
  end
end

-- Make the directory of the cursor line the root.
function M.actions.enter()
  local _, _, p = cursor_entry()
  if not p.id then
    return
  end
  local e = entry(p.id)
  if e and e.dir then
    M.open(e.spec, { kind = 'replace' })
  end
end

function M.actions.toggle_hidden()
  local buf = vim.api.nvim_get_current_buf()
  if guard_modified(buf, 'showing or hiding dot files') then
    return
  end
  pcall(req, 'toggle_hidden', buf)
  refresh(buf)
end

function M.actions.system_open()
  local _, _, p = cursor_entry()
  local e = p.id and entry(p.id)
  if e and e.local_path then
    vim.ui.open(e.local_path)
  end
end

function M.actions.refresh()
  local buf = vim.api.nvim_get_current_buf()
  if guard_modified(buf, 'reading the directory again') then
    return
  end
  refresh(buf)
end

function M.actions.close()
  local buf = vim.api.nvim_get_current_buf()
  local st = M.bufs[buf]
  if st and st.kind == 'float' then
    vim.api.nvim_win_close(0, false)
    float_win = nil
  elseif st and st.kind == 'split' and #vim.api.nvim_list_wins() > 1 then
    vim.api.nvim_win_close(0, false)
  else
    vim.cmd('silent! buffer #')
  end
end

-- Save every modified filer buffer together.
function M.save()
  local edits = {}
  for buf in pairs(M.bufs) do
    if is_filer(buf) and vim.bo[buf].modified then
      table.insert(edits, { buf = buf, lines = vim.api.nvim_buf_get_lines(buf, 0, -1, false) })
    end
  end
  if #edits == 0 then
    return
  end
  local ok, plan = pcall(req, 'plan', edits)
  if not ok then
    notify(errmsg(plan), vim.log.levels.ERROR)
    return
  end
  if #plan.ops == 0 then
    for _, e in ipairs(edits) do
      refresh(e.buf)
    end
    pcall(req, 'discard', plan.id)
    return
  end
  local function apply()
    local ok2, res = pcall(req, 'apply', plan.id)
    for buf in pairs(M.bufs) do
      if is_filer(buf) and (not vim.bo[buf].modified or vim.tbl_contains(plan.bufs, buf)) then
        refresh(buf)
      end
    end
    if not ok2 then
      notify(errmsg(res), vim.log.levels.ERROR)
      return
    end
    if not res.ok then
      confirm.report(res)
    end
  end
  if M.config.auto_confirm_simple and plan.simple then
    return apply()
  end
  -- After the write command: a window entered inside BufWriteCmd does not
  -- keep the focus, and the keys would go to the filer.
  vim.schedule(function()
    confirm.ask(plan, function(yes)
      if yes then
        apply()
      else
        pcall(req, 'discard', plan.id)
      end
    end)
  end)
end

-- Files of a backend without a local path (goda-filer-file://spec).
function M._read_file(buf)
  local spec = vim.api.nvim_buf_get_name(buf):gsub('^goda%-filer%-file://', '')
  local ok, text = pcall(req, 'read', spec)
  if not ok then
    notify(errmsg(text), vim.log.levels.ERROR)
    return
  end
  local lines = vim.split(text, '\n', { plain = true })
  if lines[#lines] == '' then
    table.remove(lines)
    vim.bo[buf].eol = true
  else
    vim.bo[buf].eol = false
  end
  vim.bo[buf].buftype = 'acwrite'
  vim.bo[buf].swapfile = false
  vim.api.nvim_buf_set_lines(buf, 0, -1, false, lines)
  vim.bo[buf].modified = false
  local ft = vim.filetype.match({ filename = spec, buf = buf })
  if ft then
    vim.bo[buf].filetype = ft
  end
end

function M._write_file(buf)
  local spec = vim.api.nvim_buf_get_name(buf):gsub('^goda%-filer%-file://', '')
  local text = table.concat(vim.api.nvim_buf_get_lines(buf, 0, -1, false), '\n')
  if vim.bo[buf].eol then
    text = text .. '\n'
  end
  local ok, err = pcall(req, 'write', spec, text)
  if not ok then
    notify(errmsg(err), vim.log.levels.ERROR)
    return
  end
  vim.bo[buf].modified = false
end

local function hijack(buf)
  local name = vim.api.nvim_buf_get_name(buf)
  if name == '' or vim.bo[buf].buftype ~= '' or vim.fn.isdirectory(name) == 0 then
    return
  end
  vim.schedule(function()
    if not vim.api.nvim_buf_is_valid(buf) then
      return
    end
    local win = vim.fn.bufwinid(buf)
    if win == -1 then
      return
    end
    vim.api.nvim_win_call(win, function()
      M.open(name, { kind = 'replace' })
    end)
    if vim.api.nvim_buf_is_valid(buf) and vim.fn.bufwinid(buf) == -1 then
      pcall(vim.api.nvim_buf_delete, buf, { force = true })
    end
  end)
end

function M.setup(opts)
  M.config = vim.tbl_deep_extend('force', vim.deepcopy(defaults), opts or {})
  if opts and opts.mappings then
    -- Keys set to false are removed; the others are added or replaced.
    M.config.mappings = vim.tbl_extend('force', vim.deepcopy(defaults.mappings), opts.mappings)
  end
  view.setup(M.config)
  if trash_sent then
    pcall(req, 'set_trash', M.config.trash)
  end
  if M.config.default_explorer then
    vim.g.loaded_netrw = 1
    vim.g.loaded_netrwPlugin = 1
    local group = vim.api.nvim_create_augroup('goda_filer_explorer', { clear = true })
    vim.api.nvim_create_autocmd('BufEnter', {
      group = group,
      callback = function(a) hijack(a.buf) end,
    })
    -- A directory given on the command line was entered before this.
    hijack(vim.api.nvim_get_current_buf())
  end
end

return M
