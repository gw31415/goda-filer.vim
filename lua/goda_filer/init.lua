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
local config = require('goda_filer.config')

local M = {}

local function req(method, ...)
  return vim.fn['goda_filer#internal#goda#request'](method, { ... })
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
-- base}.
--
-- The edits are shared: the Go side keeps them as one tree for every
-- buffer, and each buffer sends its text there as it is edited (sync), so
-- that the other buffers showing the same entries show the edit at once.
-- The base of a buffer is what it last sent or was shown of that tree,
-- with the directories that are open: {exp (id -> true), hidden, lines}.
-- An entry the buffer did not show (made since by something else) is in no
-- base and is never deleted. :write saves the tree, from every buffer.
--
-- Undo is for edits only. Like oil.nvim, a buffer drops its undo history
-- when it reads the disk (opened, read again with <C-l>, :edit or dot files
-- shown or hidden, and after every save), so an undo never goes back past a
-- save. Opening and closing a directory is not an edit: it changes the
-- base, and leaves no undo step (it drops the history too, as Vim cannot
-- change lines out of it).
M.bufs = {}

local function is_filer(buf)
  return M.bufs[buf] ~= nil and vim.api.nvim_buf_is_valid(buf)
end

-- A filer buffer with its text: one unloaded (:bdelete!) keeps its view,
-- but has no text to send or to show the tree in until it is read again.
local function live(buf)
  return is_filer(buf) and vim.api.nvim_buf_is_loaded(buf)
end

local function lines_of(buf)
  return vim.api.nvim_buf_get_lines(buf, 0, -1, false)
end

-- The base of buf, or nil and an error.
local function current(buf)
  local s = M.bufs[buf].base
  if not s then
    return nil, 'not loaded'
  end
  return s
end

-- Whether the tree has edits not saved (from any buffer).
M.dirty = false

-- The filer buffers with text (deleting one with :bdelete unloads it).
local function count_live()
  local n = 0
  for b in pairs(M.bufs) do
    if live(b) then
      n = n + 1
    end
  end
  return n
end

-- 'modified' of buf: its text is not its base yet (it holds an edit the tree
-- has not taken), or the tree has edits not saved and buf is the last filer
-- buffer. The edits are the tree's, not a buffer's: deleting a buffer drops
-- none of them, so it needs no ! while another filer buffer is there. (Vim's
-- own flag would say that a directory opened is a change.)
local function update_modified(buf)
  if not M.bufs[buf] or not vim.api.nvim_buf_is_loaded(buf) then
    return
  end
  local s = M.bufs[buf].base
  if s then
    vim.bo[buf].modified = (M.dirty and count_live() <= 1) or not vim.deep_equal(lines_of(buf), s.lines)
  end
end

local function update_all_modified()
  for b in pairs(M.bufs) do
    update_modified(b)
  end
end

local function set_base(buf, exp, hidden, lines)
  M.bufs[buf].base = { exp = exp, hidden = hidden, lines = lines }
end

-- {hidden, expanded} of a base, for the Go side.
local function state_of(s)
  local ids = {}
  for id in pairs(s.exp) do
    table.insert(ids, id)
  end
  table.sort(ids)
  return { hidden = s.hidden, expanded = ids }
end

-- The IDs on lines.
local function ids_of(lines)
  local out = {}
  for _, l in ipairs(lines) do
    local id = view.parse(l).id
    if id then
      table.insert(out, id)
    end
  end
  return out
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

-- Read the disk again for buf, with the directories of its state open
-- (and the dot files flipped when flip_hidden). The edits are dropped, and
-- so is the undo history: an undo does not go back past a read.
local function reload(buf, flip_hidden)
  local st = M.bufs[buf]
  local state = state_of(st.base)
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
  view.reset(buf, texts)
  set_base(buf, exp_of(page.lines), state.hidden, texts)
  vim.bo[buf].modifiable = not page.root.read_only
  view.decorate(buf, st)
  return true
end

-- The directories open in lines: a line with deeper lines under it.
local function exp_of_text(lines)
  local exp = {}
  for i, l in ipairs(lines) do
    local p = view.parse(l)
    if p.id then
      for j = i + 1, #lines do
        if vim.trim(lines[j]) ~= '' then
          if view.parse(lines[j]).indent > p.indent then
            exp[p.id] = true
          end
          break
        end
      end
    end
  end
  return exp
end

-- Give the lines of buf the IDs of the tree: ids[i] for line i (0: keep).
-- The change joins the edit before it, so that an undo takes both.
local function set_ids(buf, ids)
  local lines = lines_of(buf)
  local wins = vim.fn.win_findbuf(buf)
  local cursors = {}
  for _, w in ipairs(wins) do
    cursors[w] = vim.api.nvim_win_get_cursor(w)
  end
  local joined = false
  local modifiable = vim.bo[buf].modifiable
  for i, l in ipairs(lines) do
    local id = ids[i]
    local p = view.parse(l)
    if id and id ~= 0 and p.id ~= id then
      local start = #l:match('^[ \t]*')
      local text = '/' .. id .. ' '
      if not joined then
        pcall(vim.cmd, 'undojoin')
        joined = true
      end
      vim.bo[buf].modifiable = true
      pcall(vim.api.nvim_buf_set_text, buf, i - 1, start, i - 1, p.col, { text })
      local delta = #text - (p.col - start)
      for w, c in pairs(cursors) do
        if c[1] == i and c[2] >= start then
          cursors[w] = { c[1], math.max(start + #text, c[2] + delta) }
        end
      end
    end
  end
  vim.bo[buf].modifiable = modifiable
  for w, c in pairs(cursors) do
    pcall(vim.api.nvim_win_set_cursor, w, c)
  end
end

-- Whether buf has text not sent to the tree yet.
local function pending(buf)
  local st = M.bufs[buf]
  return live(buf) and st.base ~= nil and not vim.deep_equal(lines_of(buf), st.base.lines)
end

-- Show the lines of the tree in the filer buffer buf (an edit of another
-- buffer): a change that an undo takes back, as an edit. A buffer with
-- text not sent yet is left as it is: its text is merged with these lines
-- when it is sent (its base is old now).
local function show(buf, lines, force)
  local st = M.bufs[buf]
  if not force and pending(buf) then
    st.fresh = lines
    return
  end
  st.fresh = nil
  local texts = view.texts(lines, st)
  local modifiable = vim.bo[buf].modifiable
  vim.bo[buf].modifiable = true
  view.replace(buf, texts)
  vim.bo[buf].modifiable = modifiable
  set_base(buf, exp_of(lines), st.base.hidden, texts)
  view.decorate(buf, st)
end

-- Send the text of buf to the tree, and show the tree in the other
-- buffers. Returns false (and the error) when the text cannot be read now
-- (it is kept as it is, and saving says why).
local sync_one

local function sync(buf)
  if not live(buf) or not M.bufs[buf].base then
    return true
  end
  -- The text another buffer has not sent yet (an edit that did not fire
  -- TextChanged there) goes first, so that showing this edit there does
  -- not drop it.
  for b in pairs(M.bufs) do
    if b ~= buf and pending(b) then
      sync_one(b)
    end
  end
  return sync_one(buf)
end

-- Merge the edits of ours and of theirs, both from base (lists of lines),
-- or nil when they touch the same lines.
local function merge3(base, ours, theirs)
  local function hunks(other)
    local out = {}
    local a = table.concat(base, '\n') .. '\n'
    local b = table.concat(other, '\n') .. '\n'
    for _, h in ipairs(vim.diff(a, b, { result_type = 'indices' })) do
      local s = h[2] == 0 and h[1] or h[1] - 1 -- base lines [s, e) (0-based)
      table.insert(out, { s = s, e = s + h[2], lines = vim.list_slice(other, h[3], h[3] + h[4] - 1) })
    end
    return out
  end
  local all = vim.list_extend(hunks(ours), hunks(theirs))
  table.sort(all, function(x, y) return x.s < y.s or (x.s == y.s and x.e < y.e) end)
  for i = 2, #all do
    if all[i].s < all[i - 1].e or all[i].s == all[i - 1].s then
      return nil
    end
  end
  local out, at = {}, 0
  for _, h in ipairs(all) do
    vim.list_extend(out, base, at + 1, h.s)
    vim.list_extend(out, h.lines)
    at = h.e
  end
  vim.list_extend(out, base, at + 1, #base)
  return out
end

-- The text of buf was not sent before another buffer changed the tree: put
-- its edits on the tree as it is now. When they touch the same lines, show
-- the tree and drop them (an undo brings them back, as an edit).
local function rebase(buf)
  local st = M.bufs[buf]
  local lines = st.fresh
  st.fresh = nil
  local fresh = view.texts(lines, st)
  local merged = merge3(st.base.lines, lines_of(buf), fresh)
  if not merged then
    show(buf, lines, true)
    notify(vim.fn.bufname(buf) .. ': the edit not sent yet touched lines edited in another buffer, so it was'
      .. ' dropped (u brings it back)', vim.log.levels.WARN)
    return
  end
  local modifiable = vim.bo[buf].modifiable
  vim.bo[buf].modifiable = true
  view.replace(buf, merged)
  vim.bo[buf].modifiable = modifiable
  set_base(buf, exp_of(lines), st.base.hidden, fresh)
end

function sync_one(buf)
  local st = M.bufs[buf]
  if st.fresh then
    rebase(buf)
  end
  local text = lines_of(buf)
  if vim.deep_equal(text, st.base.lines) then
    st.error = nil
    return true
  end
  local others = {}
  for b, o in pairs(M.bufs) do
    if b ~= buf and live(b) and o.base then
      table.insert(others, { buf = b, state = state_of(o.base) })
    end
  end
  local ok, res = pcall(req, 'sync', buf, text, ids_of(st.base.lines), others)
  if not ok then
    st.error = errmsg(res)
    update_modified(buf)
    return false, st.error
  end
  if res.error and res.error ~= '' then
    st.error = res.error
    update_modified(buf)
    return false, st.error
  end
  st.error = nil
  set_ids(buf, res.ids)
  for _, l in ipairs(res.lines) do
    st.meta[l.id] = l
  end
  local now = lines_of(buf)
  set_base(buf, exp_of_text(now), st.base.hidden, now)
  view.decorate(buf, st)
  for _, v in ipairs(res.views) do
    if live(v.buf) and M.bufs[v.buf].base then
      show(v.buf, v.lines)
    end
  end
  M.dirty = res.dirty
  update_all_modified()
  return true
end
M._sync = sync

-- Read the directory of buf again (refused when it has edits).
local function refresh(buf)
  update_modified(buf)
  if vim.bo[buf].modified then
    notify('save or undo the changes before reading the directory again', vim.log.levels.WARN)
    return false
  end
  return reload(buf)
end

local function setup_buffer(buf)
  vim.bo[buf].buftype = 'acwrite'
  vim.bo[buf].bufhidden = 'hide'
  vim.bo[buf].swapfile = false
  -- The IDs mean nothing in another session.
  vim.bo[buf].undofile = false
  vim.bo[buf].filetype = 'goda_filer'
  local group = vim.api.nvim_create_augroup('goda_filer_buf_' .. buf, { clear = true })
  -- :edit reads the disk again, unless there are edits; :edit! drops them.
  vim.api.nvim_create_autocmd('BufReadCmd', {
    group = group, buffer = buf,
    callback = function()
      -- Read again after :bdelete!: the text is gone, not emptied by an
      -- edit, so show the tree (with the edits not saved) again.
      if M.bufs[buf].unloaded then
        M.bufs[buf].unloaded = nil
        reload(buf)
        return update_all_modified()
      end
      if vim.v.cmdbang == 1 then
        return M.discard()
      end
      update_modified(buf)
      if not vim.bo[buf].modified then
        reload(buf)
      end
    end,
  })
  vim.api.nvim_create_autocmd('BufWriteCmd', {
    group = group, buffer = buf,
    callback = function() M.save() end,
  })
  vim.api.nvim_create_autocmd({ 'TextChanged', 'TextChangedI', 'TextChangedP' }, {
    group = group, buffer = buf,
    callback = function() view.decorate_later(buf, M.bufs[buf]) end,
  })
  vim.api.nvim_create_autocmd({ 'TextChanged', 'InsertLeave', 'BufLeave' }, {
    group = group, buffer = buf,
    callback = function()
      if vim.fn.mode() ~= 'i' then
        sync(buf)
      end
    end,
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
  vim.api.nvim_create_autocmd('BufUnload', {
    group = group, buffer = buf,
    callback = function()
      if M.bufs[buf] then
        M.bufs[buf].unloaded = true
      end
      vim.schedule(update_all_modified)
    end,
  })
  vim.api.nvim_create_autocmd('BufWipeout', {
    group = group, buffer = buf,
    callback = function()
      M.bufs[buf] = nil
      pcall(req, 'close', buf)
      vim.schedule(update_all_modified)
    end,
  })
  vim.api.nvim_create_autocmd('BufWinEnter', {
    group = group, buffer = buf,
    callback = function() view.window_options(vim.api.nvim_get_current_win()) end,
  })
end

-- Open spec in buf (a new buffer when nil), with no undo history. Returns
-- the buffer or nil.
local function load(buf, spec)
  local new = buf == nil
  buf = buf or vim.api.nvim_create_buf(true, false)
  local st = { meta = {} }
  M.bufs[buf] = st
  local ok, page = pcall(req, 'open', buf, spec, { hidden = config.get('hidden'), expanded = {} })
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
  set_base(buf, {}, config.get('hidden'), texts)
  vim.bo[buf].modifiable = not page.root.read_only
  view.decorate(buf, st)
  update_all_modified()
  return buf
end

local function name_of(spec, n)
  return 'goda-filer://' .. spec .. (n > 1 and (' (' .. n .. ')') or '')
end

-- spec written the one way ("local:~/src" -> "local:/home/me/src"), or nil
-- after an error. A spec always names its backend ("backend:path").
local function resolve(spec)
  local ok, out = pcall(req, 'resolve', spec or '')
  if not ok then
    notify(errmsg(out), vim.log.levels.ERROR)
    return nil
  end
  return out
end

-- Open the directory spec ("local:/home/me", "rclone:drive:photos": the
-- backends are the ones the configuration module registers) in the current
-- window. opts: new (a new buffer even when spec is open); buf (load into
-- this buffer and leave the windows alone, for a BufReadCmd of your own: a
-- buffer that is already a filer is left as it is, as it reads itself).
function M.open(spec, opts)
  opts = opts or {}
  if opts.buf and is_filer(opts.buf) then
    return opts.buf
  end
  spec = resolve(spec)
  if not spec then
    return nil
  end
  if opts.buf then
    return load(opts.buf, spec)
  end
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
      reload(buf)
    end
  end
  vim.api.nvim_win_set_buf(0, buf)
  return buf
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
  local state = state_of({ exp = exp, hidden = s.hidden })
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
  view.unrecorded(buf, function()
    vim.api.nvim_buf_set_lines(buf, lnum, lnum, false, shown)
  end)
  set_base(buf, exp, s.hidden, base)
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
-- inside another).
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
  view.unrecorded(buf, function()
    for _, r in ipairs(ranges) do
      vim.api.nvim_buf_set_lines(buf, r[1], r[2], false, {})
    end
  end)
  set_base(buf, exp, s.hidden, base)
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

local function open_entry(e)
  if e.dir then
    return M.open(e.spec)
  end
  if e.local_path then
    vim.cmd.edit(vim.fn.fnameescape(e.local_path))
  else
    M.open_file(e.spec)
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

-- The entry of line lnum of buf (the cursor line of the current window by
-- default), for a plugin: {spec, name, dir, local_path, ...}, or nil for a
-- line that is not an entry (a new line, not saved yet).
function M.entry(buf, lnum)
  buf = (buf == nil or buf == 0) and vim.api.nvim_get_current_buf() or buf
  if not is_filer(buf) then
    return nil
  end
  if lnum == nil then
    lnum = vim.api.nvim_win_get_cursor(vim.fn.bufwinid(buf) ~= -1 and vim.fn.bufwinid(buf) or 0)[1]
  end
  local line = vim.api.nvim_buf_get_lines(buf, lnum - 1, lnum, false)[1] or ''
  local p = view.parse(line)
  if not p.id then
    return nil
  end
  local ok, e = pcall(req, 'entry', p.id)
  return ok and e or nil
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
  local nb = M.open(st.root.parent)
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
    M.open(e.spec)
  end
end

function M.actions.toggle_hidden()
  local buf = vim.api.nvim_get_current_buf()
  local ok, err = sync(buf)
  if not ok then
    return warn('fix the lines before showing or hiding dot files: ' .. err)
  end
  reload(buf, true)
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

-- After a save (done or not), every filer buffer reads the disk again,
-- with no undo history: a save cannot be undone.
local function after_save()
  M.dirty = false
  for buf in pairs(M.bufs) do
    if live(buf) then
      reload(buf)
    end
  end
end

-- Drop the edits not saved, in every filer buffer (:edit!).
function M.discard()
  pcall(req, 'reset')
  after_save()
end

-- Save the edits of every filer buffer together.
function M.save()
  local cur = vim.api.nvim_get_current_buf()
  local bufs = vim.tbl_keys(M.bufs)
  table.sort(bufs, function(a, b) return (a == cur) and b ~= cur or (b ~= cur and a < b) end)
  for _, buf in ipairs(bufs) do
    if live(buf) then
      local ok, err = sync(buf)
      if not ok then
        return notify(vim.fn.bufname(buf) .. ': ' .. err, vim.log.levels.ERROR)
      end
    end
  end
  if not M.dirty then
    return after_save()
  end
  local ok, plan = pcall(req, 'plan_all')
  if not ok then
    notify(errmsg(plan), vim.log.levels.ERROR)
    return
  end
  if #plan.ops == 0 then
    pcall(req, 'discard', plan.id)
    return after_save()
  end
  local function apply()
    local ok2, res = pcall(req, 'apply', plan.id)
    after_save()
    if not ok2 then
      notify(errmsg(res), vim.log.levels.ERROR)
      return
    end
    if not res.ok then
      confirm.report(res)
    end
  end
  if config.get('auto_confirm_simple') and plan.simple then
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

-- Files of a backend without a local path, in buffers named
-- goda-filer-file://spec: buf -> spec.
M.files = {}

local function read_file(buf)
  local spec = M.files[buf]
  local ok, file = pcall(req, 'read', spec)
  if not ok then
    notify(errmsg(file), vim.log.levels.ERROR)
    return false
  end
  local lines = vim.split(file.text, '\n', { plain = true })
  if lines[#lines] == '' then
    table.remove(lines)
    vim.bo[buf].eol = true
  else
    vim.bo[buf].eol = false
  end
  vim.bo[buf].buftype = 'acwrite'
  vim.bo[buf].swapfile = false
  vim.bo[buf].modifiable = true
  vim.api.nvim_buf_set_lines(buf, 0, -1, false, lines)
  vim.bo[buf].modified = false
  -- A file of a backend that cannot be changed reads as read-only.
  vim.bo[buf].readonly = file.read_only
  vim.bo[buf].modifiable = not file.read_only
  local ft = vim.filetype.match({ filename = spec, buf = buf })
  if ft then
    vim.bo[buf].filetype = ft
  end
  return true
end

local function write_file(buf)
  local text = table.concat(vim.api.nvim_buf_get_lines(buf, 0, -1, false), '\n')
  if vim.bo[buf].eol then
    text = text .. '\n'
  end
  local ok, err = pcall(req, 'write', M.files[buf], text)
  if not ok then
    notify(errmsg(err), vim.log.levels.ERROR)
    return
  end
  vim.bo[buf].modified = false
end

-- Open the file spec ("rclone:drive:notes.txt") of a backend without a
-- local path
-- in the current window, in a buffer that :edit reads again and :write
-- writes back. opts: buf (read into this buffer and leave the windows
-- alone, for a BufReadCmd of your own: a buffer that already holds a file
-- is left as it is, as it reads itself).
function M.open_file(spec, opts)
  opts = opts or {}
  local buf = opts.buf
  if buf and M.files[buf] then
    return buf
  end
  if not buf then
    local name = 'goda-filer-file://' .. spec
    buf = vim.fn.bufnr('^' .. vim.fn.escape(name, '\\^$.*~[]') .. '$')
    if buf ~= -1 and M.files[buf] then
      vim.api.nvim_win_set_buf(0, buf)
      return buf
    end
    if buf == -1 then
      buf = vim.api.nvim_create_buf(true, false)
      vim.api.nvim_buf_set_name(buf, name)
    end
  end
  M.files[buf] = spec
  if not read_file(buf) then
    M.files[buf] = nil
    return nil
  end
  local group = vim.api.nvim_create_augroup('goda_filer_file_' .. buf, { clear = true })
  vim.api.nvim_create_autocmd('BufReadCmd', {
    group = group, buffer = buf,
    callback = function() read_file(buf) end,
  })
  vim.api.nvim_create_autocmd('BufWriteCmd', {
    group = group, buffer = buf,
    callback = function() write_file(buf) end,
  })
  vim.api.nvim_create_autocmd('BufWipeout', {
    group = group, buffer = buf,
    callback = function() M.files[buf] = nil end,
  })
  if not opts.buf then
    vim.api.nvim_win_set_buf(0, buf)
  end
  return buf
end

-- Run the action name in the current buffer, when it is a filer buffer
-- (the <Plug>(goda-filer-...) maps of plugin/goda_filer.vim).
function M.run(name)
  local buf = vim.api.nvim_get_current_buf()
  if is_filer(buf) then
    sync(buf)
    M.actions[name]()
  end
end

-- Quitting with edits not saved: every filer buffer is modified for Vim to
-- refuse (E37, E162), as deleting one is allowed while another is there.
vim.api.nvim_create_autocmd('QuitPre', {
  group = vim.api.nvim_create_augroup('goda_filer_quit', { clear = true }),
  callback = function()
    if not M.dirty then
      return
    end
    for b in pairs(M.bufs) do
      if live(b) then
        vim.bo[b].modified = true
      end
    end
    vim.schedule(update_all_modified)
  end,
})

return M
