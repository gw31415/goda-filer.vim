-- test/run.lua in Vim (go test ./test, TestE2EVim): the functions of
-- Neovim that run.lua uses, made of the adapter of Vim
-- (lua/goda_filer/host/vim.lua) and of Vim script. The tests that need what
-- Vim does not have (a language server, extmarks, the windows of Neovim)
-- are skipped: GODA_FILER_SKIP.
-- As in Neovim (Vim takes it from the locale).
vim.command('set encoding=utf-8')
local root = assert(os.getenv('GODA_FILER_ROOT'))
vim.command('set runtimepath^=' .. vim.eval('fnameescape(' .. ('%q'):format(root) .. ')'))
local host = require('goda_filer.host')
assert(not host.has_lsp, 'the adapter of Vim is not the one picked')
local util = require('goda_filer.util')
local L = require('goda_filer.host.lua')
local fn = host.fn
-- No prompt: nobody presses a key.
vim.command('set nomore')

local api = {}
setmetatable(api, {
  __index = function (_, name)
    error('no ' .. name .. ' in Vim', 2)
  end
})
-- Neovim's indices of lines (from 0, the end left out, -1 the end) as the
-- adapter's (from 1, the end in).
local function lines_range(buf, s, e)
  local n = host.line_count(buf)
  s = s < 0 and n + 1 + s or s
  e = e < 0 and n + 1 + e or e
  return s + 1, e
end
function api.nvim_buf_get_lines(buf, s, e)
  local first, last = lines_range(buf, s, e)
  if last < first then
    return {}
  end
  return host.get_lines(buf, first, last)
end
function api.nvim_buf_set_lines(buf, s, e, _, lines)
  local first, last = lines_range(buf, s, e)
  host.set_lines(buf, first, last, lines)
end
function api.nvim_win_get_cursor(win)
  return { host.cursor(win) }
end
function api.nvim_win_set_cursor(win, pos)
  host.set_cursor(win, pos[1], pos[2])
end
function api.nvim_create_buf(_, scratch)
  return host.new_buf(scratch)
end
function api.nvim_buf_delete(buf, opts)
  if opts and opts.unload then
    host.cmd('bunload! ' .. (buf == 0 and host.current_buf() or buf))
  else
    host.wipe_buf(buf)
  end
end
api.nvim_buf_get_name = host.buf_name
api.nvim_buf_set_name = host.set_buf_name
api.nvim_buf_is_loaded = host.buf_loaded
api.nvim_buf_is_valid = host.buf_valid
api.nvim_buf_line_count = host.line_count
api.nvim_get_current_buf = host.current_buf
api.nvim_get_current_win = host.current_win
api.nvim_get_current_line = host.current_line
api.nvim_list_bufs = host.list_bufs
api.nvim_buf_call = host.buf_call
api.nvim_create_namespace = host.namespace
function api.nvim_exec_autocmds(event, opts)
  if event == 'User' then
    host.fire_user(opts.pattern, opts.data)
  else
    host.buf_call(opts.buffer or 0, function ()
      host.cmd('doautocmd <nomodeline> ' .. event)
    end)
  end
end
function api.nvim_set_current_buf(buf)
  host.cmd('buffer ' .. buf)
end
function api.nvim_win_set_buf(win, buf)
  host.win_call(win, function () host.cmd('buffer ' .. buf) end)
end
function api.nvim_replace_termcodes(s)
  return fn.eval('"' .. s:gsub('\\', '\\\\'):gsub('"', '\\"'):gsub('<', '\\<') .. '"')
end
function api.nvim_feedkeys(keys, mode)
  fn.feedkeys(keys, mode)
end

function api.nvim_get_keymap(mode)
  local out = {}
  for _, m in ipairs(fn.maplist()) do
    if m.buffer == 0 and (m.mode:find(mode, 1, true) or m.mode == ' ') then
      out[#out + 1] = m
    end
  end
  return out
end
-- The marks, from the text properties the adapter makes of them (types
-- goda_filer_{ns}_{group}_{priority}).
function api.nvim_buf_get_extmarks(buf, ns, s, e)
  buf = buf == 0 and fn.bufnr('%') or buf
  local n = fn.getbufinfo(buf)[1].linecount
  local first = type(s) == 'table' and s[1] or 0
  local last = type(e) == 'table' and e[1] or n - 1
  local out = {}
  for _, p in ipairs(fn.prop_list(first + 1, { bufnr = buf, end_lnum = last + 1 })) do
    local pns, group = p.type:match('^goda_filer_(%d+)_(.-)_%-?%d+$')
    if pns and (ns == -1 or tonumber(pns) == ns) then
      local d = {}
      group = group ~= '' and group or nil
      if p.text then
        -- (prop_list() gives no text_align: the adapter puts a padding
        -- before the text after a line only)
        if p.col == 0 and not p.text_padding_left then
          d.virt_lines = { { { p.text, group } } }
        else
          d.virt_text = { { p.text, group } }
          d.virt_text_pos = p.col == 0 and 'eol' or 'inline'
        end
      else
        d.hl_group = group
        d.end_col = p.col - 1 + p.length
      end
      out[#out + 1] = { #out + 1, p.lnum - 1, math.max(p.col - 1, 0), d }
    end
  end
  return out
end

-- The footer of a popup of dialog(), in its title.
function api.nvim_win_get_config(win)
  return { footer = fn.popup_getoptions(win).title }
end

-- Groups by number, as Neovim gives them. An autocommand of no group is
-- put in a group of its own, by which nvim_del_autocmd() deletes it.
local group_names, groups = {}, 0
function api.nvim_create_augroup(name)
  groups = groups + 1
  group_names[groups] = host.augroup(name)
  return groups
end
function api.nvim_del_augroup_by_id(id)
  host.del_augroup(group_names[id])
end
local own_groups = {}
function api.nvim_create_autocmd(event, opts)
  local o = {}
  for k, v in pairs(opts) do
    o[k] = v
  end
  local id
  if opts.group then
    o.group = group_names[opts.group]
  else
    id = api.nvim_create_augroup('goda_filer_test_au_' .. (groups + 1))
    o.group = group_names[id]
    own_groups[id] = true
  end
  host.autocmd(event, o)
  return id
end
function api.nvim_del_autocmd(id)
  assert(own_groups[id], 'not an autocommand of nvim_create_autocmd() without a group')
  own_groups[id] = nil
  api.nvim_del_augroup_by_id(id)
end

local cmd = setmetatable({}, {
  __call = function (_, c)
    host.cmd(c)
  end,
  __index = function (_, name)
    return function (arg)
      host.cmd(name .. ' ' .. fn.fnameescape(arg))
    end
  end
})

-- vim.wait(): the events of Vim (channels, timers) run during :sleep.
local function wait(timeout, cond, interval)
  interval = interval or 200
  local start = fn.reltime()
  while true do
    if cond then
      local r = cond()
      if r then
        return true, r
      end
    end
    if fn.reltimefloat(fn.reltime(start)) * 1000 >= timeout then
      return false, -1
    end
    vim.command('sleep ' .. math.max(1, math.min(interval, 20)) .. 'm')
  end
end

local function split(s, sep, opts)
  local plain = opts and opts.plain
  local out, i = {}, 1
  while true do
    local a, b = s:find(sep, i, plain)
    if not a then
      out[#out + 1] = s:sub(i)
      break
    end
    out[#out + 1] = s:sub(i, a - 1)
    i = b + 1
  end
  if opts and opts.trimempty then
    while out[1] == '' do
      table.remove(out, 1)
    end
    while out[#out] == '' do
      table.remove(out)
    end
  end
  return out
end

local function rtp_prepend(_, dir)
  vim.command('set runtimepath^=' .. fn.fnameescape(dir))
end

local opt = setmetatable({}, {
  __index = function (_, name)
    if name == 'rtp' or name == 'runtimepath' then
      return {
        prepend = rtp_prepend,
        append = function (_, dir) vim.command('set runtimepath+=' .. fn.fnameescape(dir)) end,
        remove = function (_, dir) vim.command('set runtimepath-=' .. fn.fnameescape(dir)) end
      }
    end
    error('vim.opt.' .. name .. ': not in the shim')
  end
})
local opt_local = setmetatable({}, {
  __newindex = function (_, name, v)
    host.setlocal(0, name, v)
  end
})

local function hrtime()
  return fn.reltimefloat(fn.reltime()) * 1e9
end

local shim = {
  api = api,
  fn = fn,
  cmd = cmd,
  wait = wait,
  bo = host.bo,
  wo = host.wo,
  o = host.o,
  go = host.go,
  g = host.g,
  b = host.b,
  v = host.v,
  opt = opt,
  opt_local = opt_local,
  notify = require('goda_filer.host.vim')._notify,
  schedule = host.schedule,
  log = { levels = host.levels },
  NIL = host.NIL,
  base64 = { encode = host.base64_encode, decode = host.base64_decode },
  fs = {
    dir = host.dir,
    normalize = host.normalize,
    dirname = function (p) return (p:gsub('/[^/]*$', '')) end,
    basename = function (p) return (p:match('[^/]*$')) end
  },
  inspect = L.inspect,
  trim = util.trim,
  startswith = util.startswith,
  deepcopy = util.deepcopy,
  deep_equal = util.deep_equal,
  list_extend = util.list_extend,
  tbl_map = util.tbl_map,
  tbl_keys = util.tbl_keys,
  tbl_filter = function (f, t)
    local out = {}
    for _, v in ipairs(t) do
      if f(v) then out[#out + 1] = v end
    end
    return out
  end,
  tbl_contains = function (t, v)
    for _, x in pairs(t) do
      if x == v then return true end
    end
    return false
  end,
  tbl_isempty = function (t) return next(t) == nil end,
  islist = function (t)
    if type(t) ~= 'table' then return false end
    local n = 0
    for _ in pairs(t) do
      n = n + 1
    end
    return n == #t
  end,
  pesc = function (s) return (s:gsub('[%(%)%.%%%+%-%*%?%[%]%^%$]', '%%%0')) end,
  split = split,
  iter = function (t)
    return {
      any = function (_, f)
        for _, v in ipairs(t) do
          if f(v) then return true end
        end
        return false
      end
    }
  end,
  -- No language client: the problems are the marks of set_diagnostics().
  lsp = { get_clients = function () return {} end },
  diagnostic = {
    get = function (buf)
      return api.nvim_buf_get_extmarks(buf, host.namespace('goda_filer_diagnostics'), 0, -1)
    end
  },
  keymap = {
    set = function (mode, lhs, rhs, opts)
      host.cmd(('%snoremap %s %s %s'):format(mode, opts and opts.buffer and '<buffer>' or '', lhs, rhs))
    end
  },
  uv = {
    hrtime = hrtime,
    fs_symlink = function (target, path)
      return fn.system('ln -s ' .. fn.shellescape(target) .. ' ' .. fn.shellescape(path))
        and fn.eval('v:shell_error') == 0
    end,
    fs_access = function (path)
      return fn.filewritable(path) ~= 0 and fn.filereadable(path) ~= 0
    end
  }
}
for k, v in pairs(shim) do
  vim[k] = v
end

-- The output, as `nvim -l` gives it (unbuffered: a job forks Vim).
io.stdout:setvbuf('no')
print = function (...)
  local parts = {}
  for i = 1, select('#', ...) do
    parts[#parts + 1] = tostring((select(i, ...)))
  end
  io.stdout:write(table.concat(parts, '\t') .. '\n')
  io.stdout:flush()
end
local exit = os.exit
os.exit = function (code)
  io.stdout:flush()
  io.stderr:flush()
  exit(code)
end

-- What Vim does not have.
GODA_FILER_SKIP = {
  ['the IDs are hidden with no syntax too'] = 'conceal by extmarks',
  ['problems, from the language server'] = 'no language server',
  ['round 10: the first key after a stop does nothing; saving() in a statusline; names'] = 'nvim_eval_statusline',
  ['round 15: the language server follows a buffer renamed by <CR> and by a save'] = 'no language server'
}

dofile(root .. '/test/run.lua')
exit(0)
