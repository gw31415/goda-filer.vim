-- The built-in plugin git_status: the Git status of the entries of the
-- filer buffers, in two sign columns: the index (staged) and the work tree.
-- Neovim's side: it reads the lines of a filer buffer, runs git status
-- (status.lua, no editor API) and places signs. docs/git_status.md.
--
-- Shown when g:goda_filer_git_status is true; read when used, so a change
-- takes effect at the next redraw. It uses no hook of the core: it watches
-- the lines of every filer buffer (nvim_buf_attach) and asks for one entry
-- only (require('goda_filer').entry()), to know which local directory the
-- buffer shows.
local status = require('goda_filer.git_status.status')
local view = require('goda_filer.view')

local M = {}

local ns = vim.api.nvim_create_namespace('goda_filer_git_status')
local uv = vim.uv or vim.loop

-- Options, read when used: g:goda_filer_git_status (on, false),
-- g:goda_filer_git_status_ignored (show ignored entries, true) and
-- g:goda_filer_git_status_priority (of the work tree's sign; the index's is
-- one more, so it is on the left. 8: under vim.diagnostic's signs).
local function opt(name, default)
  local v = vim.g['goda_filer_git_status' .. (name == '' and '' or '_' .. name)]
  if v == nil then
    return default
  end
  if v == 0 or v == false then
    return false
  end
  return v
end

local function enabled()
  return opt('', false) and true or false
end

local function hl()
  local links = {
    Added = 'Added',
    Modified = 'Changed',
    Renamed = 'Changed',
    Copied = 'Changed',
    TypeChanged = 'Changed',
    Deleted = 'Removed',
    Unmerged = 'DiagnosticError',
    Untracked = 'DiagnosticHint',
    Ignored = 'Comment',
  }
  for name, link in pairs(links) do
    for _, side in ipairs({ 'Index', 'WorkingTree' }) do
      vim.api.nvim_set_hl(0, 'GodaFilerGitStatus' .. side .. name, { default = true, link = link })
    end
  end
end
hl()
vim.api.nvim_create_autocmd('ColorScheme', {
  group = vim.api.nvim_create_augroup('goda_filer_git_status_hl', {}),
  callback = hl,
})

local function join(dir, name)
  return dir:sub(-1) == '/' and dir .. name or dir .. '/' .. name
end

-- Repositories by the path of their top (the directory with .git): {st (the
-- last status), stale, job, again, watch}.
local repos = {}

-- Paths found to hold .git (true) or not (false), until the next refresh.
local dotgit = {}

local function has_git(path)
  local v = dotgit[path]
  if v == nil then
    v = uv.fs_stat(path .. '/.git') ~= nil
    dotgit[path] = v
  end
  return v
end

-- The top of the work tree that holds path, or nil.
local function top_of(path)
  local d = path
  while d and d ~= '' do
    if has_git(d) then
      return d
    end
    local up = vim.fs.dirname(d)
    if up == d then
      break
    end
    d = up
  end
  return nil
end

local attached = {}
local redraw_later

-- Redraw every attached buffer that is shown in a window.
local function redraw_all()
  for buf in pairs(attached) do
    redraw_later(buf)
  end
end

-- The git directory of a work tree (.git, or the one a .git file names).
local function gitdir(top)
  local p = top .. '/.git'
  local s = uv.fs_stat(p)
  if s and s.type == 'file' then
    local f = io.open(p)
    if f then
      local d = (f:read('*l') or ''):match('^gitdir:%s*(.-)%s*$')
      f:close()
      if d and d ~= '' then
        return d:sub(1, 1) == '/' and d or join(top, d)
      end
    end
    return nil
  end
  return p
end

local refresh_timer

-- Read the status again everywhere, soon (several triggers in a row run
-- git once).
function M.refresh()
  if not enabled() then
    redraw_all() -- takes the signs away
    return
  end
  if refresh_timer then
    refresh_timer:stop()
  else
    refresh_timer = uv.new_timer()
  end
  refresh_timer:start(150, 0, vim.schedule_wrap(function()
    dotgit = {}
    for _, r in pairs(repos) do
      r.stale = true
    end
    redraw_all()
  end))
end

-- Watch the git directory, for what git does from elsewhere (a commit or an
-- add in a terminal): the index and HEAD are files in it.
local function watch(top, r)
  local dir = gitdir(top)
  if not dir or not uv.new_fs_event then
    return
  end
  local w = uv.new_fs_event()
  if not w then
    return
  end
  local ok = w:start(dir, {}, function(err, name)
    if err then
      return
    end
    if name and name ~= 'index' and name ~= 'HEAD' and not name:match('_HEAD$') then
      return
    end
    r.stale = true
    vim.schedule(M.refresh)
  end)
  if ok then
    r.watch = w
  else
    w:close()
  end
end

local function run(top, r)
  if r.job then
    r.again = true
    return
  end
  r.stale = false
  local cmd = { 'git', '-C', top }
  vim.list_extend(cmd, status.args(opt('ignored', true)))
  local ok, job = pcall(vim.system, cmd, {}, function(res)
    vim.schedule(function()
      r.job = nil
      r.st = res.code == 0 and status.parse(res.stdout) or nil
      if r.again then
        r.again = false
        run(top, r)
      end
      redraw_all()
    end)
  end)
  if ok then
    r.job = job
  end
end

-- The status of the work tree at top, or nil until git has answered (it is
-- run when there is none or it is stale).
local function status_of(top)
  local r = repos[top]
  if not r then
    r = { stale = true }
    repos[top] = r
    watch(top, r)
  end
  if r.stale then
    run(top, r)
  end
  return r.st
end

-- The local directory buf shows, from the entry of a line at the top level
-- (one call to goda-filer), kept per buffer while that entry is the same.
local roots = {}

local function root_of(buf, lines)
  for i, line in ipairs(lines) do
    local p = view.parse(line)
    if p.id and p.indent == 0 then
      local c = roots[buf]
      if c and c.id == p.id then
        return c.root
      end
      local ok, e = pcall(require('goda_filer').entry, buf, i)
      local root = ok and e and e.local_path and vim.fs.dirname(e.local_path) or nil
      roots[buf] = { id = p.id, root = root }
      return root
    end
  end
  return nil
end

local function sign(buf, row, c, side, priority)
  local name = status.names[c]
  pcall(vim.api.nvim_buf_set_extmark, buf, ns, row, 0, {
    sign_text = c,
    sign_hl_group = name and 'GodaFilerGitStatus' .. side .. name or nil,
    priority = priority,
  })
end

local function redraw(buf)
  if not attached[buf] or not vim.api.nvim_buf_is_loaded(buf) then
    return
  end
  if #vim.fn.win_findbuf(buf) == 0 then
    return -- shown again later (BufWinEnter)
  end
  vim.api.nvim_buf_clear_namespace(buf, ns, 0, -1)
  if not enabled() then
    return
  end
  local lines = vim.api.nvim_buf_get_lines(buf, 0, -1, false)
  local root = root_of(buf, lines)
  if not root then
    return
  end
  local base = top_of(root)
  local priority = opt('priority', 8)
  local stack = {}
  for i, line in ipairs(lines) do
    if vim.trim(line) ~= '' then
      local p = view.parse(line)
      while #stack > 0 and stack[#stack].indent >= p.indent do
        table.remove(stack)
      end
      local up = stack[#stack]
      local path = join(up and up.path or root, p.name)
      local top = up and up.top or base
      if p.dir then
        -- A work tree inside (a submodule, or a repository in another):
        -- what is in it has its status, the directory has the outer one.
        table.insert(stack, { indent = p.indent, path = path, top = has_git(path) and path or top })
      end
      if p.id and top and p.name ~= '' and p.name ~= '.git' then
        local st = status_of(top)
        local xy = st and status.lookup(st, path:sub(#top + 2), p.dir)
        if xy then
          -- The index on the left: a higher priority comes first.
          sign(buf, i - 1, xy:sub(1, 1), 'Index', priority + 1)
          sign(buf, i - 1, xy:sub(2, 2), 'WorkingTree', priority)
        end
      end
    end
  end
end

local pending = {}

function redraw_later(buf)
  if pending[buf] then
    return
  end
  pending[buf] = true
  vim.schedule(function()
    pending[buf] = nil
    redraw(buf)
  end)
end

-- After the lines of buf change: draw again; and when they are the disk's
-- again (read, saved, a directory opened), read the status again too.
local function changed(buf)
  vim.schedule(function()
    if vim.api.nvim_buf_is_valid(buf) and not vim.bo[buf].modified then
      M.refresh()
    end
  end)
  redraw_later(buf)
end

-- Show the status in buf, a filer buffer (while the option is on).
function M.attach(buf)
  buf = (buf == nil or buf == 0) and vim.api.nvim_get_current_buf() or buf
  if attached[buf] or not vim.api.nvim_buf_is_loaded(buf) then
    return
  end
  attached[buf] = true
  vim.api.nvim_buf_attach(buf, false, {
    on_lines = function()
      changed(buf)
    end,
    on_reload = function()
      changed(buf)
    end,
    on_detach = function()
      attached[buf] = nil
      roots[buf] = nil
    end,
  })
  vim.api.nvim_create_autocmd('BufWinEnter', {
    group = vim.api.nvim_create_augroup('goda_filer_git_status_' .. buf, {}),
    buffer = buf,
    callback = function()
      M.refresh()
    end,
  })
  redraw_later(buf)
end

M.namespace = ns

return M
