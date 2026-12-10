-- The adapter of Vim (lua/goda_filer/host/meta.lua), on the Lua interface
-- of Vim (:help lua, Vim 9.2 or later with +lua): each field does
-- what meta.lua says, with what Vim has.
--
-- The values of Vim script reach Lua as userdata (vim.list, vim.dict,
-- funcref): every value to and from Vim goes through to_vim() and
-- from_vim(), so that the plugin sees Lua tables and functions, as in
-- Neovim. What Vim does not have:
--   - no client of language servers (has_lsp is false): a client of the
--     user's own connects to the server of the filer (User
--     GodaFilerLspAttach, goda_filer#lsp_info()); without the server
--     (g:goda_filer_lsp false) the problems are text properties after
--     their lines;
--   - the changes of the text are told by lines (listener_add()), not by
--     bytes: watch_lines() tells which lines changed, came and went, which
--     is what the hidden IDs are kept by;
--   - no ZZ detected (on_typed): a ZZ saves, and the window stays;
--   - no conceal by a text property: the IDs are hidden by the syntax only;
--   - the data of a User event reaches only the callbacks of this adapter.
--   - a global holds a Funcref only under a name with a capital (E704):
--     a Lua function set in g is kept in Lua, and g:Goda_filer_bufname is
--     read for goda_filer_bufname (:help goda-filer-vim).
---@type fun(t: table, i?: integer, j?: integer): ...
local unpack = unpack or table.unpack ---@diagnostic disable-line: deprecated

-- The values given, and their number n (table.pack of Lua 5.2; nil kept).
---@return table
local function pack(...)
  return { n = select('#', ...), ... }
end

-- The items of t from i to j, in a new table (no unpack(): LuaJIT returns
-- only some thousands of values).
---@return table
local function slice(t, i, j)
  local out = {}
  for k = i, j do
    out[#out + 1] = t[k]
  end
  return out
end
local L = require('goda_filer.host.lua')

local vfn = vim.fn
local vtype = vim.type
local eval = vim.eval

-- The value of v:null in Lua (a list keeps it in its place).
local NIL = setmetatable({}, { __name = 'goda_filer.NIL', __tostring = function () return 'vim.NIL' end })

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

from_vim = function (v)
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
    return function (...)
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
  return function (...)
    local n = select('#', ...)
    local args = { ... }
    for i = 1, n do
      args[i] = from_vim(args[i])
    end
    return to_vim(f(unpack(args, 1, n)))
  end
end

to_vim = function (v)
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
  __index = function (t, name)
    local f = function (...)
      return call(name, { ... }, select('#', ...))
    end
    rawset(t, name, f)
    return f
  end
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
  local id = register(function ()
    res = pack(pcall(f))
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
  return unpack(res, 2, res.n)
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
  -- The sizes of the windows are kept: 'equalalways' off for the split and
  -- the close, and the sizes of before put back.
  -- The window before it (CTRL-W p) too.
  local was, prev = vfn.win_getid(), vfn.win_getid(vfn.winnr('#'))
  local sizes, count = vfn.winrestcmd(), vfn.winnr('$')
  local ea = vfn.eval('&equalalways')
  local function equalalways(v)
    cmd('noautocmd let &equalalways = ' .. v)
  end
  equalalways(0)
  local split = pcall(cmd, 'noautocmd keepalt keepjumps botright 1split')
  equalalways(ea)
  if not split then
    local unloaded = vfn.bufloaded(buf) == 0
    local popup = vfn.popup_create(buf, vim.dict({ hidden = 1 }))
    local tick = vfn.getbufvar(buf, 'changedtick')
    local r = pack(pcall(in_win, popup, f))
    vfn.popup_close(popup)
    -- Unloaded again, as by the split below.
    if unloaded and vfn.bufloaded(buf) == 1 and vfn.getbufvar(buf, 'changedtick') == tick
      and vfn.getbufvar(buf, '&modified') == 0 and #fn.win_findbuf(buf) == 0 then
      pcall(cmd, 'noautocmd bunload ' .. buf)
    end
    if not r[1] then
      error(r[2], 0)
    end
    return unpack(r, 2, r.n)
  end
  local tmp = vfn.win_getid()
  -- An unloaded buffer is loaded here with no autocommand (no BufReadCmd):
  -- unloaded again after, unless f changed it.
  local unloaded, tick = vfn.bufloaded(buf) == 0, nil
  local r = pack(pcall(function ()
      -- (silent!: entering a buffer whose file is gone says E211, though it
      -- is entered)
      -- (the question of a swap file left, E325, not asked: unseen, it would
      -- wait for a key)
      local shm = vfn.eval('&shortmess')
      cmd('noautocmd set shortmess+=A')
      pcall(cmd, 'noautocmd silent! keepalt keepjumps buffer! ' .. buf)
      cmd('noautocmd let &shortmess = ' .. vfn.string(shm))
      if current_buf() ~= buf then
        error('goda-filer: cannot show the buffer ' .. buf, 0)
      end
      tick = vfn.getbufvar(buf, 'changedtick')
      return f()
    end))
  local n = vfn.win_id2win(tmp)
  if n > 0 then
    -- Else not unloaded by the close, with 'nohidden': it was not hidden.
    local bh = vfn.getbufvar(buf, '&bufhidden')
    local keep = (unloaded and vfn.getbufvar(buf, 'changedtick') == tick and vfn.getbufvar(buf, '&modified') == 0)
      and 'unload'
      or 'hide'
    local set = vfn.bufexists(buf) == 1 and (bh == '' or keep == 'unload')
    if set then
      vfn.setbufvar(buf, '&bufhidden', keep)
    end
    equalalways(0)
    pcall(cmd, 'noautocmd ' .. n .. 'close!')
    equalalways(ea)
    if set and vfn.bufexists(buf) == 1 then
      vfn.setbufvar(buf, '&bufhidden', bh)
    end
  end
  if prev ~= 0 and prev ~= was and vfn.win_id2win(prev) > 0 then
    pcall(cmd, 'noautocmd call win_gotoid(' .. prev .. ')')
  end
  if vfn.win_id2win(was) > 0 then
    pcall(cmd, 'noautocmd call win_gotoid(' .. was .. ')')
  end
  if vfn.winnr('$') == count then
    pcall(cmd, sizes)
  end
  if not r[1] then
    error(r[2], 0)
  end
  return unpack(r, 2, r.n)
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

-- Whether the lines of now from s to e (from 1) are those of before in that
-- range, each as many times.
---@return boolean
local function same_lines(before, now, s, e)
  local count = {}
  for i = s, e do
    local l = before[i] or ''
    count[l] = (count[l] or 0) + 1
  end
  for i = s, e do
    local l = now[i] or ''
    local c = count[l]
    if not c or c == 0 then
      return false
    end
    count[l] = c - 1
  end
  return true
end

-- Whether lines of now from s to e (from 1) were moved: the same lines in
-- another order (:move, :sort), or a line more like another line of before
-- in that range than the line it took the place of (lines moved and
-- changed; this only up to 200 lines, a change of more is taken as changes
-- in place).
---@return boolean
local function moved(before, now, s, e)
  if same_lines(before, now, s, e) then
    for i = s, e do
      if before[i] ~= now[i] then
        return true
      end
    end
    return false
  end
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

-- A change listener_add() tells.
---@class goda_filer.host.vim.Change
---@field lnum    integer
---@field ["end"] integer
---@field added   integer
---@field col     integer

-- The buffers watched by watch_lines(): buf -> the listener.
local listeners = {}

local function get_lines(buf, first, last)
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
  last = math.min(last or n, n)
  if last < first then
    return {}
  end
  return from_vim(vfn.getbufline(buf, first, last))
end

local function set_lines(buf, first, last, lines)
  buf = bufnr(buf)
  local n = line_count(buf)
  local s = math.min(first - 1, n)
  local e = math.min(math.max(last or n, s), n)
  -- As one change: the lines replaced by the new ones, then the rest put
  -- in or taken out.
  local k = math.min(e - s, #lines) --[[@as integer]]
  if k > 0 then
    local r = call('setbufline', { buf, s + 1, slice(lines, 1, k) }, 3)
    if r ~= 0 then
      error('E21: Cannot make changes, \'modifiable\' is off', 0)
    end
  end
  if #lines > k then
    local r = call('appendbufline', { buf, s + k, slice(lines, k + 1, #lines) }, 3)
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

local function buf_name(buf)
  local name = vfn.bufname(bufnr(buf))
  if name == '' or name:match('^%a[%w+.-]*://') then
    return name
  end
  return vfn.fnamemodify(name, ':p')
end

local function new_buf(scratch)
  local buf = vfn.bufadd('')
  vfn.bufload(buf)
  vfn.setbufvar(buf, '&buflisted', scratch and 0 or 1)
  if scratch then
    vfn.setbufvar(buf, '&buftype', 'nofile')
    vfn.setbufvar(buf, '&bufhidden', 'hide')
    vfn.setbufvar(buf, '&swapfile', 0)
  end
  return buf
end

local function cursor(win)
  if win == 0 then
    return vfn.line('.'), vfn.col('.') - 1
  end
  local pos = vfn.getcurpos(win)
  return pos[2], pos[3] - 1
end

local function set_cursor(win, lnum, col)
  win_call(win, function ()
    if lnum < 1 or lnum > vfn.line('$') then
      error('Cursor position outside buffer', 0)
    end
    vfn.cursor(lnum, col + 1)
  end)
end

local function close_win(win)
  if vfn.win_gettype(win) == 'popup' then
    vfn.popup_close(win)
    return
  end
  local nr = vfn.win_id2win(win)
  if nr == 0 then
    error('Invalid window id: ' .. tostring(win), 0)
  end
  cmd(nr .. 'close!')
end

-- The command modifiers (:help :command-modifiers), skipped as
-- nvim_parse_cmd() does.
local modifiers = {}
for _, m in ipairs({
  'aboveleft',
  'belowright',
  'botright',
  'browse',
  'confirm',
  'filter',
  'hide',
  'horizontal',
  'keepalt',
  'keepjumps',
  'keepmarks',
  'keeppatterns',
  'leftabove',
  'legacy',
  'lockmarks',
  'noautocmd',
  'noswapfile',
  'rightbelow',
  'sandbox',
  'silent',
  'tab',
  'topleft',
  'unsilent',
  'verbose',
  'vertical',
  'vim9cmd'
}) do
  modifiers[m] = true
end

local function command_name(line)
  local rest = line
  local full, after = '', '' ---@type string, string
  while true do
    rest = rest:gsub('^[%s:]*', '')
    -- A range (or the count of :tab and :verbose).
    rest = rest:gsub("^[%d%.%$%%,;'<>+%-]*", ''):gsub('^%s*', '')
    local name, tail = rest:match('^(%a+)(.*)$')
    if not name then
      error('Parsing command-line: not a command', 0)
    end
    after = tail
    full = vfn.fullcommand(name)
    if full == '' then
      error('Parsing command-line: E492: Not an editor command: ' .. line, 0)
    end
    if not modifiers[full] then
      break
    end
    -- :silent! and :filter /pat/ take more before the command.
    rest = after:gsub('^!', '')
    if full == 'filter' then
      rest = rest:gsub('^%s*(%p).-%1', '', 1)
    end
  end
  local next = ''
  local bar = after:find('|', 1, true)
  if bar then
    next = after:sub(bar + 1):gsub('^%s*', '')
  end
  return full, next
end

-- Autocommands: by number, run by _au(). The data of a User event, for
-- the callbacks.
local autocmds = {}
local event_data

local function augroup(name)
  cmd('augroup ' .. name .. ' | autocmd! | augroup END')
  return name
end

local function autocmd(events, opts)
  if type(events) == 'string' then
    events = { events }
  end
  local id
  for _, event in ipairs(events) do
    id = register(nil)
    calls[id] = nil
    autocmds[id] = { event = event, callback = opts.callback }
    local entry = {
      event = event,
      cmd = 'lua require("goda_filer.host.vim")._au(' .. id .. ')',
      once = opts.once and 1 or 0,
      nested = opts.nested and 1 or 0
    }
    entry.group = opts.group
    if opts.buffer then
      entry.bufnr = bufnr(opts.buffer)
    else
      entry.pattern = opts.pattern or '*'
    end
    if call('autocmd_add', { { entry } }, 1) ~= true then
      error('cannot add the autocommand ' .. event, 0)
    end
  end
end

local function fire_user(pattern, data)
  if vfn.exists('#User#' .. pattern) == 0 then
    return
  end
  local was = event_data
  event_data = data
  local ok, e = pcall(cmd, 'doautocmd <nomodeline> User ' .. vfn.fnameescape(pattern))
  event_data = was
  if not ok then
    error(e, 0)
  end
end

local function autocmd_patterns(event)
  local out = {}
  for _, a in ipairs(call('autocmd_get', { { event = event } }, 1)) do
    out[#out + 1] = { buflocal = a.bufnr ~= nil, pattern = a.pattern }
  end
  return out
end

-- Text properties for the marks of a namespace: a type for each
-- namespace, highlight and priority.
local namespaces, next_ns = {}, 0
local ns_types = {}
local function namespace(name)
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

local function add_prop(buf, ns, lnum, col, props, group, priority)
  props.type = prop_type(ns, group, priority)
  props.bufnr = bufnr(buf)
  call('prop_add', { lnum, col, props }, 3)
end

local function mark_highlight(buf, ns, lnum, col, end_col, group, priority)
  if end_col > col then
    add_prop(buf, ns, lnum, col + 1, { end_col = end_col + 1 }, group, priority)
  end
end

local function mark_inline(buf, ns, lnum, col, chunks, priority)
  for _, c in ipairs(chunks) do
    add_prop(buf, ns, lnum, col + 1, { text = c[1] }, c[2], priority)
  end
end

local function mark_after(buf, ns, lnum, chunks, priority)
  for _, c in ipairs(chunks) do
    add_prop(buf, ns, lnum, 0, { text = c[1], text_align = 'after', text_padding_left = 1 }, c[2], priority)
  end
end

local function mark_below(buf, ns, lnum, chunks)
  local text, group = {}, nil
  for _, c in ipairs(chunks) do
    text[#text + 1] = c[1]
    group = group or c[2]
  end
  add_prop(buf, ns, lnum, 0, { text = table.concat(text), text_align = 'below' }, group, 0)
end

local function clear_marks(buf, ns)
  buf = bufnr(buf)
  local types = {}
  for name in pairs(ns_types[ns] or {}) do
    types[#types + 1] = name
  end
  local n = line_count(buf)
  if #types == 0 or n == 0 or vfn.bufloaded(buf) == 0 then
    return
  end
  call('prop_remove', { { types = types, bufnr = buf, all = 1 }, 1, n }, 3)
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
    __index = function (_, name)
      return opt_value(name, from_vim(vfn.getbufvar(bufnr(buf), '&' .. name)))
    end,
    __newindex = function (_, name, v)
      -- In a window that shows it, as Neovim (a FileType autocommand sets
      -- the options of that window: a popup of dialog() is one).
      local b = bufnr(buf)
      local win = b ~= current_buf() and (vfn.win_findbuf(b)[1] or dialogs[b])
      if win and vfn.win_gettype(win) ~= 'unknown' then
        in_win(win, function () let('&l:' .. name, opt_arg(v)) end)
      else
        call('setbufvar', { b, '&' .. name, opt_arg(v) }, 3)
      end
    end
  })
end

local function win_opts(win, scope)
  return setmetatable({}, {
    __index = function (_, name)
      if name == 0 and not scope then
        return win_opts(win, 'l:')
      end
      local w = win == 0 and vfn.win_getid() or win
      return opt_value(name, from_vim(vfn.getwinvar(w, '&' .. name)))
    end,
    __newindex = function (_, name, v)
      win_call(win, function ()
        let('&' .. (scope or '') .. name, opt_arg(v))
      end)
    end
  })
end

local function indexed(make)
  return setmetatable({}, {
    __index = function (_, k)
      if type(k) == 'number' then
        return make(k)
      end
      return make(0)[k]
    end,
    __newindex = function (_, k, v)
      make(0)[k] = v
    end
  })
end

local function scope_opts(prefix)
  return setmetatable({}, {
    __index = function (_, name)
      return opt_value(name, from_vim(eval('&' .. prefix .. name)))
    end,
    __newindex = function (_, name, v)
      let('&' .. prefix .. name, opt_arg(v))
    end
  })
end

local gdict = eval('g:')
-- A global of Vim holds a Funcref only under a name with a capital (E704):
-- a Lua function set here is kept in Lua, and a Funcref of Vim script is
-- read from the name with a capital (g:Goda_filer_bufname for
-- goda_filer_bufname) when the name itself is not set.
local gfuncs = {}
local g = setmetatable({}, {
  __index = function (_, name)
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
  __newindex = function (_, name, v)
    gfuncs[name] = nil
    if type(v) == 'function' then
      gfuncs[name] = v
      cmd('unlet! g:' .. name)
    elseif v == nil then
      cmd('unlet! g:' .. name)
    else
      gdict[name] = to_vim(v)
    end
  end
})

local b = indexed(function (buf)
  return setmetatable({}, {
    __index = function (_, name)
      return from_vim(vfn.getbufvar(bufnr(buf), name, nil))
    end,
    __newindex = function (_, name, v)
      call('setbufvar', { bufnr(buf), name, v }, 3)
    end
  })
end)

local v = setmetatable({}, {
  __index = function (_, name)
    return from_vim(eval('v:' .. name))
  end,
  __newindex = function (_, name, val)
    let('v:' .. name, val)
  end
})

local levels = { TRACE = 0, DEBUG = 1, INFO = 2, WARN = 3, ERROR = 4, OFF = 5 }

local function echo(text, opts, group)
  local history = opts and opts.history
  if opts and opts.error then
    group = group or 'ErrorMsg'
    history = true
    gdict.goda_filer_host_msg = text
    cmd('let v:errmsg = g:goda_filer_host_msg')
  end
  gdict.goda_filer_host_msg = text
  if not history then
    cmd('redraw')
  end
  cmd(('echohl %s | %s g:goda_filer_host_msg | echohl None'):format(group or 'None', history and 'echomsg' or 'echo'))
  gdict.goda_filer_host_msg = nil
end

local function notify(msg, level)
  local group = (level or 0) >= levels.ERROR and 'ErrorMsg' or (level or 0) >= levels.WARN and 'WarningMsg' or nil
  for line in (tostring(msg) .. '\n'):gmatch('(.-)\n') do
    echo(line, { history = true }, group)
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

-- f as schedule() runs it, ms milliseconds from now.
local function defer(ms, f)
  vfn.timer_start(ms, function () schedule(f) end)
end

-- The popups of dialog(): win -> title.
local titles = {}

local diag_types = { [1] = 'ErrorMsg', [2] = 'WarningMsg', [3] = 'Comment', [4] = 'Comment' }
local diag_ns

---@type goda_filer.host.Api
local editor = {
  get_lines = get_lines,
  set_lines = set_lines,
  line_count = line_count,
  buf_name = buf_name,
  set_buf_name = function (buf, name)
    buf_call(buf, function ()
      cmd('silent keepalt file ' .. vfn.fnameescape(name))
    end)
  end,
  buf_valid = function (buf)
    return vfn.bufexists(bufnr(buf)) == 1
  end,
  buf_loaded = function (buf)
    return vfn.bufloaded(bufnr(buf)) == 1
  end,
  wipe_buf = function (buf)
    cmd('bwipeout! ' .. bufnr(buf))
  end,
  new_buf = new_buf,
  list_bufs = function ()
    local out = {}
    for _, info in ipairs(fn.getbufinfo()) do
      out[#out + 1] = info.bufnr
    end
    return out
  end,
  buf_call = buf_call,
  mark = function (buf, name)
    if bufnr(buf) ~= current_buf() then
      return buf_call(buf, function () return vfn.line("'" .. name) end)
    end
    return vfn.line("'" .. name)
  end,
  buf_maps = function (buf, mode)
    return buf_call(buf, function ()
      local out = {}
      for _, m in ipairs(fn.maplist()) do
        if m.buffer == 1 and (m.mode == mode or m.mode == ' ') then
          out[#out + 1] = { lhs = m.lhs, rhs = m.rhs }
        end
      end
      return out
    end)
  end,
  current_buf = current_buf,
  current_line = function ()
    return vfn.getline('.')
  end,

  current_win = function ()
    return vfn.win_getid()
  end,
  win_buf = function (win)
    return vfn.winbufnr(win == 0 and vfn.win_getid() or win)
  end,
  win_valid = function (win)
    return vfn.win_gettype(win) ~= 'unknown'
  end,
  close_win = close_win,
  win_call = win_call,
  list_wins = function ()
    local out = {}
    for _, w in ipairs(fn.getwininfo()) do
      out[#out + 1] = w.winid
    end
    return out
  end,
  cursor = cursor,
  set_cursor = set_cursor,
  mode = function ()
    return vfn.mode()
  end,
  runtime_files = function (pattern)
    return fn.globpath(vfn.eval('&runtimepath'), pattern, 0, 1)
  end,

  echo = function (text, opts)
    echo(text, opts)
  end,
  command_name = command_name,

  autocmd = autocmd,
  augroup = augroup,
  del_augroup = function (name)
    if vfn.exists('#' .. name) == 0 then
      error('E367: No such group: "' .. name .. '"', 0)
    end
    cmd('autocmd! ' .. name .. ' | augroup! ' .. name)
  end,
  fire_user = fire_user,
  autocmd_patterns = autocmd_patterns,

  namespace = namespace,
  clear_marks = clear_marks,
  mark_hide = function () end,
  mark_highlight = mark_highlight,
  mark_inline = mark_inline,
  mark_after = mark_after,
  mark_below = mark_below
}

---@type goda_filer.host.Vars
local vars = {
  bo = indexed(buf_opts),
  wo = indexed(function (win) return win_opts(win) end),
  o = scope_opts(''),
  go = scope_opts('g:'),
  g = g,
  b = b,
  v = v,
  fn = fn,
  cmd = cmd,

  schedule = schedule,
  defer = defer,
  -- vim.notify when something set one (as in Neovim, a plugin may), else
  -- the message area.
  notify = function (msg, level)
    local f = rawget(vim, 'notify')
    if type(f) == 'function' and f ~= notify then
      return f(msg, level)
    end
    return notify(msg, level)
  end,
  levels = levels,
  NIL = NIL
}

---@type goda_filer.host.Features
local features = {
  has_lsp = false,

  hl_default_link = function (name, link)
    cmd(('highlight default link %s %s'):format(name, link))
  end,
  base64_encode = L.base64_encode,
  base64_decode = L.base64_decode,
  diff_indices = function (a, b2)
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
        h.to_count > 0 and h.to_idx + 1 or h.to_idx, h.to_count
      }
    end
    return out
  end,
  inspect = function (x)
    return L.inspect(x)
  end,
  normalize = function (path)
    return L.normalize(path)
  end,
  dir = function (path, opts)
    local depth = opts and opts.depth or 1
    local out = {}
    local kinds = {
      dir = 'directory',
      file = 'file',
      link = 'link',
      linkd = 'link',
      fifo = 'fifo',
      socket = 'socket',
      bdev = 'block',
      cdev = 'char'
    }
    local function walk(dir, prefix, level)
      local ok, entries = pcall(fn.readdirex, dir)
      if not ok then
        return
      end
      for _, e in ipairs(
        entries --[[@as table[] ]]
      ) do
        local kind = kinds[e.type] or 'unknown'
        out[#out + 1] = { prefix .. e.name, kind }
        if kind == 'directory' and level < depth then
          walk(dir .. '/' .. e.name, prefix .. e.name .. '/', level + 1)
        end
      end
    end
    walk(path, '', 1)
    local i = 0
    return function ()
      i = i + 1
      if out[i] then
        return out[i][1], out[i][2]
      end
    end
  end,
  -- listener_add() tells the changes by lines: {lnum, end, added, col}.
  -- The listener ends when the buffer is unloaded (on_detach).
  watch_lines = function (buf, on_change, on_detach)
    buf = bufnr(buf)
    if listeners[buf] then
      return true
    end
    -- The text before the change, for a change of lines in place.
    local before = from_vim(vfn.getbufline(buf, 1, '$'))
    local id = vfn.listener_add(function (vb, _, _, _, changes)
      local bn = tonumber(vb) --[[@as integer]]
      changes = from_vim(changes) ---@type goda_filer.host.vim.Change[]
      local now = from_vim(vfn.getbufline(bn, 1, '$'))
      local c = changes[1] or { lnum = 0, ['end'] = 0, added = -1, col = 0 }
      if #changes == 1 and c.added == 0 and c['end'] - c.lnum > 1 and moved(before, now, c.lnum, c['end'] - 1) then
        -- Lines moved in it (:move tells a change of the lines): lines
        -- gone and lines come.
        local n = c['end'] - c.lnum
        on_change(bn, c.lnum, false, n, 0)
        on_change(bn, c.lnum, false, 0, n)
        changes = {}
      end
      before = now
      for _, ch in ipairs(changes) do
        local old = (ch['end'] - ch.lnum) --[[@as integer]]
        local new = (old + ch.added) --[[@as integer]]
        if ch.added == 0 then
          for k = 0, old - 1 do
            on_change(bn, ch.lnum + k, true, 0, 0)
          end
        elseif old == 0 or new == 0 or ch.col <= 1 then
          on_change(bn, ch.lnum, false, old, new)
        else
          -- Inside the first line (J): it stays, the others go and come.
          on_change(bn, ch.lnum, true, old - 1, new - 1)
        end
      end
    end, buf)
    if id <= 0 then
      return false
    end
    listeners[buf] = id
    autocmd('BufUnload', {
      buffer = buf,
      once = true,
      callback = function ()
        if listeners[buf] == id then
          listeners[buf] = nil
          pcall(vfn.listener_remove, id)
          on_detach(buf)
        end
      end
    })
    return true
  end,
  on_typed = function () end,
  setlocal = function (win, name, value)
    win_call(win, function () let('&l:' .. name, opt_arg(value)) end)
  end,
  dialog = function (buf, title, width, height, on_close, asked)
    local win
    -- Come by itself: the keys of Normal mode only, and the maps of the
    -- other modes kept ('mapping' off stops them in every mode).
    local function mapping()
      -- (not while a key of the popup runs in it: :normal is Normal mode)
      if vfn.win_gettype(win) == 'popup' and vfn.win_getid() ~= win then
        local m = vfn.mode(1)
        local normal = m == 'n' or m == 'nt'
        vfn.popup_setoptions(win, vim.dict({ mapping = normal and 0 or 1 }))
        if normal then
          cmd('call feedkeys("\\<Ignore>", "n")')
        end
      end
    end
    win = call('popup_create', {
      buf,
      {
        title = ' ' .. title .. ' ',
        border = {},
        padding = { 0, 1, 0, 1 },
        pos = 'center',
        minwidth = width,
        maxwidth = width,
        minheight = height,
        maxheight = math.max(height, vfn.eval('&lines') - 6),
        -- (wrapped: a popup does not scroll sideways)
        mapping = 0,
        zindex = 200,
        filtermode = asked and 'a' or 'n',
        wrap = 1,
        -- (closed by popup_close() or CTRL-C)
        callback = function ()
          titles[win], dialogs[buf] = nil, nil
          if not asked then
            pcall(cmd, 'autocmd! goda_filer_dialog_' .. win)
            pcall(cmd, 'augroup! goda_filer_dialog_' .. win)
          end
          schedule(on_close)
          -- (the next key after it is mapped again)
          cmd('call feedkeys("\\<Ignore>", "n")')
        end,
        filter = function (w, key)
          -- (Insert mode for one command, CTRL-O: not Normal mode)
          if not asked and vfn.mode(1):sub(1, 2) == 'ni' then
            return false
          end
          return vfn['goda_filer#internal#host#popup_key'](w, key)
        end
      }
    }, 2
    )
    titles[win] = title
    dialogs[buf] = win
    if asked then
      -- Vim decided whether to map the next key before the popup came (from
      -- a timer): that key is taken again, now unmapped ('mapping' off).
      cmd('call feedkeys("\\<Ignore>", "n")')
    else
      autocmd('ModeChanged', { group = augroup('goda_filer_dialog_' .. win), callback = mapping })
      mapping()
    end
    return win
  end,
  dialog_footer = function (win, text)
    -- (no footer in a popup: in the title, which the popup is widened for)
    local title = ' ' .. (titles[win] or '') .. ' · ' .. text .. ' '
    local width = math.min(vfn.strdisplaywidth(title) - 2, vfn.eval('&columns') - 6)
    local opts = { title = title }
    if width > vfn.popup_getoptions(win).minwidth then
      opts.minwidth, opts.maxwidth = width, width
    end
    call('popup_setoptions', { win, opts }, 2)
  end,
  filetype_match = function (path, buf)
    return buf_call(buf, function ()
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
  open_external = function (path)
    local opener = vfn.has('mac') == 1 and 'open' or 'xdg-open'
    if vfn.executable(opener) ~= 1 then
      return nil, 'no ' .. opener
    end
    local job
    job = call('goda_filer#internal#host#job_start', {
      { opener, path },
      {
        stoponexit = '',
        exit_cb = function () vfn['goda_filer#internal#host#job_done'](job) end
      }
    }, 2
    )
    if job < 0 then
      return nil, 'cannot start ' .. opener
    end
    return job
  end,
  buf_uri = function (buf)
    local name = buf_name(buf)
    if name:match('^%a[%w+.-]*:') then
      return name
    end
    return 'file://' .. name:gsub('[^%w/%-%._~]', function (c) return ('%%%02X'):format(c:byte()) end)
  end,
  lsp_attach = function () end,
  lsp_detach = function () end,
  lsp_stop_all = function () end,
  set_diagnostics = function (buf, list)
    diag_ns = diag_ns or namespace('goda_filer_diagnostics')
    clear_marks(buf, diag_ns)
    for _, d in ipairs(list) do
      pcall(
        mark_after, buf, diag_ns, d.lnum, { { '■ ' .. d.message, diag_types[d.severity or 1] or 'ErrorMsg' } },
        0
      )
    end
  end
}

local has_ffi, ffi = pcall(require, 'ffi')
if has_ffi then
  pcall(
    ffi.cdef,
    [[
    int open(const char *path, int flags, int mode);
    int close(int fd);
    unsigned int getuid(void);
    int kill(int pid, int sig);
    int utimes(const char *path, const void *times);
  ]]
  )
end

-- The output of the command args (each quoted: system() takes a list only
-- after Vim 9.2), or nil when it fails.
local function sh(args)
  local words = {}
  for i, a in ipairs(args) do
    words[i] = vfn.shellescape(a)
  end
  local out = fn.system(table.concat(words, ' '))
  return vfn.eval('v:shell_error') == 0 and out or nil
end

---@return { type: string, uid: integer, mode: integer }?
local function stat(path, follow)
  local kind = vfn.getftype(follow and vfn.resolve(path) or path)
  if kind == '' then
    return nil
  end
  local args = { 'stat' }
  if follow then
    args[#args + 1] = '-L'
  end
  for _, a in ipairs(vfn.has('mac') == 1 and { '-f', '%u %p' } or { '-c', '%u %f' }) do
    args[#args + 1] = a
  end
  args[#args + 1] = path
  local out = sh(args)
  local uid, mode = (out or ''):match('^(%d+) (%x+)')
  if vfn.has('mac') == 1 then
    mode = mode and tonumber(mode, 8)
  else
    mode = mode and tonumber(mode, 16)
  end
  return {
    type = ({ dir = 'directory', link = 'link' })[kind] or kind,
    uid = (tonumber(uid) or -1) --[[@as integer]],
    mode = mode or 0
  }
end

local O_RDONLY, O_WRONLY, O_CREAT, O_APPEND = 0, 1, 64, 1024
if vfn.has('mac') == 1 then
  O_CREAT, O_APPEND = 512, 8
end

---@type goda_filer.host.Files
local files = {
  stat = function (path)
    return stat(path, true)
  end,
  lstat = function (path)
    return stat(path, false)
  end,
  locked = function (path)
    if not has_ffi then
      return nil
    end
    local fd = ffi.C.open(path, O_RDONLY, 0)
    if fd < 0 then
      return false
    end
    local held = L.flock_held(fd)
    ffi.C.close(fd)
    return held
  end,
  touch = function (path)
    if has_ffi then
      local fd = ffi.C.open(path, O_WRONLY + O_CREAT + O_APPEND, 384) -- 0600
      if fd < 0 then
        return false
      end
      ffi.C.close(fd)
      return ffi.C.utimes(path, nil) == 0
    end
    if not sh({ 'touch', path }) then
      return false
    end
    vfn.setfperm(path, 'rw-------')
    return true
  end,
  getuid = function ()
    if has_ffi then
      return tonumber(ffi.C.getuid()) --[[@as integer]]
    end
    return tonumber(sh({ 'id', '-u' })) --[[@as integer]]
  end,
  kill = function (pid, sig)
    local n = sig == 'sigterm' and 15 or sig == 'sigkill' and 9 or tonumber(sig) or 0
    if has_ffi then
      return ffi.C.kill(pid, n) == 0 and 0 or 'ESRCH'
    end
    return sh({ 'kill', '-' .. n, tostring(pid) }) and 0 or 'ESRCH'
  end,
  spawn_detached = function (path, args, on_stdout, on_stderr, on_exit)
    local argv = { path }
    for _, a in ipairs(args) do
      argv[#argv + 1] = a
    end
    local job
    job = call('goda_filer#internal#host#job_start', {
      argv,
      {
        mode = 'raw',
        stoponexit = '',
        out_cb = function (_, data) on_stdout(data) end,
        err_cb = function (_, data) on_stderr(data) end,
        exit_cb = function (_, code)
          vfn['goda_filer#internal#host#job_done'](job)
          on_exit(code)
        end
      }
    }, 2
    )
    if job < 0 then
      return nil
    end
    return {
      stop_reading = function ()
        vfn['goda_filer#internal#host#job_stop_reading'](job)
      end,
      unref = function () end
    }
  end,
  watch_dir = function (dir, f)
    -- No events of the file system in Vim: a look at the names in dir
    -- every 2 seconds, f when they changed.
    local function names()
      local ok, list = pcall(fn.readdir, dir)
      return ok
        and table.concat(
          list --[[@as string[] ]],
          '\n'
        ) or nil
    end
    local last = names()
    vfn.timer_start(2000, function ()
      local now = names()
      if now == last then
        return
      end
      last = now
      local ok, e = pcall(f)
      if not ok then
        notify(tostring(e), levels.ERROR)
      end
    end, vim.dict({ ['repeat'] = -1 })
    )
    return true
  end
}

-- The adapter, and what Vim script calls of it.
---@class goda_filer.host.Vim: goda_filer.Host
---@field _run     fun(id: integer)
---@field _notify  fun(msg: string, level?: integer)
---@field _luaeval fun(f: fun(a: any): any, a: any): any
---@field _au      fun(id: integer)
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
    data = event_data
  }
  local ok, r = pcall(a.callback, ev)
  if not ok then
    notify(tostring(r), levels.ERROR)
  end
end

return M
