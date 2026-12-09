---@meta
-- The Lua interface of Vim (:help lua-vim, Vim 9.2), for EmmyLua: the
-- global vim the adapter of Vim (lua/goda_filer/host/vim.lua) is written
-- on (test/lua_test.go, TestLuaVimAdapter).

---@class vim.List: userdata
---@field [integer] any # from 1
---@operator len: integer
local List = {}
---@param x any
---@return vim.List
function List:add(x) end
---@param x    any
---@param pos? integer
---@return vim.List
function List:insert(x, pos) end

---@class vim.Dict: userdata
---@field [string] any
---@overload fun(): (fun(): string?, any)
---@operator len: integer

---@class vim.Blob: userdata
---@field [integer] integer # from 0
---@operator len: integer
local Blob = {}
---@param bytes string
---@return vim.Blob
function Blob:add(bytes) end

---@class vim.Funcref: userdata
---@overload fun(...): any

---@class vim
vim = {}

---@param t? table
---@return vim.List
function vim.list(t) end

---@param t? table
---@return vim.Dict
function vim.dict(t) end

---@param s? string
---@return vim.Blob
function vim.blob(s) end

---@param name string
---@return vim.Funcref
function vim.funcref(name) end

---@param v any
---@return 'list' | 'dict' | 'blob' | 'funcref' | 'buffer' | 'window' | string
function vim.type(v) end

---@param cmd string
function vim.command(cmd) end

---@param expr string
---@return any
function vim.eval(expr) end

---@param name string
---@return any
function vim.call(name, ...) end

--- The functions of Vim script: their arguments and results are values of
--- Vim (vim.List, vim.Dict, ...).
---@type table<string, fun(...): any>
vim.fn = {}

function vim.beep() end

---@type { major: integer, minor: integer, patch: integer }
vim.lua_version = {}
