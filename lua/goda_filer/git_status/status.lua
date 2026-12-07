-- The Git status of a work tree, read from `git status --porcelain=v1 -z`.
-- Pure Lua with no editor API, so that Neovim and (later) Vim share it.
local M = {}

-- The arguments of git (after `git -C <root>`). --no-optional-locks: git
-- status does not write the index, so a watcher of .git sees no change of
-- ours and other git commands are never blocked by our lock.
function M.args(ignored)
  local args = { '--no-optional-locks', 'status', '--porcelain=v1', '-z', '--untracked-files=normal' }
  if ignored then
    table.insert(args, '--ignored=matching')
  end
  return args
end

local conflicts = { DD = true, AU = true, UD = true, UA = true, DU = true, AA = true, UU = true }

local function parent(p)
  return p:match('^(.*)/[^/]*$')
end

-- The letter that stands for a set of letters of one column.
local function roll(set)
  if set.U then
    return 'U'
  end
  local only
  for c in pairs(set) do
    if only then
      return 'M'
    end
    only = c
  end
  return only or ' '
end

-- parse(out) -> a status: files (path -> XY), whole (directory listed as a
-- whole, untracked or ignored -> XY) and dirs (directory -> XY rolled up
-- from what changed in it). Paths are relative to the top of the work tree,
-- with /, and without a / at the end.
function M.parse(out)
  local files, whole = {}, {}
  local fields = {}
  for f in (out or ''):gmatch('([^%z]*)%z') do
    table.insert(fields, f)
  end
  local i = 1
  while i <= #fields do
    local f = fields[i]
    if #f >= 4 then
      local xy, p = f:sub(1, 2), f:sub(4)
      if xy:sub(1, 1) == 'R' or xy:sub(1, 1) == 'C' then
        i = i + 1 -- the source path follows
      end
      if p:sub(-1) == '/' then
        whole[p:sub(1, -2)] = xy
      else
        files[p] = xy
      end
    end
    i = i + 1
  end
  -- Roll up into every directory above: the index column takes the staged
  -- changes, the work tree column the others (untracked too). What is
  -- ignored does not mark the directories above it.
  local sets = {}
  local function up(p, xy)
    local x, y = xy:sub(1, 1), xy:sub(2, 2)
    if conflicts[xy] then
      x, y = 'U', 'U'
    end
    if x == '?' then
      x = ' '
    end
    local d = parent(p)
    while d do
      local s = sets[d]
      if not s then
        s = { {}, {} }
        sets[d] = s
      end
      if x ~= ' ' then
        s[1][x] = true
      end
      if y ~= ' ' then
        s[2][y] = true
      end
      d = parent(d)
    end
  end
  for p, xy in pairs(files) do
    if xy ~= '!!' then
      up(p, xy)
    end
  end
  for p, xy in pairs(whole) do
    if xy ~= '!!' then
      up(p, xy)
    end
  end
  local dirs = {}
  for d, s in pairs(sets) do
    local xy = roll(s[1]) .. roll(s[2])
    if xy ~= '  ' then
      dirs[d] = xy
    end
  end
  return { files = files, whole = whole, dirs = dirs }
end

-- lookup(status, path, dir) -> XY of path (relative to the top), or nil when
-- it has none. A directory takes what changed in it. Something in a
-- directory that is untracked or ignored as a whole is so too.
function M.lookup(st, p, dir)
  local xy = st.files[p] or st.whole[p]
  if xy then
    return xy
  end
  local d = parent(p)
  while d do
    if st.whole[d] then
      return st.whole[d]
    end
    d = parent(d)
  end
  if dir then
    return st.dirs[p]
  end
  return nil
end

-- The name of the state of a letter, for the highlight groups.
M.names = {
  M = 'Modified',
  A = 'Added',
  D = 'Deleted',
  R = 'Renamed',
  C = 'Copied',
  T = 'TypeChanged',
  U = 'Unmerged',
  ['?'] = 'Untracked',
  ['!'] = 'Ignored',
}

return M
