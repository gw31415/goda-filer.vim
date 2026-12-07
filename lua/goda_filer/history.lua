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
local M = {}

-- The most states kept on each side of the current one.
local LIMIT = 500

local diff = (vim.text and vim.text.diff) or vim.diff

local function seqs(list)
  return vim.tbl_map(function(e) return e.seq end, list)
end

-- The undo numbers of the steps up to cur (the current state) and after it,
-- on its branch of the undo tree entries list, or nil when not found. The
-- entries of e.alt are the other branches from where e starts.
local function walk(list, prefix, cur)
  for k, e in ipairs(list) do
    if e.seq == cur then
      return vim.list_extend(vim.list_slice(prefix), seqs(vim.list_slice(list, 1, k))),
        seqs(vim.list_slice(list, k + 1))
    end
    if e.alt then
      local before = vim.list_extend(vim.list_slice(prefix), seqs(vim.list_slice(list, 1, k - 1)))
      local path, redo = walk(e.alt, before, cur)
      if path then
        return path, redo
      end
    end
  end
end

local function lines_of(buf)
  return vim.api.nvim_buf_get_lines(buf, 0, -1, false)
end

-- The states of buf on its undo branch: texts indexed from 0 (the oldest
-- one), the index of the current one and the undo numbers of the states.
-- nil when they cannot be read. Run in buf.
local function states(buf)
  local now = lines_of(buf)
  local t = vim.fn.undotree()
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
    path = vim.list_slice(path, #path - LIMIT + 1)
  end
  redo = vim.list_slice(redo, 1, LIMIT)
  local all = vim.list_extend(vim.list_slice(path), redo)
  local out, nums = {}, { [0] = root }
  for i, seq in ipairs(all) do
    nums[i] = seq
  end
  vim.cmd('silent undo ' .. root)
  out[0] = lines_of(buf)
  for i, seq in ipairs(all) do
    vim.cmd('silent undo ' .. seq)
    out[i] = lines_of(buf)
  end
  vim.cmd('silent undo ' .. t.seq_cur)
  if not vim.deep_equal(out[#path], now) or not vim.deep_equal(lines_of(buf), now) then
    vim.api.nvim_buf_set_lines(buf, 0, -1, false, now)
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
  local hunks = diff(sa, sb, { result_type = 'indices' })
  if #hunks == 0 then
    if not line or #a == 0 then
      return false
    end
    line = math.max(1, math.min(line, #a))
    vim.api.nvim_win_set_cursor(0, { line, 0 })
    vim.api.nvim_buf_set_lines(buf, line - 1, line, false, { a[line] })
    return true
  end
  local h = hunks[1]
  local first = h[2] == 0 and h[1] + 1 or h[1]
  first = math.max(1, math.min(first, #a))
  vim.api.nvim_win_set_cursor(0, { first, 0 })
  for k = #hunks, 1, -1 do
    local sa1, ca, sb1, cb = unpack(hunks[k])
    local repl = vim.list_slice(b, sb1, sb1 + cb - 1)
    if ca == 0 then
      vim.api.nvim_buf_set_lines(buf, sa1, sa1, false, repl)
    else
      vim.api.nvim_buf_set_lines(buf, sa1 - 1, sa1 - 1 + ca, false, repl)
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
  local modifiable = vim.bo[buf].modifiable
  local ul = vim.bo[buf].undolevels
  vim.bo[buf].modifiable = true
  local out = {}
  vim.api.nvim_buf_call(buf, function()
    local view = vim.fn.winsaveview()
    -- A buffer that sets no 'undolevels' of its own has -123456: the global.
    local levels = ul == -123456 and vim.go.undolevels or ul
    local old, cur, nums
    if levels >= 0 then
      old, cur, nums = states(buf)
    end
    if not old then
      old, cur = { [0] = lines_of(buf) }, 0
      nums = { [0] = vim.fn.undotree().seq_cur }
    end
    local new, hold = {}, {}
    for i = 0, #old do
      new[i], hold[i] = change(old[i], holds[nums[i]])
    end
    vim.bo[buf].undolevels = -1
    vim.api.nvim_buf_set_lines(buf, 0, -1, false, new[0])
    vim.bo[buf].undolevels = ul
    local seq = { [0] = 0 }
    out[seq[0]] = hold[0]
    for i = 1, #new do
      local line
      if not vim.deep_equal(hold[i], hold[i - 1]) then
        line = (hold[i] or hold[i - 1]).line or 1
      end
      if step(buf, new[i - 1], new[i], line) then
        vim.bo[buf].undolevels = ul -- one undo step each
        seq[i] = vim.fn.undotree().seq_last
      else
        seq[i] = seq[i - 1]
      end
      out[seq[i]] = hold[i] or out[seq[i]]
    end
    if #new > cur then
      vim.cmd('silent undo ' .. seq[cur])
    end
    vim.fn.winrestview(view)
  end)
  vim.bo[buf].modifiable = modifiable
  return out
end

return M
