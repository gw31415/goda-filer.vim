-- Lines put into a filer buffer (p, P, :put and the like) take the indent
-- of the place they land in. A line's indent says which directory it is
-- in, but lines yanked from another depth, or from another buffer, keep
-- the indent they had there.
--
-- Where they land: put after a line (p), they go beside it, or into it as
-- its first lines when it is an open directory. Put above a line (P), they
-- go beside that line. So at the end of an open directory, p on its last
-- line puts them in it, and P on the line after it puts them beside the
-- directory. Which one it was is told by the cursor line before the put.
--
-- Inside what was put, the lines keep their structure: a line deeper than
-- the line before goes one level under it (when that line is a directory),
-- one as deep as an earlier line goes beside it, whatever the spaces and
-- tabs.
local view = require('goda_filer.view')
local util = require('goda_filer.util')

local M = {}

-- The block of lines put into old to make new: its first index and its
-- length, or nil when new is not old with lines put in. hint, the first
-- line of the change ('[), picks the place when more than one fits.
function M.inserted(old, new, hint)
  local k = #new - #old
  if k <= 0 then
    return nil
  end
  local function fits(s)
    if not s or s < 1 or s > #old + 1 then
      return false
    end
    for i = 1, s - 1 do
      if old[i] ~= new[i] then
        return false
      end
    end
    for i = s, #old do
      if old[i] ~= new[i + k] then
        return false
      end
    end
    return true
  end
  if fits(hint) then
    return hint, k
  end
  local a = 0
  while a < #old and old[a + 1] == new[a + 1] do
    a = a + 1
  end
  if fits(a + 1) then
    return a + 1, k
  end
  return nil
end

local function blank(l)
  return l == nil or util.trim(l) == ''
end

-- The lines new[s .. s+k-1], put into old at s, with the indent of where
-- they land, or nil when they have it already. cursor: the cursor line in
-- old before the put (nil when not known). isdir(p): is the parsed line p
-- a directory.
function M.reindent(old, new, s, k, cursor, isdir)
  local ai, bi = s - 1, s
  while ai >= 1 and blank(old[ai]) do
    ai = ai - 1
  end
  while bi <= #old and blank(old[bi]) do
    bi = bi + 1
  end
  local a = ai >= 1 and view.parse(old[ai]) or nil
  local b = bi <= #old and view.parse(old[bi]) or nil
  local target
  if b and (not a or (cursor and cursor >= s and cursor <= bi)) then
    -- Above b (P): beside it.
    target = b.indent
  elseif a then
    -- After a (p): in it when it is an open directory, else beside it.
    target = (isdir(a) and b and b.indent > a.indent) and a.indent + 2 or a.indent
  else
    target = 0
  end
  local out, changed = {}, false
  local stack = {}
  for i = s, s + k - 1 do
    local l = new[i]
    if blank(l) then
      table.insert(out, l)
    else
      local p = view.parse(l)
      while #stack > 0 and stack[#stack].indent >= p.indent do
        table.remove(stack)
      end
      -- Nothing goes under a file: beside it instead.
      while #stack > 0 and not stack[#stack].dir do
        table.remove(stack)
      end
      local text = string.rep(' ', target + 2 * #stack) .. l:gsub('^[ \t]*', '')
      table.insert(stack, { indent = p.indent, dir = isdir(p) })
      changed = changed or text ~= l
      table.insert(out, text)
    end
  end
  return changed and out or nil
end

return M
