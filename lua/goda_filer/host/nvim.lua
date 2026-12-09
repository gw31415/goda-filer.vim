-- The adapter of Neovim (lua/goda_filer/host/meta.lua): the fields of the
-- Neovim API are the API functions themselves, so that a call through it
-- costs what a call of the API does.
-- (libuv has no types in the runtime of Neovim.)
local api, fn, uv = vim.api, vim.fn, vim.uv --[[@as table]]

local diag_ns = api.nvim_create_namespace('goda_filer_diagnostics')
local key_ns = api.nvim_create_namespace('goda_filer_zz')
local watchers = {}
-- vim.text.diff from Neovim 0.12, vim.diff before.
local diff = ((vim.text and vim.text.diff) or vim.diff) --[[@as fun(a: string, b: string, opts: table): integer[][] ]]

local function noop() end

local function lsp_clients(buf)
  return vim.lsp.get_clients({ bufnr = buf, name = 'goda-filer' })
end

---@type goda_filer.host.Api
local editor = {
  buf_get_lines = api.nvim_buf_get_lines,
  buf_set_lines = api.nvim_buf_set_lines,
  buf_line_count = api.nvim_buf_line_count,
  buf_get_name = api.nvim_buf_get_name,
  buf_set_name = api.nvim_buf_set_name,
  buf_is_valid = api.nvim_buf_is_valid,
  buf_is_loaded = api.nvim_buf_is_loaded,
  buf_delete = api.nvim_buf_delete,
  create_buf = api.nvim_create_buf,
  list_bufs = api.nvim_list_bufs,
  buf_call = api.nvim_buf_call,
  buf_get_mark = api.nvim_buf_get_mark,
  buf_get_keymap = api.nvim_buf_get_keymap,
  get_current_buf = api.nvim_get_current_buf,
  get_current_win = api.nvim_get_current_win,
  get_current_line = api.nvim_get_current_line,
  win_get_buf = api.nvim_win_get_buf,
  win_is_valid = api.nvim_win_is_valid,
  win_close = api.nvim_win_close,
  win_call = api.nvim_win_call,
  list_wins = api.nvim_list_wins,
  win_get_cursor = api.nvim_win_get_cursor,
  win_set_cursor = api.nvim_win_set_cursor,
  get_mode = api.nvim_get_mode,
  get_runtime_file = api.nvim_get_runtime_file,
  echo = api.nvim_echo,
  parse_cmd = api.nvim_parse_cmd,

  create_autocmd = api.nvim_create_autocmd,
  create_augroup = api.nvim_create_augroup,
  del_augroup_by_name = api.nvim_del_augroup_by_name,
  exec_autocmds = api.nvim_exec_autocmds,
  get_autocmds = api.nvim_get_autocmds,

  create_namespace = api.nvim_create_namespace,
  buf_set_extmark = api.nvim_buf_set_extmark,
  buf_clear_namespace = api.nvim_buf_clear_namespace,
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
  -- Looked up at each call: a plugin may put its own in place
  -- (nvim-notify), as it may vim.ui.open.
  notify = function(msg, level)
    return vim.notify(msg, level)
  end,
  levels = vim.log.levels,
  NIL = vim.NIL,
}

---@type goda_filer.host.Features
local features = {
  hl_default_link = function(name, link)
    api.nvim_set_hl(0, name, { default = true, link = link })
  end,
  base64_encode = vim.base64.encode,
  base64_decode = vim.base64.decode,
  diff_indices = function(a, b)
    return diff(a, b, { result_type = 'indices' })
  end,
  inspect = vim.inspect,
  normalize = vim.fs.normalize,
  dir = vim.fs.dir,

  watch_bytes = function(buf, on_bytes, on_detach)
    return api.nvim_buf_attach(buf, false, { on_bytes = on_bytes, on_detach = on_detach, on_reload = noop })
  end,

  on_key = function(f)
    vim.on_key(f, key_ns)
  end,

  has_lsp = true,
  from_vim = function(v) return v end,
  to_vim = function(v) return v end,

  dialog = function(buf, title, width, height)
    return api.nvim_open_win(buf, true, {
      relative = 'editor', width = width, height = height,
      row = math.floor((vim.o.lines - height) / 2) - 1, col = math.floor((vim.o.columns - width) / 2),
      -- 'winborder' when it is set; a title needs a border.
      border = (vim.o.winborder or '') == '' and 'rounded' or nil, style = 'minimal',
      title = ' ' .. title .. ' ', title_pos = 'center',
    })
  end,
  dialog_footer = function(win, text)
    api.nvim_win_set_config(win, { footer = ' ' .. text .. ' ', footer_pos = 'center' })
  end,

  filetype_match = function(path, buf)
    local ft = vim.filetype.match({ filename = path, buf = buf })
    return ft
  end,
  open_external = function(path)
    return vim.ui.open(path)
  end,
  buf_uri = vim.uri_from_bufnr,

  lsp_attach = function(buf, addr)
    local pipe = addr.pipe
    local cmd = pipe and vim.lsp.rpc.connect(pipe) or vim.lsp.rpc.connect(addr.host --[[@as string]], addr.port)
    vim.lsp.start({ name = 'goda-filer', cmd = cmd }, { bufnr = buf })
  end,
  lsp_detach = function(buf)
    for _, c in ipairs(lsp_clients(buf)) do
      pcall(vim.lsp.buf_detach_client, buf, c.id)
    end
  end,
  lsp_stop_all = function()
    for _, c in ipairs(vim.lsp.get_clients({ name = 'goda-filer' })) do
      c:stop(true)
    end
  end,
  set_diagnostics = function(buf, list)
    vim.diagnostic.set(diag_ns, buf, list)
  end,
}

---@type goda_filer.host.Files
local files = {
  fs_open = uv.fs_open,
  fs_close = uv.fs_close,
  fs_utime = uv.fs_utime,
  fs_stat = uv.fs_stat,
  fs_lstat = uv.fs_lstat,
  getuid = uv.getuid,
  kill = uv.kill,

  spawn_detached = function(path, args, on_stdout, on_stderr, on_exit)
    local out, err = uv.new_pipe(), uv.new_pipe()
    local handle ---@type any
    handle = uv.spawn(path, {
      args = args,
      stdio = { nil, out, err },
      detached = true,
    }, function(code)
      handle:close()
      on_exit(code)
    end)
    if not handle then
      out:close()
      err:close()
      return nil
    end
    out:read_start(function(_, data)
      if data then
        on_stdout(data)
      end
    end)
    err:read_start(function(_, data)
      if data then
        on_stderr(data)
      end
    end)
    return {
      stop_reading = function()
        out:read_stop()
        err:read_stop()
        out:close()
        err:close()
      end,
      unref = function()
        if not handle:is_closing() then
          handle:unref()
        end
      end,
    }
  end,

  watch_dir = function(dir, f)
    local w = uv.new_fs_event()
    if not w then
      return false
    end
    -- Kept: a handle no one holds may be collected.
    watchers[#watchers + 1] = w
    w:start(dir, {}, vim.schedule_wrap(f))
    return true
  end,
}

---@type goda_filer.Host
local M = {} ---@diagnostic disable-line: missing-fields
for _, part in ipairs({ editor, vars, features, files }) do
  for k, v in pairs(part) do
    M[k] = v
  end
end

return M
