-- Plain Lua for an adapter of an editor that does not have these
-- (lua/goda_filer/host/vim.lua): each does what the function of Neovim
-- named beside it does (TestLuaHostPure of test/lua_test.go compares them
-- in Neovim).
local M = {}

local b64 = 'ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/'
local b64index = {}
for i = 1, #b64 do
  b64index[b64:byte(i)] = i - 1
end

-- vim.base64.encode()
function M.base64_encode(s)
  local out = {}
  for i = 1, #s, 3 do
    local a, b, c = s:byte(i, i + 2)
    local n = (a * 65536 + (b or 0) * 256 + (c or 0)) --[[@as integer]]
    local d1 = (math.floor(n / 262144) % 64) --[[@as integer]]
    local d2 = (math.floor(n / 4096) % 64) --[[@as integer]]
    local d3 = (math.floor(n / 64) % 64) --[[@as integer]]
    local d4 = (n % 64) --[[@as integer]]
    out[#out + 1] = b64:sub(d1 + 1, d1 + 1) .. b64:sub(d2 + 1, d2 + 1)
      .. (b and b64:sub(d3 + 1, d3 + 1) or '=') .. (c and b64:sub(d4 + 1, d4 + 1) or '=')
  end
  return table.concat(out)
end

-- vim.base64.decode(): an error for a text that is not base64.
function M.base64_decode(s)
  if #s % 4 ~= 0 then
    error('Invalid input', 0)
  end
  local out = {}
  for i = 1, #s, 4 do
    local n, pad = 0, 0
    for j = i, i + 3 do
      local c = s:byte(j)
      local v = b64index[c]
      if c == 61 and j >= i + 2 and (j == i + 3 or s:byte(i + 3) == 61) and i + 3 == #s then
        v, pad = 0, pad + 1
      elseif not v or pad > 0 then
        error('Invalid input', 0)
      end
      n = n * 64 + v
    end
    local bytes = string.char(math.floor(n / 65536) % 256, math.floor(n / 256) % 256, n % 256)
    out[#out + 1] = bytes:sub(1, 3 - pad)
  end
  return table.concat(out)
end

-- vim.fs.normalize(): ~ and $VAR expanded, no // and no / at the end, . and
-- .. resolved where they can be.
function M.normalize(path, home)
  if path == '' then
    return ''
  end
  home = home or os.getenv('HOME') or ''
  if path == '~' or path:sub(1, 2) == '~/' then
    path = home .. path:sub(2)
  end
  path = path:gsub('%$([%w_]+)', function (name)
    return os.getenv(name)
  end)
  local abs = path:sub(1, 1) == '/'
  -- A path of a network (//host/...) keeps its two slashes.
  local root = path:match('^//[^/]') and '//' or path == '//' and '//' or '/'
  local parts = {}
  for part in path:gmatch('[^/]+') do
    if part == '..' and #parts > 0 and parts[#parts] ~= '..' then
      table.remove(parts)
    elseif part == '..' and abs then
      -- Nothing above the root.
    elseif part ~= '.' then
      parts[#parts + 1] = part
    end
  end
  local out = table.concat(parts, '/')
  if abs then
    return root .. out
  end
  return out == '' and '.' or out
end

-- vim.inspect(), for the values the plugin shows in a message (not the
-- same text for every value).
---@return string
function M.inspect(v, seen)
  local t = type(v)
  if t == 'string' then
    return (('%q'):format(v):gsub('\\\n', '\\n'))
  elseif t ~= 'table' then
    return tostring(v)
  end
  seen = seen or {}
  if seen[v] then
    return '<cycle>'
  end
  seen[v] = true
  local parts, n = {}, #v
  for i = 1, n do
    parts[#parts + 1] = M.inspect(v[i], seen)
  end
  local keys = {}
  for k in pairs(v) do
    if not (type(k) == 'number' and k >= 1 and k <= n and k == math.floor(k)) then
      keys[#keys + 1] = k
    end
  end
  table.sort(keys, function (a, b) return tostring(a) < tostring(b) end)
  for _, k in ipairs(keys) do
    local key = type(k) == 'string' and k:match('^[%a_][%w_]*$') and k or '[' .. M.inspect(k, seen) .. ']'
    parts[#parts + 1] = key .. ' = ' .. M.inspect(v[k], seen)
  end
  seen[v] = nil
  return #parts == 0 and '{}' or '{ ' .. table.concat(parts, ', ') .. ' }'
end

-- flock(2), through the FFI of LuaJIT: whether another process holds a
-- lock on the open file fd (nil without the FFI).
local has_ffi, ffi = pcall(require, 'ffi')
if has_ffi then
  pcall(ffi.cdef, 'int flock(int fd, int operation);')
end
local LOCK_EX, LOCK_NB, LOCK_UN = 2, 4, 8

---@param fd integer
---@return boolean?
function M.flock_held(fd)
  if not has_ffi then
    return nil
  end
  local free = ffi.C.flock(fd, LOCK_EX + LOCK_NB) == 0
  if free then
    ffi.C.flock(fd, LOCK_UN)
  end
  return not free
end

return M
