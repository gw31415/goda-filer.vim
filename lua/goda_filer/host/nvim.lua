-- The adapter of Neovim (lua/goda_filer/host/meta.lua): each field does
-- what meta.lua says, with the API of Neovim (lines and rows from 0 there,
-- from 1 in meta.lua).
-- (libuv has no types in the runtime of Neovim.)
local api, fn, uv = vim.api, vim.fn, vim.uv --[[@as table]]
local L = require('goda_filer.host.lua')

local diag_ns = api.nvim_create_namespace('goda_filer_diagnostics')
local key_ns = api.nvim_create_namespace('goda_filer_zz')
local watchers = {}
-- vim.text.diff from Neovim 0.12, vim.diff before.
local diff = ((vim.text and vim.text.diff) or vim.diff) --[[@as fun(a: string, b: string, opts: table): integer[][] ]]

local function noop() end
local force = { force = true }

local function lsp_clients(buf)
  return vim.lsp.get_clients({ bufnr = buf, name = 'goda-filer' })
end

---@type goda_filer.host.Api
local editor = {
  get_lines = function (buf, first, last)
    return api.nvim_buf_get_lines(buf, first - 1, last or -1, false)
  end,
  set_lines = function (buf, first, last, lines)
    api.nvim_buf_set_lines(buf, first - 1, last or -1, false, lines)
  end,
  line_count = api.nvim_buf_line_count,
  buf_name = api.nvim_buf_get_name,
  set_buf_name = api.nvim_buf_set_name,
  buf_valid = api.nvim_buf_is_valid,
  buf_loaded = api.nvim_buf_is_loaded,
  wipe_buf = function (buf)
    api.nvim_buf_delete(buf, force)
  end,
  new_buf = function (scratch)
    return api.nvim_create_buf(not scratch, scratch)
  end,
  list_bufs = api.nvim_list_bufs,
  buf_call = api.nvim_buf_call,
  mark = function (buf, name)
    return api.nvim_buf_get_mark(buf, name)[1] or 0
  end,
  buf_maps = function (buf, mode)
    local out = {}
    for _, m in ipairs(api.nvim_buf_get_keymap(buf, mode)) do
      out[#out + 1] = { lhs = m.lhs or '', rhs = m.rhs or '' }
    end
    return out
  end,
  current_buf = api.nvim_get_current_buf,
  current_line = api.nvim_get_current_line,

  current_win = api.nvim_get_current_win,
  win_buf = api.nvim_win_get_buf,
  win_valid = api.nvim_win_is_valid,
  close_win = function (win)
    api.nvim_win_close(win, true)
  end,
  win_call = api.nvim_win_call,
  list_wins = api.nvim_list_wins,
  cursor = function (win)
    local pos = api.nvim_win_get_cursor(win)
    return pos[1] --[[@as integer]], pos[2] --[[@as integer]]
  end,
  set_cursor = function (win, lnum, col)
    api.nvim_win_set_cursor(win, { lnum, col })
  end,
  mode = function ()
    return api.nvim_get_mode().mode
  end,
  runtime_files = function (pattern)
    return api.nvim_get_runtime_file(pattern, true)
  end,

  echo = function (text, opts)
    api.nvim_echo({ { text } }, opts and opts.history or false, { err = opts and opts.error or nil })
  end,
  command_name = function (line)
    local c = api.nvim_parse_cmd(line, {})
    -- (cmd is there whenever the line parses.)
    return c.cmd --[[@as string]], c.nextcmd or ''
  end,

  autocmd = function (event, opts)
    -- (The argument of a callback of Neovim has every field of
    -- goda_filer.Event, and more.)
    api.nvim_create_autocmd(
      event --[[@as any]], -- (0.12 types it as the names of events, 0.11 as string)
      opts --[[@as vim.api.keyset.create_autocmd]]
    )
  end,
  augroup = function (name)
    api.nvim_create_augroup(name, { clear = true })
    return name
  end,
  del_augroup = api.nvim_del_augroup_by_name,
  fire_user = function (pattern, data)
    api.nvim_exec_autocmds('User', { pattern = pattern, data = data, modeline = false })
  end,
  autocmd_patterns = function (event)
    local out = {}
    for _, a in ipairs(api.nvim_get_autocmds({ event = event --[[@as any]] })) do
      out[#out + 1] = { buflocal = a.buflocal or false, pattern = a.pattern }
    end
    return out
  end,

  namespace = api.nvim_create_namespace,
  clear_marks = function (buf, ns)
    api.nvim_buf_clear_namespace(buf, ns, 0, -1)
  end,
  mark_hide = function (buf, ns, lnum, col, end_col)
    api.nvim_buf_set_extmark(buf, ns, lnum - 1, col, { end_col = end_col, conceal = '' })
  end,
  mark_highlight = function (buf, ns, lnum, col, end_col, group, priority)
    api.nvim_buf_set_extmark(buf, ns, lnum - 1, col, { end_col = end_col, hl_group = group, priority = priority })
  end,
  mark_inline = function (buf, ns, lnum, col, chunks, priority)
    api.nvim_buf_set_extmark(buf, ns, lnum - 1, col, {
      virt_text = chunks,
      virt_text_pos = 'inline',
      priority = priority
    })
  end,
  mark_after = function (buf, ns, lnum, chunks, priority)
    api.nvim_buf_set_extmark(
      buf, ns, lnum - 1, 0, { virt_text = chunks, virt_text_pos = 'eol', priority = priority }
    )
  end,
  mark_below = function (buf, ns, lnum, chunks)
    api.nvim_buf_set_extmark(buf, ns, lnum - 1, 0, { virt_lines = { chunks } })
  end
}

---@type goda_filer.host.Vars
local vars = {
  bo = vim.bo,
  wo = vim.wo,
  o = vim.o,
  go = vim.go,
  g = vim.g,
  b = vim.b,
  v = vim.v,
  fn = fn,
  cmd = vim.cmd --[[@as fun(command: string)]],

  schedule = vim.schedule,
  defer = function (ms, f)
    vim.defer_fn(f, ms)
  end,
  -- Looked up at each call: a plugin may put its own in place
  -- (nvim-notify), as it may vim.ui.open.
  notify = function (msg, level)
    return vim.notify(msg, level)
  end,
  levels = vim.log.levels,
  NIL = vim.NIL
}

-- Neovim remembers local options for each buffer in each window.
-- Release only the exact value we installed, even after switching back.
local labels, installed, overrides = {}, {}, {}
local badge_group
---@type integer? The window whose winbar is being set here.
local setting

-- Neovim copies the option's setter together with its value, even when
-- a hidden buffer reappears in a different split. Remember exact pairs.
local function setter(win)
  local info = api.nvim_get_option_info2('winbar', { win = win, scope = 'local' })
  return info.last_set_sid .. ':' .. info.last_set_linenr .. ':' .. info.last_set_chan
end

local function refresh_bar(win)
  local buf = api.nvim_win_get_buf(win)
  local values = installed[buf]
  if not labels[buf] and not values or overrides[win] and overrides[win][buf] then
    return
  end
  local current = vim.wo[win][0].winbar
  local source = setter(win)
  if not (current == '' and source == '0:0:0') and not (values and values[current] == source) then
    return
  end
  local wanted = vim.go.winbar == '' and labels[buf] or ''
  if current ~= wanted then
    setting = win
    vim.wo[win][0].winbar = wanted
    setting = nil
    installed[buf] = values or {}
    installed[buf][wanted] = setter(win)
  end
end

local function file_badge(buf, name, badge)
  if not badge and not labels[buf] then
    return
  end
  if not badge_group then
    badge_group = api.nvim_create_augroup('goda_filer_badges', {})
    api.nvim_create_autocmd({ 'BufEnter', 'BufWinEnter', 'WinEnter' }, {
      group = badge_group,
      callback = function () refresh_bar(api.nvim_get_current_win()) end
    })
    api.nvim_create_autocmd('BufWipeout', {
      group = badge_group,
      callback = function (ev)
        labels[ev.buf], installed[ev.buf] = nil, nil
        for _, bars in pairs(overrides) do
          bars[ev.buf] = nil
        end
      end
    })
    api.nvim_create_autocmd('WinClosed', {
      group = badge_group,
      callback = function (ev) overrides[tonumber(ev.match)] = nil end
    })
    api.nvim_create_autocmd('OptionSet', {
      group = badge_group, pattern = 'winbar',
      callback = function ()
        if setting then return end
        if vim.v.option_command ~= 'setglobal' then
          local win = api.nvim_get_current_win()
          overrides[win] = overrides[win] or {}
          overrides[win][api.nvim_win_get_buf(win)] = true
        end
        if vim.v.option_type == 'global' then
          for _, win in ipairs(api.nvim_list_wins()) do refresh_bar(win) end
        end
      end
    })
  end
  labels[buf] = name and badge and (name:gsub('%%', '%%%%') .. ' %#GodaFilerBadge#[' .. badge .. ']%*') or nil
  for _, win in ipairs(fn.win_findbuf(buf)) do
    refresh_bar(win)
  end
end

---@type goda_filer.host.Features
local features = {
  file_badge = file_badge,
  hl_default_link = function (name, link)
    api.nvim_set_hl(0, name, { default = true, link = link })
  end,
  base64_encode = vim.base64.encode,
  base64_decode = vim.base64.decode,
  diff_indices = function (a, b)
    return diff(a, b, { result_type = 'indices' })
  end,
  inspect = vim.inspect,
  normalize = vim.fs.normalize,
  dir = vim.fs.dir,

  -- on_bytes told as lines: a change inside line row (col, old_col or
  -- new_col not 0, the line kept) or of whole lines.
  watch_lines = function (buf, on_change, on_detach)
    return api.nvim_buf_attach(buf, false, {
      on_bytes = function (_, b, _, row, col, _, old_rows, old_col, _, new_rows, new_col)
        if old_rows == 0 and new_rows == 0 then
          on_change(b, row + 1, true, 0, 0)
        elseif col == 0 and old_col == 0 and new_col == 0 then
          on_change(b, row + 1, false, old_rows, new_rows)
        else
          on_change(b, row + 1, true, old_rows, new_rows)
        end
      end,
      on_detach = function (_, b)
        on_detach(b)
      end,
      on_reload = noop
    })
  end,

  on_typed = function (f)
    vim.on_key(function (_, typed)
      f(typed or '')
    end, key_ns)
  end,
  setlocal = function (win, name, value)
    vim.wo[win][0][name] = value
  end,

  has_lsp = true,

  dialog = function (buf, title, width, height, on_close, asked)
    -- Come by itself in another mode than Normal: entered when the user is
    -- back in Normal mode.
    local mode = api.nvim_get_mode().mode
    local later = not asked and mode ~= 'n' and mode ~= 'nt'
    local win = api.nvim_open_win(buf, not later, {
      relative = 'editor',
      width = width,
      height = height,
      row = math.floor((vim.o.lines - height) / 2) - 1,
      col = math.floor((vim.o.columns - width) / 2),
      -- 'winborder' when it is set; a title needs a border.
      border = (vim.o.winborder or '') == '' and 'rounded' or nil,
      style = 'minimal',
      title = ' ' .. title .. ' ',
      title_pos = 'center'
    })
    -- (a long line is read by moving in it)
    vim.wo[win].wrap = false
    if later then
      -- (Normal mode of a terminal too; looked at again in the main loop:
      -- <CR> of a command line goes to Normal mode before the command runs)
      api.nvim_create_autocmd('ModeChanged', {
        pattern = { '*:n', '*:nt' },
        callback = function (ev)
          vim.schedule(function ()
            if not api.nvim_win_is_valid(win) then
              pcall(api.nvim_del_autocmd, ev.id)
              return
            end
            local m = api.nvim_get_mode().mode
            if m == 'n' or m == 'nt' then
              pcall(api.nvim_del_autocmd, ev.id)
              api.nvim_set_current_win(win)
            end
          end)
        end
      })
    end
    api.nvim_create_autocmd('WinClosed', {
      pattern = tostring(win),
      once = true,
      callback = function () vim.schedule(on_close) end
    })
    return win
  end,
  dialog_footer = function (win, text)
    api.nvim_win_set_config(win, { footer = ' ' .. text .. ' ', footer_pos = 'center' })
  end,

  filetype_match = function (path, buf)
    local ft = vim.filetype.match({ filename = path, buf = buf })
    return ft
  end,
  open_external = function (path)
    return vim.ui.open(path)
  end,
  buf_uri = vim.uri_from_bufnr,

  lsp_attach = function (buf, addr)
    local pipe = addr.pipe
    local cmd = pipe and vim.lsp.rpc.connect(pipe)
      or vim.lsp.rpc.connect(
        addr.host --[[@as string]],
        addr.port
      )
    vim.lsp.start({ name = 'goda-filer', cmd = cmd }, { bufnr = buf })
  end,
  lsp_detach = function (buf)
    for _, c in ipairs(lsp_clients(buf)) do
      pcall(vim.lsp.buf_detach_client, buf, c.id)
    end
  end,
  lsp_stop_all = function ()
    for _, c in ipairs(vim.lsp.get_clients({ name = 'goda-filer' })) do
      c:stop(true)
    end
  end,
  set_diagnostics = function (buf, list)
    for _, d in ipairs(list) do
      d.lnum = d.lnum - 1
    end
    vim.diagnostic.set(diag_ns, buf, list)
  end
}

---@type goda_filer.host.Files
local files = {
  stat = uv.fs_stat,
  lstat = uv.fs_lstat,
  locked = function (path)
    local fd = uv.fs_open(path, 'r', 0)
    if not fd then
      return false
    end
    local held = L.flock_held(fd)
    uv.fs_close(fd)
    return held
  end,
  touch = function (path)
    local fd = uv.fs_open(path, 'a', 384) -- 0600
    if not fd then
      return false
    end
    uv.fs_close(fd)
    local now = os.time()
    return uv.fs_utime(path, now, now) and true or false
  end,
  getuid = uv.getuid,
  kill = uv.kill,

  spawn_detached = function (path, args, on_stdout, on_stderr, on_exit)
    local out, err = uv.new_pipe(), uv.new_pipe()
    local handle ---@type any
    handle = uv.spawn(
      path,
      {
        args = args,
        stdio = { nil, out, err },
        detached = true
      },
      function (code)
        handle:close()
        on_exit(code)
      end
    )
    if not handle then
      out:close()
      err:close()
      return nil
    end
    out:read_start(function (_, data)
      if data then
        on_stdout(data)
      end
    end)
    err:read_start(function (_, data)
      if data then
        on_stderr(data)
      end
    end)
    return {
      stop_reading = function ()
        out:read_stop()
        err:read_stop()
        out:close()
        err:close()
      end,
      unref = function ()
        if not handle:is_closing() then
          handle:unref()
        end
      end
    }
  end,

  watch_dir = function (dir, f)
    local w = uv.new_fs_event()
    if not w then
      return false
    end
    -- Kept: a handle no one holds may be collected.
    watchers[#watchers + 1] = w
    w:start(dir, {}, vim.schedule_wrap(f))
    return true
  end
}

---@type goda_filer.Host
local M = {} ---@diagnostic disable-line: missing-fields
for _, part in ipairs({ editor, vars, features, files }) do
  for k, v in pairs(part) do
    M[k] = v
  end
end

return M
