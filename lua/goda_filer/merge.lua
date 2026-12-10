-- Put what a listing read into the text of a filer buffer that may have
-- been edited meanwhile (a part of a listing in the background, the whole
-- of it, a reading again behind the buffer), keeping the edits: a line
-- deleted, renamed or moved stays so, a new line stays where it was typed,
-- and no ID comes on two lines. Pure: a text (lines) in, a text out; the
-- same change is made to the base and to every state of the undo history
-- (init.lua).
--
-- The change (ch) is read against the old base (index()):
--   under    the ID of the directory the lines are in (nil: the root)
--   depth    the depth of its lines (those of the directory itself)
--   add      the lines of the Go side, in the order they are shown (a
--            directory open is followed by what is in it)
--   new      id -> true: those of add to put in (not in the old base)
--   gone     id -> true: entries to take out (with what is in them)
--   texts    id -> the text an entry has now (its label changed)
--   btext    id -> its text in the old base; bparent id -> the ID of the
--            line it is under there (0 for none)
--   meta     id -> line of the Go side (the order of the lines: its name)
--   ordered  the backend's order (Info.Ordered), not the filer's
--   part     a part of a listing (ordered: put after the others)
-- A line is the base's as long as its text and the line it is under are
-- those of the base; only such a line is taken out or rewritten.
local view = require('goda_filer.view')
local util = require('goda_filer.util')

local M = {}

-- Where a line goes among others: {dir, sort, name}, as backend.Sort
-- orders them (sort: the name in lower case).
local function key_of(m)
  local name = m.name or ''
  return { dir = (m.type == 'dir' or m.linkdir) and true or false, sort = m.sort or name:lower(), name = name }
end

local function before(a, b)
  if a.dir ~= b.dir then
    return a.dir
  end
  if a.sort ~= b.sort then
    return a.sort < b.sort
  end
  return a.name < b.name
end

-- Sort lines of the Go side as backend.Sort does.
function M.sort(lines)
  table.sort(lines, function (a, b) return before(key_of(a), key_of(b)) end)
end

local function blank(l)
  return util.trim(l) == ''
end

-- The lines of text parsed, with the index of the line each is under (0
-- for none) and where each ID is (its first line) and on how many lines.
local function parse_all(text)
  local ps, parent, pos, count = {}, {}, {}, {}
  local stack = {}
  for i, l in ipairs(text) do
    local p = view.parse(l)
    ps[i] = p
    if not blank(l) then
      while #stack > 0 and ps[stack[#stack]].indent >= p.indent do
        table.remove(stack)
      end
      parent[i] = stack[#stack] or 0
      table.insert(stack, i)
      if p.id then
        pos[p.id] = pos[p.id] or i
        count[p.id] = (count[p.id] or 0) + 1
      end
    end
  end
  return ps, parent, pos, count
end

-- The index of the last line under line i of text (i when none).
local function last_under(text, ps, i)
  local last = i
  for j = i + 1, #text do
    if not blank(text[j]) then
      if ps[j].indent <= ps[i].indent then
        break
      end
      last = j
    end
  end
  return last
end

-- btext and bparent of a base (see above).
function M.index(base)
  local ps, parent = parse_all(base)
  local btext, bparent = {}, {}
  for i, l in ipairs(base) do
    local id = ps[i].id
    if id then
      btext[id] = l
      local up = parent[i]
      bparent[id] = up and up > 0 and ps[up].id or 0
    end
  end
  return btext, bparent
end

-- The IDs of the lines of base under the line of under (every line for
-- nil): those a whole listing of it lists again.
function M.region(base, under)
  local out = {}
  local ps = parse_all(base)
  local first, last = 1, #base
  if under then
    first = nil
    for i = 1, #base do
      if ps[i].id == under then
        first, last = i + 1, last_under(base, ps, i)
        break
      end
    end
    if not first then
      return out
    end
  end
  for i = first, last do
    if ps[i] and ps[i].id then
      out[ps[i].id] = true
    end
  end
  return out
end

-- text with ch made to it. Returns the new text, map (index in text ->
-- index in the new text, nil for a line taken out) and kept (id -> true:
-- entries of ch.gone whose lines were edited, left in).
function M.apply(text, ch)
  -- A buffer holds one line: empty, it is no line.
  if #text == 1 and blank(text[1]) and not view.parse(text[1]).id then
    local out = M.apply({}, ch)
    return out, { [1] = #out > 0 and 1 or nil }, {}
  end
  local ps, parent, pos, count = parse_all(text)
  local function up_id(i)
    local u = parent[i]
    if not u or u == 0 then
      return 0
    end
    return ps[u].id or false
  end
  local function as_base(i)
    local id = ps[i].id
    return id and count[id] == 1 and ch.btext[id] == text[i] and up_id(i) == ch.bparent[id]
  end
  local removed, kept = {}, {}
  -- Entries gone: their lines out, with what is under them, when none of
  -- it was edited (every line under it the base's line of an entry gone).
  for id in pairs(ch.gone or {}) do
    local i = pos[id]
    if i and not removed[i] then
      local last = last_under(text, ps, i)
      local ok = as_base(i)
      for j = i + 1, last do
        if ok and not blank(text[j]) and not (as_base(j) and ch.gone[ps[j].id]) then
          ok = false
        end
      end
      if ok then
        for j = i, last do
          removed[j] = true
        end
      else
        kept[id] = true
      end
    end
  end
  -- Labels changed: on the lines as the base has them.
  local rewrite = {}
  for id, t in pairs(ch.texts or {}) do
    local i = pos[id]
    if i and not removed[i] and as_base(i) then
      rewrite[i] = t
    end
  end
  -- The lines to put in, by where they go: before line k of text (#text +
  -- 1: at the end).
  local groups = {}
  local put = {} -- id -> {slot, indent} of a line put in
  local path = {} -- depth -> the ID of the line of add last at it
  local last_seen = {} -- parent ID -> the last of its lines of add in text
  local function key_at(i)
    local m = ps[i].id and ch.meta[ps[i].id]
    if m then
      return key_of(m)
    end
    return { dir = ps[i].dir, sort = ps[i].name:lower(), name = ps[i].name }
  end
  -- The lines under the line j of text (0: the root) at the next level,
  -- and the index after its last line.
  local function level(j)
    local indent, first, last
    if j == 0 then
      indent, first, last = 0, 1, #text
      while last > 0 and (blank(text[last]) or removed[last]) do
        last = last - 1
      end
    else
      indent, first, last = ps[j].indent + 2, j + 1, last_under(text, ps, j)
    end
    local kids = {}
    for i = first, last do
      if not blank(text[i]) and not removed[i] and ps[i].indent == indent then
        table.insert(kids, i)
      end
    end
    return kids, last + 1, indent
  end
  for _, l in ipairs(ch.add or {}) do
    local depth = tonumber(l.depth) or 0
    local up
    if depth <= (ch.depth or 0) then
      up = ch.under or 0
    else
      up = path[depth - 1]
    end
    path[depth] = l.id
    for d in pairs(path) do
      if d > depth then
        path[d] = nil
      end
    end
    local at = pos[l.id]
    if at and not removed[at] and count[l.id] == 1 then
      last_seen[up or false] = at
    end
    if up and ch.new[l.id] and not pos[l.id] then
      local slot, indent
      if put[up] then
        -- Under a line put in: right after it (add is in order).
        slot, indent = put[up].slot, put[up].indent + 2
      elseif up == 0 or (pos[up] and count[up] == 1 and not removed[pos[up]]) then
        local j = up == 0 and 0 or pos[up]
        local kids, after
        kids, after, indent = level(j)
        slot = after
        if ch.ordered then
          if not ch.part then
            -- After the line of add before it, else first.
            local prev = last_seen[up]
            slot = prev and last_under(text, ps, prev) + 1 or (j == 0 and 1 or j + 1)
          end
        else
          local k = key_of(l)
          for _, i in ipairs(kids) do
            if before(k, key_at(i)) then
              slot = i
              break
            end
          end
        end
      end
      if slot then
        put[l.id] = { slot = slot, indent = indent }
        groups[slot] = groups[slot] or {}
        table.insert(groups[slot], string.rep(' ', indent) .. (l.text:gsub('^ *', '')))
      end
    end
  end
  local out, map = {}, {}
  for k = 1, #text + 1 do
    for _, t in ipairs(groups[k] or {}) do
      table.insert(out, t)
    end
    if k <= #text and not removed[k] then
      table.insert(out, rewrite[k] or text[k])
      map[k] = #out
    end
  end
  return out, map, kept
end

return M
