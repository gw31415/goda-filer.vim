-- Functions on Lua values, of the plugin's own: what the Lua side needs of
-- the standard library of Neovim (vim.trim(), vim.deepcopy(), ...) that is
-- plain Lua, so that it is not a part of the editor (goda_filer.host). Each
-- does what the function of Neovim of the same name does with the values
-- the plugin gives it (TestLuaUtil of test/lua_test.go compares them).
local M = {}

-- s without the white space at its start and end.
function M.trim(s)
  return s:match('^%s*(.*%S)') or ''
end

function M.startswith(s, prefix)
  return s:sub(1, #prefix) == prefix
end

-- A copy of v: a table is copied deep (a table met twice is copied once),
-- with its metatable; any other value is v.
local function deepcopy(v, seen)
  if type(v) ~= 'table' then
    return v
  end
  if seen[v] then
    return seen[v]
  end
  local copy = {}
  seen[v] = copy
  for k, x in pairs(v) do
    copy[deepcopy(k, seen)] = deepcopy(x, seen)
  end
  return setmetatable(copy, getmetatable(v))
end

function M.deepcopy(v)
  return deepcopy(v, {})
end

-- Whether a and b are equal: tables by their keys and values.
function M.deep_equal(a, b)
  if a == b then
    return true
  end
  if type(a) ~= type(b) or type(a) ~= 'table' then
    return false
  end
  for k, v in pairs(a) do
    if not M.deep_equal(v, b[k]) then
      return false
    end
  end
  for k in pairs(b) do
    if a[k] == nil then
      return false
    end
  end
  return true
end

-- The items start to finish (1 and #list by default) of list, as a new list.
function M.list_slice(list, start, finish)
  local out = {}
  for i = start or 1, finish or #list do
    out[#out + 1] = list[i]
  end
  return out
end

-- Append the items start to finish of src to dst; dst.
function M.list_extend(dst, src, start, finish)
  for i = start or 1, finish or #src do
    table.insert(dst, src[i])
  end
  return dst
end

function M.tbl_keys(t)
  local keys = {}
  for k in pairs(t) do
    table.insert(keys, k)
  end
  return keys
end

function M.tbl_map(f, t)
  local out = {}
  for k, v in pairs(t) do
    out[k] = f(v)
  end
  return out
end

-- The parts joined with "/", with no "//". Empty (and nil) parts are left
-- out, as filepath.Join of the Go side and vim.fs.joinpath of Neovim 0.12
-- do: joinpath('', 'x') is 'x', not '/x'.
function M.joinpath(...)
  local parts = { ... }
  local n = 0
  for i = 1, select('#', ...) do
    local s = parts[i]
    if s and s ~= '' then
      n = n + 1
      parts[n] = s
    end
  end
  return (table.concat(parts, '/', 1, n):gsub('//+', '/'))
end

return M
