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
local history = require('goda_filer.history')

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
-- kind (of window), snaps (seq -> snapshot, see history.lua)}.
M.bufs = {}

-- The renders of the disk so far: a snapshot of an older one is rendered
-- again before it is the base of a state.
local gen = 0

-- The buffers of the last save that applied something, and the seq each was
-- left at: buf -> seq.
M.last_write = nil

local function is_filer(buf)
  return M.bufs[buf] ~= nil and vim.api.nvim_buf_is_valid(buf)
end

local function lines_of(buf)
  return vim.api.nvim_buf_get_lines(buf, 0, -1, false)
end

-- The snapshot that is the base of the undo state of buf, rendered again
-- when the disk was rendered since. Returns nil and an error when the
-- directory cannot be listed.
local function current(buf)
  local st = M.bufs[buf]
  if not next(st.snaps) then
    return nil, 'not loaded'
  end
  local s = st.snaps[history.nearest(buf, st.snaps)]
  if s.gen < gen then
    local ok, page = pcall(req, 'render', buf, history.state(s))
    if not ok then
      return nil, errmsg(page)
    end
    st.root = page.root
    -- An entry that the state did not show and no save of the filer made
    -- came from elsewhere later: leave it out of the base, so that :write
    -- does not delete it (and the lines under it).
    local lines, skip = {}, nil
    for _, l in ipairs(page.lines) do
      if skip and l.depth > skip then
        goto continue
      end
      skip = nil
      if not s.known[l.id] and not l.made then
        skip = l.depth
      else
        table.insert(lines, l)
      end
      ::continue::
    end
    s.lines = view.texts(lines, st)
    s.gen = gen
  end
  return s
end

-- 'modified' of buf: its text is not its base. (Vim's own flag would say
-- that a directory opened or a render after a save is a change, and an
-- undo puts back the flag of the time of the change.)
local function update_modified(buf)
  if not M.bufs[buf] or not vim.api.nvim_buf_is_valid(buf) then
    return
  end
  local s = next(M.bufs[buf].snaps) and current(buf)
  if s then
    vim.bo[buf].modified = not vim.deep_equal(lines_of(buf), s.lines)
  end
end

-- Keep a snapshot of the state buf is in: exp, hidden and the lines of the
-- base.
local function snapshot(buf, exp, hidden, lines)
  local known = {}
  for _, id in ipairs(history.ids(lines, view.parse)) do
    known[id] = true
  end
  M.bufs[buf].snaps[history.seq(buf)] = {
    exp = exp, hidden = hidden, gen = gen, lines = lines, known = known,
  }
end

local function exp_of(lines)
  local exp = {}
  for _, l in ipairs(lines) do
    if l.expanded then
      exp[l.id] = true
    end
  end
  return exp
end

-- Render buf from the disk again with the view of its state (or hidden
-- flipped), as an undo step (joined to the last one when join). The text
-- becomes the base: edits are dropped, and an undo brings them back.
local function rerender(buf, join, flip_hidden)
  local st = M.bufs[buf]
  local s = st.snaps[history.nearest(buf, st.snaps)]
  local state = history.state(s)
  if flip_hidden then
    state.hidden = not state.hidden
  end
  local ok, page = pcall(req, 'render', buf, state)
  if not ok then
    notify(errmsg(page), vim.log.levels.ERROR)
    return false
  end
  st.root = page.root
  local texts = view.texts(page.lines, st)
  if not vim.deep_equal(lines_of(buf), texts) then
    history.step(buf, join, function() view.replace(buf, texts) end)
  end
  snapshot(buf, exp_of(page.lines), state.hidden, texts)
  vim.bo[buf].modifiable = not page.root.read_only
  update_modified(buf)
  view.decorate(buf, st)
  return true
end

-- Read the directory of buf again (refused when it has edits).
local function refresh(buf)
  update_modified(buf)
  if vim.bo[buf].modified then
    notify('save or undo the changes before reading the directory again', vim.log.levels.WARN)
    return false
  end
  gen = gen + 1
  return rerender(buf, false)
end

local function setup_buffer(buf)
  vim.bo[buf].buftype = 'acwrite'
  vim.bo[buf].bufhidden = 'hide'
  vim.bo[buf].swapfile = false
  -- The IDs mean nothing in another session.
  vim.bo[buf].undofile = false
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
  vim.api.nvim_create_autocmd({ 'TextChanged', 'InsertLeave' }, {
    group = group, buffer = buf,
    callback = function() update_modified(buf) end,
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

-- Open spec in buf (a new buffer when nil), with no undo history. Returns
-- the buffer or nil.
local function load(buf, spec)
  local new = buf == nil
  buf = buf or vim.api.nvim_create_buf(true, false)
  local st = { meta = {}, snaps = {} }
  M.bufs[buf] = st
  local ok, page = pcall(req, 'open', buf, spec, { hidden = M.config.hidden, expanded = {} })
  if not ok then
    M.bufs[buf] = nil
    if new then
      vim.api.nvim_buf_delete(buf, { force = true })
    end
    notify(errmsg(page), vim.log.levels.ERROR)
    return nil
  end
  st.spec = spec
  st.root = page.root
  setup_buffer(buf)
  local texts = view.texts(page.lines, st)
  view.reset(buf, texts)
  snapshot(buf, {}, M.config.hidden, texts)
  vim.bo[buf].modifiable = not page.root.read_only
  view.decorate(buf, st)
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
  else
    update_modified(buf)
    if not vim.bo[buf].modified then
      gen = gen + 1
      rerender(buf, false)
    end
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
    update_modified(buf)
    if not vim.bo[buf].modified then
      gen = gen + 1
      rerender(buf, false)
    end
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

-- The line of id in lines: its index, and how many lines have it.
local function find(lines, id)
  local at, n = nil, 0
  for i, l in ipairs(lines) do
    if view.parse(l).id == id then
      at = at or i
      n = n + 1
    end
  end
  return at, n
end

-- The lines under line i (of indent) in lines: the index of the last one
-- (i when none), and their texts with the indent from line i, blank lines
-- left out.
local function subtree(lines, i, indent)
  local last, out = i, {}
  for j = i + 1, #lines do
    local l = lines[j]
    if vim.trim(l) ~= '' then
      local c = view.parse(l)
      if c.indent <= indent then
        break
      end
      table.insert(out, string.rep(' ', c.indent - indent) .. l:gsub('^[ \t]*', ''))
      last = j
    end
  end
  return last, out
end

local function warn(msg)
  notify(msg, vim.log.levels.WARN)
end

local function expand(buf, lnum, p)
  local st = M.bufs[buf]
  local s, err = current(buf)
  if not s then
    return notify(err, vim.log.levels.ERROR)
  end
  local bi = find(s.lines, p.id)
  local _, n = find(lines_of(buf), p.id)
  if not bi then
    return warn(p.name .. '/ is not on the disk yet: save first')
  elseif n > 1 then
    return warn(p.name .. '/ is on ' .. n .. ' lines: save first')
  end
  local bp = view.parse(s.lines[bi])
  if subtree(s.lines, bi, bp.indent) > bi then
    return warn('the lines in ' .. p.name .. '/ were deleted: save or undo first')
  end
  local exp = vim.deepcopy(s.exp)
  exp[p.id] = true
  local state = history.state({ exp = exp, hidden = s.hidden })
  local ok, lines = pcall(req, 'expand', buf, p.id, math.floor(bp.indent / 2) + 1, state)
  if not ok then
    return notify(errmsg(lines), vim.log.levels.ERROR)
  end
  local add = view.texts(lines, st)
  for id in pairs(exp_of(lines)) do
    exp[id] = true
  end
  -- The text of the directory may be indented otherwise than its base.
  local shift = p.indent - bp.indent
  local shown = {}
  for i, t in ipairs(add) do
    local ws = t:match('^ *')
    shown[i] = string.rep(' ', math.max(0, #ws + shift)) .. t:sub(#ws + 1)
  end
  local base = vim.list_extend(vim.list_slice(s.lines, 1, bi), add)
  vim.list_extend(base, s.lines, bi + 1)
  history.step(buf, false, function()
    vim.api.nvim_buf_set_lines(buf, lnum, lnum, false, shown)
  end)
  snapshot(buf, exp, s.hidden, base)
  update_modified(buf)
  view.decorate(buf, st)
end

-- Can the directory of line i (p) of text be closed? Returns the index of
-- its last line in text, and the index of its line in base (nil when it
-- is not there), or nil when the lines in it were edited.
local function closable(text, i, p, base)
  local last, inside = subtree(text, i, p.indent)
  local bi = p.id and find(base, p.id)
  local was = {}
  if bi then
    was = select(2, subtree(base, bi, view.parse(base[bi]).indent))
  end
  if not vim.deep_equal(inside, was) then
    return nil
  end
  return last, bi
end

-- Close the directories of lines (text index -> parse of the line, none
-- inside another) in one undo step.
local function close(buf, s, dirs)
  local text = lines_of(buf)
  local exp = vim.deepcopy(s.exp)
  local cut = {} -- base indexes to drop
  local ranges = {}
  for i, d in pairs(dirs) do
    table.insert(ranges, { i, d.last })
    if d.bi then
      local blast = subtree(s.lines, d.bi, view.parse(s.lines[d.bi]).indent)
      for j = d.bi + 1, blast do
        cut[j] = true
        local id = view.parse(s.lines[j]).id
        if id then
          exp[id] = nil
        end
      end
    end
    exp[d.p.id] = nil
  end
  table.sort(ranges, function(a, b) return a[1] > b[1] end)
  local base = {}
  for j, l in ipairs(s.lines) do
    if not cut[j] then
      table.insert(base, l)
    end
  end
  history.step(buf, false, function()
    for _, r in ipairs(ranges) do
      vim.api.nvim_buf_set_lines(buf, r[1], r[2], false, {})
    end
  end)
  snapshot(buf, exp, s.hidden, base)
  update_modified(buf)
  view.decorate(buf, M.bufs[buf])
  return #text
end

local function collapse(buf, lnum, p)
  local s, err = current(buf)
  if not s then
    return notify(err, vim.log.levels.ERROR)
  end
  local last, bi = closable(lines_of(buf), lnum, p, s.lines)
  if not last then
    return warn('the lines in ' .. p.name .. '/ were edited: save or undo them first')
  end
  close(buf, s, { [lnum] = { p = p, last = last, bi = bi } })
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

-- Close every directory whose lines were not edited, and say how many were
-- left open.
function M.actions.collapse_all()
  local buf = vim.api.nvim_get_current_buf()
  local s, err = current(buf)
  if not s then
    return notify(err, vim.log.levels.ERROR)
  end
  local text = lines_of(buf)
  local dirs, left, any = {}, {}, false
  local i = 1
  while i <= #text do
    local p = view.parse(text[i])
    if vim.trim(text[i]) ~= '' and next_is_child(buf, i, p.indent) then
      local last, bi = closable(text, i, p, s.lines)
      if last then
        dirs[i] = { p = p, last = last, bi = bi }
        any = true
        i = last
      else
        table.insert(left, p.name .. '/')
      end
    end
    i = i + 1
  end
  if any then
    close(buf, s, dirs)
  end
  if #left > 0 then
    warn('left open, with edits inside: ' .. table.concat(left, ' '))
  end
end

function M.actions.parent()
  local buf = vim.api.nvim_get_current_buf()
  local st = M.bufs[buf]
  if not st.root.parent then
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
  update_modified(buf)
  if vim.bo[buf].modified then
    return warn('save or undo the changes before showing or hiding dot files')
  end
  rerender(buf, false, true)
end

function M.actions.system_open()
  local _, _, p = cursor_entry()
  local e = p.id and entry(p.id)
  if e and e.local_path then
    vim.ui.open(e.local_path)
  end
end

function M.actions.refresh()
  refresh(vim.api.nvim_get_current_buf())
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

-- After a save, render every filer buffer again. A buffer that was saved
-- gets the render joined to its last change when the save did all it had
-- to (so that u goes back to before it, and :write undoes the save), and
-- as a step of its own when it stopped (u brings back what is left to do).
local function after_save(saved, joined)
  gen = gen + 1
  for buf in pairs(M.bufs) do
    if is_filer(buf) then
      rerender(buf, joined and saved[buf])
    end
  end
  M.last_write = {}
  for buf in pairs(saved) do
    if is_filer(buf) then
      M.last_write[buf] = history.seq(buf)
    end
  end
end

-- Save every modified filer buffer together.
function M.save()
  local edits, saved = {}, {}
  for buf in pairs(M.bufs) do
    if is_filer(buf) then
      local s, err = current(buf)
      if not s then
        return notify(err, vim.log.levels.ERROR)
      end
      update_modified(buf)
      if vim.bo[buf].modified then
        table.insert(edits, {
          buf = buf, lines = lines_of(buf), visible = history.ids(s.lines, view.parse),
        })
        saved[buf] = true
      end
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
    pcall(req, 'discard', plan.id)
    return after_save(saved, true)
  end
  local function apply()
    local ok2, res = pcall(req, 'apply', plan.id)
    after_save(saved, ok2 and res.ok)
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

-- Undo the last save in every buffer it saved, and save that: what the
-- save did is undone on the disk (what it deleted for good stays deleted).
function M.undo_write()
  if not M.last_write or next(M.last_write) == nil then
    return warn('no save to undo')
  end
  for buf, seq in pairs(M.last_write) do
    if not is_filer(buf) or history.seq(buf) ~= seq then
      return warn('a buffer of the last save changed since: undo in each buffer, then :write')
    end
  end
  for buf in pairs(M.last_write) do
    vim.api.nvim_buf_call(buf, function() vim.cmd('silent undo') end)
  end
  M.last_write = nil
  M.save()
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
