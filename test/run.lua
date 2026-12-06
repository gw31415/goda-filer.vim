-- e2e tests in a headless Neovim (go test ./test). Prints ALL OK, or the
-- failures and exits with an error.
local tmp = assert(os.getenv('GODA_FILER_TMP'))
vim.opt.rtp:prepend(assert(os.getenv('GODA_FILER_GODA')))
vim.opt.rtp:prepend(assert(os.getenv('GODA_FILER_ROOT')))
vim.g['goda_filer#binary'] = assert(os.getenv('GODA_FILER_BIN'))
vim.cmd('runtime plugin/goda_filer.vim')
vim.o.hidden = true

local filer = require('goda_filer')
local confirm = require('goda_filer.confirm')
filer.setup({ auto_confirm_simple = false, trash = false, icons = false })

local asked, reported
confirm.ask = function(plan, cb)
  asked = plan
  cb(true)
end
confirm.report = function(res)
  reported = res
end

local failures = {}
local function check(name, got, want)
  if not vim.deep_equal(got, want) then
    table.insert(failures, name .. ': got ' .. vim.inspect(got) .. ', want ' .. vim.inspect(want))
  end
end

local function write(dir, paths)
  for _, p in ipairs(paths) do
    local full = dir .. '/' .. p
    if p:sub(-1) == '/' then
      vim.fn.mkdir(full, 'p')
    else
      vim.fn.mkdir(vim.fn.fnamemodify(full, ':h'), 'p')
      vim.fn.writefile({ 'content of ' .. p }, full)
    end
  end
end

local function ls(dir)
  local out = {}
  for name, type in vim.fs.dir(dir, { depth = 10 }) do
    table.insert(out, name .. (type == 'directory' and '/' or ''))
  end
  table.sort(out)
  return out
end

local function shown(buf)
  local out = {}
  for _, l in ipairs(vim.api.nvim_buf_get_lines(buf, 0, -1, false)) do
    out[#out + 1] = (l:gsub('/%d+ ', ''))
  end
  return out
end

local function find(buf, name)
  for i, l in ipairs(shown(buf)) do
    if vim.trim(l) == name then
      return i
    end
  end
  error('no line ' .. name .. ' in ' .. vim.inspect(shown(buf)))
end

local function line(buf, i)
  return vim.api.nvim_buf_get_lines(buf, i - 1, i, false)[1]
end

local function set(buf, i, text)
  vim.api.nvim_buf_set_lines(buf, i - 1, i, false, { text })
end

local function run(name, f)
  asked, reported = nil, nil
  local ok, err = pcall(f)
  if not ok then
    table.insert(failures, name .. ': ' .. tostring(err))
  end
end

run('open, rename and create', function()
  local dir = tmp .. '/one'
  write(dir, { 'a.txt', 'sub/x.txt', '.hidden' })
  local buf = filer.open(dir, { kind = 'replace' })
  check('shown', shown(buf), { 'sub/', 'a.txt' })
  check('name', vim.api.nvim_buf_get_name(buf), 'goda-filer://' .. dir)
  local i = find(buf, 'a.txt')
  set(buf, i, (line(buf, i):gsub('a%.txt$', 'b.txt')))
  vim.api.nvim_buf_set_lines(buf, -1, -1, false, { 'new/' })
  vim.cmd('write')
  check('ops', asked and #asked.ops, 2)
  check('files', ls(dir), { '.hidden', 'b.txt', 'new/', 'sub/', 'sub/x.txt' })
  check('modified', vim.bo[buf].modified, false)
  check('shown after', shown(buf), { 'new/', 'sub/', 'b.txt' })
end)

run('expand, move into it, collapse', function()
  local dir = tmp .. '/two'
  write(dir, { 'f', 'd/x' })
  local buf = filer.open(dir, { kind = 'replace' })
  vim.api.nvim_win_set_cursor(0, { find(buf, 'd/'), 0 })
  filer.actions.select()
  check('expanded', shown(buf), { 'd/', '  x', 'f' })
  check('still unmodified', vim.bo[buf].modified, false)
  -- Move f into d/.
  local f = line(buf, find(buf, 'f'))
  vim.api.nvim_buf_set_lines(buf, 2, 3, false, {})
  vim.api.nvim_buf_set_lines(buf, 1, 1, false, { '  ' .. vim.trim(f) })
  vim.cmd('write')
  check('files', ls(dir), { 'd/', 'd/f', 'd/x' })
  check('kept open', shown(buf), { 'd/', '  f', '  x' })
  vim.api.nvim_win_set_cursor(0, { 1, 0 })
  filer.actions.select()
  check('collapsed', shown(buf), { 'd/' })
end)

run('a move between two buffers', function()
  local a, b = tmp .. '/A', tmp .. '/B'
  write(a, { 'moved.txt', 'stay.txt' })
  write(b, { 'other.txt' })
  local ba = filer.open(a, { kind = 'replace' })
  local bb = filer.open(b, { kind = 'replace' })
  local i = find(ba, 'moved.txt')
  local text = line(ba, i)
  vim.api.nvim_buf_set_lines(ba, i - 1, i, false, {})
  vim.api.nvim_buf_set_lines(bb, -1, -1, false, { text })
  vim.cmd('write') -- in B: saves A too
  check('ops', asked and vim.tbl_map(function(o) return o.kind end, asked.ops), { 'move' })
  check('A', ls(a), { 'stay.txt' })
  check('B', ls(b), { 'moved.txt', 'other.txt' })
  check('A saved', vim.bo[ba].modified, false)
  check('A shown', shown(ba), { 'stay.txt' })
end)

run('delete for good', function()
  local dir = tmp .. '/del'
  write(dir, { 'gone/', 'gone/y', 'kept' })
  local buf = filer.open(dir, { kind = 'replace' })
  vim.api.nvim_buf_set_lines(buf, find(buf, 'gone/') - 1, find(buf, 'gone/'), false, {})
  vim.cmd('write')
  check('op', asked and asked.ops[1].kind, 'delete')
  check('files', ls(dir), { 'kept' })
end)

run('never replaces', function()
  local dir = tmp .. '/over'
  write(dir, { 'a', '.b' })
  local buf = filer.open(dir, { kind = 'replace' })
  local i = find(buf, 'a')
  set(buf, i, (line(buf, i):gsub('a$', '.b')))
  vim.cmd('write')
  check('reported', reported and reported.ops[1].status, 'failed')
  check('kept', vim.fn.readfile(dir .. '/.b'), { 'content of .b' })
end)

run('an rclone remote', function()
  local root = filer.open(':memory:', { kind = 'replace' })
  vim.api.nvim_buf_set_lines(root, 0, -1, false, { 'box/x.txt' })
  vim.cmd('write')
  local buf = filer.open(':memory:box', { kind = 'replace' })
  check('shown', shown(buf), { 'x.txt' })
  -- A file of a remote opens in a buffer of its own, and saves back.
  vim.api.nvim_win_set_cursor(0, { 1, 0 })
  filer.actions.select()
  check('file buffer', vim.api.nvim_buf_get_name(0), 'goda-filer-file://:memory:box/x.txt')
  check('file text', vim.api.nvim_buf_get_lines(0, 0, -1, false), { '' })
  vim.api.nvim_buf_set_lines(0, 0, -1, false, { 'hello' })
  vim.cmd('write')
  check('written', filer._req('read', ':memory:box/x.txt'), 'hello\n')
end)

if #failures > 0 then
  for _, f in ipairs(failures) do
    io.stderr:write('FAIL ' .. f .. '\n')
  end
  os.exit(1)
end
print('ALL OK')
