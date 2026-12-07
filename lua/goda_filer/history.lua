-- The undo history of a filer buffer.
--
-- Every undo state of a buffer has a base: the entries as the disk has
-- them now, shown with the directories that were open in that state, less
-- the entries found since that the state did not show (a save of the filer
-- made none of them, so :write must not delete them). The
-- text of the state against its base is what :write applies, so an undo of
-- what was saved, then :write, puts it back as it was.
--
-- A snapshot is kept for each change that is not an edit (a directory
-- opened or closed, a render after a save, a refresh), under the seq of the
-- undo tree it made: {exp (id -> true), hidden, gen, lines (of the base)}.
-- The base of a state is the snapshot nearest to it on its path from the
-- root of the undo tree. gen counts the renders of the disk: a snapshot
-- of an older gen is rendered again before it is used.
local M = {}

-- The seqs on the path from the root of the undo tree to target, or nil.
-- The alt branches of an entry start from the state before it.
local function path(entries, target, prefix)
  local cur = vim.list_extend({}, prefix)
  for _, e in ipairs(entries) do
    if e.alt then
      local r = path(e.alt, target, cur)
      if r then
        return r
      end
    end
    table.insert(cur, e.seq)
    if e.seq == target then
      return cur
    end
  end
  return nil
end

local function oldest(entries)
  local m = math.huge
  for _, e in ipairs(entries) do
    m = math.min(m, e.seq)
    if e.alt then
      m = math.min(m, oldest(e.alt))
    end
  end
  return m
end

function M.seq(buf)
  return vim.fn.undotree(buf).seq_cur
end

-- The seq of the snapshot that is the base of the undo state of buf.
function M.nearest(buf, snaps)
  local t = vim.fn.undotree(buf)
  local on = { [0] = true }
  for _, s in ipairs(t.seq_cur == 0 and {} or path(t.entries, t.seq_cur, {}) or {}) do
    on[s] = true
  end
  -- What is older than the tree (beyond 'undolevels') is on every path.
  local old = oldest(t.entries)
  local best, last
  for seq in pairs(snaps) do
    if (on[seq] or (seq < old and seq <= t.seq_cur)) and (not best or seq > best) then
      best = seq
    end
    if not last or seq > last then
      last = seq
    end
  end
  return best or last
end

-- Run f in buf as one undo step: joined to the last step when join (and
-- Vim allows it: not after an undo), a new step otherwise.
function M.step(buf, join, f)
  vim.api.nvim_buf_call(buf, function()
    local modifiable = vim.bo.modifiable
    vim.bo.modifiable = true
    local joined = join and pcall(vim.cmd, 'undojoin')
    if not joined then
      -- Setting 'undolevels' closes the step before.
      vim.bo.undolevels = vim.bo.undolevels
    end
    f()
    vim.bo.undolevels = vim.bo.undolevels
    vim.bo.modifiable = modifiable
  end)
end

-- {hidden, expanded} for the Go side.
function M.state(snap)
  local ids = {}
  for id in pairs(snap.exp) do
    table.insert(ids, id)
  end
  table.sort(ids)
  return { hidden = snap.hidden, expanded = ids }
end

-- The IDs on lines.
function M.ids(lines, parse)
  local out = {}
  for _, l in ipairs(lines) do
    local id = parse(l).id
    if id then
      table.insert(out, id)
    end
  end
  return out
end

return M
