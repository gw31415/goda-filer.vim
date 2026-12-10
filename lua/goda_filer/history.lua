-- Keep the undo history of a filer buffer when its view changes.
--
-- Opening or closing a directory changes the lines of a buffer without
-- being an edit, and Vim cannot change lines inside its undo history. So
-- the history is built again: every state on the current branch (from the
-- oldest to the newest redo) is read with :undo N, the change of the view
-- is made to each one, and they are put back as undo steps, each the
-- difference from the one before. The branches off the current one, the
-- undo numbers and the times are lost. An undo or redo puts the cursor on
-- the first line that the step changed. What a closed view hides of a
-- state is kept in a hold (init.lua opens it again).
local unpack = unpack or table.unpack ---@diagnostic disable-line: deprecated
local host = require('goda_filer.host')
local util = require('goda_filer.util')

local M = {}

-- The most states kept on each side of the current one.
local LIMIT = 500

local function seqs(list)
  return util.tbl_map(function (e) return e.seq end, list)
end

-- The undo numbers of the steps up to cur (the current state) and after it,
-- on its branch of the undo tree entries list, or nil when not found. The
-- entries of e.alt are the other branches from where e starts.
local function walk(list, prefix, cur)
  for k, e in ipairs(list) do
    if e.seq == cur then
      return util.list_extend(util.list_slice(prefix), seqs(util.list_slice(list, 1, k))),
        seqs(util.list_slice(list, k + 1))
    end
    if e.alt then
      local before = util.list_extend(util.list_slice(prefix), seqs(util.list_slice(list, 1, k - 1)))
      local path, redo = walk(e.alt, before, cur)
      if path then
        return path, redo
      end
    end
  end
end

local function lines_of(buf)
  return host.get_lines(buf, 1)
end

-- The states of buf on its undo branch: texts indexed from 0 (the oldest
-- one), the index of the current one and the undo numbers of the states.
-- nil when they cannot be read. Run in buf.
local function states(buf)
  local now = lines_of(buf)
  local t = host.fn.undotree()
  local path, redo
  if t.seq_cur == 0 then
    path, redo = {}, seqs(t.entries)
  else
    path, redo = walk(t.entries, {}, t.seq_cur)
  end
  if not path then
    return nil
  end
  local root = 0
  if #path > LIMIT then
    root = path[#path - LIMIT]
    path = util.list_slice(path, #path - LIMIT + 1)
  end
  redo = util.list_slice(redo, 1, LIMIT)
  local all = util.list_extend(util.list_slice(path), redo)
  local out, nums = {}, { [0] = root }
  for i, seq in ipairs(all) do
    nums[i] = seq
  end
  host.cmd('silent undo ' .. root)
  out[0] = lines_of(buf)
  for i, seq in ipairs(all) do
    host.cmd('silent undo ' .. seq)
    out[i] = lines_of(buf)
  end
  host.cmd('silent undo ' .. t.seq_cur)
  if not util.deep_equal(out[#path], now) or not util.deep_equal(lines_of(buf), now) then
    host.set_lines(buf, 1, nil, now)
    return nil
  end
  return out, #path, nums
end

-- Make a into b in buf by their differences, the cursor first on the
-- first line that changes. When they are the same, line (if given) is put
-- again as it is, for an undo step that changes only the hold. Returns
-- false when no step was made. Run in buf.
local function step(buf, a, b, line)
  local sa = table.concat(a, '\n') .. '\n'
  local sb = table.concat(b, '\n') .. '\n'
  local hunks = host.diff_indices(sa, sb)
  if #hunks == 0 then
    if not line or #a == 0 then
      return false
    end
    line = math.max(1, math.min(line, #a))
    host.set_cursor(0, line, 0)
    host.set_lines(buf, line, line, { a[line] })
    return true
  end
  local h = hunks[1]
  local first = h[2] == 0 and h[1] + 1 or h[1]
  first = math.max(1, math.min(first, #a))
  host.set_cursor(0, first, 0)
  for k = #hunks, 1, -1 do
    local sa1, ca, sb1, cb = unpack(hunks[k])
    local repl = util.list_slice(b, sb1, sb1 + cb - 1)
    if ca == 0 then
      host.set_lines(buf, sa1 + 1, sa1, repl)
    else
      host.set_lines(buf, sa1, sa1 - 1 + ca, repl)
    end
  end
  return true
end

-- Change the lines of buf without an undo step, and do the same change to
-- every state of its undo history. change(lines, hold) gives the new lines
-- and the new hold of a state: a hold is what the plugin keeps with a state
-- (holds: undo number -> hold), as the lines of a closed directory that
-- an undone edit changed; hold.line is the line where a step that changes
-- only the hold is made. change must keep a text it cannot change as it
-- is. Returns the new holds, by the new undo numbers.
function M.rebuild(buf, change, holds)
  holds = holds or {}
  local modifiable = host.bo[buf].modifiable
  local ul = host.bo[buf].undolevels
  host.bo[buf].modifiable = true
  local out = {}
  host.buf_call(buf, function ()
    local view = host.fn.winsaveview()
    -- A buffer that sets no 'undolevels' of its own has -123456: the global.
    local levels = ul == -123456 and host.go.undolevels or ul
    local old, cur, nums
    if levels >= 0 then
      old, cur, nums = states(buf)
    end
    if not old then
      old, cur = { [0] = lines_of(buf) }, 0
      nums = { [0] = host.fn.undotree().seq_cur }
    end
    local new, hold = {}, {}
    for i = 0, #old do
      new[i], hold[i] = change(old[i], holds[nums[i]])
    end
    host.bo[buf].undolevels = -1
    host.set_lines(buf, 1, nil, new[0])
    host.bo[buf].undolevels = ul
    local seq = { [0] = 0 }
    out[seq[0]] = hold[0]
    for i = 1, #new do
      local line
      if not util.deep_equal(hold[i], hold[i - 1]) then
        line = (hold[i] or hold[i - 1]).line or 1
      end
      if step(buf, new[i - 1], new[i], line) then
        host.bo[buf].undolevels = ul -- one undo step each
        seq[i] = host.fn.undotree().seq_last
      else
        seq[i] = seq[i - 1]
      end
      out[seq[i]] = hold[i] or out[seq[i]]
    end
    if #new > cur then
      host.cmd('silent undo ' .. seq[cur])
    end
    host.fn.winrestview(view)
  end)
  host.bo[buf].modifiable = modifiable
  return out
end

-- The undo history of buf written aside (:wundo), for changes that drop
-- it and are taken back (restore puts it back on the same text). nil when
-- it has none.
function M.save(buf)
  return host.buf_call(buf, function ()
    if host.fn.undotree().seq_last == 0 then
      return nil
    end
    local path = host.fn.tempname()
    if not pcall(host.cmd, 'silent wundo! ' .. host.fn.fnameescape(path)) then
      return nil
    end
    return path
  end)
end

-- Put back the history saved (M.save) of buf, whose text is again what it
-- was then; nothing when it is not.
function M.restore(buf, saved)
  if not saved then
    return
  end
  if host.buf_valid(buf) and host.buf_loaded(buf) then
    host.buf_call(buf, function ()
      pcall(host.cmd, 'silent rundo ' .. host.fn.fnameescape(saved))
    end)
  end
  M.forget(saved)
end

-- Drop a history saved (M.save) not put back.
function M.forget(saved)
  if saved then
    host.fn.delete(saved)
  end
end

return M
