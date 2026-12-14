-- goda-filer.vim: edit directories as buffers, on goda.vim.
-- (:help goda-filer. The public functions are those of M without a
-- leading "_"; the rest is internal and may change.)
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
local merge = require('goda_filer.merge')
local paste = require('goda_filer.paste')
local host = require('goda_filer.host')
local util = require('goda_filer.util')

local M = {}

-- The plan being saved in the background ({id, bufs}), or nil. While it
-- is, the Go side is busy with it: no other request is sent, and the filer
-- buffers cannot be changed.
local saving

-- A Go side has answered since the filer buffers were last read: when it
-- is no longer running (goda_filer#build() stops it, or it ended), the
-- next one knows none of them.
local hosted = false
local rehosting = false
-- The Go side stopped, and the filer buffers are not read again yet.
local stale = false

-- Read the filer buffers again on a new Go side, and end the save the old
-- one was doing. true when it was to be done.
local function rehost_now()
  if not stale or rehosting then
    return false
  end
  stale = false
  rehosting = true
  local ok, err = pcall(M._rehost)
  rehosting = false
  if not ok then
    host.notify('goda-filer: ' .. tostring(err), host.levels.ERROR)
  end
  return true
end

-- Whether the Go side stopped and the buffers are to be read again. It
-- changes no buffer (a 'statusline' may ask): host_gone() reads them, at
-- the next request or key. (Not in a callback of vim.schedule: one may run
-- while goda.vim waits for the new Go side to start.)
local function seen_gone()
  if not stale and hosted and not rehosting and host.fn['goda#is_running']('filer') == 0 then
    stale = true
    hosted = false
  end
  return stale
end

-- Whether no buffer can be changed now (E565: a 'statusline', an
-- <expr> map): tried on a scratch buffer of the plugin's.
local probe
local function text_locked()
  if not (probe and host.buf_valid(probe)) then
    local ok, b = pcall(host.new_buf, true)
    if not ok then
      return true
    end
    probe = b
  end
  local ok, err = pcall(host.set_lines, probe, 1, nil, {})
  return not ok and tostring(err):find('E565', 1, true) ~= nil
end

-- The Go side stopped: read the filer buffers again now (from a request,
-- a command or a key; not where the text cannot change). true when it had.
local function host_gone()
  seen_gone()
  return rehost_now()
end
M._host_gone = host_gone

-- A request to the Go side. wait: with no time limit (it reads or writes a
-- backend, which may be a slow remote); else g:goda#request_timeout.
local restarted = 'goda-filer: the Go side stopped (goda_filer#build(), or it ended): the filer buffers are read again on a new one; do it again'
-- The requests that name a buffer or an entry of the Go side that was
-- stopped (the others do not need what it knew).
local of_old = {
  adopt = true,
  apply = true,
  check = true,
  close = true,
  discard = true,
  entries = true,
  entry = true,
  expand = true,
  list = true,
  plan = true,
  render = true,
  root = true
}
local function call(wait, method, args)
  if host_gone() and of_old[method] then
    error(restarted, 0)
  end
  if saving and method ~= 'cancel' then
    error('goda-filer: saving, wait for it or cancel it (require("goda_filer").cancel())', 0)
  end
  local ok, res = pcall(host.fn['goda_filer#internal#goda#request'], method, args, wait)
  if ok then
    hosted = true
    return res
  end
  error(res, 0)
end

local function req(method, ...)
  return call(false, method, { ... })
end

local function req_wait(method, ...)
  return call(true, method, { ... })
end

-- The errors of a public function that returns them (quietly()) in place
-- of telling them.
local collected

local function notify(msg, level)
  -- An error thrown by a public function names the plugin already.
  msg = tostring(msg):gsub('^goda%-filer: ', '')
  if collected and (level or 0) >= host.levels.WARN then
    table.insert(collected, msg)
    return
  end
  host.notify('goda-filer: ' .. msg, level or host.levels.INFO)
end

-- f(...), with the errors and warnings it would tell returned: its result,
-- or nil and the first of them.
local function quietly(f, ...)
  local outer = collected
  collected = {}
  local ok, res = pcall(f, ...)
  local msgs = collected
  collected = outer
  if not ok then
    return nil, (tostring(res):gsub('^goda%-filer: ', ''))
  end
  if res == nil and msgs[1] then
    return nil, msgs[1]
  end
  -- Done, with warnings on the way: those are told.
  for _, m in ipairs(msgs) do
    notify(m, host.levels.WARN)
  end
  return res
end
M._quietly = quietly

-- The message of an error of a request: what the Go side said, without the
-- chain of the calls that carried it ("...Error invoking 'filer.read' on
-- channel 4:", from Neovim 0.12 "...Invoking 'filer.read' on channel 4:").
local function errmsg(e)
  e = tostring(e)
  e = e:match(".*[Ii]nvoking '[^']*' on channel %d+:%s*(.*)$") or e
  e = e:gsub('^Vim:', ''):gsub('^vim/_editor%.lua:%d+: ', ''):gsub('^Vim%(%a+%):', '')
  -- Where in Vim script it was thrown.
  e = e:gsub('^command line%.%..-, line %d+: ', ''):gsub('^function .-, line %d+: ', '')
  e = util.trim(e):gsub('^goda%-filer: ', '')
  return e
end

-- Listings (the directories a buffer shows) are made by the Go side in
-- the background (its request list). One done within LIST_WAIT
-- milliseconds is the answer of the request, and is shown at once (no
-- flicker for a quick one, as the local files); a slower one is pending:
-- the buffer says it is being read (begin_loading), and the result comes
-- later (M._listed), its lines before it as they come from a backend that
-- lists a part at a time (M._listed_part). The buffer can be edited
-- meanwhile: what comes is put in among the edits (reconcile). Each
-- listing has a number; a new one of a buffer drops the one before (as the
-- Go side does), parts and all, and so does the buffer gone.
local LIST_WAIT = 100

-- What a listing brings is put into a buffer in Normal mode only: in
-- Insert mode (or Visual, Operator-pending, the command line) the text
-- the user is changing is not changed under them, nor its undo history
-- (which a change out of the history rebuilds: history.lua). It waits
-- until then, looked at every DEFER milliseconds, in the order it came.
local DEFER = 50

local function normal_mode()
  return host.mode() == 'n' and host.fn.getcmdwintype() == ''
end

local for_normal, polling = {}, false

-- f(), now in Normal mode, else once in it.
local function when_normal(f)
  if normal_mode() and not polling then
    return f()
  end
  table.insert(for_normal, f)
  if polling then
    return
  end
  polling = true
  local function poll()
    if not normal_mode() then
      return host.defer(DEFER, poll)
    end
    polling = false
    local fs = for_normal
    for_normal = {}
    for _, g in ipairs(fs) do
      g()
    end
  end
  host.defer(DEFER, poll)
end

-- The listings pending: seq -> {buf, done, part, asking, early, parts (the
-- parts come and not put in yet), dropped}.
local lists, last_seq = {}, 0

-- Callbacks of listings that came while a save was being done (no
-- request can be made then): run after it.
local after_saving = {}

local function drop_lists(buf)
  for seq, l in pairs(lists) do
    if l.buf == buf then
      l.dropped = true
      lists[seq] = nil
    end
  end
end

-- List for buf (kind "open", "render" or "expand", args as the Go side's
-- listReq has them): done(result, err) once it is done. true when it was
-- done (done was called) before this returns; false when it is pending.
-- part (optional): part(lines, ordered, root) with the lines of each part
-- that comes while it is pending (in the main loop, after this returns,
-- in Normal mode), none after done; root: the root opened (kind "open",
-- once). A part may come after done, or not at all: the whole has it.
local function list(buf, kind, args, done, part)
  drop_lists(buf)
  last_seq = last_seq + 1
  local seq = last_seq
  local l = { buf = buf, done = done, part = part, asking = true }
  lists[seq] = l
  args.wait = LIST_WAIT
  args.parts = part ~= nil
  local ok, res = pcall(req, 'list', seq, buf, kind, args)
  l.asking = false
  if not ok then
    lists[seq] = nil
    done(nil, errmsg(res))
    return true
  end
  if not res.done and not l.early then
    if l.parts then
      host.schedule(l.put_parts)
    end
    return false
  end
  lists[seq] = nil
  local r, e = res.result, res.error
  if not res.done then
    r, e = l.early[1], l.early[2]
  end
  done(r ~= host.NIL and r or nil, e ~= nil and e ~= host.NIL and e ~= '' and e or nil)
  return true
end

-- The Go side, when a listing that was pending is done
-- (goda_filer#internal#goda#listed). In Vim it may come while the request
-- list waits for its answer: kept for it.
function M._listed(seq, res, err)
  local l = lists[seq]
  if not l then
    return
  end
  if l.asking then
    l.early = { res, err }
    return
  end
  lists[seq] = nil
  local function run()
    if l.dropped then
      return
    end
    if saving then
      table.insert(after_saving, run)
      return
    end
    if not normal_mode() then
      return when_normal(run)
    end
    local ok, e = pcall(l.done, res ~= host.NIL and res or nil, err ~= host.NIL and err ~= '' and err or nil)
    if not ok then
      host.notify('goda-filer: ' .. tostring(e), host.levels.ERROR)
    end
  end
  host.schedule(run)
end

-- The Go side, with a part of a listing pending
-- (goda_filer#internal#goda#listed_part): {lines, ordered, root}. The
-- parts that come before they are put in go in together. Their lines are
-- dropped when the listing is done before they are put in (the whole has
-- them), or during a save (the whole comes after it).
function M._listed_part(seq, p)
  local l = lists[seq]
  if not (l and l.part) or p == host.NIL then
    return
  end
  local first = not l.parts
  l.parts = l.parts or {}
  table.insert(l.parts, p)
  if not first then
    return
  end
  local function run()
    if l.dropped or lists[seq] ~= l then
      l.parts = nil
      return
    end
    if not saving and not normal_mode() then
      return when_normal(run)
    end
    local ps = l.parts or {}
    l.parts = nil
    local lines, root, ordered = {}, nil, false
    for _, q in ipairs(ps) do
      if q.root ~= nil and q.root ~= host.NIL then
        root = q.root
      end
      ordered = q.ordered == true
      if not saving and type(q.lines) == 'table' then
        util.list_extend(lines, q.lines)
      end
    end
    if #ps > 1 and not ordered then
      merge.sort(lines)
    end
    if #lines == 0 and not root then
      return
    end
    local ok, e = pcall(l.part, lines, ordered, root)
    if not ok then
      host.notify('goda-filer: ' .. tostring(e), host.levels.ERROR)
    end
  end
  l.put_parts = run
  if not l.asking then
    host.schedule(run)
  end
end

-- The buffers being read in the background: buf -> {kind, spec, text and
-- under (where it says so: after the line of the entry under, else after
-- the first line), added (id -> true: the entries its parts put in)}.
local loading = {}

-- The saves asked (:write) in a buffer being read, waiting for it: buf ->
-- {quit, win, failed}.
local waiting = {}
local load_ns = host.namespace('goda_filer_loading')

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
local bufs = {}
M._bufs = bufs

local function is_filer(buf)
  return bufs[buf] ~= nil and host.buf_valid(buf)
end

-- A filer buffer with its text: one unloaded (:bdelete) has none, and is
-- read again when it is shown.
local function live(buf)
  return is_filer(buf) and host.buf_loaded(buf)
end

local function lines_of(buf)
  return host.get_lines(buf, 1)
end

-- buf is being read in the background (kind: "open", "render" or
-- "expand"): it says so after line lnum (text; the line of the entry
-- under, when given, as lines come before it), and User GodaFilerLoading
-- is fired. It can be edited meanwhile, but a buffer being opened only
-- once its root is known (whether it is read-only: the first part says).
local function begin_loading(buf, kind, lnum, text, under)
  loading[buf] = { kind = kind, spec = bufs[buf] and bufs[buf].spec, text = text, under = under, added = {} }
  if kind == 'open' then
    host.bo[buf].modifiable = false
  end
  host.clear_marks(buf, load_ns)
  pcall(host.mark_after, buf, load_ns, lnum, { { text, 'GodaFilerLoading' } }, 5000)
  host.fire_user('GodaFilerLoading', { buf = buf, spec = loading[buf].spec, kind = kind })
end

-- The mark of buf being read, where it goes now (its lines moved).
local function mark_loading(buf)
  local l = loading[buf]
  if not l then
    return
  end
  local at = 1
  if l.under then
    for i, t in ipairs(host.get_lines(buf, 1)) do
      if view.parse(t).id == l.under then
        at = i
        break
      end
    end
  end
  host.clear_marks(buf, load_ns)
  pcall(host.mark_after, buf, load_ns, at, { { l.text, 'GodaFilerLoading' } }, 5000)
end

-- A save waiting for buf to be read (set below).
local save_waited

-- buf is no longer being read: the mark goes. Returns what begin_loading
-- noted (nil when it was not being read), for loaded(). A save waiting
-- for it starts once what was read is shown.
local function stop_loading(buf)
  local l = loading[buf]
  if not l then
    return nil
  end
  loading[buf] = nil
  if host.buf_valid(buf) then
    host.clear_marks(buf, load_ns)
  end
  if waiting[buf] then
    host.schedule(function () save_waited(buf) end)
  end
  return l
end

-- User GodaFilerLoaded, data {buf, spec, kind, ok, error}, after a
-- reading in the background (l, from stop_loading) is done and shown.
local function loaded(buf, l, err)
  if l and err and waiting[buf] then
    waiting[buf].failed = err
  end
  if l then
    host.fire_user('GodaFilerLoaded', {
      buf = buf,
      spec = bufs[buf] and bufs[buf].spec or l.spec,
      kind = l.kind,
      ok = err == nil,
      error = err or ''
    })
  end
end

-- Whether the text of buf is lines. A buffer holds at least one line, so
-- an empty listing ({}) shows as one empty line ({ '' }): that is no edit.
local function same_text(buf, lines)
  local now = lines_of(buf)
  if #lines == 0 and #now == 1 and now[1] == '' then
    return true
  end
  return util.deep_equal(now, lines)
end

-- The base of buf, or nil and an error.
local function current(buf)
  local s = bufs[buf].base
  if not s then
    return nil, 'not loaded'
  end
  return s
end

-- Whole labels of entries of buf set apart from their lines
-- (M.set_label), not saved yet.
local function has_labels(buf)
  return next(bufs[buf].labels or {}) ~= nil
end

-- 'modified' of buf: its text is not its base, or a whole label was set.
-- (Vim's own flag would say that a directory opened is a change.)
local function update_modified(buf)
  if not live(buf) then
    return
  end
  local s = bufs[buf].base
  if s then
    host.bo[buf].modified = not same_text(buf, s.lines) or has_labels(buf)
  end
end

local watch

-- Note the text of buf as it is now, so that the next change can be told
-- apart (lines put in, see paste.lua), with its cursor line.
local function settle(buf)
  local st = bufs[buf]
  if not (st and live(buf)) then
    return
  end
  st.prev = lines_of(buf)
  st.rows = {}
  for i = 1, #st.prev do
    st.rows[i] = { o = i }
  end
  watch(buf)
  st.prev_seq = host.buf_call(buf, function () return host.fn.undotree().seq_last end)
  if host.current_buf() == buf then
    st.cur = (host.cursor(0))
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
      while lines[j] and util.trim(lines[j]) == '' do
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
  bufs[buf].base = { exp = exp, hidden = hidden, lines = lines, empty = empty_of(exp, lines) }
  -- (A listing asked before is of another base: revalidate.)
  bufs[buf].gen = (bufs[buf].gen or 0) + 1
  settle(buf)
end

local function is_dir(st, p)
  local meta = p.id and st.meta[p.id]
  return p.dir or (meta and (meta.type == 'dir' or meta.linkdir)) and true or false
end

-- The cursor and the view of every window of buf: win -> winsaveview().
local function views_of(buf)
  local out = {}
  for _, win in ipairs(host.fn.win_findbuf(buf)) do
    out[win] = host.win_call(win, function () return host.fn.winsaveview() end)
  end
  return out
end

-- Every window of buf back at its view, its lines moved as map says (index
-- of the was lines before -> index of the n now, nil for a line taken
-- out: the next line left): the cursor on its line, and the top line too
-- (unless at the top of the buffer, where it stays, so that what comes
-- before is seen).
local function views_back(views, map, was, n)
  n = math.max(1, n)
  local function moved(lnum)
    for k = lnum, was do
      if map[k] then
        return map[k]
      end
    end
    return n
  end
  for win, v in pairs(views) do
    if host.win_valid(win) then
      v.lnum = math.min(moved(v.lnum), n)
      if v.topline > 1 then
        v.topline = math.min(moved(v.topline), v.lnum)
      end
      host.win_call(win, function () host.fn.winrestview(v) end)
    end
  end
end

-- Put what a listing read into buf, among its edits (set below).
local reconcile

-- Lines just put into buf take the indent of where they land (paste.lua).
-- Only a new change (not an undo or a redo) that only puts lines in.
local function reindent_put(buf)
  local st = bufs[buf]
  if not (st and st.prev) or not host.bo[buf].modifiable then
    return
  end
  local ut = host.fn.undotree()
  if ut.seq_cur ~= ut.seq_last or ut.seq_last <= (st.prev_seq or 0) then
    return
  end
  local new = lines_of(buf)
  local s, k = paste.inserted(st.prev, new, host.mark(buf, '['))
  if not s then
    return
  end
  local block = paste.reindent(st.prev, new, s, k, st.cur, function (p) return is_dir(st, p) end)
  if not block then
    return
  end
  -- One undo step with the put.
  pcall(host.cmd, 'undojoin')
  host.set_lines(buf, s, s - 1 + k, block)
  local row = (host.cursor(0))
  if row >= s and row < s + k then
    host.set_cursor(0, row, view.parse(block[row - s + 1]).col)
  end
end

-- Where each line of buf came from since settle(), told by watch_lines:
-- st.rows[i] = {o = the index of the line in st.prev it is (nil for a line
-- put in), inline = true when text changed inside it (cc, :s, <C-a>,
-- <BS>, I)}. A change of whole lines (dd, p, Vp, O) removes and puts in
-- lines; a change inside lines (J, <CR> in a name, o) keeps the first.
local function touch(st, lnum, inside, removed, added)
  local rows = st.rows
  if not rows then
    return
  end
  local first = lnum
  if inside then
    if rows[lnum] then
      rows[lnum].inline = true
    end
    first = lnum + 1
  end
  for _ = 1, removed do
    table.remove(rows, first)
  end
  for _ = 1, added do
    table.insert(rows, math.min(first, #rows + 1), {})
  end
end

-- Watch the changes of buf (touch), again after :edit or :bdelete, which
-- end the watch.
local watching = {}
watch = function (buf)
  if watching[buf] or not host.buf_loaded(buf) then
    return
  end
  watching[buf] = host.watch_lines(
    buf,
    function (b, lnum, inside, removed, added)
      local st = bufs[b]
      if st then
        touch(st, lnum, inside, removed, added)
      end
    end,
    function (b)
      watching[b] = nil
      host.schedule(function ()
        if bufs[b] and host.buf_valid(b) then
          watch(b)
        end
      end)
    end
  ) or nil
end

-- The hidden ID is text, and standard commands reach it: cc, S and :s
-- rewrite it away, :s/^/x/ and :normal I put text before it, a :s on
-- digits or <C-a> changes it, <BS> and X at the start of the name eat into
-- it. A line changed inside itself gets back the ID it had (in front, the
-- rest of the line as its name), wherever it moved in the same change: a
-- rename stays a rename. A line put whole in place of another (Vp) keeps
-- the ID it was put with; one put with no ID (a name put from text) gets
-- the ID of the line it replaced, when no line has it. A line emptied
-- inside itself by an insert (cc<Esc>, S<Esc>: left) keeps its ID with no
-- name: it is still the line of its entry, which the save refuses with an
-- empty name (dd deletes it).
local function keep_ids(buf, left)
  local st = bufs[buf]
  if not (st and st.prev) or not host.bo[buf].modifiable then
    return
  end
  -- Not after an undo (a redo to the tip brings the IDs back itself).
  local ut = host.buf_call(buf, host.fn.undotree)
  if ut.seq_cur ~= ut.seq_last then
    return
  end
  local new = lines_of(buf)
  local rows = watching[buf] and st.rows and #st.rows == #new and st.rows or nil
  local same = #new == #st.prev
  local has = {}
  for _, l in ipairs(new) do
    local id = view.parse(l).id
    if id then
      has[id] = true
    end
  end
  local fix = {}
  for i, l in ipairs(new) do
    -- The line it was, and how it changed.
    local o, inline
    if rows then
      o, inline = rows[i].o, rows[i].inline
    elseif same then
      o = i
    end
    local prev = o and st.prev[o]
    if not prev and same and not view.parse(l).id then
      -- Put whole with no ID in place of the line there.
      o, prev = i, st.prev[i]
    end
    local was = view.parse(prev or '')
    local now = view.parse(l)
    if was.id and l ~= prev and (inline or (not now.id and not has[was.id])) then
      local tag = '/' .. was.id .. ' '
      local indent = l:match('^[ \t]*')
      local rest = l:sub(#indent + 1)
      local name
      if util.trim(l) == '' then
        -- Emptied by an insert on the cursor line (not the last line
        -- deleted, which leaves an empty one): the ID stays, with no name.
        if inline and left and i == (host.cursor(0)) and host.current_buf() == buf then
          name = ''
        end
      elseif now.id then
        if now.id ~= was.id then
          name = l:sub(now.col + 1)
        end
      else
        local at = rest:find(tag, 2, true)
        if at then
          -- Text put before the ID.
          name = rest:sub(1, at - 1) .. rest:sub(at + #tag)
        else
          -- What is left of the ID, if anything.
          local k = 0
          while k < #tag and rest:sub(k + 1, k + 1) == tag:sub(k + 1, k + 1) do
            k = k + 1
          end
          name = rest:sub(k >= 2 and k + 1 or 1)
        end
      end
      if name then
        fix[i] = prev:sub(1, was.col - #tag) .. tag .. name
        has[was.id] = true
      end
    end
  end
  if next(fix) == nil then
    return
  end
  host.buf_call(buf, function ()
    pcall(host.cmd, 'undojoin')
    local here = host.current_buf() == buf
    local row, col = host.cursor(0)
    for i, l in pairs(fix) do
      local old = new[i]
      host.set_lines(buf, i, i, { l })
      if here and i == row then
        host.set_cursor(0, row, math.max(col + #l - #old, view.parse(l).col))
      end
    end
  end)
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

-- The edits of the modified filer buffers, for the Go side. Those of a
-- buffer being read are left out of a save (it waits for the whole: see
-- save_waited), not out of a check (all; once the Go side has its view).
local function edits(all)
  local out = {}
  for buf, st in pairs(bufs) do
    local read = not loading[buf] or all and st.root
    if live(buf) and st.base and read and (not same_text(buf, st.base.lines) or has_labels(buf)) then
      local labels = {}
      for id, text in pairs(st.labels or {}) do
        table.insert(labels, { id = id, text = text })
      end
      table.insert(out, {
        buf = buf,
        uri = host.buf_uri(buf),
        lines = lines_of(buf),
        visible = ids_of(st.base.lines),
        labels = labels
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
  if saving then
    return
  end
  local es = edits(true)
  local ok, res = true, { states = {}, problems = {} }
  if #es > 0 or next(problems) then
    ok, res = pcall(req, 'check', es)
  end
  local by = {}
  for _, e in ipairs(es) do
    by[e.buf] = e.lines
  end
  for _, st in pairs(bufs) do
    st.states = nil
  end
  for _, r in ipairs(ok and res.states or {}) do
    local st, lines = bufs[r.buf], by[r.buf]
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
  for buf, st in pairs(bufs) do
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
  -- Without the language server (g:goda_filer_lsp false), the problems go
  -- to the editor directly (host.set_diagnostics: vim.diagnostic in
  -- Neovim, text properties in Vim). With it, only its clients show them.
  if not config.get('lsp') then
    for buf in pairs(probs) do
      local ds = {}
      for _, p in ipairs(probs[buf]) do
        table.insert(ds, {
          lnum = p.line + 1,
          col = p.col,
          end_col = p.end_col,
          severity = p.severity,
          code = p.code,
          message = p.message,
          source = 'goda-filer'
        })
      end
      host.set_diagnostics(buf, ds)
    end
  end
end

local recolor_pending = false

local function recolor_later()
  if recolor_pending then
    return
  end
  recolor_pending = true
  host.schedule(function ()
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

-- User GodaFilerRead, data {buf, spec, reason}: buf read the disk, for
-- reason: "open" (opened), "reload" (:edit, refresh), "hidden" (the dot
-- files shown or hidden) or "save" (after a save). Which directories to
-- open then is the user's: the Git status all open, say (run('expand_all',
-- buf)).
local function read_event(buf, reason)
  local st = bufs[buf]
  if st then
    host.fire_user('GodaFilerRead', { buf = buf, spec = st.spec, reason = reason })
  end
end

-- Where the language server listens ({pipe} or {host, port}, and cmd, the
-- command that relays a client's stdio to it), false when it cannot be
-- started.
local lsp_addr

-- The URIs the filer buffers are attached by (attach_lsp), by buffer.
local lsp_uris = {}

-- The server started, and where it listens (lsp_addr), or nil after a
-- warning. buf and uri, when given: the server learns the document of buf
-- (its name now), by which it completes the new lines. The socket is
-- named by the process of the editor, so it stays where it is when the
-- Go side is started again.
local function lsp_server(buf, uri)
  if lsp_addr == false then
    return nil
  end
  local ok, addr = pcall(req, 'lsp', buf or 0, uri or '', host.fn.getpid())
  if not ok then
    notify('no language server: ' .. errmsg(addr), host.levels.WARN)
    lsp_addr = false
    return nil
  end
  lsp_addr = addr
  return addr
end

-- Attach buf to the language server of the filer: the problems that keep
-- the edits from being saved are its diagnostics, and it completes and
-- describes the labels and the new lines. In Neovim the filer connects
-- the client "goda-filer" (host.lsp_attach); set it up as any client
-- (vim.diagnostic.config, LspAttach, where client.name tells it). Any
-- editor: User GodaFilerLspAttach, data {buf, uri, cmd, pipe or host and
-- port}, for a client of the user's own (the document is uri, the name of
-- buf, as it is). Not with g:goda_filer_lsp false.
local function attach_lsp(buf)
  if not config.get('lsp') then
    return
  end
  local name = host.buf_name(buf)
  if not util.startswith(name, M._scheme) and M._spec_of_name(name) then
    -- An old name (goda-filer://{spec}), named the new way right after
    -- (read_in): its spec may make no URI, which a client cannot take.
    return
  end
  local uri = host.buf_uri(buf)
  local addr = lsp_server(buf, uri)
  if not addr then
    return
  end
  host.lsp_attach(buf, addr)
  lsp_uris[buf] = uri
  host.fire_user('GodaFilerLspAttach', {
    buf = buf, uri = uri, cmd = addr.cmd, pipe = addr.pipe, host = addr.host, port = addr.port
  })
end

-- Detach buf from the language server (before its name changes, or as it
-- goes): User GodaFilerLspDetach, data {buf, uri}, the URI it was attached
-- by.
local function detach_lsp(buf)
  host.lsp_detach(buf)
  local uri = lsp_uris[buf]
  if uri then
    lsp_uris[buf] = nil
    host.fire_user('GodaFilerLspDetach', { buf = buf, uri = uri })
  end
end

-- The language server of the filer for a client of the user's own (any
-- editor): {cmd, pipe or host and port, scheme, filetypes}, the server
-- started; nil after a warning when it cannot be (or g:goda_filer_lsp is
-- false). cmd relays the client's stdio to the server; the documents are
-- the filer buffers, by their names as they are (scheme "goda-filer").
-- goda_filer#lsp_info() in Vim script.
function M.lsp_info()
  if not config.get('lsp') then
    return nil
  end
  local addr = lsp_server()
  if not addr then
    return nil
  end
  return {
    cmd = addr.cmd, pipe = addr.pipe, host = addr.host, port = addr.port,
    scheme = 'goda-filer', filetypes = { 'goda_filer' },
  }
end

-- Read the disk again for buf, with the directories of its state open
-- (and the dot files flipped when flip_hidden). The edits are dropped, and
-- so is the undo history: an undo does not go back past a read.
local rename_moved

-- Said when a read leaves out n entries for their names.
local function warn_bad(n)
  if (n or 0) > 0 then
    notify(
      ('%d entries are not shown: their names are not UTF-8, hold a line break, or are given to two entries of one directory that the backend cannot tell apart'):format(n),
      host.levels.WARN
    )
  end
end

-- A save moved the directory (or one it is in): the buffer shows it where
-- it is now (root: as page.root has it).
local function root_moved(st, root)
  if root.spec and root.spec ~= st.spec then
    st.spec = root.spec
    st.moved = true
  end
end

-- A session line ID is useful only for entries without a backend ID.
-- Keep it separate from the identity used for writes.
local badge_nodes, badges, renamed_badges = {}, {}, {}
local renamed, renamed_ids = {}, {}
local unreadable_selection = {}
local function set_badge(buf, item)
  badges[buf] = item and item.badge and item or nil
  if host.file_badge then host.file_badge(buf, item and item.name, item and item.badge) end
end
local function clear_badge(buf)
  badge_nodes[buf] = nil
  set_badge(buf)
end

-- Only match entries actually present in a completed listing. A Ref can
-- appear or disappear with a sibling, changing the line ID of a survivor.
local function update_badges(page)
  if not host.file_badge or page.kept then
    return
  end
  local by_key, by_node = {}, {}
  local function add(index, id, buf)
    index[id] = index[id] or {}
    table.insert(index[id], buf)
  end
  for buf in pairs(M._files) do
    local fid = M._file_ids[buf]
    if (not unreadable_selection[buf] or badges[buf]) and fid and fid.key then
      local ids = by_key[fid.key] or {}
      by_key[fid.key] = ids
      add(ids, fid.id, buf)
    elseif not unreadable_selection[buf] and badge_nodes[buf] then
      add(by_node, badge_nodes[buf], buf)
    end
  end
  -- Only fresh, fully accounted parents can prove absence.
  for _, parent in ipairs(page.complete or {}) do
    for _, saved in pairs(renamed_badges) do
      local item = saved.item
      if item and item.key == parent.key and (item.parent or '') == parent.path then
        saved.absent = true
      end
    end
    for buf, item in pairs(badges) do
      if item.key == parent.key and (item.parent or '') == parent.path then
        item.absent = true
      end
    end
  end
  local function update(line)
    for buf, saved in pairs(renamed_badges) do
      local fid = renamed_ids[buf]
      if fid and fid.key == line.key and fid.id == line.entry_id
        or not line.entry_id and saved.node == line.id then
        saved.item = { name = line.name, badge = line.badge, key = line.key, parent = line.parent }
        saved.absent = nil
      end
    end
    local ids = by_key[line.key]
    local matches = ids and ids[line.entry_id] or not line.entry_id and by_node[line.id]
    if matches then
      for _, buf in ipairs(matches) do
        set_badge(buf, { name = line.name, badge = line.badge, key = line.key, parent = line.parent })
      end
    end
  end
  for _, line in ipairs(page.lines) do update(line) end
  for _, line in ipairs(page.hidden_badges or {}) do update(line) end
  for _, saved in pairs(renamed_badges) do
    if saved.absent then saved.item, saved.absent = nil, nil end
  end
  for buf, item in pairs(badges) do
    if item.absent then set_badge(buf) end
  end
end

-- Show page (of the Go side's render) in buf, read with state.
local function show_page(buf, page, state)
  local st = bufs[buf]
  st.root = page.root
  root_moved(st, page.root)
  st.labels = {}
  local texts = view.texts(page.lines, st)
  view.reset(buf, texts)
  st.holds = {}
  set_base(buf, exp_kept(st.base and st.base.exp, page.lines), state.hidden, texts)
  host.bo[buf].modifiable = not page.root.read_only
  view.decorate(buf, st)
end

-- Put page (of the Go side's render), read in the background with state,
-- into buf among the edits made meanwhile (reconcile).
local function merge_page(buf, page, state)
  local st = bufs[buf]
  st.root = page.root
  root_moved(st, page.root)
  reconcile(buf, {
    lines = page.lines,
    whole = true,
    exp = exp_kept(st.base.exp, page.lines),
    hidden = state.hidden
  })
  host.bo[buf].modifiable = not page.root.read_only
end

-- The lines of a part of the listing of buf (lines, ordered) put in among
-- the lines under the entry under (nil: the root), each where it goes;
-- exp: the directories open then. The entries put in are noted, to take
-- them out again if the listing fails (drop_added).
local function merge_part(buf, under, lines, ordered, exp)
  local l = loading[buf]
  if #lines == 0 or not l then
    return
  end
  local new = reconcile(buf, { under = under, lines = lines, ordered = ordered, exp = exp })
  for id in pairs(new) do
    l.added[id] = true
  end
  mark_loading(buf)
end

-- The listing of buf (l, as stop_loading returned it) failed: the lines
-- its parts put in go, unless they were edited.
local function drop_added(buf, l)
  if l and next(l.added) then
    reconcile(buf, { under = l.under, lines = {}, gone = l.added, quiet = true })
  end
end

-- Read buf again in the background, as the user is shown what was read
-- before (a listing kept, or the buffer shown again): what changed is put
-- in among the edits (reconcile), unless the buffer was read again,
-- opened or closed a directory in the meantime.
local function revalidate(buf)
  local st = bufs[buf]
  if saving or not (st and st.base) or loading[buf] or not live(buf) then
    return
  end
  local gen, state = st.gen, state_of(st.base)
  list(buf, 'render', { state = state, fresh = true }, function (page, err)
    if err or bufs[buf] ~= st or not live(buf) or st.gen ~= gen or loading[buf] then
      return
    end
    update_badges(page)
    local texts = {}
    for i, l in ipairs(page.lines) do
      texts[i] = l.text
    end
    if util.deep_equal(texts, st.base.lines) then
      -- The same lines: their marks may be new.
      for _, l in ipairs(page.lines) do
        st.meta[l.id] = l
      end
      st.root = page.root
      view.decorate(buf, st)
      return
    end
    merge_page(buf, page, state)
    rename_moved({ buf })
    read_event(buf, 'reload')
  end)
end

-- sync: read it before this returns (no background); else it may be
-- pending, and true is returned (the buffer is shown read when it is).
-- Pending, the read starts at once: the edits are dropped (:edit!), and
-- the undo history; what is edited while it is read stays, among what
-- comes.
local function reload(buf, reason, flip_hidden, quiet, sync)
  local st = bufs[buf]
  local state = state_of(st.base)
  if flip_hidden then
    state.hidden = not state.hidden
  end
  local function finish(page, err)
    local l = stop_loading(buf)
    if bufs[buf] ~= st or not live(buf) then
      return false
    end
    if err then
      drop_added(buf, l)
      update_modified(buf)
      notify(err, host.levels.ERROR)
      loaded(buf, l, err)
      return false
    end
    update_badges(page)
    if l then
      merge_page(buf, page, state)
    else
      show_page(buf, page, state)
    end
    if reason ~= 'save' then
      warn_bad(page.root.bad_names)
    end
    if not quiet then
      rename_moved({ buf })
      read_event(buf, reason)
    end
    loaded(buf, l)
    if page.kept then
      revalidate(buf)
    end
    return true
  end
  if sync then
    local ok, page = pcall(req_wait, 'render', buf, state, reason == 'reload')
    return finish(ok and page or nil, not ok and errmsg(page) or nil)
  end
  local result
  -- The dot files shown or hidden: what was read before, read again
  -- after. :edit and a refresh: what the backend has now.
  local args = { state = state, kept = reason == 'hidden', fresh = reason == 'reload' }
  local function part(lines, ordered)
    if bufs[buf] == st and loading[buf] and live(buf) then
      merge_part(buf, nil, lines, ordered)
    end
  end
  if list(buf, 'render', args, function (page, err) result = finish(page, err) end, part) then
    return result
  end
  st.labels = {}
  st.holds = {}
  view.reset(buf, st.base.lines)
  settle(buf)
  view.decorate(buf, st)
  begin_loading(buf, 'render', 1, 'reading again…')
  return true
end

-- Read the directory of buf again (refused when it has edits).
local function refresh(buf)
  update_modified(buf)
  if host.bo[buf].modified then
    notify('save or undo the changes before reading the directory again', host.levels.WARN)
    return false
  end
  return reload(buf, 'reload')
end

-- Open the directories that the current undo state holds closed (set
-- below).
local reopen

-- Set the filetype of buf in a window that shows it, as :edit does: a
-- buffer read while hidden (open() reads before it shows) gets it when it
-- is first shown, so that the setlocal of an ftplugin is of that window
-- and not of the window that Neovim makes for an autocommand.
local function set_filetype(buf, ft, again)
  if host.bo[buf].filetype == ft then
    -- (:edit keeps 'filetype' and clears the syntax items, which hide the
    -- IDs in Vim)
    local syn = host.bo[buf].syntax
    if again and syn ~= '' then
      host.bo[buf].syntax = syn
    end
    return
  end
  if #host.fn.win_findbuf(buf) > 0 then
    host.bo[buf].filetype = ft
    return
  end
  host.autocmd('BufWinEnter', {
    group = host.augroup('goda_filer_filetype_' .. buf),
    buffer = buf,
    once = true,
    callback = function ()
      if host.bo[buf].filetype ~= ft then
        host.bo[buf].filetype = ft
      end
    end
  })
end

-- The options of a filer buffer. :bdelete clears those that are not
-- set when it is read again (filetype, so the syntax that hides the IDs).
local function buffer_options(buf, again)
  host.bo[buf].buftype = 'acwrite'
  host.bo[buf].bufhidden = 'hide'
  host.bo[buf].swapfile = false
  -- The IDs mean nothing in another session.
  host.bo[buf].undofile = false
  set_filetype(buf, 'goda_filer', again)
end

-- Save every filer buffer (set below).
local save
-- Save once buf is read (set below).
local wait_save

-- The name the buffer was written to (:write name), when it is not the
-- buffer's own: a write of the text elsewhere, which the filer does not
-- save. nil for the buffer's own name.
-- An error of a write command, told as Vim tells one (no Lua traceback):
-- the buffer stays modified, so :wq does not quit.
local function write_error(e)
  local msg = tostring(e):gsub('^goda%-filer: ', '')
  host.echo('goda-filer: ' .. msg, { history = true, error = true })
end

local function written_elsewhere(buf)
  local afile = host.fn.expand('<afile>')
  if afile == '' then
    return nil
  end
  local name = host.buf_name(buf)
  if afile == name or host.fn.fnamemodify(afile, ':p') == host.fn.fnamemodify(name, ':p') then
    return nil
  end
  return afile
end

-- Open a spec in a buffer (set below).
local load

-- Filer buffers with on_bytes attached: buf -> true.
-- again: read in a buffer that was not a filer buffer (a file of the same
-- name): its syntax is set again (buffer_options).
local function setup_buffer(buf, again)
  buffer_options(buf, again)
  watch(buf)
  local group = host.augroup('goda_filer_buf_' .. buf)
  -- :edit reads the disk again, unless there are edits; :edit! drops them.
  host.autocmd('BufReadCmd', {
    group = group,
    buffer = buf,
    callback = function ()
      if not bufs[buf] then
        return
      end
      -- Not read yet (it was being opened): read it from the start.
      if not bufs[buf].opened then
        local st = bufs[buf]
        st.unloaded = nil
        -- (The entry it was entered by kept: load keeps one that a session
        -- gave and that waits for the listing.)
        load(buf, st.spec, 'reload', nil, not st.adopt and st.via or nil)
        return
      end
      -- Read again after :bdelete: the text and its edits are gone.
      if bufs[buf].unloaded then
        bufs[buf].unloaded = nil
        buffer_options(buf, true)
        reload(buf, 'reload')
        attach_lsp(buf)
        return recolor_later()
      end
      update_modified(buf)
      if host.v.cmdbang == 1 or not host.bo[buf].modified then
        reload(buf, 'reload')
        recolor_later()
      end
    end
  })
  host.autocmd({ 'FileWriteCmd', 'FileAppendCmd' }, {
    group = group,
    buffer = buf,
    callback = function (ev)
      write_error(('a filer buffer is saved with :write, not written to %s'):format(ev.match))
    end
  })
  host.autocmd('BufWriteCmd', {
    group = group,
    buffer = buf,
    callback = function ()
      local other = written_elsewhere(buf)
      if other then
        return write_error(('a filer buffer is saved with :write, not written to %s'):format(other))
      end
      local st = bufs[buf]
      local now = host.buf_name(buf)
      if st and st.name and st.name ~= now then
        -- :saveas, or :file then :write: the name is not what the filer
        -- read. The buffer gets its name back (:saveas left the old name
        -- to an unread buffer: wiped).
        host.buf_call(buf, function ()
          host.cmd('keepalt file ' .. host.fn.fnameescape(st.name))
        end)
        for _, b in ipairs(host.list_bufs()) do
          if b ~= buf and host.buf_name(b) == st.name and not host.buf_loaded(b) then
            host.wipe_buf(b)
          end
        end
        return write_error(('a filer buffer is saved under its own name, not as %s (named back)'):format(now))
      end
      if st and loading[buf] then
        -- Saved once it is read (what is not read yet is not in it).
        update_modified(buf)
        if host.bo[buf].modified then
          return wait_save(buf)
        end
      end
      local ok, e = pcall(save)
      if not ok then
        write_error(e)
      end
    end
  })
  host.autocmd({ 'TextChanged', 'TextChangedI', 'TextChangedP' }, {
    group = group,
    buffer = buf,
    callback = function () view.decorate_later(buf, bufs[buf]) end
  })
  host.autocmd({ 'TextChanged', 'InsertLeave' }, {
    group = group,
    buffer = buf,
    callback = function (ev)
      if ev.event == 'TextChanged' then
        reindent_put(buf)
      end
      keep_ids(buf, ev.event == 'InsertLeave')
      reopen(buf)
      settle(buf)
      update_modified(buf)
      recolor_later()
    end
  })
  -- Keep the cursor off the hidden ID, so that an edit starts at the name.
  host.autocmd({ 'CursorMoved', 'CursorMovedI', 'InsertEnter' }, {
    group = group,
    buffer = buf,
    callback = function (ev)
      local lnum, col = host.cursor(0)
      -- The cursor line before a change (as long as no line came or went).
      local st = bufs[buf]
      if st and st.prev and #st.prev == host.line_count(buf) then
        st.cur = lnum
      end
      local line = host.current_line()
      local p = view.parse(line)
      if p.id and col < p.col then
        host.set_cursor(0, lnum, p.col)
        if ev.event == 'InsertEnter' then
          -- I, gI, 0i: insert at the name (and not back where it was).
          host.v.char = 'k'
        end
      end
    end
  })
  host.autocmd('BufHidden', {
    group = group,
    buffer = buf,
    callback = function ()
      update_modified(buf)
    end
  })
  host.autocmd('BufUnload', {
    group = group,
    buffer = buf,
    callback = function ()
      if bufs[buf] then
        bufs[buf].unloaded = true
      end
      host.schedule(recolor)
    end
  })
  host.autocmd('BufWipeout', {
    group = group,
    buffer = buf,
    callback = function ()
      bufs[buf] = nil
      drop_lists(buf)
      loading[buf] = nil
      waiting[buf] = nil
      -- (A client stopped later would touch it: vim.lsp of Neovim 0.11
      -- resets the options of every buffer it had, gone or not.)
      detach_lsp(buf)
      if not saving then
        pcall(req, 'close', buf)
      end
      host.schedule(recolor)
    end
  })
  host.autocmd('BufWinEnter', {
    group = group,
    buffer = buf,
    callback = function () view.window_options(host.current_win()) end
  })
end

-- A filer buffer that cannot be read (any more) is not one: nothing in it
-- is written anywhere, and :edit (the BufReadCmd of goda-filer://) tries
-- again.
local function unreadable(buf)
  bufs[buf] = nil
  pcall(host.del_augroup, 'goda_filer_buf_' .. buf)
  host.bo[buf].buftype = 'nofile'
  host.bo[buf].modifiable = false
end

-- Set while a session is restored: the session file set the filetype, and
-- so the syntax, of the buffer just before.
local restoring = false

-- The entries that the roots of buffers of the sessions restored were
-- entered by (via), by the numbers of those buffers (a number is not
-- given again to another buffer): kept by M._vias for the buffers read
-- later (a hidden buffer of the session, read when it is shown).
local session_vias = {}

-- The cursor and the view of each window of a filer buffer that a session
-- restored: win -> { buf, view, entry } (winsaveview(), and the path of the
-- entry under the cursor), given to the window once its buffer is read
-- (show_opened), as the session makes the buffer with :file and does not
-- read it.
local session_views = {}

-- A path with no trailing slash.
local function bare_path(p)
  return (tostring(p or ''):gsub('/+$', ''))
end

-- The line of buf that shows the entry at path, or of the nearest of its
-- parents that is shown (the buffer is read with its directories closed):
-- nil when none is.
local function line_of_path(buf, path)
  local at = {}
  for _, e in ipairs((M.entries(buf))) do
    if e.path and e.lnum then
      at[bare_path(e.path)] = at[bare_path(e.path)] or e.lnum
    end
  end
  path = bare_path(path)
  while path ~= '' do
    if at[path] then
      return at[path]
    end
    path = path:match('^(.*)/[^/]*$') or ''
  end
  return nil
end

-- The view a session restored for win, given back now (buf read): on the
-- line of its entry (or of the nearest parent shown) when the session kept
-- one, the top line as far above it as it was.
local function session_view_back(win, buf)
  local p = session_views[win]
  session_views[win] = nil
  if not (p and p.buf == buf and host.win_valid(win) and host.win_buf(win) == buf) then
    return
  end
  local v = p.view
  local lnum = tonumber(v.lnum) or 1
  local above = tonumber(v.topline) and math.max(0, lnum - v.topline) or nil
  if type(p.entry) == 'string' then
    lnum = line_of_path(buf, p.entry) or lnum
  end
  v.lnum = math.max(1, math.min(lnum, host.line_count(buf)))
  if above then
    v.topline = math.max(1, v.lnum - above)
  end
  pcall(host.win_call, win, function () host.fn.winrestview(v) end)
end

-- The entry kept for the buffer buf by a session restored, taken.
local function take_session_via(buf)
  local via = session_vias[buf]
  session_vias[buf] = nil
  return via
end

-- Show page in buf, just opened (set below).
local show_opened

-- Open spec in buf, with no undo history. Returns the buffer or nil.
-- The listing may be pending (see list): buf is returned, empty, and says
-- that it is being read; its lines come as they are read, and it can be
-- edited once its root is known. ready(buf or nil) once it is read (or
-- could not be), before this returns when it was quick.
load = function (buf, spec, reason, ready, via)
  local was = bufs[buf] ~= nil
  -- A buffer of a session, read now: the entry it was entered by then,
  -- made the root's host once it is read (show_opened: the host's backend
  -- does not hold up the listing of the root).
  local prev = bufs[buf]
  local kept = take_session_via(buf)
  local adopt = not via and (kept or prev and prev.adopt and prev.spec == spec and prev.via) or nil
  if M._files and M._files[buf] then
    clear_badge(buf)
    M._files[buf], M._file_ids[buf] = nil, nil
    pcall(host.del_augroup, 'goda_filer_file_' .. buf)
  end
  local st = { meta = {}, spec = spec, via = via or adopt, adopt = adopt and true or nil }
  bufs[buf] = st
  local hidden = config.get('show_hidden')
  local restored, out = restoring, nil
  local function finish(page, err)
    local l = stop_loading(buf)
    if bufs[buf] ~= st then
      return
    end
    if not host.buf_valid(buf) then
      bufs[buf] = nil
      return
    end
    st.reading = nil
    if err then
      -- (A session's view is not given to a read of later.)
      for w, p in pairs(session_views) do
        if p.buf == buf then
          session_views[w] = nil
        end
      end
      -- (What came of it goes with it.)
      if l and host.buf_loaded(buf) then
        view.reset(buf, {})
      end
      bufs[buf] = nil
      -- A filer buffer that cannot be read (any more: gone, or out of
      -- reach) is not one: nothing in it is written anywhere, and :edit
      -- tries again. (A buffer the user gave to open() is left as it is,
      -- unless it was being read.)
      if was or l or util.startswith(host.buf_name(buf), 'goda-filer://') then
        unreadable(buf)
      end
      notify(err, host.levels.ERROR)
      loaded(buf, l, err)
      if ready then
        ready(nil)
      end
      return
    end
    out = buf
    update_badges(page)
    show_opened(buf, st, page, was, restored, hidden, reason, l and host.buf_loaded(buf))
    loaded(buf, l)
    if ready then
      ready(buf)
    end
    if page.kept then
      revalidate(buf)
    end
  end
  local args = { spec = spec, via = via, state = { hidden = hidden, expanded = {} }, kept = true }
  local function part(lines, ordered, root)
    if bufs[buf] ~= st or not loading[buf] or not live(buf) then
      return
    end
    if root and not st.root then
      -- Known: it can be edited, unless read-only (or a save is being
      -- done: after_save says).
      st.root = root
      if not saving then
        host.bo[buf].modifiable = not root.read_only
      end
    end
    merge_part(buf, nil, lines, ordered)
  end
  if list(buf, 'open', args, finish, part) then
    return out
  end
  -- Pending: an empty filer buffer that says it is being read, and has
  -- read nothing yet.
  setup_buffer(buf, not was and not restoring)
  view.reset(buf, {})
  st.reading = true
  set_base(buf, {}, hidden, {})
  begin_loading(buf, 'open', 1, 'reading ' .. spec .. '…')
  return buf
end

-- The page of a buffer just opened (load) shown in it; merged: put in
-- among what came before it and the edits made meanwhile (it was read in
-- the background).
show_opened = function (buf, st, page, was, restored, hidden, reason, merged)
  host.bo[buf].modifiable = true
  st.root = page.root
  st.opened = true
  setup_buffer(buf, not was and not restored)
  if merged then
    reconcile(buf, { lines = page.lines, whole = true, exp = exp_of(page.lines), hidden = hidden })
  else
    local texts = view.texts(page.lines, st)
    view.reset(buf, texts)
    st.holds = {}
    set_base(buf, exp_of(page.lines), hidden, texts)
  end
  host.bo[buf].modifiable = not page.root.read_only
  view.decorate(buf, st)
  -- A buffer already in a window (a session that gives a filer its name
  -- with :file and reads it later) gets no BufWinEnter: hide the IDs there.
  for _, win in ipairs(host.fn.win_findbuf(buf)) do
    view.window_options(win)
    session_view_back(win, buf)
  end
  attach_lsp(buf)
  bufs[buf].name = host.buf_name(buf)
  -- An entry that holds the root of another backend was opened: the
  -- buffer is the root's, named by its spec (and goes by it from now).
  -- The entry is kept (via), and made the root's host again when the Go
  -- side starts again (M._rehost), so that the root's parent stays the
  -- entry's (when it still holds the root: Session.Adopt).
  if page.root.spec and page.root.spec ~= st.spec then
    st.via = st.spec
  end
  root_moved(st, page.root)
  rename_moved({ buf })
  -- An entry given back by a session while the buffer was being read:
  -- made the root's host now that the Go side knows the buffer.
  if st.adopt then
    st.adopt = nil
    pcall(req, 'adopt', buf, st.via)
  end
  warn_bad(page.root.bad_names)
  read_event(buf, reason or 'open')
end

-- Every filer buffer read again on a Go side that does not know them (it
-- was started again), and the language server joined again. Edits are
-- dropped, and told.
function M._rehost()
  for buf in pairs(badge_nodes) do clear_badge(buf) end
  for buf, saved in pairs(renamed_badges) do
    if saved.node then renamed_badges[buf] = nil end
  end
  local cut = saving
  saving = nil
  lsp_addr = nil
  -- (The Go side that was to answer them is gone.)
  for b in pairs(bufs) do
    drop_lists(b)
    stop_loading(b)
    waiting[b] = nil
  end
  host.lsp_stop_all()
  local lost = {}
  for b, st in pairs(bufs) do
    if host.buf_valid(b) and host.buf_loaded(b) and st.spec then
      if host.bo[b].modified then
        table.insert(lost, host.buf_name(b))
      end
      load(b, st.spec, 'reload', nil, st.via)
    else
      bufs[b] = nil
    end
  end
  if #lost > 0 then
    notify('the edits of ' .. table.concat(lost, ', ') .. ' are dropped: make them again', host.levels.WARN)
  end
  if cut then
    saving = cut
    M._applied(
      cut.id, nil,
      'the save was cut (the Go side stopped): what was done stays done, and a file being copied or moved may be left as a hidden .goda-filer-… beside its place'
    )
  end
end

-- The spec written the one way ("local:~/src" -> "local:/home/me/src"),
-- and what it names: {spec, dir, local_path, nest} (nest: the spec of the
-- root an entry holds itself, not opened here; opening spec shows it, or
-- the root that one holds in turn). nil and
-- an error when it cannot be opened. A spec always names its backend
-- ("domain:path").
function M.resolve(spec)
  local ok, out = pcall(req_wait, 'resolve', spec or '')
  if not ok then
    return nil, errmsg(out)
  end
  return out
end

local function resolve(spec)
  local r, err = M.resolve(spec)
  if not r then
    notify(err, host.levels.ERROR)
  end
  return r
end

-- The buffer named name exactly (bufnr() would take a part of a name), or
-- nil.
local function buf_named(name)
  -- A name with no scheme ("filer local:/x") is kept by Vim as a path.
  local full = name:match('^%a[%w+.-]*://') and name or host.fn.fnamemodify(name, ':p')
  for _, b in ipairs(host.list_bufs()) do
    local n = host.buf_name(b)
    if n == name or n == full then
      return b
    end
  end
  return nil
end

-- The prefix of the names of the buffers that the filer reads itself
-- (plugin/goda_filer.vim): goda-filer:///{spec}. The authority is empty,
-- so that the name is a URI whatever the spec is (rclone:drive:x has no
-- valid authority) and the clients of the language server, which take the
-- name as the URI of the document, keep it as it is.
M._scheme = 'goda-filer:///'

-- What every name of the filer's own starts with, the old ones
-- (goda-filer://{spec}, before 2026-12) too: the autocommands read both.
local scheme_prefix = 'goda-filer://'

-- The name of the buffer for target ({spec, dir, local_path, n}: the n-th
-- buffer of spec, from 1): g:goda_filer_bufname when it gives one, else
-- goda-filer:///{spec} (goda-filer:///{n}/{spec} from the second: a spec
-- starts with its domain, never with a number, so the name reads back the
-- one way), or the local path of a file that has one, as :edit would name
-- it.
local function bufname(target)
  local f = config.raw('bufname')
  if type(f) == 'function' then
    local ok, name = pcall(f, util.deepcopy(target))
    if not ok then
      notify('g:goda_filer_bufname: ' .. errmsg(name), host.levels.ERROR)
    elseif type(name) == 'string' and name ~= '' then
      return name
    end
  end
  if not target.dir and target.local_path then
    return host.fn.fnamemodify(target.local_path, ':~:.')
  end
  if target.n > 1 then
    return ('%s%d/%s'):format(M._scheme, target.n, target.spec)
  end
  return M._scheme .. target.spec
end

-- A buffer that only holds its name (a hidden one of a session, added
-- with :badd, or one whose read failed): no filer or file buffer, unedited
-- and in no window. A filer buffer that is to have that name takes it.
local function leftover(o)
  return not bufs[o] and not (M._files and M._files[o]) and not host.bo[o].modified
    and #host.fn.win_findbuf(o) == 0 and (not host.buf_loaded(o) or host.bo[o].buftype == 'nofile')
end

-- A name for spec that no buffer has: the first of n = 1, 2, ... (only 1
-- unless new). own: the buffer that is to have the name, whose own name is
-- free for it.
local function free_name(target, new, own)
  local n = 1
  local last
  while true do
    target.n = n
    local name = bufname(target)
    local o = new and buf_named(name)
    if not o or o == own then
      return name
    end
    if name == last or n > 99 then
      error(
        'g:goda_filer_bufname gives the name ' .. name .. ' again for n = ' .. n
          .. ': a buffer with new = true needs a name of its n', 0
      )
    end
    last = name
    n = n + 1
  end
end

-- Name the buffers of list whose directory moved (st.moved) as their spec
-- is now: every old name is given up first, so that two buffers can trade
-- names (a swap).
-- :file name in buf, keeping the # of its windows (quiet: no autocommand,
-- for a name only held for a moment). false when it cannot.
local function set_name(b, name, quiet)
  -- The language server knows a buffer by its name, given when it is
  -- attached (didOpen): detached here, attached again after (attach_lsp).
  if bufs[b] then
    detach_lsp(b)
  end
  return pcall(host.buf_call, b, function ()
    host.cmd((quiet and 'noautocmd ' or '') .. 'silent keepalt file ' .. host.fn.fnameescape(name))
  end)
end

rename_moved = function (list)
  local olds, held = {}, {}
  for _, b in ipairs(list) do
    local st = bufs[b]
    if st and st.moved and host.buf_valid(b) then
      st.moved = nil
      olds[b] = host.buf_name(b)
      held[olds[b]] = b
    end
  end
  -- The buffers of the names given up (:file leaves them, unread).
  local function wipe(gone)
    for _, o in ipairs(host.list_bufs()) do
      if gone[host.buf_name(o)] and not host.buf_loaded(o) then
        pcall(host.wipe_buf, o)
      end
    end
  end
  local function target(b)
    local st = bufs[b]
    return { spec = st.spec, dir = true, local_path = st.root and st.root.local_path }
  end
  -- A name another of them takes (two directories traded names, or moved
  -- one after the other) is given up first, under a name held for a moment
  -- (no autocommand for it).
  local gone = {}
  for b in pairs(olds) do
    local t = target(b)
    t.n = 1
    local o = held[bufname(t)]
    if o and o ~= b and host.buf_name(o) == olds[o] then
      gone[olds[o]] = true
      set_name(o, ('%s (moved %d)'):format(olds[o], o), true)
    end
  end
  wipe(gone)
  gone = {}
  for b, old in pairs(olds) do
    local st = bufs[b]
    gone[host.buf_name(b)] = true
    gone[old] = true
    -- (The first name, held by a leftover, is taken: other windows that
    -- had that one as # lose it.)
    local first = target(b)
    first.n = 1
    local o = buf_named(bufname(first))
    if o and o ~= b and leftover(o) then
      pcall(host.wipe_buf, o)
    end
    local ok, name = pcall(free_name, target(b), true, b)
    if ok and name == host.buf_name(b) then
      -- Named so already (a nest, named by its root before it was read).
    elseif not ok or not set_name(b, name) then
      set_name(b, old)
    end
    st.name = host.buf_name(b)
    if not lsp_uris[b] then
      attach_lsp(b)
    end
  end
  wipe(gone)
end

-- The spec a name of the filer's own (goda-filer:///{spec} or
-- goda-filer:///{n}/{spec}, or the same with two slashes, as the names
-- were before) stands for, or nil.
function M._spec_of_name(name)
  if not util.startswith(name, scheme_prefix) then
    return nil
  end
  local rest = name:sub(#scheme_prefix + 1):gsub('^/', '', 1)
  return rest:match('^%d+/(%a.*)$') or rest
end

-- Show buf in the current window, as :buffer does (the window's # and
-- jumps stay as they would).
local function show(buf)
  if host.current_buf() ~= buf then
    host.cmd('buffer ' .. buf)
  end
end

-- The filer buffer of the current window, when a move inside the filer
-- (<CR>, the parent) to spec may read spec in it in place of a new buffer:
-- it has no edits, no other window shows it, and no buffer shows spec yet.
-- A buffer with edits stays, so that a line cut from it can be put in the
-- next one. Opening a filer from outside (open()) never reuses one.
local function reusable(spec)
  local buf = host.current_buf()
  if not live(buf) or loading[buf] or bufs[buf].spec == spec or #host.fn.win_findbuf(buf) ~= 1 then
    return nil
  end
  for b, st in pairs(bufs) do
    if st.spec == spec and is_filer(b) then
      return nil
    end
  end
  update_modified(buf)
  if host.bo[buf].modified then
    return nil
  end
  return buf
end

-- opts.replace of open(): a buffer that only stands for a directory in the
-- current window (the empty buffer that :edit dir, or a hijack of a
-- FileType or BufReadCmd, made). The filer is read in it, so that the
-- window keeps its buffer, # and jumps; when spec is open in another
-- buffer already, that one is shown and the stand-in is wiped, and the
-- window gets back the # it had. Returns the stand-in and that #, or nil
-- when buf is not one: not the current buffer, a filer, edited, or shown in
-- another window too.
local function standin(buf)
  if not buf or buf == 0 or buf ~= host.current_buf() or is_filer(buf) or host.bo[buf].modified
    or #host.fn.win_findbuf(buf) ~= 1 then
    return nil
  end
  return buf, host.fn.bufnr('#')
end

-- Wipe the stand-in when no window shows it any more, and give the current
-- window back the # the stand-in had in place of the stand-in itself.
local function drop_standin(stand, alt)
  if not host.buf_valid(stand) or is_filer(stand) or #host.fn.win_findbuf(stand) > 0 or host.bo[stand].modified then
    return
  end
  local was = host.fn.bufnr('#') == stand
  host.wipe_buf(stand)
  if was and alt > 0 and alt ~= host.current_buf() and host.buf_valid(alt) then
    host.fn.setreg('#', alt)
  end
end

-- Read spec in buf (a filer buffer with no edits, or a stand-in) and give
-- it name, keeping the # of the window (:keepalt file). :file leaves a
-- buffer of the old name, unread: it is wiped. Returns buf, or nil when
-- spec cannot be read (buf then shows what it showed).
-- ready(buf or nil) once it is read (see load).
local function read_in(buf, spec, name, ready)
  local was = bufs[buf] and bufs[buf].spec
  local via = bufs[buf] and bufs[buf].via
  local old = host.buf_name(buf)
  if was then
    pcall(req, 'close', buf)
    host.bo[buf].modifiable = true
  end
  local function rename(to, from)
    if from == to then
      return
    end
    detach_lsp(buf)
    host.buf_call(buf, function () host.cmd('silent keepalt file ' .. host.fn.fnameescape(to)) end)
    if bufs[buf] then
      bufs[buf].name = host.buf_name(buf)
      attach_lsp(buf)
    end
    for _, b in ipairs(host.list_bufs()) do
      if b ~= buf and host.buf_name(b) == from and not host.buf_loaded(b) then
        host.wipe_buf(b)
      end
    end
  end
  local renamed = false
  local got = load(buf, spec, nil, function (b)
    if not b then
      if was and host.buf_valid(buf) then
        -- Back to what it showed (it was named for spec while read).
        if renamed then
          rename(old, name)
        end
        load(buf, was, 'reload', nil, via)
      end
    end
    if ready then
      ready(b)
    end
  end)
  if not got then
    return nil
  end
  if bufs[buf] and bufs[buf].spec ~= spec then
    -- Read already, as the root of another backend that spec holds: named
    -- by that root (show_opened).
    return buf
  end
  renamed = true
  rename(name, old)
  return buf
end

-- Open the directory spec ("local:/home/me", "rclone:drive:photos": the
-- backends are the ones the configuration module registers) in the current
-- window. opts: new (a new buffer even when spec is open); buf (load into
-- this buffer and leave the windows alone, for a BufReadCmd of your own: a
-- filer buffer of the same spec is left as it is, as it reads itself; one
-- of another spec, with no edits, reads spec in place of its own);
-- replace (the buffer of the current window that stands for spec, such as
-- the buffer of a directory that :edit made: see standin). moving: a move
-- inside the filer, which may read spec in the current buffer.
-- Returns the filer buffer shown, or nil. ready(buf), once it shows spec
-- read (it may be pending: see load).
local function open_dir(spec, opts, moving, ready)
  local function done(b)
    if b and ready then
      ready(b)
    end
  end
  opts = opts or {}
  local r = resolve(spec)
  if not r then
    return nil
  end
  spec = r.spec
  if not r.dir then
    notify(spec .. (r.exists and ' is not a directory' or ': no such directory'), host.levels.ERROR)
    return nil
  end
  if opts.buf then
    local buf = opts.buf
    if is_filer(buf) then
      if bufs[buf].spec == spec or not live(buf) then
        return buf
      end
      update_modified(buf)
      if host.bo[buf].modified then
        notify('save or undo the changes before reading another directory in this buffer', host.levels.WARN)
        return nil
      end
      pcall(req, 'close', buf)
      host.bo[buf].modifiable = true
      local was, via = bufs[buf].spec, bufs[buf].via
      return load(buf, spec, nil, function (b)
        if not b and host.buf_valid(buf) then
          load(buf, was, 'reload', nil, via)
        end
        done(b)
      end)
    end
    return load(buf, spec, nil, done)
  end
  -- Shown already: show it again, read again unless it has edits. (An
  -- entry that holds the root of another backend: that root, also while
  -- it is being opened by its entry, named by the root already.)
  if not opts.new then
    local named = bufname({ spec = r.nest or spec, dir = true, n = 1 })
    for b, st in pairs(bufs) do
      if (st.spec == spec or st.spec == r.nest or host.buf_name(b) == named) and is_filer(b) then
        local stand, alt = standin(opts.replace)
        show(b)
        if stand then
          drop_standin(stand, alt)
        end
        -- Shown as it is, and read again in the background. Entered by
        -- the entry, the entry is the root's host (its parent) from now:
        -- in the background, as it may open roots (the parent asks).
        if r.nest and st.spec == r.nest then
          st.via = spec
          pcall(req, 'adopt', b, spec)
        end
        revalidate(b)
        if not loading[b] then
          done(b)
        end
        return b
      end
    end
  end
  -- (An entry that holds a root: the buffer is named by the root from the
  -- start, and takes the place of a buffer that only holds that name.)
  local name = free_name({ spec = r.nest or spec, dir = true }, opts.new)
  local stand = standin(opts.replace)
  local into = stand or moving and not opts.new and reusable(spec) or nil
  if into and not buf_named(name) then
    if moving then
      host.set_cursor(0, 1, 0)
    end
    return read_in(into, spec, name, done)
  end
  local buf = buf_named(name)
  -- A file buffer of the name makes way for a new one, and so does one
  -- that only holds the name of the root an entry holds, unread (a
  -- session's :badd): read for the entry, it would read its own name.
  if buf and (M._files and M._files[buf] or r.nest and leftover(buf) and not host.buf_loaded(buf))
    and not host.bo[buf].modified and #host.fn.win_findbuf(buf) == 0 then
    host.wipe_buf(buf)
    buf = nil
  end
  if not buf then
    buf = host.new_buf(false)
    host.set_buf_name(buf, name)
  end
  local got = load(buf, spec, nil, function (b)
    if not b and host.buf_valid(buf) and host.buf_name(buf) == name and #host.fn.win_findbuf(buf) == 0 then
      host.wipe_buf(buf)
    end
    done(b)
  end)
  if not got then
    return nil
  end
  local alt = stand and host.fn.bufnr('#')
  show(buf)
  if stand then
    drop_standin(stand, alt)
  end
  return buf
end

-- Returns the buffer, or nil and the error (not told: goda_filer#open()
-- and the maps tell it).
function M.open(spec, opts)
  return quietly(open_dir, spec, opts, false)
end

-- Go to the directory spec from the filer of the current window (<CR>, the
-- parent): in the same buffer when it has no edits.
local function move(spec)
  return open_dir(spec, {}, true)
end

-- The entry of the cursor line: {id, depth, line} or nil.
local function cursor_entry()
  local buf = host.current_buf()
  local lnum = (host.cursor(0))
  local line = host.get_lines(buf, lnum, lnum)[1] or ''
  local p = view.parse(line)
  return buf, lnum, p
end

local function next_is_child(buf, lnum, indent)
  local next = host.get_lines(buf, lnum + 1, lnum + 1)[1]
  if not next or util.trim(next) == '' then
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
  local s = bufs[buf] and bufs[buf].base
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
    if util.trim(l) ~= '' then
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
    return util.deepcopy(hold.real), util.deepcopy(hold.hidden)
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
  notify(msg, host.levels.WARN)
end

-- Put the lines read under a directory opened (set below).
local put_expanded

-- Open the directory of line lnum (p) of buf: every directory in it too,
-- deep. sync: read before this returns, else it may be pending (the buffer
-- says it is being read, and its lines come under it as they are read,
-- among the edits). ready(opened) when it is done (opened or not).
local function expand(buf, lnum, p, deep, sync, ready)
  local function out(v)
    if ready then
      ready(v)
    end
  end
  local st = bufs[buf]
  local s, err = current(buf)
  if not s then
    notify(err, host.levels.ERROR)
    return out(false)
  end
  local bi = find(s.lines, p.id)
  local _, n = find(lines_of(buf), p.id)
  if not bi then
    warn(p.name .. '/ is not on the disk yet: save first')
    return out(false)
  elseif n > 1 then
    warn(p.name .. '/ is on ' .. n .. ' lines: save first')
    return out(false)
  end
  local bp = view.parse(s.lines[bi])
  if subtree(s.lines, bi, bp.indent) > bi then
    warn('the lines in ' .. p.name .. '/ were deleted: save or undo first')
    return out(false)
  end
  local exp_was = s.exp[p.id]
  local exp = util.deepcopy(s.exp)
  exp[p.id] = true
  local state = state_of({ exp = exp, hidden = s.hidden })
  local depth = math.floor(bp.indent / 2) + 1
  -- The directories open with it, as the base has them now (the lines
  -- that came put in already).
  local function open_now(lines)
    local now = util.deepcopy(st.base.exp)
    now[p.id] = true
    for id in pairs(exp_of(lines or {})) do
      now[id] = true
    end
    return now
  end
  local function finish(res, e)
    local l = stop_loading(buf)
    if bufs[buf] ~= st or not live(buf) then
      return out(false)
    end
    if e then
      drop_added(buf, l)
      local bl = st.base.lines
      local at = find(bl, p.id)
      if st.base.exp[p.id] and not exp_was and at and subtree(bl, at, view.parse(bl[at]).indent) == at then
        -- Nothing of it is left: closed, as it was.
        local now = util.deepcopy(st.base.exp)
        now[p.id] = nil
        set_base(buf, now, st.base.hidden, bl)
      end
      update_modified(buf)
      notify(e, host.levels.ERROR)
      loaded(buf, l, e)
      return out(false)
    end
    update_badges(res)
    if st.meta[p.id] then
      st.meta[p.id].hidden = res.hidden
      st.meta[p.id].bad = res.bad
    end
    local bad = res.bad or 0
    for _, x in ipairs(res.lines) do
      bad = bad + (x.bad or 0)
    end
    warn_bad(bad)
    if l then
      -- Read in the background: put in among what came and the edits.
      reconcile(buf, { under = p.id, depth = depth, lines = res.lines, whole = true, exp = open_now(res.lines) })
    else
      if st.base ~= s then
        return out(false)
      end
      put_expanded(buf, st, s, lnum, p, bp, exp, res)
    end
    loaded(buf, l)
    if res.kept then
      revalidate(buf)
    end
    return out(true)
  end
  if sync then
    local ok, res = pcall(req_wait, 'expand', buf, p.id, depth, state, deep and true or false)
    return finish(ok and res or nil, not ok and errmsg(res) or nil)
  end
  local args = { id = p.id, depth = depth, state = state, deep = deep and true or false, kept = true }
  local function part(lines, ordered)
    if bufs[buf] == st and loading[buf] and live(buf) then
      merge_part(buf, p.id, lines, ordered, open_now())
    end
  end
  if not list(buf, 'expand', args, finish, part) then
    begin_loading(buf, 'expand', lnum, 'reading…', p.id)
  end
end

-- The lines of res (of the Go side's expand) put under the directory of
-- line lnum (p; bp its parse in the base s) of buf, exp the directories
-- open then.
put_expanded = function (buf, st, s, lnum, p, bp, exp, res)
  local lines = res.lines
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
    if next and util.trim(next) ~= '' and view.parse(next).indent > view.parse(text[at]).indent then
      return text
    end
    local shift = view.parse(text[at]).indent - bp.indent
    local out = util.list_slice(text, 1, at)
    for _, t in ipairs(add) do
      local ws = t:match('^ *')
      table.insert(out, string.rep(' ', math.max(0, #ws + shift)) .. t:sub(#ws + 1))
    end
    return util.list_extend(out, text, at + 1)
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
  local col = select(2, host.cursor(0))
  st.holds = history.rebuild(buf, open, st.holds)
  if host.current_buf() == buf then
    host.set_cursor(0, lnum, col)
  end
  set_base(buf, exp, s.hidden, put(s.lines))
  update_modified(buf)
  view.decorate(buf, st)
end

-- Put what a listing read (o.lines, of the Go side, in the order they are
-- shown) into buf, among the edits made meanwhile (merge.lua): into its
-- base, its text and every state of its undo history (history.rebuild,
-- as opening a directory does: an undo does not take them out, and no
-- step is lost), each window's cursor on its line. o:
--   under   the directory they are under (nil: the root), at depth
--   whole   the whole listing of it: the entries of the base there that are
--           not in it are gone (their lines go, unless edited: then they
--           stay, the base keeping them, and the user is told, unless
--           quiet; the save then fails on them)
--   gone    id -> true: entries to take out as well
--   ordered the backend's order (a part: after the others)
--   exp, hidden  the base's now (default: as they were)
-- Returns the IDs put in (id -> true).
reconcile = function (buf, o)
  local st = bufs[buf]
  local s = st.base
  local depth = o.depth
  if not depth then
    depth = o.lines[1] and tonumber(o.lines[1].depth) or 0
  end
  local btext, bparent = merge.index(s.lines)
  local new, gone, texts, listed = {}, {}, {}, {}
  for _, l in ipairs(o.lines) do
    st.meta[l.id] = l
    listed[l.id] = true
    if btext[l.id] == nil then
      new[l.id] = true
    elseif btext[l.id] ~= l.text then
      texts[l.id] = l.text
    end
  end
  if o.whole then
    for id in pairs(merge.region(s.lines, o.under)) do
      if not listed[id] then
        gone[id] = true
      end
    end
  end
  for id in pairs(o.gone or {}) do
    gone[id] = true
  end
  local ch = {
    under = o.under,
    depth = depth,
    add = o.lines,
    new = new,
    gone = gone,
    texts = texts,
    btext = btext,
    bparent = bparent,
    meta = st.meta,
    ordered = o.ordered,
    part = not o.whole
  }
  local text = lines_of(buf)
  -- An entry gone whose lines were edited stays, in the base too.
  local _, _, kept = merge.apply(text, ch)
  for id in pairs(kept) do
    gone[id] = nil
  end
  local now, map = merge.apply(text, ch)
  local base = merge.apply(s.lines, ch)
  local views = views_of(buf)
  local has_history = host.buf_call(buf, function () return host.fn.undotree().seq_last end) > 0
  if has_history and (not util.deep_equal(base, s.lines) or not util.deep_equal(now, text)) then
    local function change(t, hold)
      local real, hidden = held(t, hold)
      return shown_of((merge.apply(real, ch)), hidden)
    end
    st.holds = history.rebuild(buf, change, st.holds)
  elseif not util.deep_equal(now, text) then
    view.unrecorded(buf, function () view.replace(buf, now) end)
  end
  set_base(buf, o.exp or s.exp, o.hidden == nil and s.hidden or o.hidden, base)
  views_back(views, map, #text, host.line_count(buf))
  update_modified(buf)
  view.decorate(buf, st)
  if not o.quiet and next(kept) then
    local names = {}
    for id in pairs(kept) do
      table.insert(names, view.parse(btext[id]).name)
    end
    table.sort(names)
    notify(
      ('%s: gone on its backend, but edited here: %s (the save fails on them: undo or delete them)'):format(
        st.spec, table.concat(names, ', ')
      ), host.levels.WARN
    )
  end
  return new
end

-- An undo or redo onto a state that holds directories closed (their lines
-- changed by an edit there) opens them, so the edit shows. The cursor goes
-- to the first line that the opening brings and the base does not have.
local reopening = false
reopen = function (buf)
  local st = bufs[buf]
  if reopening or not (st and st.holds and next(st.holds)) or host.current_buf() ~= buf then
    return
  end
  local seq = host.fn.undotree().seq_cur
  if not st.holds[seq] then
    return
  end
  reopening = true
  local before = {}
  for _, l in ipairs(lines_of(buf)) do
    before[l] = true
  end
  local lnum, col = host.cursor(0)
  for _ = 1, 100 do
    local hold = st.holds[host.fn.undotree().seq_cur]
    if not hold then
      break
    end
    local text, opened = lines_of(buf), false
    for id in pairs(hold.hidden) do
      local at, n = find(text, id)
      if n == 1 then
        expand(buf, at, view.parse(text[at]), false, true)
        opened = true
        break
      end
    end
    if not opened then
      st.holds[host.fn.undotree().seq_cur] = nil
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
      lnum, col = j, 0
      break
    end
  end
  host.set_cursor(0, math.min(lnum, #text), col)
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
  if not util.deep_equal(inside, was) then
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
  local exp = util.deepcopy(s.exp)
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
        if util.deep_equal(inside, was[d.p.id]) then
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
  local lnum, col = host.cursor(0)
  local drop, row = dropped(text), 0
  for j = 1, lnum do
    if not drop[j] then
      row = row + 1
    end
  end
  local st = bufs[buf]
  st.holds = history.rebuild(buf, shut, st.holds)
  if host.current_buf() == buf then
    host.set_cursor(0, math.max(1, row), drop[lnum] and 0 or col)
  end
  set_base(buf, exp, s.hidden, base)
  update_modified(buf)
  view.decorate(buf, bufs[buf])
  return #text
end

local function collapse(buf, lnum, p, all)
  local s, err = current(buf)
  if not s then
    return notify(err, host.levels.ERROR)
  end
  local last, bi = closable(lines_of(buf), lnum, p, s.lines)
  if not last then
    return warn('the lines in ' .. p.name .. '/ were edited: save or undo them first')
  end
  close(buf, s, { [lnum] = { p = p, last = last, bi = bi } }, all)
end

-- Open the file spec of a backend: as :edit of its local path when it has
-- one, else in a buffer of its own that the filer reads and writes.
-- Read a file of a backend into a buffer (set below).
local open_file, prepare_selection
local pending_selection = {}

local function open_file_buffer(spec, local_path, expected)
  local target = { spec = spec, dir = false, local_path = local_path, n = 1 }
  local name = bufname(target)
  if local_path and not M._spec_of_name(name) then
    if expected then return warn('cannot verify the selected entry through a local path') end
    host.cmd('edit ' .. host.fn.fnameescape(name))
    return host.current_buf()
  end
  local buf = buf_named(name)
  if expected and buf and not prepare_selection(buf, spec, expected) then
    return warn('cannot verify the entry in ' .. name)
  end
  local prev, alt = host.current_buf(), host.fn.bufnr('#')
  local made = not buf
  if made then
    buf = host.new_buf(false)
    if expected then pending_selection[buf] = { expected = expected, spec = spec, name = name } end
  end
  local pending = pending_selection[buf]
  local ok, opened = pcall(function ()
    if made then host.set_buf_name(buf, name) end
    -- Naming and entering the buffer may themselves dispatch a read.
    if not pending or not pending.attempted or pending.opened then show(buf) end
    if pending and pending.name and host.buf_name(buf) ~= pending.name then
      return nil
    end
    if pending and pending.attempted then return pending.opened end
    return open_file(spec, { buf = buf }, expected)
  end)
  pending_selection[buf] = nil
  if not ok or not opened then
    if not ok then warn(errmsg(opened)) end
    if host.buf_valid(prev) and prev ~= buf then
      host.cmd('keepalt buffer ' .. prev)
      if alt > 0 and host.buf_valid(alt) then
        host.fn.setreg('#', alt)
      end
    end
    if made and #host.fn.win_findbuf(buf) == 0 then
      pcall(host.wipe_buf, buf)
    end
    return nil
  end
  return buf
end

local function open_entry(e)
  if e.enter then
    -- An entry that leads to the root of another backend (a commit of a
    -- log, to its tree).
    return move(e.enter)
  end
  if e.dir then
    -- An entry that holds the root of another backend (e.nest) opens as
    -- that root: the buffer is named by the root's own spec once it is
    -- read (show_opened), and its parent is the parent of the entry.
    return move(e.spec)
  end
  if e.identity_pending then return warn('refresh the filer to identify the moved entry') end
  local expected
  if e.entry_id and e.entry_id ~= '' then
    expected = { key = e.domain .. ':' .. e.key, id = e.entry_id }
  end
  return open_file_buffer(e.spec, e.local_path, expected)
end

local function entry(id)
  local ok, e = pcall(req, 'entry', id)
  if not ok then
    notify(errmsg(e), host.levels.ERROR)
    return nil
  end
  return e
end

-- buf, or the current buffer for nil and 0.
local function bufnr(buf)
  return (buf == nil or buf == 0) and host.current_buf() or buf
end

-- The cursor line of buf: that of the current window when it shows buf (the
-- same buffer can be in more windows, such as a float), else of a window
-- with it.
local function cursor_line(buf)
  local win = host.win_buf(0) == buf and 0 or host.fn.bufwinid(buf)
  return (host.cursor(win ~= -1 and win or 0))
end

-- The entry of line lnum of buf (the cursor line of the current window by
-- default): {id, spec, domain, key, path, name, dir, type, local_path,
-- label, enter, nest, lnum}, or nil for a line that is not an entry (a new line,
-- not saved yet) or a buffer that is not a filer buffer.
function M.entry(buf, lnum)
  buf = bufnr(buf)
  if not is_filer(buf) then
    return nil
  end
  -- After a stop the line is another entry: read again, and say so.
  if seen_gone() then
    if not text_locked() then
      host_gone()
    end
    return nil, (restarted:gsub('^goda%-filer: ', ''))
  end
  if saving then
    return nil, 'a save is being done'
  end
  lnum = lnum or cursor_line(buf)
  local line = host.get_lines(buf, lnum, lnum)[1] or ''
  local p = view.parse(line)
  if not p.id then
    return nil
  end
  local ok, e = pcall(req, 'entry', p.id)
  if not ok then
    return nil
  end
  e.lnum = lnum
  return e
end

-- The entries of the lines of buf (the current buffer by default), in the
-- order of the lines, as entry() gives them: one request for all. A line
-- that is not an entry is left out.
function M.entries(buf)
  buf = bufnr(buf)
  if not is_filer(buf) then
    return {}
  end
  -- After a stop the line is another entry: read again, and say so.
  if seen_gone() then
    if not text_locked() then
      host_gone()
    end
    return {}, (restarted:gsub('^goda%-filer: ', ''))
  end
  if saving then
    return {}, 'a save is being done'
  end
  local lnums, ids = {}, {}
  for i, l in ipairs(lines_of(buf)) do
    local id = view.parse(l).id
    if id then
      table.insert(ids, id)
      lnums[#ids] = i
    end
  end
  local ok, es = pcall(req, 'entries', ids)
  if not ok then
    return {}
  end
  local by = {}
  for _, e in ipairs(es) do
    by[e.id] = e
  end
  local out = {}
  for k, id in ipairs(ids) do
    local e = by[id]
    if e then
      e = util.deepcopy(e)
      e.lnum = lnums[k]
      table.insert(out, e)
    end
  end
  return out
end

-- What the filer buffer buf (the current buffer by default) shows: {spec,
-- domain, key, path, backend, read_only, labeled, parent, parent_name,
-- parent_id, local_path, show_hidden, hidden_count, bad_names, bad_count},
-- as it was last read; nil when buf is not a filer buffer. spec is "domain:" .. key .. path.
function M.info(buf)
  buf = bufnr(buf)
  local st = is_filer(buf) and bufs[buf]
  if not (st and st.root) then
    return nil
  end
  local out = util.deepcopy(st.root)
  out.show_hidden = st.base and st.base.hidden or false
  return out
end

local actions = {}

-- Open the entry of the cursor line: go into a directory (as netrw's <CR>,
-- in the same buffer when it has no edits), open a file.
function actions.open()
  local _, _, p = cursor_entry()
  if not p.id then
    return
  end
  local e = entry(p.id)
  if e then
    open_entry(e)
  end
end

-- Open or close the directory of the cursor line in place; open a file.
function actions.toggle_or_open()
  local buf, lnum, p = cursor_entry()
  if not p.id then
    return
  end
  local st = bufs[buf]
  local meta = st.meta[p.id]
  if meta and (meta.type == 'dir' or meta.linkdir) then
    if loading[buf] then
      return warn('the directory is being read: wait for it')
    end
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

function actions.toggle()
  local buf, lnum, p = cursor_entry()
  local meta = p.id and bufs[buf].meta[p.id]
  if not (meta and (meta.type == 'dir' or meta.linkdir)) then
    return actions.collapse()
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
function M._indent(lnum)
  lnum = lnum or host.v.lnum
  local buf = host.current_buf()
  local st = bufs[buf]
  if not (st and st.base) or lnum < 2 or st.cur ~= lnum - 1 then
    return -1
  end
  local p = view.parse(host.get_lines(buf, lnum - 1, lnum - 1)[1])
  if not (p.id and is_dir(st, p)) then
    return -1
  end
  -- Under the directory: the line after the new one, or nothing when it
  -- was read empty.
  local after = host.get_lines(buf, lnum + 1, lnum + 1)[1]
  if (after and util.trim(after) ~= '' and view.parse(after).indent > p.indent) or st.base.empty[p.id] then
    return p.indent + 2
  end
  return -1
end

-- Open the directory of the cursor line (nothing when it is open).
function actions.expand()
  local buf, lnum, p = cursor_entry()
  local meta = p.id and bufs[buf].meta[p.id]
  if meta and (meta.type == 'dir' or meta.linkdir) and not is_open(buf, lnum, p) then
    expand(buf, lnum, p)
  end
end

-- Open the directories of the lines lnums of buf (from the last line up),
-- every directory in them too, one after the other, then done(). Each is
-- found by its entry when its turn comes (the lines may have been edited
-- while the one before was read).
local function expand_lines(buf, lnums, done)
  local ids, text = {}, lines_of(buf)
  for _, lnum in ipairs(lnums) do
    table.insert(ids, view.parse(text[lnum]).id)
  end
  local i = 0
  local function step()
    i = i + 1
    local id = ids[i]
    if not id or not live(buf) then
      return done and done()
    end
    local lnum, n = find(lines_of(buf), id)
    if n ~= 1 then
      return step()
    end
    expand(buf, lnum, view.parse(host.get_lines(buf, lnum, lnum)[1]), true, false, step)
  end
  step()
end

-- The lines from last up to first of buf that are directories not open
-- (not links to them: a link may lead up; nor nests, the roots of other
-- backends, |goda-filer-nest|).
local function closed_dirs(buf, first, last)
  local text, out = lines_of(buf), {}
  for i = last, first, -1 do
    local q = view.parse(text[i])
    local m = q.id and bufs[buf].meta[q.id]
    if m and m.type == 'dir' and not m.nest and not is_open(buf, i, q) then
      table.insert(out, i)
    end
  end
  return out
end

-- Open the directory of the cursor line and every directory in it (as zO
-- opens the folds under the cursor).
function actions.expand_recursive()
  local buf, lnum, p = cursor_entry()
  local meta = p.id and bufs[buf].meta[p.id]
  if not (meta and (meta.type == 'dir' or meta.linkdir)) then
    return
  end
  if is_open(buf, lnum, p) then
    -- Open: the directories closed in it.
    expand_lines(buf, closed_dirs(buf, lnum + 1, subtree(lines_of(buf), lnum, p.indent)))
  else
    expand(buf, lnum, p, true)
  end
end

-- Open every directory of the buffer (as zR opens every fold).
function actions.expand_all()
  local buf = host.current_buf()
  local win = host.current_win()
  local lnum, col = host.cursor(0)
  expand_lines(buf, closed_dirs(buf, 1, host.line_count(buf)), function ()
    if host.win_valid(win) and host.win_buf(win) == buf then
      host.set_cursor(win, math.min(lnum, host.line_count(buf)), col)
    end
  end)
end

-- Close the directory of the cursor line, or the one it is in (all: every
-- directory in it too, as zC closes the folds under the cursor).
local function collapse_here(all)
  local buf, lnum, p = cursor_entry()
  if p.id and is_open(buf, lnum, p) then
    return collapse(buf, lnum, p, all)
  end
  for l = lnum - 1, 1, -1 do
    local q = view.parse(host.get_lines(buf, l, l)[1])
    if q.indent < p.indent and q.id then
      host.set_cursor(0, l, 0)
      return collapse(buf, l, q, all)
    end
  end
end

function actions.collapse()
  collapse_here(false)
end

function actions.collapse_recursive()
  collapse_here(true)
end

-- Close every directory whose lines were not edited, and say how many were
-- left open.
function actions.collapse_all()
  local buf = host.current_buf()
  local s, err = current(buf)
  if not s then
    return notify(err, host.levels.ERROR)
  end
  local text = lines_of(buf)
  local dirs, left, any = {}, {}, false
  local i = 1
  while i <= #text do
    local p = view.parse(text[i])
    if util.trim(text[i]) ~= '' and is_open(buf, i, p) then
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

function actions.parent()
  local buf = host.current_buf()
  local st = bufs[buf]
  -- The parent as the Go side has it now: an entry that holds the root
  -- (entered or expanded since it was read) is its host.
  local root = st.root
  local ok, now = pcall(req, 'root', buf)
  if ok and type(now) == 'table' and root and now.spec == root.spec then
    root = now
  end
  if not (root and root.parent) then
    return
  end
  local name, id = root.parent_name, root.parent_id
  open_dir(root.parent, {}, true, function (nb)
    if name then
      view.cursor_to_name(nb, name, bufs[nb] and bufs[nb].meta, id)
    end
  end)
end

function actions.toggle_hidden()
  local buf = host.current_buf()
  update_modified(buf)
  if host.bo[buf].modified then
    return warn('save or undo the changes before showing or hiding dot files')
  end
  reload(buf, 'hidden', true)
end

-- Open the entry of the cursor line (the root on a line with none) with
-- the application of the OS (vim.ui.open), when it has a local path.
function actions.system_open()
  local buf, _, p = cursor_entry()
  local e = p.id and entry(p.id)
  local path = e and e.local_path or (not p.id and bufs[buf].root.local_path)
  if not path then
    return warn((e and e.spec or bufs[buf].root.spec) .. ' has no local path to open (see :help goda-filer-mount)')
  end
  local _, e = host.open_external(path)
  if e then
    warn(tostring(e))
  end
end

function actions.refresh()
  refresh(host.current_buf())
end

-- The names of the actions, for run().
M._action_names = util.tbl_keys(actions)
table.sort(M._action_names)

-- After a save (done or not), every filer buffer reads the disk again,
-- with no undo history: a save cannot be undone.
local function after_save(done)
  local read, named = {}, {}
  for buf, st in pairs(bufs) do
    -- (One being read is read after the save: what it read is put in
    -- among the edits.)
    if live(buf) and loading[buf] then
      host.bo[buf].modifiable = st.root ~= nil and not st.root.read_only
    elseif live(buf) and st.base then
      if reload(buf, 'save', false, true, true) then
        table.insert(read, buf)
        table.insert(named, buf)
      else
        -- Where it is now (the save may have moved it), as the Go side has it.
        local st = bufs[buf]
        local okr, root = pcall(req, 'root', buf)
        if okr and root.spec and root.spec ~= st.spec then
          st.spec = root.spec
          st.root = root
          st.moved = true
          table.insert(named, buf)
        end
        local r = (done or not host.bo[buf].modified) and M.resolve(st.spec)
        if r and r.exists == false then
          -- Gone (deleted by the save, or from outside).
          unreadable(buf)
        else
          -- Out of reach for now: the edits left stay, to save again or
          -- undo, and :edit reads it again.
          host.bo[buf].modifiable = not (st.root and st.root.read_only)
        end
      end
    end
  end
  -- Names once every spec is known (two directories may trade names), then
  -- the events.
  rename_moved(named)
  for _, buf in ipairs(read) do
    read_event(buf, 'save')
  end
  recolor()
end

-- A :write that quits (:wq, :x, :exit, :wqall, :xall, :w | q, ZZ): the save
-- is confirmed (or done in the background) after the command, so Vim
-- refuses to quit, and the quit is done once the save is. What the command
-- was is read when the command line is left (CmdlineLeave, parsed as Vim
-- parses it), and from ZZ typed; quitting holds it until the command is
-- over. (A :wq run from a mapping or a script is not seen: it saves, and
-- the window stays.)
local quitting
local quit_cmds = {
  wq = 'quit',
  xit = 'quit',
  exit = 'quit',
  wqall = 'qall',
  xall = 'qall',
  quit = 'quit',
  close = 'quit',
  qall = 'qall',
  quitall = 'qall'
}
local function note_quit(what)
  quitting = what
  host.schedule(function () quitting = nil end)
end
local quit_group = host.augroup('goda_filer_quit')
host.autocmd('CmdlineLeave', {
  group = quit_group,
  pattern = ':',
  callback = function ()
    -- Nothing to do while there is no filer buffer.
    if host.v.event.abort or next(bufs) == nil then
      return
    end
    local line = host.fn.getcmdline()
    local ok, name, rest = pcall(host.command_name, line)
    if not ok then
      return
    end
    local what = name ~= 'quit' and name ~= 'close' and name ~= 'qall' and name ~= 'quitall' and quit_cmds[name]
    -- :w | q, :update | q
    if not what and (name == 'write' or name == 'update' or name == 'wall') and rest ~= '' then
      local ok2, next = pcall(host.command_name, rest)
      what = ok2 and quit_cmds[next] or nil
    end
    if what then
      note_quit(what)
    end
  end
})
local zz = ''
host.on_typed(function (typed)
  -- ZZ saves the buffer it is typed in: only a filer buffer matters.
  if not bufs[host.current_buf()] then
    zz = ''
    return
  end
  if typed ~= '' and host.mode() == 'n' then
    zz = (zz .. typed):sub(-2)
    if zz == 'ZZ' then
      note_quit('quit')
    end
  end
end)

-- Whether the current window is the last that :quit counts: as Vim's
-- only_one_window(), the windows of help (unless in one), preview and
-- popup (a floating window) are not.
local function only_window()
  if host.fn.tabpagenr('$') > 1 then
    return false
  end
  local help = host.bo[host.current_buf()].buftype == 'help'
  local n = 0
  for w = 1, host.fn.winnr('$') do
    local ty = host.fn.win_gettype(w)
    local bt = host.fn.getbufvar(host.fn.winbufnr(w), '&buftype')
    if w == host.fn.winnr() or ty ~= 'popup' and ty ~= 'preview' and (help or bt ~= 'help') then
      n = n + 1
    end
  end
  return n == 1
end

-- The whole of a plan being saved: {id, win, quit}.
local function finish_save(res, err)
  local s = saving
  saving = nil
  host.echo('')
  after_save(res ~= nil and res.ok and not (err and err ~= ''))
  if err and err ~= '' then
    notify(err, host.levels.ERROR)
  elseif s and s.told and res and res.ok then
    -- Its start was told: so is its end.
    notify(('saved: %d changes'):format(s.total), host.levels.INFO)
  end
  local ops = res and res.ops or {}
  M._rename_buffers(ops)
  host.fire_user('GodaFilerSaved', { ok = res ~= nil and res.ok or false, ops = ops, left = res and res.left or {} })
  -- The listings that came during the save.
  local later = after_saving
  after_saving = {}
  for _, f in ipairs(later) do
    f()
  end
  if not res or err and err ~= '' then
    return
  end
  if not res.ok then
    return confirm.report(res)
  end
  if s and s.quit and host.current_win() == s.win then
    -- (why not, when another buffer is not saved: E37, E162)
    -- Looked at here: a :quit that fails waits for a key in Neovim. Not
    -- with 'confirm' (it asks) or 'autowriteall' (it writes): :quit does.
    -- With 'autowriteall' a buffer with no name is not written: still told.
    local confirm_on, autowrite = host.o.confirm, host.o.autowriteall
    local last = not confirm_on and (s.quit:match('^qa') ~= nil or only_window())
    local other
    for _, b in ipairs(host.fn.getbufinfo({ bufmodified = 1 })) do
      local bt = host.bo[b.bufnr].buftype
      if last and b.bufnr ~= host.current_buf() and (bt == '' or bt == 'acwrite') and (not autowrite or b.name == '') then
        other = b
        break
      end
    end
    if other then
      notify(
        ('saved; E162: No write since last change for buffer "%s"'):format(
          other.name ~= '' and other.name or '[No Name]'
        ), host.levels.WARN
      )
    else
      local ok, e = pcall(host.cmd, s.quit)
      if not ok then
        notify('saved; ' .. errmsg(e), host.levels.WARN)
      end
    end
  end
end

-- The Go side, as a plan is applied (goda_filer#internal#goda#progress):
-- User GodaFilerProgress, data {done, total, op} (op: the change done
-- last, as GodaFilerSaved has them).
function M._progress(id, done, total, op)
  if saving and saving.id == id then
    saving.done, saving.total = done, total
    host.echo(('goda-filer: saving %d/%d %s'):format(done, total, op.dst or op.src or ''))
    host.fire_user('GodaFilerProgress', { done = done, total = total, op = op })
  end
end

-- A save that takes longer than this (milliseconds) is told when it
-- starts, and when it ends.
local TELL_SAVE = 1000

-- The Go side, when a plan is applied (goda_filer#internal#goda#applied).
function M._applied(id, res, err)
  if not saving or saving.id ~= id then
    return
  end
  finish_save(res ~= host.NIL and res or nil, err)
end

-- The local path with the symbolic links on its way resolved, also when it
-- is gone (moved away): its nearest directory there resolved, the rest
-- after it.
local function real_path(path)
  path = host.normalize(path)
  local rest = ''
  while path ~= '' and path ~= '/' and host.fn.getftype(path) == '' do
    rest = '/' .. host.fn.fnamemodify(path, ':t') .. rest
    path = host.fn.fnamemodify(path, ':h')
  end
  return host.normalize(host.fn.resolve(path)) .. rest
end

-- Rename the buffers of the local files that a save moved (ops of
-- GodaFilerSaved), as the files are now named. An unchanged buffer reads
-- the file again there; one with changes gets the new name only, and
-- :write! saves them there (Vim's E13: the file exists).
function M._rename_buffers(ops)
  M._rename_files(ops)
  M._local_to_backend(ops)
  for _, op in ipairs(ops or {}) do
    if op.kind == 'move' and op.status == 'done' and op.src_local and op.dst_local then
      local from = real_path(op.src_local)
      for _, b in ipairs(host.list_bufs()) do
        local name = host.buf_name(b)
        if host.bo[b].buftype == '' and name ~= '' then
          name = real_path(host.fn.fnamemodify(name, ':p'))
          local rel = name == from and '' or (util.startswith(name, from .. '/') and name:sub(#from + 1))
          if rel then
            host.set_buf_name(b, op.dst_local .. rel)
            host.buf_call(b, function ()
              if not host.bo[b].modified then
                host.cmd('silent! keepalt keepjumps edit!')
              else
                notify(
                  ('%s moved to %s with changes: :write! saves them there'):format(
                    op.src_local .. rel, op.dst_local .. rel
                  ), host.levels.WARN
                )
              end
            end)
          end
        end
      end
    end
  end
end

-- Whether to ask before saving plan (g:goda_filer_confirm). A change that
-- cannot be undone, or that its backend warns about, is always asked.
local function ask_first(plan)
  for _, op in ipairs(plan.ops) do
    if op.kind == 'warning' or op.kind == 'edit' and not op.undoable then
      return true
    end
  end
  local c = config.raw('confirm')
  if type(c) == 'function' then
    local ok, yes = pcall(c, util.deepcopy(plan))
    if not ok then
      notify('g:goda_filer_confirm: ' .. errmsg(yes), host.levels.ERROR)
      return true
    end
    -- (0 is false, as a Funcref of Vim script answers)
    return yes ~= nil and yes ~= false and yes ~= 0
  end
  return c ~= false and c ~= 0
end

-- Apply plan in the background: the filer buffers cannot be changed until
-- it is done (finish_save), and :write in one says so.
local function apply(plan, quit, win)
  local ok, err = pcall(req, 'apply', plan.id)
  if not ok then
    notify(errmsg(err), host.levels.ERROR)
    return after_save()
  end
  local s = { id = plan.id, quit = quit, win = win, bufs = plan.bufs, done = 0, total = #plan.ops }
  saving = s
  for buf in pairs(bufs) do
    if live(buf) then
      host.bo[buf].modifiable = false
    end
  end
  host.fire_user('GodaFilerProgress', { done = 0, total = s.total })
  host.defer(TELL_SAVE, function ()
    if saving == s then
      s.told = true
      notify(('saving: %d changes…'):format(s.total), host.levels.INFO)
    end
  end)
end

-- A plan waiting for its confirmation, or a save begun in this tick: a
-- second write of the same command (:wall writes each modified buffer)
-- has nothing more to save, as the first took the edits of every buffer.
local pending, this_tick = false, false

-- Save the edits of every filer buffer together (:write, :update, ZZ in
-- any of them). quit and win: of a :write that waited (save_waited).
save = function (quit, win)
  if pending or this_tick then
    return
  end
  if host_gone() then
    error(restarted, 0)
  end
  if saving then
    error('goda-filer: a save is being done: wait for it, or cancel it (require("goda_filer").cancel())', 0)
  end
  -- A save from Insert mode (a <Cmd> map) comes before InsertLeave.
  for b in pairs(bufs) do
    if live(b) then
      keep_ids(b)
      settle(b)
    end
  end
  local es = edits()
  for _, b in ipairs(util.tbl_keys(bufs)) do
    update_modified(b)
  end
  if #es == 0 then
    return
  end
  if quit == nil then
    quit, win = quitting, host.current_win()
  end
  this_tick = true
  host.schedule(function () this_tick = false end)
  local ok, plan = pcall(req_wait, 'plan', es)
  if not ok then
    error('goda-filer: ' .. errmsg(plan), 0)
  end
  if plan.problems then
    -- Not saved: shown on their lines (the Go side keeps what only a plan
    -- finds while the buffer is as it is).
    recolor()
    error('goda-filer: not saved: ' .. plan.message, 0)
  end
  if #plan.ops == 0 then
    pcall(req, 'discard', plan.id)
    after_save()
    if quit then
      host.schedule(function ()
        if host.current_win() == win then
          pcall(host.cmd, quit)
        end
      end)
    end
    return
  end
  if not ask_first(plan) then
    return apply(plan, quit, win)
  end
  -- After the write command: a window entered inside BufWriteCmd does not
  -- keep the focus, and the keys would go to the filer.
  pending = true
  host.schedule(function ()
    local asked, err = pcall(confirm.ask, plan, function (yes)
      pending = false
      if yes then
        apply(plan, quit, win)
      else
        pcall(req, 'discard', plan.id)
      end
    end)
    if not asked then
      pending = false
      pcall(req, 'discard', plan.id)
      notify(errmsg(err), host.levels.ERROR)
    end
  end)
end

-- A save asked in buf (:write) while it is being read: it waits for it,
-- and its quit with it (:wq).
wait_save = function (buf)
  waiting[buf] = { quit = quitting, win = host.current_win() }
  notify(('%s is being read: saved once it is'):format(bufs[buf].spec), host.levels.INFO)
end

-- The save asked in buf while it was being read, now that it is (from
-- stop_loading): done, after a save being done or asked; not when the
-- reading failed.
save_waited = function (buf)
  local w = waiting[buf]
  if not w or loading[buf] then
    return
  end
  if saving or pending or this_tick then
    host.defer(100, function () save_waited(buf) end)
    return
  end
  waiting[buf] = nil
  local st = bufs[buf]
  if not st then
    return
  end
  if w.failed then
    return notify(('%s not saved: it could not be read'):format(st.spec), host.levels.WARN)
  end
  local ok, e = pcall(save, w.quit or false, w.win)
  if not ok then
    notify(errmsg(e), host.levels.ERROR)
  end
end

-- Stop the save being done, before its next change (what is done stays
-- done), and the saves waiting for a buffer to be read. false when there
-- is none.
function M.cancel()
  local had = saving ~= nil or next(waiting) ~= nil
  for b in pairs(waiting) do
    waiting[b] = nil
  end
  if host_gone() then
    return had
  end
  if not saving then
    return had
  end
  pcall(req, 'cancel', saving.id)
  return true
end

-- What the filer does in the background, for a 'statusline': {loading =
-- the buffers being read, saving = {done, total} while a save is being
-- done}. goda_filer#status() in Vim script.
function M.status()
  local out = { loading = {} }
  for b in pairs(loading) do
    if host.buf_valid(b) then
      table.insert(out.loading, b)
    end
  end
  table.sort(out.loading)
  if saving and not stale then
    out.saving = { done = saving.done or 0, total = saving.total or 0 }
  end
  return out
end

-- Whether a save is being done in the background.
function M.saving()
  -- A save of a Go side that stopped is over (it is ended in a moment).
  if seen_gone() and not text_locked() then
    host_gone()
  end
  return saving ~= nil and not stale
end

-- Files of a backend without a local path, in buffers of their own: buf ->
-- spec.
local files = {}
M._files = files

-- The entry the buffer of each holds, where the backend gives IDs (read:
-- file.id, and what a write answers): buf -> { id = ID, key = the key of
-- its backend, name = its name }. A write is refused when the file at the
-- spec is another entry (a twin of its name, or the entry read moved away
-- from the spec), :write! writes it anew where it is gone and the spec
-- ends with its name, and a save that moves the entry is followed by it
-- (M._rename_files), whatever path it was read by (a name or a Ref,
-- "name@ID"): by its ID in its backend (an ID is of one backend).
local file_ids = {}
M._file_ids = file_ids
local opening_selection, installing_selection = {}, {}

-- The last element of a spec or a path.
local function base_of(p)
  return (p or ''):match('[^/:]*$')
end

-- The entry a read or a write answered ({ id, key, name }; nil for an
-- entry with no ID).
local function id_of(res, previous)
  local id = type(res) == 'table' and res.id
  if type(id) ~= 'string' or id == '' then
    return nil
  end
  local name = res.name
  if type(name) ~= 'string' or name == '' then
    name = base_of(res.path)
  end
  return { id = id, key = type(res.key) == 'string' and res.key or nil, name = name,
    selected = previous and previous.selected }
end

-- The arguments of the write request of buf's own file: the ID, the
-- name and :write! (anew), as strings and a boolean (no hole).
function M._selected_origin(buf, spec)
  local origin = host.b[buf].goda_filer_selected_origin
  if type(origin) == 'table' and origin.spec == spec then return origin end
end

function M._require_origin_binding(buf, spec)
  local origin, fid = M._selected_origin(buf, spec), file_ids[buf]
  if origin and (not fid or not fid.selected or files[buf] ~= spec or fid.id ~= origin.id or fid.key ~= origin.key) then
    error('open the selected destination from its filer line before writing', 0)
  end
end

local function write_args(buf, anew)
  M._require_origin_binding(buf, files[buf])
  local fid = file_ids[buf]
  if unreadable_selection[buf] or pending_selection[buf] or opening_selection[buf] or installing_selection[buf] then
    error('cannot write the selected entry until it has been reread', 0)
  end
  if fid and fid.selected then
    return fid.id, fid.name, false, assert(fid.key)
  end
  return fid and fid.id or '', fid and fid.name or '', (anew and fid ~= nil) or false
end

-- Split text into lines, and the 'fileformat' and 'endofline' of it.
-- The bytes of a file of a backend, through a temporary file, so that Vim
-- reads and writes them as it does a file: 'fileencodings',
-- 'fileformats', 'bomb', 'eol' and the rest.
local function with_temp(bytes, f)
  local tmp = host.fn.tempname()
  local ok, res = pcall(function ()
    if bytes then
      local fd = assert(io.open(tmp, 'wb'))
      local written, write_err = fd:write(bytes)
      local closed, close_err = fd:close()
      assert(written, write_err)
      assert(closed, close_err)
    end
    local result = f(tmp)
    if not bytes then
      local fd = assert(io.open(tmp, 'rb'))
      local out, read_err = fd:read('*a')
      local closed, close_err = fd:close()
      assert(out, read_err)
      assert(closed, close_err)
      return out
    end
    return result
  end)
  -- :read and :write of a name make a buffer of it: not left behind.
  local tb = host.fn.bufnr(tmp)
  if tb > 0 and not host.buf_loaded(tb) then
    pcall(host.wipe_buf, tb)
  end
  os.remove(tmp)
  if not ok then error(res, 0) end
  return res
end

-- Read bytes into the current buffer below line at (0: above the first),
-- as :read does; ++edit sets the options of the file as :edit would.
-- cmdarg: the ++opt of the command (v:cmdarg: ++enc, ++ff, ++bad, ++bin).
local function read_bytes(bytes, at, edit, cmdarg)
  with_temp(bytes, function (tmp)
    host.cmd(
      ('silent noautocmd keepalt keepjumps %dread %s %s %s'):format(
        at, edit and '++edit' or '', cmdarg or '', host.fn.fnameescape(tmp)
      )
    )
  end)
end

-- The bytes of lines l1 to l2 of buf as :write would write them to a file
-- (no autocommands: this is the write that a *WriteCmd stands for).
local function bytes_of(buf, l1, l2, cmdarg)
  return with_temp(nil, function (tmp)
    host.buf_call(buf, function ()
      host.cmd(
        ('silent noautocmd keepalt lockmarks %d,%dwrite! %s %s'):format(l1, l2, cmdarg or '', host.fn.fnameescape(tmp))
      )
    end)
  end) or ''
end

-- Files not written yet (:edit of a name that is not there): buf -> true.
local fresh = {}

local function read_own(buf, expected)
  local fid = file_ids[buf]
  expected = expected or fid and fid.selected and fid
  if not expected then
    if unreadable_selection[buf] then error('open the destination by its filer line first', 0) end
    return req_wait('read', files[buf])
  end
  local file = req_wait('read', files[buf], expected.key, expected.id)
  if file.id ~= expected.id or file.key ~= expected.key then
    error('cannot verify the selected entry', 0)
  end
  return file
end

local function set_file_badge(buf, file)
  if not host.file_badge then return end
  badge_nodes[buf] = file.node_id
  if file.badge then view.highlights() end
  set_badge(buf, { name = file.display_name, badge = file.badge, key = file.key, parent = file.parent })
end

local function read_file(buf, cmdarg, expected, installing)
  local saved = renamed_badges[buf]
  if saved and (saved.protected or saved.blocked) then saved.replaced = true end
  local spec = files[buf]
  local ok, file = pcall(read_own, buf, expected)
  if not ok and fresh[buf] and not expected and not unreadable_selection[buf] then
    -- Not there yet: an empty buffer, as :edit of a new file.
    file = { data = '', read_only = false, path = spec:match('[^/:]*$') }
    host.echo(('"%s" [New]'):format(host.buf_name(buf)))
  elseif not ok then
    notify(errmsg(file), host.levels.ERROR)
    return false
  end
  if installing then installing() end
  host.bo[buf].modifiable = true
  local name = host.buf_name(buf)
  host.buf_call(buf, function ()
    host.cmd('silent doautocmd <nomodeline> BufReadPre ' .. host.fn.fnameescape(name))
  end)
  host.bo[buf].buftype = 'acwrite'
  host.bo[buf].swapfile = false
  host.bo[buf].readonly = false
  -- What was read is no change: out of the undo history.
  view.unrecorded(buf, function ()
    host.buf_call(buf, function ()
      host.set_lines(buf, 1, nil, {})
      read_bytes(host.base64_decode(file.data or ''), 0, true, cmdarg)
      -- :0read leaves the empty line the buffer had below what it read.
      if host.line_count(buf) > 1 then
        host.set_lines(buf, host.line_count(buf), host.line_count(buf), {})
      end
    end)
  end)
  file_ids[buf] = id_of(file, file_ids[buf])
  if expected then file_ids[buf].selected = true end
  fresh[buf] = not ok or nil
  host.bo[buf].modified = false
  -- A file of a backend that cannot be changed reads as read-only.
  host.bo[buf].readonly = file.read_only
  host.bo[buf].modifiable = not file.read_only
  -- The filetype of its path in the backend: the spec is "domain:key"
  -- before it ("rclone:drive:Makefile" has no name of its own).
  local ft = host.filetype_match(file.path ~= '' and file.path or spec, buf)
  if ft then
    host.bo[buf].filetype = ft
  end
  host.buf_call(buf, function ()
    host.cmd('doautocmd BufReadPost ' .. host.fn.fnameescape(name))
  end)
  if not installing then set_file_badge(buf, file) end
  return true, file
end

local function current_file_text(buf)
  local bo = host.bo[buf]
  return { lines = host.get_lines(buf, 1), modified = bo.modified,
    modifiable = bo.modifiable, readonly = bo.readonly, filetype = bo.filetype, fileformat = bo.fileformat,
    fileencoding = bo.fileencoding, bomb = bo.bomb, endofline = bo.endofline }
end

local function read_selected(buf, cmdarg, expected, before, unloaded)
  local in_progress = installing_selection[buf]
  if in_progress then
    in_progress.reentered = true
    return false
  end
  local identity, was_fresh, was_blocked = file_ids[buf], fresh[buf], unreadable_selection[buf]
  local spec, name = files[buf], host.buf_name(buf)
  local binding = expected or identity and identity.selected and identity
  unreadable_selection[buf] = true
  local attempt = {}
  installing_selection[buf] = attempt
  local installed
  local ok, done, file = pcall(read_file, buf, cmdarg, expected, function () installed = true end)
  local current = file_ids[buf]
  if host.buf_name(buf) ~= name or files[buf] ~= spec then
    if host.buf_name(buf) ~= name then set_name(buf, name, true) end
    ok, done = false, 'selected file changed during the read callback'
  elseif binding and ok and done and (not current or current.id ~= binding.id or current.key ~= binding.key) then
    ok, done = false, 'selected file changed during the read callback'
  end
  if attempt.reentered then ok, done = false, 'selected read was interrupted by a nested read' end
  installing_selection[buf] = nil
  if ok and done then
    unreadable_selection[buf] = nil
    -- The verified bytes now belong to this selection, not a previous name.
    renamed[buf], renamed_ids[buf], renamed_badges[buf] = nil, nil, nil
    if M._selected_origin(buf, spec) and binding then host.b[buf].goda_filer_selected_origin = nil end
    set_file_badge(buf, file)
    return true
  end
  file_ids[buf], fresh[buf] = identity, was_fresh
  -- An attempted promotion must not change the manually opened file.
  unreadable_selection[buf] = identity and identity.selected and true or was_blocked
  if expected and not before then
    -- An unloaded promotion had no bytes to restore and cannot become an
    -- ordinary writer with contents only partly read.
    file_ids[buf] = { id = expected.id, key = expected.key, selected = true }
    unreadable_selection[buf] = true
    clear_badge(buf)
  end
  if installed and not before then
    local bo = host.bo[buf]
    bo.modifiable = true
    view.unrecorded(buf, function () host.set_lines(buf, 1, nil, { '' }) end)
    bo.modified = false
    bo.modifiable = false
    clear_badge(buf)
  elseif before and (installed or unloaded) then
    local bo = host.bo[buf]
    bo.modifiable = true
    view.unrecorded(buf, function () host.set_lines(buf, 1, nil, before.lines) end)
    bo.fileformat, bo.fileencoding, bo.bomb, bo.endofline =
      before.fileformat, before.fileencoding, before.bomb, before.endofline
    -- Do not dispatch another FileType hook while rolling back a rejected read.
    if bo.filetype ~= before.filetype then
      host.buf_call(buf, function ()
        host.cmd('noautocmd setlocal filetype=' .. host.fn.fnameescape(before.filetype))
      end)
    end
    bo.readonly, bo.modifiable, bo.modified = before.readonly, before.modifiable, before.modified
  end
  if not ok then notify(errmsg(done), host.levels.ERROR) end
  return false
end

-- A manually read file's bytes and metadata may be from separate lookups.
-- A matching cached ID alone cannot promote it to a selected file.
prepare_selection = function (buf, spec, expected)
  local fid = file_ids[buf]
  if not files[buf] and not host.buf_loaded(buf) and not host.bo[buf].modified then
    pending_selection[buf] = { expected = expected, spec = spec }
    return true
  end
  if opening_selection[buf] or files[buf] ~= spec
    or fid and (fid.id ~= expected.id or fid.key ~= expected.key) then
    return false
  end
  -- For an unloaded selected file BufReadCmd will take the guarded path.
  if fid and fid.selected and (not host.buf_loaded(buf) or not unreadable_selection[buf]) then
    return true
  end
  if host.bo[buf].modified then return false end
  if not host.buf_loaded(buf) then
    pending_selection[buf] = { expected = expected, spec = spec }
    return true
  end
  return read_selected(buf, '', expected, current_file_text(buf))
end

-- A user callback can rename or reload the buffer while preparing a save.
local function write_binding(buf)
  local fid = file_ids[buf]
  if unreadable_selection[buf] or opening_selection[buf] or fid and fid.selected then
    return { spec = files[buf], name = host.buf_name(buf), id = fid and fid.id, key = fid and fid.key }
  end
end

local function check_write_binding(buf, was)
  if not was then return end
  local now = write_binding(buf)
  if not now or now.spec ~= was.spec or now.name ~= was.name or now.id ~= was.id or now.key ~= was.key then
    error('selected file changed during the write callback', 0)
  end
end

-- anew: :write! (made anew where it is gone, see file_ids).
local function write_file(buf, cmdarg, anew)
  local name, binding = host.buf_name(buf), write_binding(buf)
  host.buf_call(buf, function ()
    host.cmd('silent doautocmd <nomodeline> BufWritePre ' .. host.fn.fnameescape(name))
  end)
  local bytes = bytes_of(buf, 1, host.line_count(buf), cmdarg)
  check_write_binding(buf, binding)
  local ok, res = pcall(req_wait, 'write', files[buf], host.base64_encode(bytes), write_args(buf, anew))
  if not ok then
    error('goda-filer: ' .. errmsg(res), 0)
  end
  file_ids[buf] = id_of(res, file_ids[buf]) or file_ids[buf]
  fresh[buf] = nil
  host.bo[buf].modified = false
  -- A callback can start a new rename; only retire the save just completed.
  renamed[buf], renamed_ids[buf], renamed_badges[buf] = nil, nil, nil
  host.buf_call(buf, function ()
    host.cmd('silent doautocmd <nomodeline> BufWritePost ' .. host.fn.fnameescape(name))
  end)
end

-- Renamed by the plugin itself (not :file or :saveas): buf -> true.
local renaming = {}

-- buf stops being the buffer of a file of a backend: an ordinary buffer of
-- the name it has now (:saveas path, :file path).
local function detach(buf)
  local fid, saved = file_ids[buf], renamed_badges[buf]
  local origin
  if fid and fid.selected or unreadable_selection[buf] then
    origin = { spec = files[buf], id = fid and fid.id, key = fid and fid.key }
  elseif saved and (saved.protected or saved.blocked) then
    fid = renamed_ids[buf]
    origin = { spec = renamed[buf], id = fid and fid.id, key = fid and fid.key }
  end
  -- A name-only local detach does not make the known backend path an
  -- ordinary write destination. Buffer-local lifetime includes :file.
  if origin and origin.spec then host.b[buf].goda_filer_selected_origin = origin end
  unreadable_selection[buf] = nil
  clear_badge(buf)
  renamed[buf], renamed_ids[buf], renamed_badges[buf] = nil, nil, nil
  files[buf], fresh[buf], file_ids[buf] = nil, nil, nil
  pcall(host.del_augroup, 'goda_filer_file_' .. buf)
  host.bo[buf].buftype = ''
  host.bo[buf].swapfile = host.go.swapfile
  -- Set by the plugin for a file of a read-only backend: not for a copy.
  host.bo[buf].readonly = false
  host.bo[buf].modifiable = true
end

-- Renamed by :file or :saveas to a file of a backend, not written yet:
-- buf -> the spec it was (as Vim's "not edited": E13 for a file there,
-- without !), and the ID of its entry (file_ids).

-- A write refused under the name buf just took in this command (:saveas,
-- or 'cpoptions' F for a buffer with no name): as Vim does for a path, the
-- buffer keeps the name it had, and :saveas leaves the name tried as the
-- alternate file. A name taken earlier with :file stays (:write! writes
-- it). Returns '' when the name was given back, nil when it stays.
local function name_back(buf, tried)
  local was = host.g['goda_filer#internal#renamed']
  local old = type(was) == 'table' and was[tostring(buf)]
  if not old then
    if host.b[buf].goda_filer_renamed then
      return nil -- :file, before this command
    end
    old = '' -- 'cpoptions' F
  end
  local alt = host.fn.bufnr('#')
  local full = old ~= '' and host.fn.fnamemodify(old, ':p')
  local saveas = full and alt > 0
    and alt ~= buf and not host.buf_loaded(alt)
    and host.fn.fnamemodify(host.buf_name(alt), ':p') == full
  if saveas then
    host.wipe_buf(alt)
  end
  renaming[buf] = true
  host.buf_call(buf, function ()
    if old == '' then
      pcall(host.cmd, 'silent keepalt 0file')
    else
      pcall(host.cmd, 'silent keepalt file ' .. host.fn.fnameescape(old))
    end
  end)
  renaming[buf] = nil
  -- :file leaves the name it took to an unread buffer.
  for _, o in ipairs(host.list_bufs()) do
    if o ~= buf and host.buf_name(o) == tried and not host.buf_loaded(o) then
      if saveas then
        host.fn.setreg('#', o)
      else
        host.wipe_buf(o)
      end
      saveas = false
    end
  end
  if saveas then
    host.fn.setreg('#', host.fn.bufadd(tried))
  end
  return ''
end

-- Another plugin's *Cmd autocommand of event for name (netrw's scp://):
-- not one of the filer.
local function handled_elsewhere(event, name)
  for _, au in ipairs(host.autocmd_patterns(event)) do
    if not au.buflocal and au.pattern and not util.startswith(au.pattern, scheme_prefix)
      and host.fn.match(name, host.fn.glob2regpat(au.pattern)) >= 0 then
      return true
    end
  end
  return false
end

local attach, write_to
-- Read the file spec ("rclone:drive:notes.txt") of a backend without a
-- local path. With opts.buf, into that buffer (for a BufReadCmd of your
-- own: a buffer that already holds a file is left as it is, as it reads
-- itself), which :edit reads again and :write writes back; without, in a
-- buffer of its own in the current window (goda-filer://{spec}, or the
-- name g:goda_filer_bufname gives). Returns the buffer, or nil (and the
-- error, from M.open_file()).
open_file = function (spec, opts, expected)
  opts = opts or {}
  local buf = opts.buf
  if buf and files[buf] then
    local fid = file_ids[buf]
    if expected and (opening_selection[buf] or unreadable_selection[buf] or not fid or not fid.selected
      or fid.id ~= expected.id or fid.key ~= expected.key) then
      return nil
    end
    return buf
  end
  local r, err = M.resolve(spec)
  if not r then
    notify(err, host.levels.ERROR)
    return nil
  end
  if not r.exists and not buf then
    notify(r.spec .. ': no such file', host.levels.ERROR)
    return nil
  end
  if r.dir then
    notify(r.spec .. ' is a directory: open() it', host.levels.ERROR)
    return nil
  end
  if not buf then
    for b, s in pairs(files) do
      if s == r.spec and host.buf_valid(b) then
        show(b)
        return b
      end
    end
    return open_file_buffer(r.spec, r.local_path)
  end
  files[buf] = r.spec
  -- Not there yet (:edit of a new name): empty, made by :write.
  fresh[buf] = not r.exists or nil
  if expected then
    opening_selection[buf] = true
    local ok, attached = pcall(function ()
      if not read_selected(buf, opts.cmdarg, expected) then return false end
      attach(buf)
      return true
    end)
    opening_selection[buf] = nil
    if not ok or not attached then
      pcall(host.del_augroup, 'goda_filer_file_' .. buf)
      clear_badge(buf)
      files[buf], fresh[buf], file_ids[buf], unreadable_selection[buf] = nil, nil, nil, nil
      if not ok then notify(errmsg(attached), host.levels.ERROR) end
      return nil
    end
  else
    if not read_file(buf, opts.cmdarg) then
      files[buf], fresh[buf], file_ids[buf] = nil, nil, nil
      return nil
    end
    attach(buf)
  end
  return buf
end

-- The autocommands of the buffer of the file files[buf].
attach = function (buf)
  local group = host.augroup('goda_filer_file_' .. buf)
  local function own(name)
    return name == host.buf_name(buf)
  end
  -- :edit! unloads the text before BufReadCmd. Keep the previous lines
  -- until that command verifies a selected entry, but not for hidden files.
  local unloaded
  host.autocmd('BufUnload', {
    group = group,
    buffer = buf,
    callback = function ()
      local fid = file_ids[buf]
      if not (fid and fid.selected or unreadable_selection[buf]) then return end
      local before = current_file_text(buf)
      unloaded = before
      host.schedule(function ()
        if unloaded == before then unloaded = nil end
      end)
    end
  })
  host.autocmd('BufReadCmd', {
    group = group,
    buffer = buf,
    callback = function ()
      local before = unloaded
      unloaded = nil
      local fid, pending = file_ids[buf], pending_selection[buf]
      pending_selection[buf] = nil
      local origin = M._selected_origin(buf, files[buf])
      local expected = pending and pending.expected
        or not (fid and fid.selected) and origin and origin.id and origin.key and origin
      if origin and not expected and not (fid and fid.selected) then
        unreadable_selection[buf] = true
      end
      if expected or fid and fid.selected or unreadable_selection[buf] then
        local loaded = read_selected(buf, host.v.cmdarg, expected, before, true)
        if pending then pending.attempted, pending.opened = true, loaded and buf end
      else
        read_file(buf, host.v.cmdarg)
      end
    end
  })
  -- A write to another name: a goda-filer:// name is written by the
  -- autocommands of plugin/goda_filer.vim (M._write), a path as Vim
  -- writes one.
  local function elsewhere(event, name, l1, l2, append)
    if M._spec_of_name(name) or handled_elsewhere(event, name) then
      return
    end
    -- A path, as Vim writes one (BufWritePre and BufWritePost of it too).
    local ei = host.o.eventignore
    host.o.eventignore = 'BufWriteCmd,FileWriteCmd,FileAppendCmd' .. (ei ~= '' and ',' .. ei or '')
    local ok, e = pcall(
      host.cmd,
      ('silent keepalt %d,%dwrite%s %s %s%s'):format(
        l1, l2, host.v.cmdbang == 1 and '!' or '', host.v.cmdarg, append and '>> ' or '', host.fn.fnameescape(name)
      )
    )
    host.o.eventignore = ei
    if not ok then
      error(e, 0)
    end
  end
  local function guarded(f)
    return function (ev)
      local ok, e = pcall(f, ev)
      if not ok then
        write_error(errmsg(e))
      end
    end
  end
  host.autocmd('BufWriteCmd', {
    group = group,
    buffer = buf,
    nested = true,
    callback = guarded(function (ev)
      if own(ev.match) then
        if renamed[buf] and not fresh[buf] and host.v.cmdbang ~= 1 then
          local note = name_back(buf, ev.match)
          if note then
            -- Back to the file it was (the name only: nothing was read).
            files[buf], fresh[buf], file_ids[buf] = renamed[buf], nil, renamed_ids[buf]
            local saved = renamed_badges[buf]
            if saved then
              unreadable_selection[buf] = saved.blocked or saved.replaced
              if unreadable_selection[buf] then
                clear_badge(buf)
                notify('reread the selected file before editing its contents', host.levels.WARN)
              else
                badge_nodes[buf] = saved.node
                set_badge(buf, saved.item)
              end
            end
            renamed[buf], renamed_ids[buf], renamed_badges[buf] = nil, nil, nil
          end
          error('E13: File exists (add ! to override)' .. (note or ''), 0)
        end
        write_file(buf, host.v.cmdarg, host.v.cmdbang == 1)
        return
      end
      elsewhere(ev.event, ev.match, 1, host.line_count(buf))
    end)
  })
  host.autocmd({ 'FileWriteCmd', 'FileAppendCmd' }, {
    group = group,
    buffer = buf,
    nested = true,
    callback = guarded(function (ev)
      local l1, l2 = host.fn.line("'["), host.fn.line("']")
      if own(ev.match) and ev.event == 'FileWriteCmd' then
        -- Part of the buffer over the whole file, as :1,2write! does.
        if host.v.cmdbang ~= 1 then
          error('E140: Use ! to write partial buffer', 0)
        end
        local ok, res = pcall(req_wait, 'write', files[buf], host.base64_encode(bytes_of(buf, l1, l2, host.v.cmdarg)), write_args(buf, false))
        if not ok then
          error(errmsg(res), 0)
        end
        file_ids[buf] = id_of(res, file_ids[buf]) or file_ids[buf]
        return
      end
      if own(ev.match) then
        return write_to(buf, files[buf], l1, l2, true)
      end
      elsewhere(ev.event, ev.match, l1, l2, ev.event == 'FileAppendCmd')
    end)
  })
  -- :file and :saveas: a goda-filer:// name is that file of a backend;
  -- another name makes it an ordinary buffer of that name.
  local previous_name
  host.autocmd('BufFilePre', {
    group = group, buffer = buf, callback = function () previous_name = host.buf_name(buf) end,
  })
  host.autocmd('BufFilePost', {
    group = group,
    buffer = buf,
    callback = function ()
      if renaming[buf] or installing_selection[buf] then
        return
      end
      local spec = M._spec_of_name(host.buf_name(buf))
      local r = spec and M.resolve(spec)
      local fid = file_ids[buf]
      local saved = renamed_badges[buf]
      if spec and not r and (unreadable_selection[buf] or fid and fid.selected or saved and (saved.protected or saved.blocked)) then
        if not previous_name or not set_name(buf, previous_name, true) then unreadable_selection[buf] = true end
        notify('cannot resolve that backend name; the selected write remains guarded', host.levels.WARN)
        return
      end
      if r and not r.dir and not r.local_path then
        local fid, saved, old_id = file_ids[buf], renamed_badges[buf], renamed_ids[buf]
        if r.spec == files[buf] and (unreadable_selection[buf] or fid and fid.selected) then
          return
        end
        -- Coming back to the protected name is not a new write destination.
        if r.spec == renamed[buf] and (old_id and old_id.selected or saved and saved.blocked) then
          if saved and saved.replaced and previous_name then
            local tried = host.buf_name(buf)
            if set_name(buf, previous_name, true) then
              local placeholder = buf_named(tried)
              if placeholder and placeholder ~= buf and not files[placeholder] and not host.buf_loaded(placeholder) then
                pcall(host.wipe_buf, placeholder)
              end
              notify('the buffer contains another file; open the selected file from its filer line', host.levels.WARN)
              return
            end
          end
          files[buf], fresh[buf], file_ids[buf] = r.spec, nil, old_id
          unreadable_selection[buf] = saved and (saved.blocked or saved.replaced)
          if unreadable_selection[buf] then
            clear_badge(buf)
            notify('reread the selected file before editing its contents', host.levels.WARN)
          else
            badge_nodes[buf] = saved and saved.node
            set_badge(buf, saved and saved.item)
          end
          renamed[buf], renamed_ids[buf], renamed_badges[buf] = nil, nil, nil
          return
        end
        -- The file it was, for a write refused under the new name.
        if not renamed[buf] then
          renamed[buf], renamed_ids[buf] = files[buf], file_ids[buf]
          renamed_badges[buf] = { node = badge_nodes[buf], item = badges[buf],
            blocked = unreadable_selection[buf], protected = fid and fid.selected }
        end
        clear_badge(buf)
        unreadable_selection[buf] = nil
        -- Another file: the ID of its entry is known once it is written.
        files[buf], fresh[buf], file_ids[buf] = r.spec, not r.exists or nil, nil
        host.bo[buf].readonly = false
        host.bo[buf].modifiable = true
      else
        detach(buf)
      end
    end
  })
  host.autocmd('BufWipeout', {
    group = group,
    buffer = buf,
    callback = function ()
      unreadable_selection[buf] = nil
      clear_badge(buf)
      renamed_badges[buf] = nil
      files[buf], fresh[buf], renamed[buf], file_ids[buf], renamed_ids[buf] = nil, nil, nil, nil, nil
    end
  })
end

-- The lines l1 to l2 of buf to the file spec (appended with append).
write_to = function (buf, spec, l1, l2, append)
  if pending_selection[buf] or installing_selection[buf] then error('cannot write during a selected read', 0) end
  local r, err = M.resolve(spec or '')
  if not r then
    error(err, 0)
  end
  if r.dir then
    error(r.spec .. ' is a directory', 0)
  end
  M._require_origin_binding(buf, r.spec)
  local bytes = bytes_of(buf, l1, l2, host.v.cmdarg)
  local fid, old = file_ids[buf], renamed_badges[buf]
  if r.spec == files[buf] and (unreadable_selection[buf] or fid and fid.selected) then
    local id, name, anew, key = write_args(buf, false)
    if append then bytes = host.base64_decode(read_own(buf).data or '') .. bytes end
    local res = req_wait('write', r.spec, host.base64_encode(bytes), id, name, anew, key)
    return r, id_of(res, fid)
  elseif r.spec == renamed[buf] and old and (old.protected or old.blocked) then
    error('return to the selected file and reread it before writing to it', 0)
  end
  if append and r.exists then
    bytes = host.base64_decode(req_wait('read', r.spec).data or '') .. bytes
  end
  local ok, res = pcall(req_wait, 'write', r.spec, host.base64_encode(bytes))
  if not ok then
    error(errmsg(res), 0)
  end
  return r, id_of(res)
end

-- :write, :saveas, :{range}write and :write >> of a goda-filer://{spec}
-- name that is not the buffer's own file (plugin/goda_filer.vim): the
-- lines l1 to l2 of buf to the file spec. A whole buffer written under its
-- own name (:saveas) becomes the buffer of that file.
function M._write(buf, name, l1, l2, append)
  if is_filer(buf) then
    return -- refused by the filer buffer itself
  end
  local mine = name == host.buf_name(buf)
  if files[buf] and mine then
    return -- its own file: the buffer's autocommands
  end
  local ok, e = pcall(function ()
    local spec = M._spec_of_name(name)
    -- Also under the buffer's own name, just taken (:saveas, :file,
    -- 'cpoptions' F): it is not that file yet.
    if not append and host.v.cmdbang ~= 1 then
      local r = M.resolve(spec or '')
      if r and r.exists then
        local note = mine and name_back(buf, name)
        error('E13: File exists (add ! to override)' .. (note or ''), 0)
      end
    end
    -- The autocommands of the write it stands for, as for a path.
    local whole = l1 == 1 and l2 == host.line_count(buf)
    local kind = append and 'FileAppend' or whole and 'BufWrite' or 'FileWrite'
    local function event(when)
      host.buf_call(buf, function ()
        host.cmd(('silent doautocmd <nomodeline> %s%s %s'):format(kind, when, host.fn.fnameescape(name)))
      end)
    end
    local binding = write_binding(buf)
    event('Pre')
    check_write_binding(buf, binding)
    local r, id = write_to(buf, spec, l1, l2, append)
    event('Post')
    if mine and not append and l1 == 1 and l2 == host.line_count(buf) then
      files[buf], file_ids[buf] = r.spec, id
      host.bo[buf].buftype = 'acwrite'
      host.bo[buf].swapfile = false
      host.bo[buf].modified = false
      attach(buf)
    end
  end)
  if not ok then
    write_error(errmsg(e))
  end
end

-- The buffers of files of backends moved by a save follow them: the new
-- spec and its name (a move to a local path makes it a buffer of that
-- path). A buffer of an entry with an ID (file_ids) follows the move of
-- that ID in its backend (op.src_id, op.src_key), whatever path it was
-- read by (the entry's name, or its Ref "name@ID" where two entries have
-- the name), and not the move of another entry of the spec it has; it
-- then holds the ID of the entry where it went (op.dst_id: another, into
-- another backend). A buffer of a file in a directory moved follows it
-- by the directory's spec, or another spec of it (op.src_also: its Ref,
-- or its name), and holds no ID that it cannot know after a move into
-- another backend.
function M._rename_files(ops)
  for _, op in ipairs(ops or {}) do
    if op.kind == 'move' and op.status == 'done' and op.src and op.dst then
      local froms = { op.src }
      for _, a in ipairs(op.src_also or {}) do
        table.insert(froms, a)
      end
      local other = op.src_key ~= op.dst_key
      for b, sp in pairs(files) do
        local fid, src_id = file_ids[b], op.src_id ~= '' and op.src_id or nil
        local rel
        if fid and src_id then
          rel = fid.id == src_id and (not fid.key or not op.src_key or fid.key == op.src_key) and ''
        else
          rel = sp == op.src and ''
        end
        if not rel then
          for _, from in ipairs(froms) do
            if util.startswith(sp, from .. '/') then
              rel = sp:sub(#from + 1)
              break
            end
          end
        end
        if rel and fid then
          if rel == '' and op.dst_id and op.dst_id ~= '' then
            file_ids[b] = { id = op.dst_id, key = op.dst_key, name = base_of(op.dst), selected = fid.selected }
          elseif other then
            if fid.selected then unreadable_selection[b] = true end
            file_ids[b] = nil
          elseif rel == '' then
            fid.name = base_of(op.dst)
          end
        end
        if rel and host.buf_valid(b) then
          if other or rel == '' then
            clear_badge(b)
          elseif badges[b] and op.dst_key and util.startswith(op.dst, op.dst_key) then
            local path = op.dst:sub(#op.dst_key + 1) .. rel
            badges[b].parent = path:match('^(.*)/[^/]*$') or ''
          end
          local old = host.buf_name(b)
          local name
          if op.dst_local then
            detach(b)
            name = host.fn.fnamemodify(op.dst_local .. rel, ':~:.')
          else
            files[b] = op.dst .. rel
            name = bufname({ spec = files[b], dir = false, n = 1 })
          end
          renaming[b] = true
          host.buf_call(b, function ()
            pcall(host.cmd, 'silent keepalt file ' .. host.fn.fnameescape(name))
          end)
          renaming[b] = nil
          for _, o in ipairs(host.list_bufs()) do
            if o ~= b and host.buf_name(o) == old and not host.buf_loaded(o) then
              host.wipe_buf(o)
            end
          end
          if op.dst_local and not host.bo[b].modified then
            host.buf_call(b, function () host.cmd('silent! keepalt keepjumps edit!') end)
          end
        end
      end
    end
  end
end

-- A local file moved by a save to a backend with no local path: its
-- buffer becomes the buffer of the file there (one with changes is told).
-- The paths are compared with their links resolved (/tmp on macOS is
-- /private/tmp).
function M._local_to_backend(ops)
  for _, op in ipairs(ops or {}) do
    if op.kind == 'move' and op.status == 'done' and op.src_local and not op.dst_local and op.dst then
      local from = real_path(op.src_local)
      for _, b in ipairs(host.list_bufs()) do
        local name = host.buf_name(b)
        if host.bo[b].buftype == '' and name ~= '' then
          local real = real_path(host.fn.fnamemodify(name, ':p'))
          name = host.normalize(name)
          local rel = real == from and '' or (util.startswith(real, from .. '/') and real:sub(#from + 1))
          if rel and host.bo[b].modified then
            notify(
              ('%s moved to %s with changes: :saveas! %s%s saves them there'):format(
                op.src_local .. rel, op.dst .. rel, M._scheme, op.dst .. rel
              ), host.levels.WARN
            )
          elseif rel then
            local spec = op.dst .. rel
            renaming[b] = true
            host.buf_call(b, function ()
              pcall(
                host.cmd, 'silent keepalt file ' .. host.fn.fnameescape(bufname({ spec = spec, dir = false, n = 1 }))
              )
            end)
            renaming[b] = nil
            for _, o in ipairs(host.list_bufs()) do
              if o ~= b and host.normalize(host.buf_name(o)) == name and not host.buf_loaded(o) then
                host.wipe_buf(o)
              end
            end
            host.buf_call(b, function () open_file(spec, { buf = b }) end)
          end
        end
      end
    end
  end
end

function M.open_file(spec, opts)
  return quietly(open_file, spec, opts)
end

-- The result of M[name](...) and its error, as a list for Vim script
-- (autoload/goda_filer.vim): {buf or v:null, error or ''}.
function M._both(name, ...)
  local b, err = M[name](...)
  return { b == nil and host.NIL or b, err or '' }
end

-- Read the buffer buf named goda-filer://{spec} (BufReadCmd of
-- plugin/goda_filer.vim, and a session restored): the directory or the
-- file spec names. false when buf has another name.
function M._read(buf)
  local spec = M._spec_of_name(host.buf_name(buf))
  local pending = pending_selection[buf]
  if pending and pending.attempted then return true end
  if pending and spec and not files[buf] then
    local expected = pending.expected
    pending.attempted = true
    if pending.name and host.buf_name(buf) ~= pending.name then return true end
    pending.opened = open_file(pending.spec, { buf = buf, cmdarg = host.v.cmdarg }, expected)
    if not pending.opened then
      files[buf] = pending.spec
      file_ids[buf] = { id = expected.id, key = expected.key, selected = true }
      unreadable_selection[buf] = true
      host.bo[buf].buftype = 'acwrite'
      attach(buf)
    end
    return true
  end
  if not spec then
    return false
  end
  local r, err = M.resolve(spec)
  if not r then
    notify(err, host.levels.ERROR)
    return true
  end
  local origin = M._selected_origin(buf, r.spec)
  if origin then
    if origin.id and origin.key and not r.dir and not r.local_path then
      open_file(r.spec, { buf = buf, cmdarg = host.v.cmdarg }, { id = origin.id, key = origin.key })
    else
      notify('open the selected destination from its filer line', host.levels.ERROR)
    end
    return true
  end
  local path = not r.dir and r.local_path
  if path then
    -- A file with a local path is that file, as :edit of the path opens it.
    host.schedule(function ()
      for _, win in ipairs(host.fn.win_findbuf(buf)) do
        host.win_call(win, function ()
          host.cmd('keepalt edit ' .. host.fn.fnameescape(host.fn.fnamemodify(path, ':~:.')))
        end)
      end
      if host.buf_valid(buf) and #host.fn.win_findbuf(buf) == 0 then
        host.wipe_buf(buf)
      end
    end)
  elseif r.dir then
    local name = host.buf_name(buf)
    local renamed = r.spec ~= spec or r.nest or not util.startswith(name, M._scheme)
      and bufname({ spec = r.spec, dir = true, n = 1 }) ~= name
    if renamed and buf == host.current_buf() then
      -- A spec written another way (local:~/src, a / at the end), a name
      -- of the old form (goda-filer://{spec}, whose spec may make no
      -- URI), or an entry that holds a root (the buffer of that root): the
      -- buffer of the spec as written once, shown again if there is one.
      open_dir(r.spec, { replace = buf })
    else
      local new = not util.startswith(name, M._scheme) and bufname({ spec = r.spec, dir = true, n = 1 })
      if new and new ~= name and not buf_named(new) and set_name(buf, new, true) then
        -- An old name, in a window that is not the current one (a session
        -- restored): named the new way before it is read. (:file left a
        -- buffer of the old name, unread.)
        local old = buf_named(name)
        if old and old ~= buf and not host.buf_loaded(old) then
          pcall(host.wipe_buf, old)
        end
      end
      open_dir(r.spec, { buf = buf })
    end
  else
    -- With the ++opt of :edit (++enc, ++ff).
    open_file(spec, { buf = buf, cmdarg = host.v.cmdarg })
  end
  return true
end

-- :read goda-filer://{spec} (FileReadCmd): the text of the file spec below
-- the line '[, as :read puts it.
function M._file_read(name, cmdarg)
  local spec = M._spec_of_name(name)
  local r, err = M.resolve(spec or '')
  if not r then
    return notify(err, host.levels.ERROR)
  end
  if r.dir then
    return notify(r.spec .. ' is a directory', host.levels.ERROR)
  end
  local ok, file = pcall(req_wait, 'read', r.spec)
  if not ok then
    return notify(errmsg(file), host.levels.ERROR)
  end
  read_bytes(host.base64_decode(file.data or ''), host.fn.line("'["), false, cmdarg)
end

-- A session restored (:mksession): a buffer of the filer that a
-- window shows is named but empty, as the session makes it with :file and
-- no read. Read them. state: what the session kept of the filer
-- (M._session_state), given back: the entries the roots were entered by,
-- and the cursor and the view of each window, once its buffer is read.
function M._restore(state)
  state = type(state) == 'table' and state or {}
  if type(state.vias) == 'table' then
    M._vias(state.vias)
  end
  for win in pairs(session_views) do
    if not host.win_valid(win) then
      session_views[win] = nil
    end
  end
  local cur = host.fn.tabpagenr()
  for _, v in ipairs(type(state.views) == 'table' and state.views or {}) do
    if type(v) == 'table' and type(v.name) == 'string' and type(v.view) == 'table' then
      -- The window: the nth of the windows of its tab page that show the
      -- buffer of its name (a session skips some windows, help or terminal
      -- ones, and so numbers the others anew). Tab 0: the session kept the
      -- current tab only, restored into the current one.
      local tab = (tonumber(v.tab) or 0) > 0 and v.tab or cur
      local info = host.fn.gettabinfo(tab)[1]
      local nth, win = tonumber(v.nth) or 1, nil
      for _, w in ipairs(info and info.windows or {}) do
        if host.fn.win_gettype(w) ~= 'popup' and host.buf_name(host.win_buf(w)) == v.name then
          nth = nth - 1
          if nth == 0 then
            win = w
            break
          end
        end
      end
      if win then
        session_views[win] = { buf = host.win_buf(win), view = v.view, entry = v.entry }
      end
    end
  end
  for win, p in pairs(session_views) do
    -- (A buffer read already: its view now.)
    if bufs[p.buf] and bufs[p.buf].opened then
      session_view_back(win, p.buf)
    end
  end
  for _, win in ipairs(host.list_wins()) do
    local buf = host.win_buf(win)
    if not is_filer(buf) and not files[buf] and M._spec_of_name(host.buf_name(buf)) then
      restoring = true
      local ok, e = pcall(host.win_call, win, function () M._read(buf) end)
      restoring = false
      if not ok then
        -- (Its view is not given to a read of later.)
        for w, p in pairs(session_views) do
          if p.buf == buf then
            session_views[w] = nil
          end
        end
        error(e, 0)
      end
    end
  end
end

-- A session written (:mksession): what it keeps of the filer, for the end
-- of the session file (plugin/goda_filer.vim), which a session restored
-- gives to M._restore. A buffer of a session is made by its name with
-- :file and no cursor: vias, the entries the roots of the buffers were
-- entered by (via), by the names of those buffers (the name, the root's
-- spec, says nothing of the entry); views, the cursor and the view
-- (winsaveview()) and the entry under the cursor of each window of a
-- filer buffer that the session keeps (with "blank" in 'sessionoptions'),
-- of the tabs it keeps (all with "tabpages", the current one otherwise:
-- tab 0), each by its place among the windows of its tab that show its
-- buffer. A buffer or a window of a session restored that is
-- not read yet keeps them too. Nil: nothing to keep.
function M._session_state()
  local vias, n = {}, 0
  for b, st in pairs(bufs) do
    if st.via and host.buf_valid(b) then
      vias[host.buf_name(b)] = st.via
      n = n + 1
    end
  end
  for b, via in pairs(session_vias) do
    if host.buf_valid(b) then
      local name = host.buf_name(b)
      if not vias[name] then
        vias[name] = via
        n = n + 1
      end
    end
  end
  local views = {}
  local ssop = ',' .. host.o.sessionoptions .. ','
  -- A session keeps a window of a filer buffer (a buffer with no file,
  -- 'buftype' acwrite) only with "blank" in 'sessionoptions'.
  local blank = ssop:find(',blank,', 1, true) ~= nil
  local tabs = ssop:find(',tabpages,', 1, true) ~= nil
  local cur = host.fn.tabpagenr()
  local wins = blank and host.fn.getwininfo() or {}
  table.sort(wins, function (a, b)
    return a.tabnr < b.tabnr or (a.tabnr == b.tabnr and a.winnr < b.winnr)
  end)
  -- The paths of the entries of a buffer by line (one request a buffer;
  -- none once the Go side has stopped, as a session written may be the
  -- last thing before the editor quits).
  local paths = {}
  local function path_at(b, lnum)
    if seen_gone() then
      return nil
    end
    if not paths[b] then
      paths[b] = {}
      for _, e in ipairs((M.entries(b))) do
        if e.lnum and type(e.path) == 'string' then
          paths[b][e.lnum] = e.path
        end
      end
    end
    local p = paths[b][lnum]
    -- (A name that is not UTF-8 is not kept: json_encode() refuses it.)
    return p and pcall(host.fn.json_encode, p) and p or nil
  end
  local seen = {}
  for _, w in ipairs(wins) do
    local b, win = w.bufnr, w.winid
    local st = bufs[b]
    if (tabs or w.tabnr == cur) and st and is_filer(b) and host.fn.win_gettype(win) ~= 'popup' then
      local name = host.buf_name(b)
      local k = w.tabnr .. '\n' .. name
      seen[k] = (seen[k] or 0) + 1
      local p = session_views[win] and session_views[win].buf == b and session_views[win]
      local view, entry
      if p then
        view, entry = p.view, p.entry
      elseif st.opened then
        view = host.win_call(win, function () return host.fn.winsaveview() end)
        entry = path_at(b, view.lnum)
      end
      if view then
        table.insert(views, { tab = tabs and w.tabnr or 0, nth = seen[k], name = name, view = view, entry = entry })
      end
    end
  end
  if n == 0 and #views == 0 then
    return nil
  end
  local out = {}
  if n > 0 then
    out.vias = vias
  end
  if #views > 0 then
    out.views = views
  end
  return out
end

-- A session restored that had entries (M._session_state): each made the host
-- of the root of the buffer of its name again, as entering the entry
-- would (the Go side checks that it still holds that root:
-- Session.Adopt). A buffer read already (a window of the session) is
-- adopted now, one being read once it is read, and one not read yet
-- (hidden) when it is read (load).
function M._vias(vias)
  for b in pairs(session_vias) do
    if not host.buf_valid(b) then
      session_vias[b] = nil
    end
  end
  for name, via in pairs(type(vias) == 'table' and vias or {}) do
    local b = type(name) == 'string' and type(via) == 'string' and buf_named(name)
    if b then
      session_vias[b] = via
    end
  end
  for b, st in pairs(bufs) do
    local via = host.buf_valid(b) and take_session_via(b)
    if via and not st.via then
      st.via = via
      if st.opened then
        pcall(req, 'adopt', b, via)
      else
        st.adopt = true
      end
    end
  end
end

-- The marks of entries that a late marker (git, say) of the Go side gave
-- after their listing: put them on the lines of those entries.
-- An entry made the host of the root that buf shows (the adopt sent when
-- it was entered): the root's parent is that entry's now.
function M._adopted(buf, root)
  local st = bufs[buf]
  if st and st.root and type(root) == 'table' and root.spec == st.root.spec then
    st.root.parent, st.root.parent_name, st.root.parent_id = root.parent, root.parent_name, root.parent_id
  end
end

function M._marks(updates)
  local by = {}
  for _, u in ipairs(updates or {}) do
    by[u.id] = u.mark
  end
  for buf, st in pairs(bufs) do
    local changed = false
    for id, mark in pairs(by) do
      local meta = st.meta[id]
      if meta and not util.deep_equal(meta.mark, mark) then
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

-- The line lnum of a labeled filer buffer buf (the current buffer and its
-- cursor line by default): the buffer, the index of the line, the parse
-- of it and the state, or nil and an error.
local function label_line(buf, lnum)
  buf = bufnr(buf)
  if not live(buf) then
    return nil, 'not a filer buffer'
  end
  local st = bufs[buf]
  if not (st.root and st.root.labeled) then
    return nil, 'the lines of this buffer are names, not labels'
  end
  lnum = lnum or cursor_line(buf)
  local line = host.get_lines(buf, lnum, lnum)[1]
  local p = view.parse(line)
  if not (line and p.id and st.meta[p.id]) then
    return nil, 'no entry on this line'
  end
  if st.meta[p.id].labeled == false then
    -- Nested from a backend whose lines are names.
    return nil, 'the line is a name, not a label'
  end
  return buf, lnum, p, st, line
end

-- The whole label of the entry of line lnum of the filer buffer buf: the
-- text as the line says it (its first line) after the label set
-- (set_label) or read. nil and an error when the line is not an entry of
-- a labeled buffer.
function M.label(buf, lnum)
  local b, _, p, st, line = label_line(buf, lnum)
  if not b then
    return nil, _
  end
  local whole = st.labels and st.labels[p.id] or st.meta[p.id].label or ''
  local rest = whole:match('^[^\n]*(\n.*)$') or ''
  return line:sub(p.col + 1):gsub('%s+$', '') .. rest
end

-- Set the whole label of the entry of line lnum of the filer buffer buf to
-- text, to be saved with the buffer (:write, the confirmation as for any
-- edit): its line shows the first line (an undoable change of the
-- buffer), and the lines after it are kept apart. true, or nil and an
-- error. The backend checks it as it checks the lines.
function M.set_label(buf, lnum, text)
  local b, i, p, st, line = label_line(buf, lnum)
  if not b then
    return nil, i
  end
  local new = line:sub(1, p.col) .. text:match('^[^\n]*')
  if new ~= line then
    host.set_lines(b, i, i, { new })
  end
  st.labels = st.labels or {}
  local read = st.meta[p.id].label or ''
  if read == text or (not text:find('\n') and not read:find('\n')) then
    -- All on the line: the line says it (and an undo takes it back).
    st.labels[p.id] = nil
  else
    st.labels[p.id] = text
  end
  update_modified(b)
  recolor()
  return true
end

-- The actions that run in a buffer being read (on the lines that came).
local while_read = { open = true, toggle_or_open = true, parent = true, system_open = true }

-- Run the action name ("open", "parent", "toggle", ...: the
-- <Plug>(goda-filer-...) maps of plugin/goda_filer.vim) in the filer buffer
-- buf (the current buffer by default; another runs in a window that shows
-- it). An error for a name that is not an action.
function M.run(name, buf)
  local f = actions[name]
  if not f then
    error(('goda-filer: no action %q (%s)'):format(tostring(name), table.concat(M._action_names, ', ')), 2)
  end
  buf = bufnr(buf)
  if not is_filer(buf) then
    return
  end
  if host_gone() then
    return warn((restarted:gsub('^goda%-filer: ', '')))
  end
  if saving then
    return warn('a save is being done: wait for it, or cancel it (require("goda_filer").cancel())')
  end
  -- Being read: the lines that came are entries, but what is shown does
  -- not change until it is read (a directory opened or closed, the dot
  -- files, a reading again).
  if loading[buf] and not (while_read[name] and bufs[buf].root) then
    return warn('the directory is being read: wait for it')
  end
  if buf == host.current_buf() then
    return f()
  end
  local win = host.fn.bufwinid(buf)
  if win == -1 then
    return host.buf_call(buf, f)
  end
  host.win_call(win, f)
end

-- The problems of buf as the last check found them, for a test (the
-- language server shows them).
function M._problems(buf)
  return util.deepcopy(problems[buf] or {})
end

-- What saving does to each line of buf, for a test: line -> state.
function M._states(buf)
  recolor()
  local st, out = bufs[buf], {}
  for i, l in ipairs(lines_of(buf)) do
    out[i] = st.states and st.states[l] or (view.parse(l).id and '' or 'new')
  end
  return out
end

return M
