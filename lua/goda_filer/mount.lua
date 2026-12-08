-- goda-filer.vim: mount a root in the local file system, so that an
-- application of the OS opens an entry that has no local path (a file of an
-- rclone remote, of an archive, of a commit). :help goda-filer-mount
--
-- It is a plugin, not the core: the binary of the configuration serves the
-- mounts when its main calls mount.Run (plugins/mount), and this module uses
-- only the public functions of the core. It only
-- gives functions: which root to mount, and how long to keep it, are for
-- the caller to say, every time (there is no default and no key).
--
-- A mount is a process of its own, apart from Neovim, with a state
-- directory in the temporary directory (one for each root). Its holds are
-- files there: it unmounts itself when every hold is released.
local uv = vim.uv

local M = {}

local function notify(msg, level)
  vim.notify('goda-filer-mount: ' .. msg, level or vim.log.levels.INFO)
end

-- The same as mount.Base() of the Go side (os.TempDir(): $TMPDIR, else
-- /tmp). Not a directory that someone else made there (internal/userdir).
local function base()
  local tmp = vim.env.TMPDIR
  if tmp == nil or tmp == '' then
    tmp = '/tmp'
  end
  local dir = vim.fs.joinpath(tmp, 'goda-filer-' .. uv.getuid())
  local st = uv.fs_lstat(dir)
  if st and (st.type ~= 'directory' or st.uid ~= uv.getuid() or bit.band(st.mode, 63) ~= 0) then
    error(dir .. ' is not only yours (it must be yours, with mode 0700)', 0)
  end
  return vim.fs.joinpath(dir, 'mnt')
end

local function state_of(root)
  return vim.fs.joinpath(base(), vim.fn.sha256(root):sub(1, 16))
end

local function read(p)
  local f = io.open(p, 'r')
  if not f then
    return nil
  end
  local s = f:read('*a')
  f:close()
  return s
end

local function exists(p)
  return uv.fs_stat(p) ~= nil
end

-- flock(2), through the FFI of LuaJIT (nil in a Neovim built without it).
local has_ffi, ffi = pcall(require, 'ffi')
if has_ffi then
  pcall(ffi.cdef, 'int flock(int fd, int operation);')
end
local LOCK_EX, LOCK_NB, LOCK_UN = 2, 4, 8

local pid_of

-- The mount process of state lives: it holds the lock of state for its
-- life (a pid alone may be another process's after it died). Without
-- flock(2), whether its pid lives.
local function serving(state)
  if not has_ffi then
    local pid = pid_of(state)
    return pid ~= nil and (uv.kill(pid, 0) == 0)
  end
  local fd = uv.fs_open(vim.fs.joinpath(state, 'lock'), 'r', 0)
  if not fd then
    return false
  end
  local free = ffi.C.flock(fd, LOCK_EX + LOCK_NB) == 0
  if free then
    ffi.C.flock(fd, LOCK_UN)
  end
  uv.fs_close(fd)
  return not free
end

pid_of = function(state)
  return tonumber(vim.trim(read(vim.fs.joinpath(state, 'pid')) or ''))
end

-- The hold of keep: 'nvim' (until this Neovim ends), a time ('30s', '10m',
-- '2h', or a number of seconds: until nothing is open in the mount for that
-- long), or 'unmount' (until unmount()).
local function hold_of(keep)
  if keep == 'nvim' then
    return 'nvim-' .. vim.fn.getpid()
  elseif keep == 'unmount' then
    return 'unmount'
  elseif type(keep) == 'number' and keep > 0 and keep == math.floor(keep) then
    return 'idle-' .. keep
  elseif type(keep) == 'string' then
    local n, unit = keep:match('^(%d+)([smh])$')
    n = tonumber(n)
    if n and n > 0 then
      return 'idle-' .. n * ({ s = 1, m = 60, h = 3600 })[unit]
    end
  end
  error(("keep is 'nvim', a time ('10m', '30s', '2h', or seconds) or 'unmount', not %s"):format(vim.inspect(keep)), 0)
end

-- The keep of a hold, as list() gives it: {keep = 'nvim', pid},
-- {keep = 'idle', seconds}, {keep = 'unmount'}.
local function keep_of(hold)
  local pid = hold:match('^nvim%-(%d+)$')
  if pid then
    return { keep = 'nvim', pid = tonumber(pid) }
  end
  local secs = hold:match('^idle%-(%d+)$')
  if secs then
    return { keep = 'idle', seconds = tonumber(secs) }
  end
  return { keep = hold }
end

-- The spec written the one way (an error when it cannot be opened).
local function resolve(spec)
  local r, err = require('goda_filer').resolve(spec)
  if not r then
    error(err, 0)
  end
  return r.spec
end

-- The path of target under root: '' when it is root, nil when root is not
-- above it.
local function relative(root, target)
  if target == root then
    return ''
  end
  local last = root:sub(-1)
  if (last == '/' or last == ':') and vim.startswith(target, root) then
    return target:sub(#root + 1)
  end
  if vim.startswith(target, root .. '/') then
    return target:sub(#root + 2)
  end
  return nil
end

-- The mounts this Neovim used, state -> root: for GodaFilerUnmount.
local known = {}
local watcher

local function watch()
  if watcher then
    return
  end
  watcher = uv.new_fs_event()
  if not watcher then
    return
  end
  watcher:start(base(), {}, vim.schedule_wrap(function()
    for state, root in pairs(known) do
      if not exists(state) then
        known[state] = nil
        vim.api.nvim_exec_autocmds('User', { pattern = 'GodaFilerUnmount', modeline = false, data = { root = root } })
      end
    end
  end))
end

local function mounted(state, root)
  if not known[state] then
    known[state] = root
    watch()
  end
  vim.api.nvim_exec_autocmds('User', {
    pattern = 'GodaFilerMount',
    modeline = false,
    data = { root = root, dir = vim.fs.joinpath(state, 'm') },
  })
end

-- touch makes p, or sets its time to now.
local function touch(p)
  local fd = uv.fs_open(p, 'a', 384) -- 0600
  if not fd then
    return false
  end
  uv.fs_close(fd)
  local now = os.time()
  uv.fs_utime(p, now, now)
  return true
end

-- start mounts root (or joins its mount) with hold; cb(err).
local function start(state, root, hold, cb)
  if
    serving(state)
    and exists(vim.fs.joinpath(state, 'ready'))
    and not exists(vim.fs.joinpath(state, 'closing'))
    and touch(vim.fs.joinpath(state, 'holds', hold))
  then
    return cb(nil)
  end
  local ok, bin = pcall(vim.fn['goda_filer#binary'])
  if not ok or vim.fn.executable(bin) ~= 1 then
    return cb('the binary of goda-filer is not built (call goda_filer#build())')
  end
  local out, err = uv.new_pipe(), uv.new_pipe()
  local errs, done = {}, false
  local handle
  local function finish(e)
    if done then
      return
    end
    done = true
    out:read_stop()
    err:read_stop()
    out:close()
    err:close()
    if handle and not handle:is_closing() then
      -- The mount lives on without Neovim.
      handle:unref()
    end
    vim.schedule(function() cb(e) end)
  end
  handle = uv.spawn(bin, {
    args = { 'goda-filer-mount', state, root, hold },
    stdio = { nil, out, err },
    detached = true,
  }, function(code)
    handle:close()
    if not done then
      local msg = vim.trim(table.concat(errs))
      finish(msg ~= '' and msg or ('the mount ended (%d)'):format(code))
    end
  end)
  if not handle then
    out:close()
    err:close()
    return cb('cannot start ' .. bin)
  end
  local got = ''
  out:read_start(function(_, data)
    if data then
      got = got .. data
      if got:find('ready\n', 1, true) then
        finish(nil)
      end
    end
  end)
  err:read_start(function(_, data)
    if data then
      table.insert(errs, data)
    end
  end)
end

local function check(target, opts)
  vim.validate('opts', opts, 'table')
  if type(target) == 'table' then
    target = vim.deepcopy(target)
  elseif type(target) ~= 'string' then
    error('target is an entry (require("goda_filer").entry()) or a spec', 0)
  end
  if type(opts.root) ~= 'string' or opts.root == '' then
    error('opts.root is the spec to mount: the target, or a spec above it', 0)
  end
  return target, hold_of(opts.keep)
end

-- path(target, opts, cb): the local path of target, through a mount of
-- opts.root; cb(path) or cb(nil, err), later.
--   target: an entry (require('goda_filer').entry()) or a spec. An entry
--     with a local path is that path, with no mount.
--   opts.root: the spec to mount: target itself, or a spec above it (the
--     root of the filer: require('goda_filer').info().spec). A file is mounted
--     in a directory that shows only it (and the files made beside it
--     through the mount).
--   opts.keep: how long the mount stays: 'nvim' (until this Neovim ends),
--     a time ('10m', or seconds: until nothing is open in it for that long) or
--     'unmount' (until unmount()). A mount of the same root takes every
--     keep it is given: it stays for the longest.
function M.path(target, opts, cb)
  local ok, t, hold = pcall(check, target, opts or {})
  if not ok then
    return cb(nil, t)
  end
  if type(t) == 'table' then
    if t.local_path then
      return cb(t.local_path)
    end
    t = t.spec
  end
  local rok, root = pcall(resolve, opts.root)
  if not rok then
    return cb(nil, tostring(root))
  end
  if type(target) == 'string' then
    local tok, r = pcall(resolve, t)
    if not tok then
      return cb(nil, tostring(r))
    end
    t = r
  end
  local rel = relative(root, t)
  if not rel then
    return cb(nil, ('%s is not under %s'):format(t, root))
  end
  local sok, state = pcall(state_of, root)
  if not sok then
    return cb(nil, tostring(state))
  end
  start(state, root, hold, function(err)
    if err then
      return cb(nil, err)
    end
    mounted(state, root)
    local top = read(vim.fs.joinpath(state, 'top')) or ''
    local p = vim.fs.joinpath(state, 'm')
    for _, part in ipairs({ top, rel }) do
      if part ~= '' then
        p = vim.fs.joinpath(p, part)
      end
    end
    cb(p)
  end)
end

-- open(target, opts): path(), then vim.ui.open() of it. The errors are
-- notified.
function M.open(target, opts)
  M.path(target, opts, function(p, err)
    if not p then
      return notify(tostring(err), vim.log.levels.ERROR)
    end
    local _, e = vim.ui.open(p)
    if e then
      notify(e, vim.log.levels.ERROR)
    end
  end)
end

-- The mounts (of every Neovim): {root, dir, pid, busy, last_used, holds}.
-- busy: a file is open (read from or written to) in it, or not uploaded yet;
-- last_used: when it was last busy (seconds since the epoch); holds: what
-- keeps it ({keep = 'nvim', pid}, {keep = 'idle', seconds},
-- {keep = 'unmount'}).
function M.list()
  local out = {}
  for name, kind in vim.fs.dir(base()) do
    local state = vim.fs.joinpath(base(), name)
    local pid = kind == 'directory' and pid_of(state)
    if pid and serving(state) and exists(vim.fs.joinpath(state, 'ready')) then
      local busy, last = (read(vim.fs.joinpath(state, 'status')) or ''):match('^busy (%d) (%d+)')
      local holds = {}
      local names = {}
      for h in vim.fs.dir(vim.fs.joinpath(state, 'holds')) do
        table.insert(names, h)
      end
      table.sort(names)
      for _, h in ipairs(names) do
        table.insert(holds, keep_of(h))
      end
      table.insert(out, {
        root = vim.trim(read(vim.fs.joinpath(state, 'root')) or ''),
        dir = vim.fs.joinpath(state, 'm'),
        pid = pid,
        busy = busy == '1',
        last_used = tonumber(last),
        holds = holds,
      })
    end
  end
  return out
end

local function stop(state)
  local pid = pid_of(state)
  if pid and serving(state) then
    uv.kill(pid, 'sigterm')
  end
end

-- unmount(root): unmount the mount of the spec root, open files or not.
function M.unmount(root)
  if type(root) ~= 'string' or root == '' then
    error('unmount(root): root is the spec that was mounted (unmount_all() unmounts every one)', 2)
  end
  local ok, r = pcall(resolve, root)
  if not ok then
    return notify(tostring(r), vim.log.levels.ERROR)
  end
  local sok, state = pcall(state_of, r)
  if not sok then
    return notify(tostring(state), vim.log.levels.ERROR)
  end
  stop(state)
end

-- unmount_all(): unmount every mount, of every Neovim, open files or not.
function M.unmount_all()
  for name in vim.fs.dir(base()) do
    stop(vim.fs.joinpath(base(), name))
  end
end

return M
