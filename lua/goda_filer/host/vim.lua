-- The adapter of Vim (lua/goda_filer/host/meta.lua), on the Lua interface
-- of Vim (:help lua, Vim 9.1.0071 or later with +lua). The fields of the
-- Neovim API do what the functions of Neovim do, with what Vim has.
--
-- The values of Vim script reach Lua as userdata (vim.list, vim.dict,
-- funcref): every value to and from Vim goes through to_vim() and
-- from_vim(), so that the plugin sees Lua tables and functions, as in
-- Neovim. What Vim does not have:
--   - no language server (has_lsp is false): the problems are text
--     properties after their lines;
--   - the changes of the text are told by lines (listener_add()), not by
--     bytes: watch_bytes() tells which lines changed, came and went, which
--     is what the hidden IDs are kept by;
--   - no ZZ detected (on_key): a ZZ saves, and the window stays;
--   - no conceal by a text property: the IDs are hidden by the syntax only;
--   - the data of a User event reaches only the callbacks of this adapter.
--   - a global holds a Funcref only under a name with a capital (E704):
--     a Lua function set in g is kept in Lua, and g:Goda_filer_bufname is
--     read for goda_filer_bufname (:help goda-filer-vim).
---@type fun(t: table, i?: integer, j?: integer): ...
local unpack = unpack or table.unpack ---@diagnostic disable-line: deprecated
local L = require('goda_filer.host.lua')

local vfn = vim.fn
local vtype = vim.type
local eval = vim.eval

-- The value of v:null in Lua (a list keeps it in its place).
local NIL = setmetatable({}, { __name = 'goda_filer.NIL', __tostring = function() return 'vim.NIL' end })

---@type fun(v: any): any
local from_vim
---@type fun(v: any): any
local to_vim

-- Call the function f of Vim script (a name or a funcref) with the Lua
-- values of args (from 1 to n): its result, or an error with Vim's message.
local function call(f, args, n)
  local list = vim.list()
  for i = 1, n do
    list:add(to_vim(args[i]))
  end
  local r = vfn['goda_filer#internal#host#call'](f, list)
  if r[1] ~= 1 then
    error(r[2], 0)
  end
  return from_vim(r[2])
end

from_vim = function(v)
  local t = vtype(v)
  if t == 'list' then
    local out = {}
    for i = 1, #v do
      local x = v[i]
      out[i] = x == nil and NIL or from_vim(x)
    end
    return out
  elseif t == 'dict' then
    local out = {}
    for k, x in v() do
      out[k] = from_vim(x)
    end
    return out
  elseif t == 'funcref' then
    return function(...)
      return call(v, { ... }, select('#', ...))
    end
  elseif t == 'blob' then
    local out = {}
    for i = 0, #v - 1 do
      out[#out + 1] = string.char(v[i])
    end
    return table.concat(out)
  end
  return v
end

-- A Lua function, for Vim: its arguments and result converted.
local function wrap(f)
  return function(...)
    local n = select('#', ...)
    local args = { ... }
    for i = 1, n do
      args[i] = from_vim(args[i])
    end
    return to_vim(f(unpack(args, 1, n)))
  end
end

to_vim = function(v)
  if v == NIL then
    return nil
  end
  local t = type(v)
  if t == 'function' then
    return wrap(v)
  elseif t ~= 'table' then
    return v
  end
  if next(v) == nil or v[1] ~= nil then
    local list = vim.list()
    for i = 1, #v do
      list:add(to_vim(v[i]))
    end
    return list
  end
  local dict = vim.dict()
  for k, x in pairs(v) do
    dict[tostring(k)] = to_vim(x)
  end
  return dict
end

-- The functions of Vim script, on Lua values.
local fn = setmetatable({}, {
  __index = function(t, name)
    local f = function(...)
      return call(name, { ... }, select('#', ...))
    end
    rawset(t, name, f)
    return f
  end,
})

local function cmd(command)
  local e = vfn['goda_filer#internal#host#exe'](command)
  if e ~= '' then
    error(e, 0)
  end
end

-- let name = value (a variable or an option of Vim script).
local function let(name, value)
  local e = vfn['goda_filer#internal#host#let'](name, to_vim(value))
  if e ~= '' then
    error(e, 0)
  end
end

local function current_buf()
  return vfn.bufnr('%')
end

local function bufnr(buf)
  return (buf == 0 or buf == nil) and current_buf() or buf
end

-- Functions run from Vim (win_execute(), autocommands, timers), by number.
local calls, next_call = {}, 0
local function register(f)
  next_call = next_call + 1
  calls[next_call] = f
  return next_call
end

-- f() with win the current window (win_execute()): its results.
local function in_win(win, f)
  local res
  local id = register(function()
    res = { n = 0 }
    local r = { pcall(f) }
    res.n = #r
    for i = 1, table.maxn(r) do
      res[i] = r[i]
    end
  end)
  local ok, e = pcall(vfn.win_execute, win, 'lua require("goda_filer.host.vim")._run(' .. id .. ')', '')
  calls[id] = nil
  if not ok then
    error(e, 0)
  end
  if not res then
    error('goda-filer: cannot run in the window ' .. tostring(win), 0)
  end
  if not res[1] then
    error(res[2], 0)
  end
  return unpack(res, 2, table.maxn(res))
end

local function buf_call(buf, f)
  buf = bufnr(buf)
  if buf == current_buf() then
    return f()
  end
  local win = vfn.bufwinid(buf)
  if win ~= -1 then
    return in_win(win, f)
  end
  -- Not in a window of this tab: in a window opened for it a moment, as
  -- the window of autocommands of Neovim (no autocommand for entering or
  -- leaving it; a popup refuses :edit, E994). With no room for one (E36):
  -- in a hidden popup.
  local was = vfn.win_getid()
  if not pcall(cmd, 'noautocmd keepalt keepjumps botright 1split') then
    local popup = vfn.popup_create(buf, vim.dict({ hidden = 1 }))
    local r = { pcall(in_win, popup, f) }
    vfn.popup_close(popup)
    if not r[1] then
      error(r[2], 0)
    end
    return unpack(r, 2, table.maxn(r))
  end
  local tmp = vfn.win_getid()
  local r = { pcall(function()
    -- (silent!: entering a buffer whose file is gone says E211, though it
    -- is entered)
    cmd('noautocmd silent! keepalt keepjumps buffer! ' .. buf)
    if current_buf() ~= buf then
      error('goda-filer: cannot show the buffer ' .. buf, 0)
    end
    return f()
  end) }
  local n = vfn.win_id2win(tmp)
  if n > 0 then
    pcall(cmd, 'noautocmd ' .. n .. 'close!')
  end
  if vfn.win_id2win(was) > 0 then
    pcall(cmd, 'noautocmd call win_gotoid(' .. was .. ')')
  end
  if not r[1] then
    error(r[2], 0)
  end
  return unpack(r, 2, table.maxn(r))
end

local function win_call(win, f)
  if win == 0 or win == vfn.win_getid() then
    return f()
  end
  return in_win(win, f)
end

local function line_count(buf)
  local info = vfn.getbufinfo(bufnr(buf))
  return #info > 0 and info[1].linecount or 0
end

-- A line index of the Neovim API (from 0; -1 the end) as a line number
-- from 1 below which it is.
local function index(_, i, n)
  if i < 0 then
    return n + i + 1
  end
  return i
end

-- How alike two lines are: the length of their common start and end.
---@return integer
local function alike(a, b)
  local n = math.min(#a, #b)
  local p = 0
  while p < n and a:byte(p + 1) == b:byte(p + 1) do
    p = p + 1
  end
  local q = 0
  while q < n - p and a:byte(#a - q) == b:byte(#b - q) do
    q = q + 1
  end
  return p + q
end

-- Whether a line of now from s to e (from 1) is more like another line of
-- before in that range than the line it took the place of: lines moved
-- (up to 200 lines; a change of more is taken as changes in place).
---@return boolean
local function moved(before, now, s, e)
  if e - s >= 200 then
    return false
  end
  for i = s, e do
    local l = now[i] or ''
    local own = alike(before[i] or '', l)
    for j = s, e do
      if j ~= i and alike(before[j] or '', l) > own then
        return true
      end
    end
  end
  return false
end

-- The buffers watched by watch_bytes(): buf -> the listener.
local listeners = {}

local function buf_get_lines(buf, s, e, strict)
  buf = bufnr(buf)
  if vfn.bufloaded(buf) == 0 then
    return {}
  end
  -- What the listener has not told yet is told before the text is read
  -- (Vim tells the changes before a redraw).
  if listeners[buf] then
    vfn.listener_flush(buf)
  end
  local n = line_count(buf)
  s, e = index(buf, s, n), index(buf, e, n)
  if strict and (s > n or e > n) then
    error('Index out of bounds', 0)
  end
  if e <= s then
    return {}
  end
  return from_vim(vfn.getbufline(buf, s + 1, math.min(e, n)))
end

local function buf_set_lines(buf, s, e, strict, lines)
  buf = bufnr(buf)
  local n = line_count(buf)
  s, e = index(buf, s, n), index(buf, e, n)
  if strict and (s > n or e > n) then
    error('Index out of bounds', 0)
  end
  s, e = math.min(s, n), math.min(math.max(e, s), n)
  -- As one change: the lines replaced by the new ones, then the rest put
  -- in or taken out.
  local k = math.min(e - s, #lines) --[[@as integer]]
  if k > 0 then
    local r = call('setbufline', { buf, s + 1, { unpack(lines, 1, k) } }, 3)
    if r ~= 0 then
      error('E21: Cannot make changes, \'modifiable\' is off', 0)
    end
  end
  if #lines > k then
    local r = call('appendbufline', { buf, s + k, { unpack(lines, k + 1) } }, 3)
    if r ~= 0 then
      error('E21: Cannot make changes, \'modifiable\' is off', 0)
    end
  elseif e - s > k then
    if s + k == 0 and e == n then
      -- Every line: a buffer keeps one, empty.
      call('deletebufline', { buf, 2, '$' }, 3)
      if k == 0 then
        call('setbufline', { buf, 1, '' }, 3)
      end
    else
      call('deletebufline', { buf, s + k + 1, e }, 3)
    end
  end
end

local function buf_get_name(buf)
  local name = vfn.bufname(bufnr(buf))
  if name == '' or name:match('^%a[%w+.-]*://') then
    return name
  end
  return vfn.fnamemodify(name, ':p')
end

local function buf_delete(buf, opts)
  cmd(('%s %d'):format(opts and opts.unload and 'bunload!' or 'bwipeout!', bufnr(buf)))
end

local function create_buf(listed, scratch)
  local buf = vfn.bufadd('')
  vfn.bufload(buf)
  vfn.setbufvar(buf, '&buflisted', listed and 1 or 0)
  if scratch then
    vfn.setbufvar(buf, '&buftype', 'nofile')
    vfn.setbufvar(buf, '&bufhidden', 'hide')
    vfn.setbufvar(buf, '&swapfile', 0)
  end
  return buf
end

local function win_get_cursor(win)
  if win == 0 then
    return { vfn.line('.'), vfn.col('.') - 1 }
  end
  local pos = vfn.getcurpos(win)
  return { pos[2], pos[3] - 1 }
end

local function win_set_cursor(win, pos)
  local row, col = pos[1], pos[2]
  local f = function()
    if row < 1 or row > vfn.line('$') then
      error('Cursor position outside buffer', 0)
    end
    vfn.cursor(row, col + 1)
  end
  win_call(win, f)
end

local function win_close(win, force)
  if vfn.win_gettype(win) == 'popup' then
    vfn.popup_close(win)
    return
  end
  local nr = vfn.win_id2win(win)
  if nr == 0 then
    error('Invalid window id: ' .. tostring(win), 0)
  end
  cmd(nr .. 'close' .. (force and '!' or ''))
end

-- Parse a command line, as far as the plugin asks: {cmd (the full name),
-- nextcmd (after a |)}; an error for a line that is not a command.
local function parse_cmd(line)
  local rest = line:gsub('^[%s:]*', '')
  -- A range.
  rest = rest:gsub("^[%d%.%$%%,;'<>+%-]*", ''):gsub('^%s*', '')
  local name, after = rest:match('^(%a+)(.*)$')
  if not name then
    error('Parsing command-line: not a command', 0)
  end
  local full = vfn.fullcommand(name)
  if full == '' then
    error('Parsing command-line: E492: Not an editor command: ' .. line, 0)
  end
  local next = ''
  local bar = after:find('|', 1, true)
  if bar then
    next = after:sub(bar + 1):gsub('^%s*', '')
  end
  return { cmd = full, nextcmd = next }
end

-- Autocommands: by number, run by _au(). The data of a User event, for
-- the callbacks.
local autocmds = {}
local event_data
local group_names, group_ids, next_group = {}, {}, 0

local function create_augroup(name, opts)
  if not group_ids[name] then
    next_group = next_group + 1
    group_ids[name], group_names[next_group] = next_group, name
  end
  if not opts or opts.clear ~= false then
    cmd('augroup ' .. name .. ' | autocmd! | augroup END')
  else
    cmd('augroup ' .. name .. ' | augroup END')
  end
  return group_ids[name]
end

local function create_autocmd(events, opts)
  if type(events) == 'string' then
    events = { events }
  end
  local id
  for _, event in ipairs(events) do
    id = register(nil)
    calls[id] = nil
    autocmds[id] = { event = event, callback = opts.callback, group = opts.group }
    local entry = {
      event = event,
      cmd = 'lua require("goda_filer.host.vim")._au(' .. id .. ')',
      once = opts.once and 1 or 0,
      nested = opts.nested and 1 or 0,
    }
    if opts.group then
      entry.group = type(opts.group) == 'number' and group_names[opts.group] or opts.group
    end
    if opts.buffer then
      entry.bufnr = bufnr(opts.buffer)
    else
      entry.pattern = opts.pattern or '*'
    end
    if call('autocmd_add', { { entry } }, 1) ~= true then
      error('cannot add the autocommand ' .. event, 0)
    end
  end
  return id
end

local function exec_autocmds(event, opts)
  local pattern = opts and opts.pattern or ''
  if vfn.exists('#' .. event .. (pattern ~= '' and '#' .. pattern or '')) == 0 then
    return
  end
  local was = event_data
  event_data = opts and opts.data
  local ok, e = pcall(cmd, ('doautocmd %s %s %s'):format(opts and opts.modeline == false and '<nomodeline>' or '',
    event, vfn.fnameescape(pattern)))
  event_data = was
  if not ok then
    error(e, 0)
  end
end

local function get_autocmds(opts)
  local out = {}
  for _, a in ipairs(call('autocmd_get', { { event = opts.event } }, 1)) do
    out[#out + 1] = { buflocal = a.bufnr ~= nil, pattern = a.pattern, event = a.event, group_name = a.group }
  end
  return out
end

-- Text properties for the marks of a namespace: a type for each
-- namespace, highlight and priority.
local namespaces, next_ns = {}, 0
local ns_types = {}
local next_mark = 0

local function create_namespace(name)
  if name ~= '' and namespaces[name] then
    return namespaces[name]
  end
  next_ns = next_ns + 1
  if name ~= '' then
    namespaces[name] = next_ns
  end
  ns_types[next_ns] = {}
  return next_ns
end

local function prop_type(ns, group, priority)
  local name = ('goda_filer_%d_%s_%d'):format(ns, group or '', priority or 0)
  local types = ns_types[ns]
  if not types[name] then
    local props = { priority = priority or 0, combine = 1 }
    if group and group ~= '' then
      props.highlight = group
    end
    if next(call('prop_type_get', { name }, 1)) == nil then
      call('prop_type_add', { name, props }, 2)
    end
    types[name] = true
  end
  return name
end

local function buf_set_extmark(buf, ns, row, col, opts)
  buf = bufnr(buf)
  next_mark = next_mark + 1
  local lnum = row + 1
  if opts.virt_text then
    for _, chunk in ipairs(opts.virt_text) do
      local p = { type = prop_type(ns, chunk[2], opts.priority), bufnr = buf, text = chunk[1] }
      if opts.virt_text_pos == 'inline' then
        call('prop_add', { lnum, col + 1, p }, 3)
      else
        p.text_align = 'after'
        p.text_padding_left = 1
        call('prop_add', { lnum, 0, p }, 3)
      end
    end
  end
  if opts.virt_lines then
    for _, vl in ipairs(opts.virt_lines) do
      local text, group = {}, nil
      for _, chunk in ipairs(vl) do
        text[#text + 1] = chunk[1]
        group = group or chunk[2]
      end
      call('prop_add', { lnum, 0, { type = prop_type(ns, group, opts.priority), bufnr = buf,
        text = table.concat(text), text_align = 'below' } }, 3)
    end
  end
  if opts.hl_group and opts.end_col then
    if opts.end_col > col then
      call('prop_add', { lnum, col + 1, { type = prop_type(ns, opts.hl_group, opts.priority), bufnr = buf,
        end_col = opts.end_col + 1 } }, 3)
    end
  end
  return next_mark
end

local function buf_clear_namespace(buf, ns, s, e)
  buf = bufnr(buf)
  local types = {}
  for name in pairs(ns_types[ns] or {}) do
    types[#types + 1] = name
  end
  local n = line_count(buf)
  if #types == 0 or n == 0 or vfn.bufloaded(buf) == 0 then
    return
  end
  s, e = index(buf, s, n), index(buf, e, n)
  if e <= s then
    return
  end
  call('prop_remove', { { types = types, bufnr = buf, all = 1 }, s + 1, math.min(e, n) }, 3)
end

-- Options and variables, as vim.bo and the rest of Neovim.
local bools = {}
---@return boolean
local function is_bool(name)
  if bools[name] == nil then
    bools[name] = vfn['goda_filer#internal#host#is_bool'](name) == 1
  end
  return bools[name]
end

local function opt_value(name, v)
  if is_bool(name) then
    return v ~= 0 and v ~= false
  end
  return v
end

local function opt_arg(v)
  if type(v) == 'boolean' then
    return v and 1 or 0
  end
  return v
end

-- The popups of dialog(): buf -> win (win_findbuf() finds no popup).
local dialogs = {}

local function buf_opts(buf)
  return setmetatable({}, {
    __index = function(_, name)
      return opt_value(name, from_vim(vfn.getbufvar(bufnr(buf), '&' .. name)))
    end,
    __newindex = function(_, name, v)
      -- In a window that shows it, as Neovim (a FileType autocommand sets
      -- the options of that window: a popup of dialog() is one).
      local b = bufnr(buf)
      local win = b ~= current_buf() and (vfn.win_findbuf(b)[1] or dialogs[b])
      if win and vfn.win_gettype(win) ~= 'unknown' then
        in_win(win, function() let('&l:' .. name, opt_arg(v)) end)
      else
        call('setbufvar', { b, '&' .. name, opt_arg(v) }, 3)
      end
    end,
  })
end

local function win_opts(win, scope)
  return setmetatable({}, {
    __index = function(_, name)
      if name == 0 and not scope then
        return win_opts(win, 'l:')
      end
      local w = win == 0 and vfn.win_getid() or win
      return opt_value(name, from_vim(vfn.getwinvar(w, '&' .. name)))
    end,
    __newindex = function(_, name, v)
      win_call(win, function()
        let('&' .. (scope or '') .. name, opt_arg(v))
      end)
    end,
  })
end

local function indexed(make)
  return setmetatable({}, {
    __index = function(_, k)
      if type(k) == 'number' then
        return make(k)
      end
      return make(0)[k]
    end,
    __newindex = function(_, k, v)
      make(0)[k] = v
    end,
  })
end

local function scope_opts(prefix)
  return setmetatable({}, {
    __index = function(_, name)
      return opt_value(name, from_vim(eval('&' .. prefix .. name)))
    end,
    __newindex = function(_, name, v)
      let('&' .. prefix .. name, opt_arg(v))
    end,
  })
end

local gdict = eval('g:')
-- A global of Vim holds a Funcref only under a name with a capital (E704):
-- a Lua function set here is kept in Lua, and a Funcref of Vim script is
-- read from the name with a capital (g:Goda_filer_bufname for
-- goda_filer_bufname) when the name itself is not set.
local gfuncs = {}
local g = setmetatable({}, {
  __index = function(_, name)
    if gfuncs[name] then
      return gfuncs[name]
    end
    local x = gdict[name]
    if x == nil then
      x = gdict[(name:gsub('^%l', string.upper))]
      if vtype(x) ~= 'funcref' then
        return nil
      end
    end
    return from_vim(x)
  end,
  __newindex = function(_, name, v)
    gfuncs[name] = nil
    if type(v) == 'function' then
      gfuncs[name] = v
      cmd('unlet! g:' .. name)
    elseif v == nil then
      cmd('unlet! g:' .. name)
    else
      gdict[name] = to_vim(v)
    end
  end,
})

local b = indexed(function(buf)
  return setmetatable({}, {
    __index = function(_, name)
      return from_vim(vfn.getbufvar(bufnr(buf), name, nil))
    end,
    __newindex = function(_, name, v)
      call('setbufvar', { bufnr(buf), name, v }, 3)
    end,
  })
end)

local v = setmetatable({}, {
  __index = function(_, name)
    return from_vim(eval('v:' .. name))
  end,
  __newindex = function(_, name, val)
    let('v:' .. name, val)
  end,
})

local levels = { TRACE = 0, DEBUG = 1, INFO = 2, WARN = 3, ERROR = 4, OFF = 5 }

local function echo(chunks, history, opts)
  local text, group = {}, nil
  for _, c in ipairs(chunks) do
    text[#text + 1] = c[1]
    group = group or c[2]
  end
  local msg = table.concat(text)
  if opts and opts.err then
    group = group or 'ErrorMsg'
    gdict.goda_filer_host_msg = msg
    cmd('let v:errmsg = g:goda_filer_host_msg')
  end
  gdict.goda_filer_host_msg = msg
  cmd(('echohl %s | %s g:goda_filer_host_msg | echohl None'):format(group or 'None', history and 'echomsg' or 'echo'))
  gdict.goda_filer_host_msg = nil
end

local function notify(msg, level)
  local group = (level or 0) >= levels.ERROR and 'ErrorMsg' or (level or 0) >= levels.WARN and 'WarningMsg' or nil
  for line in (tostring(msg) .. '\n'):gmatch('(.-)\n') do
    echo({ { line, group } }, true, {})
  end
end

-- f from the main loop, as vim.schedule() of Neovim: a timer of Vim also
-- fires while a function of Vim script waits (:sleep, a request of
-- goda.vim), and f then waits for that function to end.
local function schedule(f)
  local function run()
    if vfn.expand('<stack>'):find('function ', 1, true) then
      vfn.timer_start(10, run)
      return
    end
    local ok, e = pcall(f)
    if not ok then
      notify(tostring(e), levels.ERROR)
    end
  end
  vfn.timer_start(0, run)
end

-- The popups of dialog(): win -> title.
local titles = {}

local diag_types = { [1] = 'ErrorMsg', [2] = 'WarningMsg', [3] = 'Comment', [4] = 'Comment' }
local diag_ns

---@type goda_filer.host.Api
local editor = {
  buf_get_lines = buf_get_lines,
  buf_set_lines = buf_set_lines,
  buf_line_count = line_count,
  buf_get_name = buf_get_name,
  buf_set_name = function(buf, name)
    buf_call(buf, function()
      cmd('keepalt file ' .. vfn.fnameescape(name))
    end)
  end,
  buf_is_valid = function(buf)
    return vfn.bufexists(bufnr(buf)) == 1
  end,
  buf_is_loaded = function(buf)
    return vfn.bufloaded(bufnr(buf)) == 1
  end,
  buf_delete = buf_delete,
  create_buf = create_buf,
  list_bufs = function()
    local out = {}
    for _, info in ipairs(fn.getbufinfo()) do
      out[#out + 1] = info.bufnr
    end
    return out
  end,
  buf_call = buf_call,
  buf_get_mark = function(buf, name)
    local pos = fn.getpos("'" .. name)
    if bufnr(buf) ~= current_buf() then
      pos = buf_call(buf, function() return fn.getpos("'" .. name) end)
    end
    return { pos[2], math.max(pos[3] - 1, 0) --[[@as integer]] }
  end,
  buf_get_keymap = function(buf, mode)
    return buf_call(buf, function()
      local out = {}
      for _, m in ipairs(fn.maplist()) do
        if m.buffer == 1 and (m.mode == mode or m.mode == ' ') then
          out[#out + 1] = { lhs = m.lhs, rhs = m.rhs }
        end
      end
      return out
    end)
  end,
  get_current_buf = current_buf,
  get_current_win = function()
    return vfn.win_getid()
  end,
  get_current_line = function()
    return vfn.getline('.')
  end,
  win_get_buf = function(win)
    return vfn.winbufnr(win == 0 and vfn.win_getid() or win)
  end,
  win_is_valid = function(win)
    return vfn.win_gettype(win) ~= 'unknown'
  end,
  win_close = win_close,
  win_call = win_call,
  list_wins = function()
    local out = {}
    for _, w in ipairs(fn.getwininfo()) do
      out[#out + 1] = w.winid
    end
    return out
  end,
  win_get_cursor = win_get_cursor,
  win_set_cursor = win_set_cursor,
  get_mode = function()
    return { mode = vfn.mode() }
  end,
  get_runtime_file = function(name, all)
    local found = fn.globpath(vfn.eval('&runtimepath'), name, 0, 1)
    return all and found or { found[1] }
  end,
  echo = echo,
  parse_cmd = parse_cmd,

  create_autocmd = create_autocmd,
  create_augroup = create_augroup,
  del_augroup_by_name = function(name)
    if vfn.exists('#' .. name) == 0 then
      error('E367: No such group: "' .. name .. '"', 0)
    end
    cmd('autocmd! ' .. name .. ' | augroup! ' .. name)
  end,
  exec_autocmds = exec_autocmds,
  get_autocmds = get_autocmds,

  create_namespace = create_namespace,
  buf_set_extmark = buf_set_extmark,
  buf_clear_namespace = buf_clear_namespace,
}

---@type goda_filer.host.Vars
local vars = {
  bo = indexed(buf_opts),
  wo = indexed(function(win) return win_opts(win) end),
  o = scope_opts(''),
  go = scope_opts('g:'),
  g = g,
  b = b,
  v = v,
  fn = fn,
  cmd = cmd,

  schedule = schedule,
  -- vim.notify when something set one (as in Neovim, a plugin may), else
  -- the message area.
  notify = function(msg, level)
    local f = rawget(vim, 'notify')
    if type(f) == 'function' and f ~= notify then
      return f(msg, level)
    end
    return notify(msg, level)
  end,
  levels = levels,
  NIL = NIL,
}

---@type goda_filer.host.Features
local features = {
  has_lsp = false,
  from_vim = from_vim,
  to_vim = to_vim,

  hl_default_link = function(name, link)
    cmd(('highlight default link %s %s'):format(name, link))
  end,
  base64_encode = L.base64_encode,
  base64_decode = L.base64_decode,
  diff_indices = function(a, b2)
    local function lines(s)
      local out = {}
      for l in s:gmatch('(.-)\n') do
        out[#out + 1] = l
      end
      return out
    end
    local out = {}
    for _, h in ipairs(call('diff', { lines(a), lines(b2), { output = 'indices' } }, 3)) do
      out[#out + 1] = {
        h.from_count > 0 and h.from_idx + 1 or h.from_idx, h.from_count,
        h.to_count > 0 and h.to_idx + 1 or h.to_idx, h.to_count,
      }
    end
    return out
  end,
  inspect = function(x)
    return L.inspect(x)
  end,
  normalize = function(path)
    return L.normalize(path)
  end,
  dir = function(path, opts)
    local depth = opts and opts.depth or 1
    local out = {}
    local kinds = { dir = 'directory', file = 'file', link = 'link', linkd = 'link', fifo = 'fifo', socket = 'socket',
      bdev = 'block', cdev = 'char' }
    local function walk(dir, prefix, level)
      local ok, entries = pcall(fn.readdirex, dir)
      if not ok then
        return
      end
      for _, e in ipairs(entries --[[@as table[] ]]) do
        local kind = kinds[e.type] or 'unknown'
        out[#out + 1] = { prefix .. e.name, kind }
        if kind == 'directory' and level < depth then
          walk(dir .. '/' .. e.name, prefix .. e.name .. '/', level + 1)
        end
      end
    end
    walk(path, '', 1)
    local i = 0
    return function()
      i = i + 1
      if out[i] then
        return out[i][1], out[i][2]
      end
    end
  end,
  -- listener_add() tells the changes by lines: {lnum, end, added, col}
  -- given as on_bytes() would tell them, as far as lines go (the byte
  -- columns and lengths are those of the first column, or 0). The listener
  -- ends when the buffer is unloaded (on_detach).
  watch_bytes = function(buf, on_bytes, on_detach)
    buf = bufnr(buf)
    if listeners[buf] then
      return true
    end
    -- The text before the change, for a change of lines in place.
    local before = from_vim(vfn.getbufline(buf, 1, '$'))
    local id = vfn.listener_add(function(vb, _, _, _, changes)
      local bn = tonumber(vb) --[[@as integer]]
      local tick = vfn.getbufvar(bn, 'changedtick')
      -- (the arguments of on_bytes(), but the first two)
      local function emit(...)
        on_bytes(nil, bn, ...)
      end
      changes = from_vim(changes)
      local now = from_vim(vfn.getbufline(bn, 1, '$'))
      local c = changes[1]
      if #changes == 1 and c.added == 0 and c['end'] - c.lnum > 1 and moved(before, now, c.lnum, c['end'] - 1) then
        -- Lines moved in it (:move tells a change of the lines): lines
        -- gone and lines come, as Neovim tells it.
        local n = c['end'] - c.lnum
        emit(tick, c.lnum - 1, 0, 0, n, 0, 0, 0, 0)
        emit(tick, c.lnum - 1, 0, 0, 0, 0, 0, n, 0)
        changes = {}
      end
      before = now
      for _, ch in ipairs(changes) do
        local row, old = ch.lnum - 1, ch['end'] - ch.lnum
        local new = old + ch.added
        if ch.added == 0 then
          for k = 0, old - 1 do
            emit(tick, row + k, k == 0 and ch.col - 1 or 0, 0, 0, 0, 0, 0, 0)
          end
        elseif old == 0 or new == 0 or ch.col <= 1 then
          emit(tick, row, 0, 0, old, 0, 0, new, 0)
        else
          -- Inside the first line (J): it stays, the others go and come.
          emit(tick, row, ch.col - 1, 0, old - 1, 0, 0, new - 1, 0)
        end
      end
    end, buf)
    if id <= 0 then
      return false
    end
    listeners[buf] = id
    create_autocmd('BufUnload', { buffer = buf, once = true, callback = function()
      if listeners[buf] == id then
        listeners[buf] = nil
        pcall(vfn.listener_remove, id)
        on_detach(nil, buf)
      end
    end })
    return true
  end,
  on_key = function() end,
  dialog = function(buf, title, width, height)
    local win = call('popup_create', { buf, {
      title = ' ' .. title .. ' ', border = {}, padding = { 0, 1, 0, 1 }, pos = 'center',
      minwidth = width, maxwidth = width, minheight = height, maxheight = height,
      mapping = 0, zindex = 200,
      filter = function(w, key)
        return vfn['goda_filer#internal#host#popup_key'](w, key)
      end,
    } }, 2)
    titles[win] = title
    dialogs[buf] = win
    return win
  end,
  dialog_footer = function(win, text)
    call('popup_setoptions', { win, { title = ' ' .. (titles[win] or '') .. ' · ' .. text .. ' ' } }, 2)
  end,
  filetype_match = function(path, buf)
    return buf_call(buf, function()
      local was = vfn.eval('&filetype')
      local ei = vfn.eval('&eventignore')
      cmd('set eventignore+=FileType')
      local ok = pcall(cmd, 'silent! doautocmd filetypedetect BufRead ' .. vfn.fnameescape(path))
      local ft = vfn.eval('&filetype')
      let('&l:filetype', was)
      let('&eventignore', ei)
      if ok and ft ~= '' and ft ~= was then
        return ft
      end
      return ft ~= '' and ft or nil
    end)
  end,
  open_external = function(path)
    local opener = vfn.has('mac') == 1 and 'open' or 'xdg-open'
    if vfn.executable(opener) ~= 1 then
      return nil, 'no ' .. opener
    end
    local job
    job = call('goda_filer#internal#host#job_start', { { opener, path }, {
      stoponexit = '', exit_cb = function() vfn['goda_filer#internal#host#job_done'](job) end } }, 2)
    if job < 0 then
      return nil, 'cannot start ' .. opener
    end
    return job
  end,
  buf_uri = function(buf)
    local name = buf_get_name(buf)
    if name:match('^%a[%w+.-]*:') then
      return name
    end
    return 'file://' .. name:gsub('[^%w/%-%._~]', function(c) return ('%%%02X'):format(c:byte()) end)
  end,
  lsp_attach = function() end,
  lsp_detach = function() end,
  lsp_stop_all = function() end,
  set_diagnostics = function(buf, list)
    diag_ns = diag_ns or create_namespace('goda_filer_diagnostics')
    buf_clear_namespace(buf, diag_ns, 0, -1)
    for _, d in ipairs(list) do
      pcall(buf_set_extmark, buf, diag_ns, d.lnum, d.col, { virt_text = { { '■ ' .. d.message,
        diag_types[d.severity or 1] or 'ErrorMsg' } }, virt_text_pos = 'eol' })
    end
  end,
}

local has_ffi, ffi = pcall(require, 'ffi')
if has_ffi then
  pcall(ffi.cdef, [[
    int open(const char *path, int flags, int mode);
    int close(int fd);
    unsigned int getuid(void);
    int kill(int pid, int sig);
    int utimes(const char *path, const void *times);
  ]])
end

local function sh(args)
  local out = fn.system(args)
  return vfn.eval('v:shell_error') == 0 and out or nil
end

---@return { type: string, uid: integer, mode: integer }?
local function stat(path, follow)
  local kind = vfn.getftype(follow and vfn.resolve(path) or path)
  if kind == '' then
    return nil
  end
  local out = sh(vfn.has('mac') == 1 and { 'stat', '-f', '%u %p', path } or { 'stat', '-c', '%u %f', path })
  local uid, mode = (out or ''):match('^(%d+) (%x+)')
  if vfn.has('mac') == 1 then
    mode = mode and tonumber(mode, 8)
  else
    mode = mode and tonumber(mode, 16)
  end
  return {
    type = ({ dir = 'directory', link = 'link' })[kind] or kind,
    uid = (tonumber(uid) or -1) --[[@as integer]],
    mode = mode or 0,
  }
end

local O_RDONLY, O_WRONLY, O_CREAT, O_APPEND = 0, 1, 64, 1024
if vfn.has('mac') == 1 then
  O_CREAT, O_APPEND = 512, 8
end

---@type goda_filer.host.Files
local files = {
  fs_open = function(path, flags, mode)
    if not has_ffi then
      return nil
    end
    local f = flags == 'r' and O_RDONLY or O_WRONLY + O_CREAT + O_APPEND
    local fd = ffi.C.open(path, f, mode)
    return fd >= 0 and fd or nil
  end,
  fs_close = function(fd)
    return has_ffi and ffi.C.close(fd) == 0 or nil
  end,
  fs_utime = function(path)
    if has_ffi then
      return ffi.C.utimes(path, nil) == 0 or nil
    end
    return sh({ 'touch', path }) ~= nil or nil
  end,
  fs_stat = function(path)
    return stat(path, true)
  end,
  fs_lstat = function(path)
    return stat(path, false)
  end,
  getuid = function()
    if has_ffi then
      return tonumber(ffi.C.getuid()) --[[@as integer]]
    end
    return tonumber(sh({ 'id', '-u' })) --[[@as integer]]
  end,
  kill = function(pid, sig)
    local n = sig == 'sigterm' and 15 or sig == 'sigkill' and 9 or tonumber(sig) or 0
    if has_ffi then
      return ffi.C.kill(pid, n) == 0 and 0 or 'ESRCH'
    end
    return sh({ 'kill', '-' .. n, tostring(pid) }) and 0 or 'ESRCH'
  end,
  spawn_detached = function(path, args, on_stdout, on_stderr, on_exit)
    local argv = { path }
    for _, a in ipairs(args) do
      argv[#argv + 1] = a
    end
    local job
    job = call('goda_filer#internal#host#job_start', { argv, {
      mode = 'raw', stoponexit = '',
      out_cb = function(_, data) on_stdout(data) end,
      err_cb = function(_, data) on_stderr(data) end,
      exit_cb = function(_, code)
        vfn['goda_filer#internal#host#job_done'](job)
        on_exit(code)
      end,
    } }, 2)
    if job < 0 then
      return nil
    end
    return {
      stop_reading = function()
        vfn['goda_filer#internal#host#job_stop_reading'](job)
      end,
      unref = function() end,
    }
  end,
  watch_dir = function(_, f)
    -- No events of the file system in Vim: a look every 2 seconds.
    vfn.timer_start(2000, function()
      local ok, e = pcall(f)
      if not ok then
        notify(tostring(e), levels.ERROR)
      end
    end, vim.dict({ ['repeat'] = -1 }))
    return true
  end,
}

-- The adapter, and what Vim script calls of it.
---@class goda_filer.host.Vim: goda_filer.Host
---@field _run fun(id: integer)
---@field _notify fun(msg: string, level?: integer)
---@field _luaeval fun(f: fun(a: any): any, a: any): any
---@field _au fun(id: integer)
local M = {} ---@diagnostic disable-line: missing-fields
for _, part in ipairs({ editor, vars, features, files }) do
  for k, x in pairs(part) do
    M[k] = x
  end
end

-- Run a function registered for a window or an autocommand (from Vim).
function M._run(id)
  local f = calls[id]
  if f then
    f()
  end
end

-- The Lua expression f of luaeval() (autoload/goda_filer/internal/host.vim),
-- on the Lua value of _A: its result, as Vim script takes it.
-- The messages, without vim.notify.
M._notify = notify

function M._luaeval(f, a)
  return to_vim(f(from_vim(a)))
end

function M._au(id)
  local a = autocmds[id]
  if not a then
    return
  end
  local ev = {
    id = id,
    event = a.event,
    buf = tonumber(vfn.expand('<abuf>')) or 0,
    match = vfn.expand('<amatch>'),
    file = vfn.expand('<afile>'),
    data = event_data,
  }
  local ok, r = pcall(a.callback, ev)
  if not ok then
    notify(tostring(r), levels.ERROR)
  end
end

return M
