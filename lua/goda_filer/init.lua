-- goda-filer.vim: edit directories as buffers, on goda.vim.
--
-- A buffer shows a root (a directory of the local file system or of an
-- rclone remote). Its lines are "/ID label", the ID hidden: edit them as
-- text and :write. The label of an entry is its name, unless its backend
-- has labels of its own (the Git status of gitstatus:, the message of a
-- commit; the name is then shown beside it). A label may be of more than
-- one line: the line shows the first, and the whole is read and set with
-- label() and set_label(). Every modified filer buffer is saved together,
-- so a line cut in one buffer and put in another is a move. The problems
-- that keep the edits from being saved are the diagnostics of the
-- language server of the filer, which every filer buffer is attached to.
--
-- The Go side (the plugin "filer" of goda.vim) lists, plans and applies;
-- this side shows and edits.
local view = require('goda_filer.view')
local confirm = require('goda_filer.confirm')
local config = require('goda_filer.config')
local history = require('goda_filer.history')
local paste = require('goda_filer.paste')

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
-- The base of a buffer is what it read of the disk, shown with the
-- directories that are open: {exp (id -> true), hidden, lines}. Its text
-- against its base is its edits, like oil.nvim: each buffer holds its own,
-- and :write saves the edits of every filer buffer together (so a line cut
-- in one and put in another is a move). An entry the buffer did not read
-- (made since by something else) is in no base and is never deleted. A
-- buffer deleted with :bdelete! drops its edits: a line put elsewhere from
-- it is then a copy, and an entry cut from it stays.
--
-- Undo is for edits only. Like oil.nvim, a buffer drops its undo history
-- when it reads the disk (opened, read again with <C-l>, :edit or dot files
-- shown or hidden, and after every save), so an undo never goes back past a
-- save. Opening and closing a directory is not an edit: it changes the
-- base, and leaves no undo step. The history is built again with the
-- directory opened or closed in each state (history.lua).
M.bufs = {}

local function is_filer(buf)
  return M.bufs[buf] ~= nil and vim.api.nvim_buf_is_valid(buf)
end

-- A filer buffer with its text: one unloaded (:bdelete) has none, and is
-- read again when it is shown.
local function live(buf)
  return is_filer(buf) and vim.api.nvim_buf_is_loaded(buf)
end

local function lines_of(buf)
  return vim.api.nvim_buf_get_lines(buf, 0, -1, false)
end

-- Whether the text of buf is lines. A buffer holds at least one line, so
-- an empty listing ({}) shows as one empty line ({ '' }): that is no edit.
local function same_text(buf, lines)
  local now = lines_of(buf)
  if #lines == 0 and #now == 1 and now[1] == '' then
    return true
  end
  return vim.deep_equal(now, lines)
end

-- The base of buf, or nil and an error.
local function current(buf)
  local s = M.bufs[buf].base
  if not s then
    return nil, 'not loaded'
  end
  return s
end

-- Whole labels of entries of buf set apart from their lines
-- (M.set_label), not saved yet.
local function has_labels(buf)
  return next(M.bufs[buf].labels or {}) ~= nil
end

-- 'modified' of buf: its text is not its base, or a whole label was set.
-- (Vim's own flag would say that a directory opened is a change.)
local function update_modified(buf)
  if not live(buf) then
    return
  end
  local s = M.bufs[buf].base
  if s then
    vim.bo[buf].modified = not same_text(buf, s.lines) or has_labels(buf)
  end
end

-- Note the text of buf as it is now, so that the next change can be told
-- apart (lines put in, see paste.lua), with its cursor line.
local function settle(buf)
  local st = M.bufs[buf]
  if not (st and live(buf)) then
    return
  end
  st.prev = lines_of(buf)
  st.prev_seq = vim.api.nvim_buf_call(buf, function() return vim.fn.undotree().seq_last end)
  if vim.api.nvim_get_current_buf() == buf then
    st.cur = vim.api.nvim_win_get_cursor(0)[1]
  end
end

-- The open directories of lines (exp) with no line under them: they were
-- read empty. Without this, an open empty directory would look closed (no
-- line under it) and open again on a toggle.
local function empty_of(exp, lines)
  local out = {}
  for i, l in ipairs(lines) do
    local p = view.parse(l)
    if p.id and exp[p.id] then
      local j = i + 1
      while lines[j] and vim.trim(lines[j]) == '' do
        j = j + 1
      end
      if not (lines[j] and view.parse(lines[j]).indent > p.indent) then
        out[p.id] = true
      end
    end
  end
  return out
end

local function set_base(buf, exp, hidden, lines)
  M.bufs[buf].base = { exp = exp, hidden = hidden, lines = lines, empty = empty_of(exp, lines) }
  settle(buf)
end

local function is_dir(st, p)
  local meta = p.id and st.meta[p.id]
  return p.dir or (meta and (meta.type == 'dir' or meta.linkdir)) and true or false
end

-- Lines just put into buf take the indent of where they land (paste.lua).
-- Only a new change (not an undo or a redo) that only puts lines in.
local function reindent_put(buf)
  local st = M.bufs[buf]
  if not (st and st.prev) or not vim.bo[buf].modifiable then
    return
  end
  local ut = vim.fn.undotree()
  if ut.seq_cur ~= ut.seq_last or ut.seq_last <= (st.prev_seq or 0) then
    return
  end
  local new = lines_of(buf)
  local s, k = paste.inserted(st.prev, new, vim.api.nvim_buf_get_mark(buf, '[')[1])
  if not s then
    return
  end
  local block = paste.reindent(st.prev, new, s, k, st.cur, function(p) return is_dir(st, p) end)
  if not block then
    return
  end
  -- One undo step with the put.
  pcall(vim.cmd, 'undojoin')
  vim.api.nvim_buf_set_lines(buf, s - 1, s - 1 + k, false, block)
  local row = vim.api.nvim_win_get_cursor(0)[1]
  if row >= s and row < s + k then
    vim.api.nvim_win_set_cursor(0, { row, view.parse(block[row - s + 1]).col })
  end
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

-- The edits of the modified filer buffers, for the Go side.
local function edits()
  local out = {}
  for buf, st in pairs(M.bufs) do
    if live(buf) and st.base and (not same_text(buf, st.base.lines) or has_labels(buf)) then
      local labels = {}
      for id, text in pairs(st.labels or {}) do
        table.insert(labels, { id = id, text = text })
      end
      table.insert(out, {
        buf = buf,
        uri = vim.uri_from_bufnr(buf),
        lines = lines_of(buf),
        visible = ids_of(st.base.lines),
        labels = labels,
      })
    end
  end
  return out
end

-- The problems of each filer buffer, as the last check found them: buf ->
-- list (for the tests: the language server shows them).
local problems = {}

-- Colour the lines of every filer buffer by what saving does (new, a copy,
-- moved or renamed): st.states, line text -> state. The check sends the
-- problems that keep the edits from being saved to the language server.
-- What a line is can hang on the edits of another buffer (a line cut
-- there and put here is a move), so all of them are read again. The Go
-- side is asked even when no buffer has edits once there were problems: it
-- tells the language server that they are gone.
local function recolor()
  local es = edits()
  local ok, res = true, { states = {}, problems = {} }
  if #es > 0 or next(problems) then
    ok, res = pcall(req, 'check', es)
  end
  local by = {}
  for _, e in ipairs(es) do
    by[e.buf] = e.lines
  end
  for _, st in pairs(M.bufs) do
    st.states = nil
  end
  for _, r in ipairs(ok and res.states or {}) do
    local st, lines = M.bufs[r.buf], by[r.buf]
    if st and lines then
      st.states = {}
      for i, state in ipairs(r.states) do
        if lines[i] then
          st.states[lines[i]] = state
        end
      end
    end
  end
  local probs = {}
  for buf, st in pairs(M.bufs) do
    if live(buf) then
      view.decorate(buf, st)
      probs[buf] = {}
    end
  end
  for _, p in ipairs(ok and res.problems or {}) do
    if probs[p.buf] then
      table.insert(probs[p.buf], p)
    end
  end
  local now = {}
  for buf, list in pairs(probs) do
    if #list > 0 then
      now[buf] = list
    end
  end
  problems = now
end

local recolor_pending = false

local function recolor_later()
  if recolor_pending then
    return
  end
  recolor_pending = true
  vim.schedule(function()
    recolor_pending = false
    recolor()
  end)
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

-- exp_of(lines), keeping from old the directories not on lines: those
-- inside a closed directory, which open again with it as they were.
local function exp_kept(old, lines)
  local exp, shown = exp_of(lines), {}
  for _, l in ipairs(lines) do
    shown[l.id] = true
  end
  for id in pairs(old or {}) do
    if not shown[id] then
      exp[id] = true
    end
  end
  return exp
end

-- User GodaFilerRead, data {buf, spec}: buf read the disk (opened, read
-- again, saved). Which directories to open then is the user's: the Git
-- status all open, say (actions.expand_all in the buffer).
local function read_event(buf)
  local st = M.bufs[buf]
  if st then
    vim.api.nvim_exec_autocmds('User', { pattern = 'GodaFilerRead', data = { buf = buf, spec = st.spec }, modeline = false })
  end
end

-- Where the language server listens ({pipe} or {host, port}), false when
-- it cannot be started.
local lsp_addr

-- Attach buf to the language server of the filer (the client
-- "goda_filer", shared by every filer buffer): the problems that keep the
-- edits from being saved are its diagnostics, and it completes and
-- describes the labels. Set it up as any client (vim.diagnostic.config,
-- LspAttach).
local function attach_lsp(buf)
  if lsp_addr == nil then
    local ok, addr = pcall(req, 'lsp')
    if not ok then
      notify('no language server: ' .. errmsg(addr), vim.log.levels.WARN)
      lsp_addr = false
    else
      lsp_addr = addr
    end
  end
  if not lsp_addr then
    return
  end
  local cmd
  if lsp_addr.pipe then
    cmd = vim.lsp.rpc.connect(lsp_addr.pipe)
  else
    cmd = vim.lsp.rpc.connect(lsp_addr.host, lsp_addr.port)
  end
  vim.lsp.start({ name = 'goda_filer', cmd = cmd }, { bufnr = buf })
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
  st.labels = {}
  local texts = view.texts(page.lines, st)
  view.reset(buf, texts)
  st.holds = {}
  set_base(buf, exp_kept(st.base.exp, page.lines), state.hidden, texts)
  vim.bo[buf].modifiable = not page.root.read_only
  view.decorate(buf, st)
  read_event(buf)
  return true
end

-- Read the directory of buf again (refused when it has edits).
local function refresh(buf)
  update_modified(buf)
  if vim.bo[buf].modified then
    notify('save or undo the changes before reading the directory again', vim.log.levels.WARN)
    return false
  end
  return reload(buf)
end

-- Open the directories that the current undo state holds closed (set
-- below).
local reopen

-- The options of a filer buffer. :bdelete clears those that are not
-- set when it is read again (filetype, so the syntax that hides the IDs).
local function buffer_options(buf)
  vim.bo[buf].buftype = 'acwrite'
  vim.bo[buf].bufhidden = 'hide'
  vim.bo[buf].swapfile = false
  -- The IDs mean nothing in another session.
  vim.bo[buf].undofile = false
  if vim.bo[buf].filetype ~= 'goda_filer' then
    vim.bo[buf].filetype = 'goda_filer'
  end
end

local function setup_buffer(buf)
  buffer_options(buf)
  local group = vim.api.nvim_create_augroup('goda_filer_buf_' .. buf, { clear = true })
  -- :edit reads the disk again, unless there are edits; :edit! drops them.
  vim.api.nvim_create_autocmd('BufReadCmd', {
    group = group, buffer = buf,
    callback = function()
      -- Read again after :bdelete: the text and its edits are gone.
      if M.bufs[buf].unloaded then
        M.bufs[buf].unloaded = nil
        buffer_options(buf)
        reload(buf)
        attach_lsp(buf)
        return recolor_later()
      end
      update_modified(buf)
      if vim.v.cmdbang == 1 or not vim.bo[buf].modified then
        reload(buf)
        recolor_later()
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
  vim.api.nvim_create_autocmd({ 'TextChanged', 'InsertLeave' }, {
    group = group, buffer = buf,
    callback = function(ev)
      if ev.event == 'TextChanged' then
        reindent_put(buf)
      end
      reopen(buf)
      settle(buf)
      update_modified(buf)
      recolor_later()
    end,
  })
  -- Keep the cursor off the hidden ID, so that an edit starts at the name.
  vim.api.nvim_create_autocmd({ 'CursorMoved', 'CursorMovedI' }, {
    group = group, buffer = buf,
    callback = function()
      local c = vim.api.nvim_win_get_cursor(0)
      -- The cursor line before a change (as long as no line came or went).
      local st = M.bufs[buf]
      if st and st.prev and #st.prev == vim.api.nvim_buf_line_count(buf) then
        st.cur = c[1]
      end
      local line = vim.api.nvim_get_current_line()
      local p = view.parse(line)
      if p.id and c[2] < p.col then
        vim.api.nvim_win_set_cursor(0, { c[1], p.col })
      end
    end,
  })
  vim.api.nvim_create_autocmd('BufHidden', {
    group = group, buffer = buf,
    callback = function()
      update_modified(buf)
    end,
  })
  vim.api.nvim_create_autocmd('BufUnload', {
    group = group, buffer = buf,
    callback = function()
      if M.bufs[buf] then
        M.bufs[buf].unloaded = true
      end
      vim.schedule(recolor)
    end,
  })
  vim.api.nvim_create_autocmd('BufWipeout', {
    group = group, buffer = buf,
    callback = function()
      M.bufs[buf] = nil
      pcall(req, 'close', buf)
      vim.schedule(recolor)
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
  st.fresh = true
  st.root = page.root
  setup_buffer(buf)
  local texts = view.texts(page.lines, st)
  view.reset(buf, texts)
  st.holds = {}
  set_base(buf, exp_of(page.lines), config.get('hidden'), texts)
  vim.bo[buf].modifiable = not page.root.read_only
  view.decorate(buf, st)
  -- A buffer already in a window (a session that gives a filer its name
  -- with :file and reads it later) gets no BufWinEnter: hide the IDs there.
  for _, win in ipairs(vim.fn.win_findbuf(buf)) do
    view.window_options(win)
  end
  attach_lsp(buf)
  read_event(buf)
  return buf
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

-- Which buffer shows a spec, and by what name, is not the plugin's: it asks
-- your config with the User event GodaFilerOpen, data {spec, dir, new,
-- reuse, local_path, name}, and that opens it in the current window (an
-- :edit of a name that a BufReadCmd of yours reads with opts.buf, say).
-- False when no config answers.
local function route(data)
  if #vim.api.nvim_get_autocmds({ event = 'User', pattern = 'GodaFilerOpen' }) == 0 then
    notify('nothing opens ' .. data.spec .. ': no User GodaFilerOpen autocmd', vim.log.levels.WARN)
    return false
  end
  vim.api.nvim_exec_autocmds('User', { pattern = 'GodaFilerOpen', data = data, modeline = false })
  return true
end

-- The filer buffer of the current window, when a move inside the filer
-- (<CR>, the parent) to spec may read spec in it in place of a new buffer
-- (reuse of GodaFilerOpen): it has no edits, no other window shows it, and
-- no buffer shows spec yet. A buffer with edits stays, so that a line cut
-- from it can be put in the next one. Opening a filer from outside (open())
-- never reuses one.
local function reusable(spec)
  local buf = vim.api.nvim_get_current_buf()
  if not live(buf) or M.bufs[buf].spec == spec or #vim.fn.win_findbuf(buf) ~= 1 then
    return nil
  end
  for b, st in pairs(M.bufs) do
    if st.spec == spec and is_filer(b) then
      return nil
    end
  end
  update_modified(buf)
  if vim.bo[buf].modified then
    return nil
  end
  return buf
end

-- opts.replace of open(): a buffer that only stands for a directory in the
-- current window (the empty buffer that :edit dir, or a hijack of a
-- FileType or BufReadCmd, made). Opening a filer with :edit name from it
-- makes the stand-in the window's #, and wiping it then leaves no # at all:
-- the buffer the person was in before :edit dir is lost from <C-^>. So the
-- stand-in goes to your config as reuse (the filer is read in it: the
-- window keeps its buffer, # and jumps), and when your config shows another
-- buffer (spec is open already, or it ignores reuse) the stand-in is wiped
-- and the window gets back the # it had. Returns the stand-in and that #,
-- or nil when buf is not one: not the current buffer, a filer, edited, or
-- shown in another window too (then it stays, as the window's #).
local function standin(buf)
  if not buf or buf == 0 or buf ~= vim.api.nvim_get_current_buf() or is_filer(buf)
      or vim.bo[buf].modified or #vim.fn.win_findbuf(buf) ~= 1 then
    return nil
  end
  return buf, vim.fn.bufnr('#')
end

-- After the router: wipe the stand-in when no window shows it any more (a
-- buffer with edits stays), and give the current window back the # the
-- stand-in had in place of the stand-in itself.
local function drop_standin(stand, alt)
  if not vim.api.nvim_buf_is_valid(stand) or is_filer(stand) or #vim.fn.win_findbuf(stand) > 0
      or vim.bo[stand].modified then
    return
  end
  local was = vim.fn.bufnr('#') == stand
  vim.api.nvim_buf_delete(stand, { force = true })
  if was and alt > 0 and alt ~= vim.api.nvim_get_current_buf() and vim.api.nvim_buf_is_valid(alt) then
    vim.fn.setreg('#', alt)
  end
end

-- Open the directory spec ("local:/home/me", "rclone:drive:photos": the
-- backends are the ones the configuration module registers) in the current
-- window, through your config (User GodaFilerOpen, above). opts: new (a new
-- buffer even when spec is open, told to your config); buf (load into this
-- buffer and leave the windows alone, for a BufReadCmd of your own: a filer
-- buffer of the same spec is left as it is, as it reads itself; one of
-- another spec, with no edits, reads spec in place of its own); replace
-- (the buffer of the current window that stands for spec, such as the
-- buffer of a directory that :edit made: see replace_with).
-- Returns the filer buffer shown, or nil.
local function open_dir(spec, opts, moving)
  opts = opts or {}
  if opts.buf and is_filer(opts.buf) then
    local st = M.bufs[opts.buf]
    spec = resolve(spec)
    if not spec or st.spec == spec or not live(opts.buf) then
      return opts.buf
    end
    update_modified(opts.buf)
    if vim.bo[opts.buf].modified then
      notify('save or undo the changes before reading another directory in this buffer', vim.log.levels.WARN)
      return nil
    end
    -- Read again what it showed when spec cannot be read.
    local was = st.spec
    pcall(req, 'close', opts.buf)
    vim.bo[opts.buf].modifiable = true
    local buf = load(opts.buf, spec)
    if not buf then
      if load(opts.buf, was) then
        M.bufs[opts.buf].fresh = nil
      end
    end
    return buf
  end
  spec = resolve(spec)
  if not spec then
    return nil
  end
  if opts.buf then
    return load(opts.buf, spec)
  end
  local stand, alt = standin(opts.replace)
  local reuse = stand or moving and not opts.new and reusable(spec) or nil
  local routed = route({ spec = spec, dir = true, new = opts.new and true or false, reuse = reuse })
  if stand then
    drop_standin(stand, alt)
  end
  if not routed then
    return nil
  end
  local buf = vim.api.nvim_get_current_buf()
  local st = M.bufs[buf]
  if not (is_filer(buf) and st.spec == spec) then
    return nil
  end
  -- Shown again (not read just now): read the disk, unless it has edits.
  if st.fresh then
    st.fresh = nil
    if buf == reuse then
      vim.api.nvim_win_set_cursor(0, { 1, 0 })
    end
  elseif live(buf) then
    update_modified(buf)
    if not vim.bo[buf].modified then
      reload(buf)
    end
  end
  return buf
end

function M.open(spec, opts)
  return open_dir(spec, opts, false)
end

-- Go to the directory spec from the filer of the current window (<CR>, the
-- parent): in the same buffer when it has no edits.
local function move(spec)
  return open_dir(spec, {}, true)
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

-- Is the directory of line lnum (p) of buf open: lines under it, or open
-- and read empty.
local function is_open(buf, lnum, p)
  if next_is_child(buf, lnum, p.indent) then
    return true
  end
  local s = M.bufs[buf] and M.bufs[buf].base
  return p.id ~= nil and s ~= nil and s.empty[p.id] == true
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

-- The text of an undo state with its hold: the lines with the directories
-- that it holds closed opened (real), and the IDs of those (hidden).
local function held(text, hold)
  if hold then
    return vim.deepcopy(hold.real), vim.deepcopy(hold.hidden)
  end
  return text, {}
end

-- The lines shown for real with the directories of hidden closed, and the
-- hold to keep (nil when none is closed).
local function shown_of(real, hidden)
  if next(hidden) == nil then
    return real, nil
  end
  local drop = {}
  for id in pairs(hidden) do
    local at, n = find(real, id)
    if n == 1 then
      for j = at + 1, subtree(real, at, view.parse(real[at]).indent) do
        drop[j] = true
      end
    end
  end
  local out, line = {}, nil
  for j, l in ipairs(real) do
    if not drop[j] then
      table.insert(out, l)
      local id = view.parse(l).id
      if not line and id and hidden[id] then
        line = #out
      end
    end
  end
  return out, { real = real, hidden = hidden, line = line }
end

local function warn(msg)
  notify(msg, vim.log.levels.WARN)
end

-- Open the directory of line lnum (p) of buf: every directory in it too,
-- deep.
local function expand(buf, lnum, p, deep)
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
  local ok, res = pcall(req, 'expand', buf, p.id, math.floor(bp.indent / 2) + 1, state, deep and true or false)
  if not ok then
    return notify(errmsg(res), vim.log.levels.ERROR)
  end
  local lines = res.lines
  if st.meta[p.id] then
    st.meta[p.id].hidden = res.hidden
  end
  local add = view.texts(lines, st)
  for id in pairs(exp_of(lines)) do
    exp[id] = true
  end
  -- Put the lines under the directory in a text (the base, the lines and
  -- every state of the undo history), indented as the directory is there.
  -- A text where it is not on one line, or open already, is kept as it is.
  local function put(text)
    local at, n = find(text, p.id)
    if n ~= 1 then
      return text
    end
    local next = text[at + 1]
    if next and vim.trim(next) ~= '' and view.parse(next).indent > view.parse(text[at]).indent then
      return text
    end
    local shift = view.parse(text[at]).indent - bp.indent
    local out = vim.list_slice(text, 1, at)
    for _, t in ipairs(add) do
      local ws = t:match('^ *')
      table.insert(out, string.rep(' ', math.max(0, #ws + shift)) .. t:sub(#ws + 1))
    end
    return vim.list_extend(out, text, at + 1)
  end
  -- A state that holds the directory closed shows the lines it held.
  local function open(text, hold)
    local real, hidden = held(text, hold)
    if hidden[p.id] then
      hidden[p.id] = nil
    else
      real = put(real)
    end
    return shown_of(real, hidden)
  end
  local col = vim.api.nvim_win_get_cursor(0)[2]
  st.holds = history.rebuild(buf, open, st.holds)
  if vim.api.nvim_get_current_buf() == buf then
    vim.api.nvim_win_set_cursor(0, { lnum, col })
  end
  set_base(buf, exp, s.hidden, put(s.lines))
  update_modified(buf)
  view.decorate(buf, st)
end

-- An undo or redo onto a state that holds directories closed (their lines
-- changed by an edit there) opens them, so the edit shows. The cursor goes
-- to the first line that the opening brings and the base does not have.
local reopening = false
reopen = function(buf)
  local st = M.bufs[buf]
  if reopening or not (st and st.holds and next(st.holds)) or vim.api.nvim_get_current_buf() ~= buf then
    return
  end
  local seq = vim.fn.undotree().seq_cur
  if not st.holds[seq] then
    return
  end
  reopening = true
  local before = {}
  for _, l in ipairs(lines_of(buf)) do
    before[l] = true
  end
  local cursor = vim.api.nvim_win_get_cursor(0)
  for _ = 1, 100 do
    local hold = st.holds[vim.fn.undotree().seq_cur]
    if not hold then
      break
    end
    local text, opened = lines_of(buf), false
    for id in pairs(hold.hidden) do
      local at, n = find(text, id)
      if n == 1 then
        expand(buf, at, view.parse(text[at]))
        opened = true
        break
      end
    end
    if not opened then
      st.holds[vim.fn.undotree().seq_cur] = nil
      break
    end
  end
  local base = {}
  for _, l in ipairs(st.base and st.base.lines or {}) do
    base[l] = true
  end
  local text = lines_of(buf)
  for j, l in ipairs(text) do
    if not before[l] and not base[l] then
      cursor = { j, 0 }
      break
    end
  end
  vim.api.nvim_win_set_cursor(0, { math.min(cursor[1], #text), cursor[2] })
  reopening = false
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
-- inside another). The directories inside them stay open or closed as they
-- were, to show so when they open again (as a fold does), or close too
-- when all.
local function close(buf, s, dirs, all)
  local text = lines_of(buf)
  local exp = vim.deepcopy(s.exp)
  local cut = {} -- base indexes to drop
  for i, d in pairs(dirs) do
    if d.bi then
      local blast = subtree(s.lines, d.bi, view.parse(s.lines[d.bi]).indent)
      for j = d.bi + 1, blast do
        cut[j] = true
        local id = view.parse(s.lines[j]).id
        if id and all then
          exp[id] = nil
        end
      end
    end
    exp[d.p.id] = nil
  end
  local base = {}
  for j, l in ipairs(s.lines) do
    if not cut[j] then
      table.insert(base, l)
    end
  end
  -- The lines to drop from a text (the lines and every state of the undo
  -- history): those under each directory that is on one line there.
  local function dropped(text)
    local drop = {}
    for _, d in pairs(dirs) do
      local at, n = find(text, d.p.id)
      if n == 1 then
        local last = subtree(text, at, view.parse(text[at]).indent)
        for j = at + 1, last do
          drop[j] = true
        end
      end
    end
    return drop
  end
  -- The lines under each directory in the base, as subtree gives them.
  local was = {}
  for _, d in pairs(dirs) do
    was[d.p.id] = d.bi and select(2, subtree(s.lines, d.bi, view.parse(s.lines[d.bi]).indent)) or {}
  end
  -- A state whose lines under a directory are not those of the base (an
  -- edit undone, or one to redo) keeps them in its hold, and the
  -- directory opens again when the state is shown (reopen).
  local function shut(text, hold)
    local real, hidden = held(text, hold)
    local drop = {}
    for _, d in pairs(dirs) do
      local at, n = find(real, d.p.id)
      if n == 1 then
        local last, inside = subtree(real, at, view.parse(real[at]).indent)
        if vim.deep_equal(inside, was[d.p.id]) then
          for j = at + 1, last do
            drop[j] = true
          end
        else
          hidden[d.p.id] = true
        end
      end
    end
    local out = {}
    for j, l in ipairs(real) do
      if not drop[j] then
        table.insert(out, l)
      end
    end
    return shown_of(out, hidden)
  end
  -- The cursor stays on its line, or goes to the line above the ones
  -- dropped.
  local cur = vim.api.nvim_win_get_cursor(0)
  local drop, row = dropped(text), 0
  for j = 1, cur[1] do
    if not drop[j] then
      row = row + 1
    end
  end
  local st = M.bufs[buf]
  st.holds = history.rebuild(buf, shut, st.holds)
  if vim.api.nvim_get_current_buf() == buf then
    vim.api.nvim_win_set_cursor(0, { math.max(1, row), drop[cur[1]] and 0 or cur[2] })
  end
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
  if e.enter then
    -- An entry that leads to the root of another backend (a commit of a
    -- log, to its tree).
    return move(e.enter)
  end
  if e.dir then
    return move(e.spec)
  end
  route({ spec = e.spec, dir = false, new = false, local_path = e.local_path, name = e.name })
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
    -- The cursor of the current window when it shows buf (the same buffer
    -- can be in more windows, such as a float), else of a window with it.
    local win = vim.api.nvim_win_get_buf(0) == buf and 0 or vim.fn.bufwinid(buf)
    lnum = vim.api.nvim_win_get_cursor(win ~= -1 and win or 0)[1]
  end
  local line = vim.api.nvim_buf_get_lines(buf, lnum - 1, lnum, false)[1] or ''
  local p = view.parse(line)
  if not p.id then
    return nil
  end
  local ok, e = pcall(req, 'entry', p.id)
  return ok and e or nil
end

-- The spec of the root that buf shows (the current buffer by default), or
-- nil when buf is not a filer buffer.
function M.root(buf)
  buf = (buf == nil or buf == 0) and vim.api.nvim_get_current_buf() or buf
  local st = is_filer(buf) and M.bufs[buf]
  return st and st.root and st.root.spec or nil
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
    if is_open(buf, lnum, p) then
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
  if is_open(buf, lnum, p) then
    collapse(buf, lnum, p)
  else
    expand(buf, lnum, p)
  end
end

-- The indent of a new line lnum of the current buffer ('indentexpr' of
-- indent/goda_filer.vim), in the way of a put (paste.lua): a line opened
-- after an open directory (o on it) goes into it, as its first line, even
-- when it is empty. -1 (keep the indent, 'autoindent') for any other line:
-- a line opened above another (O) goes beside it. Which one it was is told
-- by the cursor line before the change (st.cur), as for a put.
function M.indent(lnum)
  lnum = lnum or vim.v.lnum
  local buf = vim.api.nvim_get_current_buf()
  local st = M.bufs[buf]
  if not (st and st.base) or lnum < 2 or st.cur ~= lnum - 1 then
    return -1
  end
  local p = view.parse(vim.api.nvim_buf_get_lines(buf, lnum - 2, lnum - 1, false)[1])
  if not (p.id and is_dir(st, p)) then
    return -1
  end
  -- Under the directory: the line after the new one, or nothing when it
  -- was read empty.
  local after = vim.api.nvim_buf_get_lines(buf, lnum, lnum + 1, false)[1]
  if (after and vim.trim(after) ~= '' and view.parse(after).indent > p.indent) or st.base.empty[p.id] then
    return p.indent + 2
  end
  return -1
end

-- Open the directory of the cursor line (nothing when it is open).
function M.actions.expand()
  local buf, lnum, p = cursor_entry()
  local meta = p.id and M.bufs[buf].meta[p.id]
  if meta and (meta.type == 'dir' or meta.linkdir) and not is_open(buf, lnum, p) then
    expand(buf, lnum, p)
  end
end

-- Open the directory of the cursor line and every directory in it (as zO
-- opens the folds under the cursor).
function M.actions.expand_recursive()
  local buf, lnum, p = cursor_entry()
  local meta = p.id and M.bufs[buf].meta[p.id]
  if not (meta and (meta.type == 'dir' or meta.linkdir)) then
    return
  end
  if is_open(buf, lnum, p) then
    -- Open: the directories closed in it.
    local text = lines_of(buf)
    local last = subtree(text, lnum, p.indent)
    for i = last, lnum + 1, -1 do
      local q = view.parse(text[i])
      local m = q.id and M.bufs[buf].meta[q.id]
      if m and (m.type == 'dir' or m.linkdir) and not is_open(buf, i, q) then
        expand(buf, i, q, true)
      end
    end
  else
    expand(buf, lnum, p, true)
  end
end

-- Open every directory of the buffer (as zR opens every fold).
function M.actions.expand_all()
  local buf = vim.api.nvim_get_current_buf()
  local text = lines_of(buf)
  local cursor = vim.api.nvim_win_get_cursor(0)
  for i = #text, 1, -1 do
    local q = view.parse(text[i])
    local m = q.id and M.bufs[buf].meta[q.id]
    if m and (m.type == 'dir' or m.linkdir) and not is_open(buf, i, q) then
      expand(buf, i, q, true)
    end
  end
  vim.api.nvim_win_set_cursor(0, { math.min(cursor[1], vim.api.nvim_buf_line_count(buf)), cursor[2] })
end

-- Close the directory of the cursor line, or the one it is in.
function M.actions.collapse()
  local buf, lnum, p = cursor_entry()
  if p.id and is_open(buf, lnum, p) then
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
    if vim.trim(text[i]) ~= '' and is_open(buf, i, p) then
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
    close(buf, s, dirs, true)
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
  local name = st.root.parent_name
  local nb = move(st.root.parent)
  if nb and name then
    view.cursor_to_name(nb, name, M.bufs[nb] and M.bufs[nb].meta)
  end
end

-- Make the directory of the cursor line the root.
function M.actions.enter()
  local _, _, p = cursor_entry()
  if not p.id then
    return
  end
  local e = entry(p.id)
  if e and e.enter then
    move(e.enter)
  elseif e and e.dir then
    move(e.spec)
  end
end

function M.actions.toggle_hidden()
  local buf = vim.api.nvim_get_current_buf()
  update_modified(buf)
  if vim.bo[buf].modified then
    return warn('save or undo the changes before showing or hiding dot files')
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
  for buf in pairs(M.bufs) do
    if live(buf) then
      reload(buf)
    end
  end
  recolor()
end

-- The last keys typed, to tell a :write that quits (:wq, :x, ZZ) from one
-- that does not, like oil.nvim: the save is confirmed after the command,
-- so Vim refuses to quit, and the quit is done once the save is.
local keys = ''
vim.on_key(function(key)
  keys = (keys .. key):sub(-8)
end, vim.api.nvim_create_namespace('goda_filer_keys'))

local function quit_after()
  for _, k in ipairs({ ':wq\r', ':x\r', ':xit\r', ':exit\r', 'ZZ' }) do
    if vim.endswith(keys, k) then
      return 'quit'
    end
  end
  for _, k in ipairs({ ':wqa\r', ':wqall\r', ':xa\r', ':xall\r' }) do
    if vim.endswith(keys, k) then
      return 'qall'
    end
  end
end

-- Save the edits of every filer buffer together (:write, :update, ZZ in
-- any of them).
function M.save()
  local es = edits()
  for _, b in ipairs(vim.tbl_keys(M.bufs)) do
    update_modified(b)
  end
  if #es == 0 then
    return
  end
  local quit, win = quit_after(), vim.api.nvim_get_current_win()
  local function done()
    if quit and vim.api.nvim_get_current_win() == win then
      pcall(vim.cmd, quit)
    end
  end
  local ok, plan = pcall(req, 'plan', es)
  if not ok then
    notify(errmsg(plan), vim.log.levels.ERROR)
    return
  end
  if plan.problems then
    -- Not saved: shown on their lines (the Go side keeps what only a plan
    -- finds while the buffer is as it is).
    recolor()
    notify('not saved: ' .. plan.message, vim.log.levels.ERROR)
    return
  end
  if #plan.ops == 0 then
    pcall(req, 'discard', plan.id)
    after_save()
    return vim.schedule(done)
  end
  local function apply()
    local ok2, res = pcall(req, 'apply', plan.id)
    after_save()
    if not ok2 then
      notify(errmsg(res), vim.log.levels.ERROR)
      return
    end
    if not res.ok then
      return confirm.report(res)
    end
    -- After the write command, which refuses to quit (the buffer was
    -- modified when it ended).
    vim.schedule(done)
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
  -- The filetype of its path in the backend: the spec is "domain:key"
  -- before it ("rclone:drive:Makefile" has no name of its own).
  local ft = vim.filetype.match({ filename = file.path ~= '' and file.path or spec, buf = buf })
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
-- local path. With opts.buf, read it into that buffer (for a BufReadCmd of
-- your own: a buffer that already holds a file is left as it is, as it
-- reads itself), which :edit reads again and :write writes back. Without,
-- your config opens it, as for a directory (User GodaFilerOpen). Returns
-- the buffer, or nil.
function M.open_file(spec, opts)
  opts = opts or {}
  local buf = opts.buf
  if buf and M.files[buf] then
    return buf
  end
  if not buf then
    route({ spec = spec, dir = false, new = false })
    buf = vim.api.nvim_get_current_buf()
    return M.files[buf] == spec and buf or nil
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
  return buf
end

-- The marks of entries that a late marker (git, say) of the Go side gave
-- after their listing: put them on the lines of those entries.
function M._marks(updates)
  local by = {}
  for _, u in ipairs(updates or {}) do
    by[u.id] = u.mark
  end
  for buf, st in pairs(M.bufs) do
    local changed = false
    for id, mark in pairs(by) do
      local meta = st.meta[id]
      if meta and not vim.deep_equal(meta.mark, mark) then
        meta.mark = mark
        changed = true
      end
    end
    if changed and live(buf) then
      view.decorate(buf, st)
    end
  end
end

-- Whole labels. A label of more than one line (the message of a commit)
-- shows its first line, and editing the line edits the first line; the
-- whole is read and set with these two, to be edited as the user likes (a
-- buffer of its own, a float, a prompt): the filer has no UI for it.

-- The whole label of the entry of line lnum of the filer buffer buf: {id,
-- text}, the text as the line says it (its first line) after the label set
-- (set_label) or read. nil and an error when the line is not an entry of
-- a labeled buffer.
function M.label(buf, lnum)
  if buf == 0 then
    buf = vim.api.nvim_get_current_buf()
  end
  if not live(buf) then
    return nil, 'not a filer buffer'
  end
  local st = M.bufs[buf]
  if not (st.root and st.root.labeled) then
    return nil, 'the lines of this buffer are names, not labels'
  end
  local line = vim.api.nvim_buf_get_lines(buf, lnum - 1, lnum, false)[1] or ''
  local p = view.parse(line)
  local meta = p.id and st.meta[p.id]
  if not meta then
    return nil, 'no entry on this line'
  end
  local whole = st.labels and st.labels[p.id] or meta.label or ''
  local rest = whole:match('^[^\n]*(\n.*)$') or ''
  return { id = p.id, text = line:sub(p.col + 1):gsub('%s+$', '') .. rest }
end

-- Set the whole label of the entry id in the filer buffer buf to text, to
-- be saved with the buffer (:write, the confirmation as for any edit): its
-- line shows the first line, and the buffer is modified. true, or nil and
-- an error (a line gone). The backend checks it as it checks the lines.
function M.set_label(buf, id, text)
  if buf == 0 then
    buf = vim.api.nvim_get_current_buf()
  end
  if not live(buf) then
    return nil, 'not a filer buffer'
  end
  local st = M.bufs[buf]
  local ls = lines_of(buf)
  local i = find(ls, id)
  if not i then
    return nil, 'the line of the entry is gone'
  end
  local q = view.parse(ls[i])
  local new = ls[i]:sub(1, q.col) .. text:match('^[^\n]*')
  if new ~= ls[i] then
    vim.api.nvim_buf_set_lines(buf, i - 1, i, false, { new })
  end
  st.labels = st.labels or {}
  if st.meta[id] and st.meta[id].label == text then
    st.labels[id] = nil
  else
    st.labels[id] = text
  end
  update_modified(buf)
  recolor()
  return true
end

-- Run the action name in the current buffer, when it is a filer buffer
-- (the <Plug>(goda-filer-...) maps of plugin/goda_filer.vim).
function M.run(name)
  if is_filer(vim.api.nvim_get_current_buf()) then
    M.actions[name]()
  end
end

-- The problems of buf as the last check found them, for a test (the
-- language server shows them).
function M._problems(buf)
  return vim.deepcopy(problems[buf] or {})
end

-- What saving does to each line of buf, for a test: line -> state.
function M._states(buf)
  recolor()
  local st, out = M.bufs[buf], {}
  for i, l in ipairs(lines_of(buf)) do
    out[i] = st.states and st.states[l] or (view.parse(l).id and '' or 'new')
  end
  return out
end

return M
