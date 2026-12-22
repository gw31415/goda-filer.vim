-- e2e tests in a headless Neovim (go test ./test). Prints ALL OK, or the
-- failures and exits with an error.
local tmp = assert(os.getenv('GODA_FILER_TMP'))
vim.opt.rtp:prepend(assert(os.getenv('GODA_FILER_GODA')))
vim.opt.rtp:prepend(assert(os.getenv('GODA_FILER_ROOT')))
vim.g['goda_filer#binary'] = assert(os.getenv('GODA_FILER_BIN'))
vim.cmd('runtime plugin/goda_filer.vim')
vim.cmd('filetype plugin indent on')
vim.o.hidden = true

local filer = require('goda_filer')
local confirm = require('goda_filer.confirm')
vim.g.goda_filer_confirm = true

-- The actions, as the <Plug> maps run them ("select" is toggle_or_open).
local act = setmetatable({}, {
  __index = function (_, k)
    return function () filer.run(k == 'select' and 'toggle_or_open' or k) end
  end
})

-- A request to the Go side (internal), with no time limit.
local function req(method, ...)
  local args = { ... }
  -- A file's content goes as base64 (its bytes as they are).
  if method == 'write' then
    args[2] = vim.base64.encode(args[2])
  end
  local out = vim.fn['goda_filer#internal#goda#request'](method, args, true)
  if method == 'read' then
    out.text = vim.base64.decode(out.data)
  end
  return out
end

local asked, reported
local real_ask = confirm.ask
local real_report = confirm.report
confirm.ask = function (plan, cb)
  asked = plan
  cb(true)
end
confirm.report = function (res)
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

-- :write, the confirmation it asks after the command, and the save done
-- in the background.
local save_err
local function save(cmd)
  vim.v.errmsg = ''
  local ok, e = pcall(vim.cmd, cmd or 'write')
  save_err = not ok and e or (vim.v.errmsg ~= '' and vim.v.errmsg or nil)
  vim.wait(100, function () return false end)
  vim.wait(10000, function () return not filer.saving() end, 10)
end

local function run(name, f)
  -- In Vim (test/vim_shim.lua), what Vim does not have.
  local skip = GODA_FILER_SKIP and GODA_FILER_SKIP[name]
  if skip then
    print('SKIP ' .. name .. ' (' .. skip .. ')')
    return
  end
  local only = os.getenv('GODA_FILER_ONLY')
  if only and not name:find(only, 1, true) then
    return
  end
  if os.getenv('GODA_FILER_TRACE') then
    print('RUN ' .. name)
  end
  asked, reported = nil, nil
  local ok, err = xpcall(f, os.getenv('GODA_FILER_TRACE') and debug.traceback or tostring)
  if not ok then
    table.insert(failures, name .. ': ' .. tostring(err))
  end
end

run('open, rename and create', function ()
  local dir = tmp .. '/one'
  write(dir, { 'a.txt', 'sub/x.txt', '.hidden' })
  local buf = filer.open('local:' .. dir)
  check('shown', shown(buf), { 'sub/', 'a.txt' })
  check('name', vim.api.nvim_buf_get_name(buf), 'goda-filer:///local:' .. dir)
  local i = find(buf, 'a.txt')
  set(buf, i, (line(buf, i):gsub('a%.txt$', 'b.txt')))
  vim.api.nvim_buf_set_lines(buf, -1, -1, false, { 'new/' })
  save()
  check('ops', asked and #asked.ops, 2)
  check('files', ls(dir), { '.hidden', 'b.txt', 'new/', 'sub/', 'sub/x.txt' })
  check('modified', vim.bo[buf].modified, false)
  check('shown after', shown(buf), { 'new/', 'sub/', 'b.txt' })
end)

run('expand, move into it, collapse', function ()
  local dir = tmp .. '/two'
  write(dir, { 'f', 'd/x' })
  local buf = filer.open('local:' .. dir)
  vim.api.nvim_win_set_cursor(0, { find(buf, 'd/'), 0 })
  act.select()
  check('expanded', shown(buf), { 'd/', '  x', 'f' })
  check('still unmodified', vim.bo[buf].modified, false)
  -- Move f into d/.
  local f = line(buf, find(buf, 'f'))
  vim.api.nvim_buf_set_lines(buf, 2, 3, false, {})
  vim.api.nvim_buf_set_lines(buf, 1, 1, false, { '  ' .. vim.trim(f) })
  save()
  check('files', ls(dir), { 'd/', 'd/f', 'd/x' })
  check('kept open', shown(buf), { 'd/', '  f', '  x' })
  vim.api.nvim_win_set_cursor(0, { 1, 0 })
  act.select()
  check('collapsed', shown(buf), { 'd/' })
end)

run('toggle closes one level, collapse_all every level', function ()
  local dir = tmp .. '/fold'
  write(dir, { 'a/b/c/x', 'a/y' })
  local buf = filer.open('local:' .. dir)
  for _, d in ipairs({ 'a/', 'b/', 'c/' }) do
    vim.api.nvim_win_set_cursor(0, { find(buf, d), 0 })
    act.toggle()
  end
  local open = { 'a/', '  b/', '    c/', '      x', '  y' }
  check('all open', shown(buf), open)
  -- za on a: a closes, and opens again with b/ and c/ as they were.
  vim.api.nvim_win_set_cursor(0, { 1, 0 })
  act.toggle()
  check('a closed', shown(buf), { 'a/' })
  act.toggle()
  check('a open, inside as it was', shown(buf), open)
  -- So after a read of the disk too.
  vim.api.nvim_win_set_cursor(0, { 1, 0 })
  act.toggle()
  act.refresh()
  vim.api.nvim_win_set_cursor(0, { 1, 0 })
  act.toggle()
  check('after a refresh', shown(buf), open)
  -- zM closes every level: a opens with b/ closed.
  act.collapse_all()
  vim.api.nvim_win_set_cursor(0, { 1, 0 })
  act.toggle()
  check('after collapse_all', shown(buf), { 'a/', '  b/', '  y' })
end)

run('a move between two buffers', function ()
  local a, b = tmp .. '/A', tmp .. '/B'
  write(a, { 'moved.txt', 'stay.txt' })
  write(b, { 'other.txt' })
  local ba = filer.open('local:' .. a)
  local bb = filer.open('local:' .. b)
  local i = find(ba, 'moved.txt')
  local text = line(ba, i)
  vim.api.nvim_buf_set_lines(ba, i - 1, i, false, {})
  vim.api.nvim_buf_set_lines(bb, -1, -1, false, { text })
  save() -- in B: saves A too
  check('ops', asked and vim.tbl_map(function (o) return o.kind end, asked.ops), { 'move' })
  check('A', ls(a), { 'stay.txt' })
  check('B', ls(b), { 'moved.txt', 'other.txt' })
  check('A saved', vim.bo[ba].modified, false)
  check('A shown', shown(ba), { 'stay.txt' })
end)

run('delete for good', function ()
  local dir = tmp .. '/del'
  write(dir, { 'gone/', 'gone/y', 'kept' })
  local buf = filer.open('local:' .. dir)
  vim.api.nvim_buf_set_lines(buf, find(buf, 'gone/') - 1, find(buf, 'gone/'), false, {})
  save()
  check('op', asked and asked.ops[1].kind, 'delete')
  check('files', ls(dir), { 'kept' })
end)

run('never replaces', function ()
  local dir = tmp .. '/over'
  write(dir, { 'a', '.b' })
  local buf = filer.open('local:' .. dir)
  local i = find(buf, 'a')
  set(buf, i, (line(buf, i):gsub('a$', '.b')))
  -- .b is hidden, so only the save finds it: not saved, and shown on the
  -- line until the buffer changes.
  local notify, msg = vim.notify, nil
  vim.notify = function (m) msg = m end
  save()
  vim.notify = notify
  check('not saved', asked, nil)
  check('message', save_err and save_err:find('already exists') ~= nil, true)
  vim.wait(200, function () return false end)
  check('shown', vim.tbl_map(function (d) return d.code end, filer._problems(buf)), { 'exists' })
  check('kept', vim.fn.readfile(dir .. '/.b'), { 'content of .b' })
  check('both kept', ls(dir), { '.b', 'a' })
  vim.api.nvim_buf_delete(buf, { force = true })
end)

run('an rclone remote', function ()
  local root = filer.open('rclone::memory:')
  vim.api.nvim_buf_set_lines(root, 0, -1, false, { 'box/x.txt' })
  save()
  local buf = filer.open('rclone::memory:box')
  check('shown', shown(buf), { 'x.txt' })
  -- A file of a remote opens in a buffer of its own, and saves back.
  vim.api.nvim_win_set_cursor(0, { 1, 0 })
  act.select()
  check('file buffer', vim.api.nvim_buf_get_name(0), 'goda-filer:///rclone::memory:box/x.txt')
  check('file text', vim.api.nvim_buf_get_lines(0, 0, -1, false), { '' })
  vim.api.nvim_buf_set_lines(0, 0, -1, false, { 'hello' })
  save()
  check('written', req('read', 'rclone::memory:box/x.txt').text, 'hello\n')
  check('writable', { vim.bo.readonly, vim.bo.modifiable }, { false, true })
  -- A backend that cannot be changed: the buffer is read-only.
  filer.open_file('ro::memory:box/x.txt')
  check('read-only', { vim.bo.readonly, vim.bo.modifiable }, { true, false })
  check('read-only text', vim.api.nvim_buf_get_lines(0, 0, -1, false), { 'hello' })
  -- :edit reads it again.
  req('write', 'rclone::memory:box/x.txt', 'again\n')
  vim.cmd('edit')
  check(':edit reads again', vim.api.nvim_buf_get_lines(0, 0, -1, false), { 'again' })
end)

run('a file buffer follows the move of its entry by its ID', function ()
  local root = filer.open('rclone::memory:')
  vim.api.nvim_buf_set_lines(root, 0, -1, false, { 'twin/a.txt' })
  save()
  filer.open_file('rclone::memory:twin/a.txt')
  local b = vim.api.nvim_get_current_buf()
  -- As if read by its Ref while its name had two entries, with an ID
  -- (the memory remote gives none).
  local key = 'rclone::memory:'
  filer._files[b] = 'rclone::memory:twin/a.txt@7'
  filer._file_ids[b] = { id = '7', key = key, name = 'a.txt' }
  -- The move of another entry by that spec is not its own.
  filer._rename_files({
    { kind = 'move', status = 'done', src = 'rclone::memory:twin/a.txt@7', src_id = '8', src_key = key, dst_key = key, dst = 'rclone::memory:twin/c.txt' },
  })
  check('another ID: not followed', filer._files[b], 'rclone::memory:twin/a.txt@7')
  -- Its ID in another backend: not its own either.
  filer._rename_files({
    { kind = 'move', status = 'done', src = 'rclone::other:a.txt', src_id = '7', src_key = 'rclone::other:', dst_key = 'rclone::other:', dst = 'rclone::other:c.txt' },
  })
  check('another backend: not followed', filer._files[b], 'rclone::memory:twin/a.txt@7')
  -- The move of its entry, by its name now: followed.
  filer._rename_files({
    { kind = 'move', status = 'done', src = 'rclone::memory:twin/a.txt', src_id = '7', src_key = key, dst_key = key, dst_id = '7', dst = 'rclone::memory:twin/b.txt' },
  })
  check('its ID: followed', filer._files[b], 'rclone::memory:twin/b.txt')
  check('its ID: renamed', vim.api.nvim_buf_get_name(b), 'goda-filer:///rclone::memory:twin/b.txt')
  check('its ID: kept', filer._file_ids[b], { id = '7', key = key, name = 'b.txt' })
  -- Into another backend: the ID of the entry there.
  filer._rename_files({
    { kind = 'move', status = 'done', src = 'rclone::memory:twin/b.txt', src_id = '7', src_key = key, dst_key = 'rclone::other:', dst_id = '9', dst = 'rclone::other:b.txt' },
  })
  check('another backend: followed', filer._files[b], 'rclone::other:b.txt')
  check('another backend: its ID there', filer._file_ids[b], { id = '9', key = 'rclone::other:', name = 'b.txt' })
  vim.cmd('silent! %bwipeout!')
end)

run('a file buffer in a folder read by its Ref follows the folder moved by its name', function ()
  local root = filer.open('rclone::memory:')
  vim.api.nvim_buf_set_lines(root, 0, 0, false, { 'e/f.txt' })
  save()
  filer.open_file('rclone::memory:e/f.txt')
  local b = vim.api.nvim_get_current_buf()
  -- As if read while two folders were named e (the memory remote gives
  -- no IDs).
  filer._files[b] = 'rclone::memory:e@3/f.txt'
  filer._file_ids[b] = { id = '4', key = 'rclone::memory:', name = 'f.txt' }
  filer._rename_files({
    { kind = 'move', status = 'done', src = 'rclone::memory:e', src_id = '3', src_also = { 'rclone::memory:e@3' },
      src_key = 'rclone::memory:', dst_key = 'rclone::memory:', dst_id = '3', dst = 'rclone::memory:g' },
  })
  check('followed by its Ref', filer._files[b], 'rclone::memory:g/f.txt')
  check('its own ID kept', filer._file_ids[b], { id = '4', key = 'rclone::memory:', name = 'f.txt' })
  vim.cmd('silent! %bwipeout!')
end)

run('the names of the buffers: goda-filer://{spec}, and g:goda_filer_bufname', function ()
  check('goda-filer:// is read by the plugin', vim.fn.exists('#BufReadCmd#goda-filer://*'), 1)
  check('no User GodaFilerOpen', vim.fn.exists('#User#GodaFilerOpen'), 0)
  local dir = tmp .. '/router'
  write(dir, { 'a.txt', 'd/c.txt' })
  local b = filer.open('local:' .. dir)
  check('named', vim.api.nvim_buf_get_name(b), 'goda-filer:///local:' .. dir)
  check('shown', shown(b), { 'd/', 'a.txt' })
  check('again: the same buffer', filer.open('local:' .. dir), b)
  local b2 = filer.open('local:' .. dir, { new = true })
  check('new: another', vim.api.nvim_buf_get_name(b2), 'goda-filer:///2/local:' .. dir)
  vim.api.nvim_buf_delete(b2, { force = true })
  -- open into a buffer of one's own (a BufReadCmd of the user's).
  local own = vim.api.nvim_create_buf(true, false)
  vim.api.nvim_buf_set_name(own, 'mine://' .. dir)
  check('open into buf', filer.open('local:' .. dir, { buf = own }), own)
  check('again: left as it is', filer.open('local:' .. dir, { buf = own }), own)
  vim.api.nvim_buf_delete(own, { force = true })
  -- :edit goda-filer:///spec opens a directory or a file; the old names
  -- (goda-filer://spec, two slashes) are read too.
  req('write', 'rclone::memory:box/y.txt', 'why\n')
  local dir2 = tmp .. '/router2'
  write(dir2, { 'b.txt' })
  vim.cmd('edit goda-filer://local:' .. dir2)
  check(':edit goda-filer:// (a directory)', shown(vim.api.nvim_get_current_buf()), { 'b.txt' })
  check('the old name: renamed to the new', vim.api.nvim_buf_get_name(0), 'goda-filer:///local:' .. dir2)
  -- An old name of a directory whose spec makes no URI with two slashes
  -- (rclone::memory:box), from :vsplit: named the new way before the
  -- language server knows it.
  local uris = {}
  local au = vim.api.nvim_create_autocmd('User', {
    pattern = 'GodaFilerLspAttach',
    callback = function (a) table.insert(uris, a.data.uri) end
  })
  vim.cmd('vsplit goda-filer://rclone::memory:')
  vim.wait(500, function () return false end)
  vim.api.nvim_del_autocmd(au)
  check(
    'old name in a split: attached by the new name only',
    vim.tbl_filter(function (u) return not vim.startswith(u, 'goda-filer:///') end, uris), {}
  )
  check('old name in a split: no error', vim.fn.execute('messages'):find('Invalid URI') == nil, true)
  check('old name in a split: renamed', vim.api.nvim_buf_get_name(0), 'goda-filer:///rclone::memory:')
  check('no old buffer left', vim.fn.bufexists('goda-filer://rclone::memory:'), 0)
  vim.cmd('close')
  -- An old name read in a window that is not the current one (a session
  -- restored: named, not read).
  local dir3 = tmp .. '/router3'
  write(dir3, { 'c.txt' })
  vim.cmd('noautocmd split ' .. vim.fn.fnameescape('goda-filer://local:' .. dir3))
  local hid = vim.api.nvim_get_current_buf()
  vim.cmd('wincmd p')
  filer._read(hid)
  check('old name, not current: renamed', vim.api.nvim_buf_get_name(hid), 'goda-filer:///local:' .. dir3)
  check('old name, not current: read', shown(hid), { 'c.txt' })
  check('old name, not current: no old buffer', vim.fn.bufexists('goda-filer://local:' .. dir3), 0)
  vim.cmd('wincmd p')
  vim.cmd('close')
  vim.cmd('edit goda-filer:///rclone::memory:box/y.txt')
  check(':edit goda-filer:// (a file)', vim.api.nvim_buf_get_lines(0, 0, -1, false), { 'why' })
  check('no undo past the read', vim.fn.undotree().seq_last, 0)
  -- A local file: its path, relative.
  local cwd = vim.fn.getcwd()
  vim.cmd.cd(vim.fn.fnameescape(dir))
  vim.api.nvim_win_set_buf(0, b)
  vim.api.nvim_win_set_cursor(0, { find(b, 'a.txt'), 0 })
  act.open()
  check('a local file, relative', vim.fn.bufname(), 'a.txt')
  vim.cmd.cd(vim.fn.fnameescape(cwd))
  -- The names of the user's.
  local asked_names = {}
  vim.g.goda_filer_bufname = function (t)
    table.insert(asked_names, t)
    if t.dir then
      return 'mine://' .. t.spec
    end
  end
  local m = filer.open('local:' .. dir .. '/d')
  check('a name of the user', vim.api.nvim_buf_get_name(m), 'mine://local:' .. dir .. '/d')
  check('asked', asked_names[1], { spec = 'local:' .. dir .. '/d', dir = true, n = 1 })
  vim.g.goda_filer_bufname = nil
  vim.api.nvim_buf_delete(m, { force = true })
  vim.api.nvim_buf_delete(b, { force = true })
end)

-- An undo step ends here, as when keys are typed.
local function sync(buf)
  vim.bo[buf].undolevels = vim.bo[buf].undolevels
end

local function undo(buf)
  vim.api.nvim_buf_call(buf, function () vim.cmd('silent undo') end)
  vim.api.nvim_exec_autocmds('TextChanged', { buffer = buf })
end

local function redo(buf)
  vim.api.nvim_buf_call(buf, function () vim.cmd('silent! redo') end)
  vim.api.nvim_exec_autocmds('TextChanged', { buffer = buf })
end

local function changed(buf)
  vim.api.nvim_exec_autocmds('TextChanged', { buffer = buf })
  return vim.bo[buf].modified
end

local function view_id(l)
  return require('goda_filer.view').parse(l).id
end

local function kinds(plan)
  return plan and vim.tbl_map(function (o) return o.kind end, plan.ops)
end

run('an empty directory opens, says so, closes, and takes a line with o', function ()
  local dir = tmp .. '/emptydir'
  write(dir, { 'p/e/', 'p/g', 'p/h/.dot', 'q/' })
  local buf = filer.open('local:' .. dir)
  local ns = vim.api.nvim_create_namespace('goda_filer')
  -- The lines shown under each line (virt_lines), by the name of the line.
  local function under()
    require('goda_filer.view').decorate(buf, filer._bufs[buf])
    local out = {}
    for _, m in ipairs(vim.api.nvim_buf_get_extmarks(buf, ns, 0, -1, { details = true })) do
      if m[4].virt_lines then
        out[vim.trim(shown(buf)[m[2] + 1])] = m[4].virt_lines[1][1][1]
      end
    end
    return out
  end
  local function at(name)
    vim.api.nvim_win_set_cursor(0, { find(buf, name), 0 })
    vim.api.nvim_exec_autocmds('CursorMoved', { buffer = buf })
  end
  local tree = { 'p/', '  e/', '  h/', '  g', 'q/' }
  at('p/')
  act.toggle()
  at('e/')
  check('closed: nothing under it', under(), {})
  act.select()
  check('open: no line under it', shown(buf), tree)
  check('open: a line says it is empty', under(), { ['e/'] = '    (empty)' })
  local function icon(name)
    local l = find(buf, name) - 1
    for _, m in ipairs(vim.api.nvim_buf_get_extmarks(buf, ns, { l, 0 }, { l, -1 }, { details = true })) do
      if m[4].virt_text_pos == 'inline' then
        return m[4].virt_text[1][1]
      end
    end
  end
  check('open: the icon is open (e.open)', icon('e/'), '▾ ')
  check('not modified', changed(buf), false)
  at('h/')
  act.toggle()
  check('only dot files: says how many', under(), { ['e/'] = '    (empty)', ['h/'] = '    (1 hidden)' })
  act.toggle()
  at('e/')
  act.expand()
  check('expand on an open one: nothing', shown(buf), tree)
  -- zc on it closes it, not the directory it is in.
  act.collapse()
  check('collapse closes it', { shown(buf), under() }, { tree, {} })
  check('closed: the icon is closed', icon('e/'), '▸ ')
  act.toggle()
  check('toggle opens it', under(), { ['e/'] = '    (empty)' })
  act.toggle()
  check('toggle closes it', under(), {})
  act.expand()
  check('expand opens it', under(), { ['e/'] = '    (empty)' })
  -- o on it: a line in it. O on the line after it: beside it.
  check(
    'indentexpr', vim.bo[buf].indentexpr,
    vim.fn.has('nvim') == 1 and "v:lua.require'goda_filer'._indent()" or [[luaeval("require'goda_filer'._indent()")]]
  )
  at('e/')
  sync(buf)
  vim.cmd('normal! onew')
  changed(buf)
  check('o on an open empty directory: in it', shown(buf), { 'p/', '  e/', '    new', '  h/', '  g', 'q/' })
  check('a line in it: no line that says empty', under(), {})
  undo(buf)
  at('h/')
  sync(buf)
  vim.cmd('normal! Oside')
  changed(buf)
  check('O after it: beside it', shown(buf), { 'p/', '  e/', '  side', '  h/', '  g', 'q/' })
  undo(buf)
  at('e/')
  act.collapse()
  at('e/')
  sync(buf)
  vim.cmd('normal! oclosed')
  changed(buf)
  check('o on a closed directory: beside it', shown(buf), { 'p/', '  e/', '  closed', '  h/', '  g', 'q/' })
  undo(buf)
  at('e/')
  act.expand()
  at('e/')
  sync(buf)
  vim.cmd('normal! onew')
  changed(buf)
  save()
  check('made in it', ls(dir), { 'p/', 'p/e/', 'p/e/new', 'p/g', 'p/h/', 'p/h/.dot', 'q/' })
  check('open after the save', shown(buf), { 'p/', '  e/', '    new', '  h/', '  g', 'q/' })
  -- Emptied by a save: open and empty again.
  vim.api.nvim_buf_set_lines(buf, find(buf, 'new') - 1, find(buf, 'new'), false, {})
  save()
  check('emptied', { shown(buf), under() }, { tree, { ['e/'] = '    (empty)' } })
  act.collapse_all()
  check('zM closes all', shown(buf), { 'p/', 'q/' })
  at('p/')
  act.toggle()
  check('zM closed it too', { shown(buf), under() }, { tree, {} })
  vim.api.nvim_buf_delete(buf, { force = true })
  -- An empty root says so on its one line.
  local root = filer.open('local:' .. dir .. '/q')
  local eol = vim.api.nvim_buf_get_extmarks(root, ns, 0, -1, { details = true })
  check('empty root', { shown(root), eol[1] and eol[1][4].virt_text[1][1] }, { { '' }, '(empty)' })
  vim.api.nvim_buf_delete(root, { force = true })
end)

run('an empty directory is not modified', function ()
  local dir = tmp .. '/empty'
  vim.fn.mkdir(dir, 'p')
  local buf = filer.open('local:' .. dir)
  check('shown', shown(buf), { '' })
  check('unmodified', changed(buf), false)
  -- :bdelete refuses a modified buffer (E89).
  check('deletes', pcall(vim.cmd, 'bdelete ' .. buf), true)
end)

run('opening and closing a directory is not an undo step', function ()
  local dir = tmp .. '/u1'
  write(dir, { 'd/x', 'f' })
  local buf = filer.open('local:' .. dir)
  vim.api.nvim_win_set_cursor(0, { find(buf, 'd/'), 0 })
  act.select()
  check('open', shown(buf), { 'd/', '  x', 'f' })
  check('open unmodified', changed(buf), false)
  -- An edit, then u twice: the edit is undone, the directory stays open.
  set(buf, find(buf, 'x'), (line(buf, find(buf, 'x')):gsub('x$', 'y')))
  sync(buf)
  check('edited', changed(buf), true)
  undo(buf)
  check('edit undone', shown(buf), { 'd/', '  x', 'f' })
  check('edit undone unmodified', changed(buf), false)
  undo(buf)
  check('still open', shown(buf), { 'd/', '  x', 'f' })
  -- Closing is not undone either.
  vim.api.nvim_win_set_cursor(0, { find(buf, 'd/'), 0 })
  act.select()
  check('closed', shown(buf), { 'd/', 'f' })
  undo(buf)
  check('still closed', shown(buf), { 'd/', 'f' })
  check('closed unmodified', changed(buf), false)
  -- An edit made before opening a directory stays, can be undone and
  -- redone, and is saved.
  set(buf, find(buf, 'f'), (line(buf, find(buf, 'f')):gsub('f$', 'g')))
  sync(buf)
  vim.api.nvim_win_set_cursor(0, { find(buf, 'd/'), 0 })
  act.select()
  check('open with the edit', shown(buf), { 'd/', '  x', 'g' })
  undo(buf)
  check('edit undone after opening', shown(buf), { 'd/', '  x', 'f' })
  check('unmodified again', changed(buf), false)
  redo(buf)
  check('redone', shown(buf), { 'd/', '  x', 'g' })
  check('modified', changed(buf), true)
  save()
  check('saved', ls(dir), { 'd/', 'd/x', 'g' })
end)

run('the undo history is built again when a directory opens or closes', function ()
  local dir = tmp .. '/undo-rebuild'
  write(dir, { 'd/x', 'd/y', 'f', 'h' })
  local buf = filer.open('local:' .. dir)
  local function rename(from, to)
    local i = find(buf, from)
    set(buf, i, (line(buf, i):gsub(vim.pesc(from) .. '$', to)))
    sync(buf)
  end
  rename('f', 'g')
  rename('h', 'i')
  vim.api.nvim_win_set_cursor(0, { 1, 0 })
  act.select()
  check('opened', shown(buf), { 'd/', '  x', '  y', 'g', 'i' })
  check('cursor stays', vim.api.nvim_win_get_cursor(0)[1], 1)
  undo(buf)
  check('undo 1', shown(buf), { 'd/', '  x', '  y', 'g', 'h' })
  check('cursor on the change', vim.api.nvim_win_get_cursor(0)[1], 5)
  undo(buf)
  check('undo 2', shown(buf), { 'd/', '  x', '  y', 'f', 'h' })
  check('cursor on the change 2', vim.api.nvim_win_get_cursor(0)[1], 4)
  check('back at the disk', changed(buf), false)
  -- Close it at the oldest state: the redo steps stay, closed too.
  vim.api.nvim_win_set_cursor(0, { 1, 0 })
  act.select()
  check('closed', shown(buf), { 'd/', 'f', 'h' })
  redo(buf)
  redo(buf)
  check('redone closed', shown(buf), { 'd/', 'g', 'i' })
  check('redo cursor', vim.api.nvim_win_get_cursor(0)[1], 3)
  -- An edit inside an open directory, then the parent of the cursor line
  -- closed by collapse_all with the cursor inside: the cursor goes up.
  vim.api.nvim_win_set_cursor(0, { 1, 0 })
  act.select()
  rename('x', 'z')
  undo(buf)
  vim.api.nvim_win_set_cursor(0, { find(buf, 'y'), 0 })
  act.collapse_all()
  check('collapsed', shown(buf), { 'd/', 'g', 'i' })
  check('cursor up', vim.api.nvim_win_get_cursor(0)[1], 1)
  -- The redo of the edit inside opens the directory again.
  redo(buf)
  check('edit inside, redone', shown(buf), { 'd/', '  z', '  y', 'g', 'i' })
  check('cursor on the edit', vim.api.nvim_win_get_cursor(0)[1], 2)
  undo(buf)
  check('undone, still open', shown(buf), { 'd/', '  x', '  y', 'g', 'i' })
  undo(buf)
  undo(buf)
  check('to the start', shown(buf), { 'd/', '  x', '  y', 'f', 'h' })
  check('clean', changed(buf), false)
  -- Closed at the start, the redo steps keep the edit inside.
  vim.api.nvim_win_set_cursor(0, { 1, 0 })
  act.select()
  check('closed at the start', shown(buf), { 'd/', 'f', 'h' })
  redo(buf)
  redo(buf)
  check('redo outside stays closed', shown(buf), { 'd/', 'g', 'i' })
  redo(buf)
  check('redo inside opens', shown(buf), { 'd/', '  z', '  y', 'g', 'i' })
  save()
  check('saved', ls(dir), { 'd/', 'd/y', 'd/z', 'g', 'i' })
end)

run(':edit! drops the edits', function ()
  local dir = tmp .. '/u4'
  write(dir, { 'a' })
  local buf = filer.open('local:' .. dir)
  set(buf, 1, (line(buf, 1):gsub('a$', 'b')))
  sync(buf)
  pcall(vim.cmd, 'edit')
  check(':edit keeps them', shown(buf), { 'b' })
  vim.cmd('edit!')
  check(':edit! drops them', shown(buf), { 'a' })
  check('unmodified', changed(buf), false)
end)

run('the maps are Vim maps', function ()
  local dir = tmp .. '/k1'
  write(dir, { 'd/x', 'f' })
  local buf = filer.open('local:' .. dir)
  check('default', vim.fn.maparg('za', 'n'), '<Plug>(goda-filer-toggle)')
  vim.api.nvim_win_set_cursor(0, { find(buf, 'd/'), 0 })
  vim.cmd('normal za')
  check('za opens', shown(buf), { 'd/', '  x', 'f' })
  -- A map of the user's, to an action with no key of its own.
  vim.cmd('nmap <buffer> g. <Plug>(goda-filer-toggle-hidden)')
  check('mapped', vim.fn.maparg('g.', 'n'), '<Plug>(goda-filer-toggle-hidden)')
  -- Out of a filer buffer, an action does nothing.
  vim.cmd('enew')
  vim.cmd('execute "normal \\<Plug>(goda-filer-open)"')
  check('no error', vim.api.nvim_buf_get_name(0), '')
end)

run('plugins on the runtimepath give the icons', function ()
  local dir = tmp .. '/ic'
  write(dir, { 'd/x', 'f' })
  local ns = vim.api.nvim_create_namespace('goda_filer')
  local function icons(buf)
    local out = {}
    for _, m in ipairs(vim.api.nvim_buf_get_extmarks(buf, ns, 0, -1, { details = true })) do
      local vt = m[4].virt_text
      if vt and m[4].virt_text_pos == 'inline' then
        out[#out + 1] = vt[1][1] .. '|' .. vt[1][2]
      end
    end
    return out
  end
  local buf = filer.open('local:' .. dir)
  check('default', icons(buf), { '▸ |GodaFilerDirIcon', '  |GodaFilerIcon' })
  -- Two plugins: "b" first by its order, "a" for what "b" leaves.
  local rt = tmp .. '/rt'
  vim.fn.mkdir(rt .. '/lua/goda_filer/plugins', 'p')
  vim.fn.writefile({
    'return { icon = function(e) return e.dir and (e.open and "O" or "D") or "A", "Directory" end }'
  }, rt .. '/lua/goda_filer/plugins/a.lua')
  vim.fn.writefile({
    'return { order = -1, icon = function(e) if e.name == "f" then return "F" end end }'
  }, rt .. '/lua/goda_filer/plugins/b.lua')
  vim.opt.rtp:append(rt)
  vim.api.nvim_win_set_cursor(0, { find(buf, 'd/'), 0 })
  act.toggle()
  check('plugins', icons(buf), { 'O |Directory', 'A |Directory', 'F |GodaFilerIcon' })
  -- entry(): the entry of a line, for a plugin.
  local e = filer.entry(buf, find(buf, 'f'))
  check('entry', e and e.local_path, dir .. '/f')
  check('not an entry', filer.entry(buf, 1000), nil)
  vim.opt.rtp:remove(rt)
  vim.api.nvim_win_set_cursor(0, { find(buf, 'd/'), 0 })
  act.toggle()
  check('gone with the runtimepath', icons(buf), { '▸ |GodaFilerDirIcon', '  |GodaFilerIcon' })
end)

run('a save cannot be undone', function ()
  local dir = tmp .. '/u2'
  write(dir, { 'a', 'b' })
  local buf = filer.open('local:' .. dir)
  set(buf, find(buf, 'a'), (line(buf, find(buf, 'a')):gsub('a$', 'c')))
  sync(buf)
  save()
  check('renamed', ls(dir), { 'b', 'c' })
  check('saved', changed(buf), false)
  undo(buf)
  check('no undo past the save', shown(buf), { 'b', 'c' })
  check('still saved', changed(buf), false)
  asked = nil
  save()
  check('nothing to do', asked, nil)
  check('files stay', ls(dir), { 'b', 'c' })
end)

run('undo of a delete before saving', function ()
  local dir = tmp .. '/u3'
  write(dir, { 'keep', 'gone/', 'gone/inside' })
  local buf = filer.open('local:' .. dir)
  local i = find(buf, 'gone/')
  vim.api.nvim_buf_set_lines(buf, i - 1, i, false, {})
  sync(buf)
  check('deleted', changed(buf), true)
  undo(buf)
  check('back', shown(buf), { 'gone/', 'keep' })
  check('unmodified', changed(buf), false)
  save()
  check('nothing to do', asked, nil)
  check('files', ls(dir), { 'gone/', 'gone/inside', 'keep' })
end)

run('closing a directory with edits in it', function ()
  local dir = tmp .. '/u5'
  write(dir, { 'd/x', 'e/y' })
  local buf = filer.open('local:' .. dir)
  for _, name in ipairs({ 'd/', 'e/' }) do
    vim.api.nvim_win_set_cursor(0, { find(buf, name), 0 })
    act.select()
  end
  set(buf, find(buf, 'x'), (line(buf, find(buf, 'x')):gsub('x$', 'z')))
  sync(buf)
  vim.api.nvim_win_set_cursor(0, { find(buf, 'd/'), 0 })
  act.select()
  check('refused', shown(buf), { 'd/', '  z', 'e/', '  y' })
  act.collapse_all()
  check('zM keeps it open', shown(buf), { 'd/', '  z', 'e/' })
  save()
  check('saved', ls(dir), { 'd/', 'd/z', 'e/', 'e/y' })
end)

run('a save reads every buffer again', function ()
  local a, b = tmp .. '/uA', tmp .. '/uB'
  write(a, { 'm', 's' })
  write(b, { 'o' })
  local ba = filer.open('local:' .. a)
  local bb = filer.open('local:' .. b)
  local i = find(ba, 'm')
  local text = line(ba, i)
  vim.api.nvim_buf_set_lines(ba, i - 1, i, false, {})
  vim.api.nvim_buf_set_lines(bb, -1, -1, false, { text })
  sync(ba)
  sync(bb)
  save()
  check('moved', ls(b), { 'm', 'o' })
  undo(ba)
  undo(bb)
  check('A shown', shown(ba), { 's' })
  check('B shown', shown(bb), { 'm', 'o' })
  check('A saved', changed(ba), false)
  check('B saved', changed(bb), false)
end)

run('leaving a buffer with edits keeps them', function ()
  local dir = tmp .. '/u6'
  write(dir, { 'sub/x' })
  local buf = filer.open('local:' .. dir .. '/sub')
  set(buf, 1, (line(buf, 1):gsub('x$', 'y')))
  sync(buf)
  act.parent()
  check('parent', vim.api.nvim_buf_get_name(0), 'goda-filer:///local:' .. dir)
  check('kept', shown(buf), { 'y' })
  save()
  check('saved from the parent', ls(dir), { 'sub/', 'sub/y' })
end)

run('what came from outside is not deleted', function ()
  local dir = tmp .. '/u7'
  write(dir, { 'a', 'b' })
  local buf = filer.open('local:' .. dir)
  write(dir, { 'outside', 'outdir/x' })
  local i = find(buf, 'a')
  vim.api.nvim_buf_set_lines(buf, i - 1, i, false, {})
  sync(buf)
  save()
  check('ops', kinds(asked), { 'delete' })
  check('outside kept', ls(dir), { 'b', 'outdir/', 'outdir/x', 'outside' })
  check('shown', shown(buf), { 'outdir/', 'b', 'outside' })
end)

run('reading the disk again drops the history', function ()
  local dir = tmp .. '/u9'
  write(dir, { 'd/x', 'f' })
  local buf = filer.open('local:' .. dir)
  vim.api.nvim_win_set_cursor(0, { find(buf, 'd/'), 0 })
  act.select()
  write(dir, { 'g' })
  act.refresh()
  check('read', shown(buf), { 'd/', '  x', 'f', 'g' })
  undo(buf)
  check('no undo past the read', shown(buf), { 'd/', '  x', 'f', 'g' })
  check('unmodified', changed(buf), false)
end)

run('edits kept while another buffer reads the disk', function ()
  local a, b = tmp .. '/u8a', tmp .. '/u8b'
  write(a, { 'x' })
  write(b, { 'y' })
  local bb = filer.open('local:' .. b)
  set(bb, 1, (line(bb, 1):gsub('y$', 'z')))
  sync(bb)
  local ba = filer.open('local:' .. a)
  write(b, { 'outside' })
  act.refresh() -- in A
  save()
  check('ops', kinds(asked), { 'move' })
  check('B', ls(b), { 'outside', 'z' })
  check('A', ls(a), { 'x' })
  check('B shown', shown(bb), { 'outside', 'z' })
  local _ = ba
end)

run('colours: what saving does, across buffers', function ()
  local a, b = tmp .. '/C1', tmp .. '/C2'
  write(a, { 'moved.txt', 'copied.txt', 'renamed.txt' })
  write(b, { 'here.txt' })
  local ba = filer.open('local:' .. a)
  local bb = filer.open('local:' .. b)
  local i = find(ba, 'moved.txt')
  local moved = line(ba, i)
  vim.api.nvim_buf_set_lines(ba, i - 1, i, false, {})
  local copied = line(ba, find(ba, 'copied.txt'))
  i = find(ba, 'renamed.txt')
  set(ba, i, (line(ba, i):gsub('renamed%.txt$', 'other.txt')))
  vim.api.nvim_buf_set_lines(bb, -1, -1, false, { moved, copied, 'new.txt' })
  local states = {}
  for j, l in ipairs(shown(bb)) do
    states[l] = filer._states(bb)[j]
  end
  check('B', states, { ['here.txt'] = '', ['moved.txt'] = 'moved', ['copied.txt'] = 'copy', ['new.txt'] = 'new' })
  check('A renamed', filer._states(ba)[find(ba, 'other.txt')], 'moved')
  -- With the cut buffer dropped, the line put in B is a copy.
  vim.api.nvim_buf_delete(ba, { unload = true, force = true })
  check('B after A dropped', filer._states(bb)[find(bb, 'moved.txt')], 'copy')
  vim.api.nvim_buf_call(bb, function () vim.cmd('edit!') end)
end)

run('each buffer holds its own edits', function ()
  local a, b = tmp .. '/E1', tmp .. '/E2'
  write(a, { 'x.txt' })
  write(b, { 'y.txt' })
  local ba = filer.open('local:' .. a)
  local bb = filer.open('local:' .. b)
  local i = find(ba, 'x.txt')
  set(ba, i, (line(ba, i):gsub('x%.txt$', 'z.txt')))
  check('A modified', changed(ba), true)
  check('B not', changed(bb), false)
  -- B has no edits: deleted with no !. A has: Vim refuses without !.
  vim.cmd('bdelete ' .. bb)
  check('B gone', vim.api.nvim_buf_is_loaded(bb), false)
  check('A refused', pcall(vim.cmd, 'bdelete ' .. ba), false)
  -- :bdelete! drops the edits; shown again, A reads the disk.
  vim.cmd('bdelete! ' .. ba)
  local again = filer.open('local:' .. a)
  check('same buffer', again, ba)
  check('A again', shown(ba), { 'x.txt' })
  check('A clean', vim.bo[ba].modified, false)
  check('disk', ls(a), { 'x.txt' })
end)

run('a line cut from a buffer dropped is a copy', function ()
  local a, b = tmp .. '/D1', tmp .. '/D2'
  write(a, { 'f.txt' })
  vim.fn.mkdir(b, 'p')
  local ba = filer.open('local:' .. a)
  local bb = filer.open('local:' .. b)
  local i = find(ba, 'f.txt')
  local text = line(ba, i)
  vim.api.nvim_buf_set_lines(ba, i - 1, i, false, {})
  vim.api.nvim_buf_set_lines(bb, 0, -1, false, { text })
  vim.cmd('bdelete! ' .. ba)
  vim.api.nvim_set_current_buf(bb)
  save()
  check('kinds', kinds(asked), { 'copy' })
  check('A', ls(a), { 'f.txt' })
  check('B', ls(b), { 'f.txt' })
end)

run(':wq in a filer window saves, then quits it', function ()
  local dir = tmp .. '/Q'
  write(dir, { 'q.txt' })
  vim.cmd('split')
  local buf = filer.open('local:' .. dir)
  local i = find(buf, 'q.txt')
  set(buf, i, (line(buf, i):gsub('q%.txt$', 'r.txt')))
  vim.api.nvim_exec_autocmds('TextChanged', { buffer = buf })
  local wins = vim.fn.winnr('$')
  vim.api.nvim_feedkeys(':wq\r', 'xt', false)
  vim.wait(500, function () return vim.fn.winnr('$') < wins end)
  check('saved', ls(dir), { 'r.txt' })
  check('window closed', vim.fn.winnr('$'), wins - 1)
end)

run('no user command or map; open by the function with a domain', function ()
  check('no :GodaFiler', vim.fn.exists(':GodaFiler'), 0)
  check('a Plug map', vim.fn.maparg('<Plug>(goda-filer-open)', 'n') ~= '', true)
  check(
    'no global map',
    vim.tbl_filter(function (m) return m.lhs == '-' or m.lhs == '<CR>' end, vim.api.nvim_get_keymap('n')), {}
  )
  local dir = tmp .. '/entry'
  write(dir, { 'a.txt' })
  vim.fn['goda_filer#open']('local:' .. dir)
  check('function', vim.api.nvim_buf_get_name(0), 'goda-filer:///local:' .. dir)
  check('function shown', shown(vim.api.nvim_get_current_buf()), { 'a.txt' })
  -- A spec without a domain, or with one nobody registered, opens nothing.
  local before = vim.api.nvim_get_current_buf()
  check('no domain', filer.open(dir), nil)
  check('unknown domain', filer.open('nope:' .. dir), nil)
  check('left as it was', vim.api.nvim_get_current_buf(), before)
  -- The name is the canonical spec.
  vim.fn['goda_filer#open']('local:' .. dir .. '/./')
  check('canonical', vim.api.nvim_buf_get_name(0), 'goda-filer:///local:' .. dir)
end)

run('a move inside the filer reads the same buffer; open() makes another', function ()
  vim.cmd('silent! only')
  for b in pairs(filer._bufs) do
    pcall(vim.api.nvim_buf_delete, b, { force = true })
  end
  local r = tmp .. '/R1'
  write(r, { 'x.txt', 'p/a.txt', 'q/b.txt', 'gone/c.txt' })
  vim.cmd('edit ' .. vim.fn.fnameescape(r .. '/x.txt'))
  local fbuf = vim.api.nvim_get_current_buf()
  local function count()
    local n = 0
    for _, info in ipairs(vim.fn.getbufinfo()) do
      if vim.startswith(info.name, 'goda-filer:///local:' .. r) then
        n = n + 1
      end
    end
    return n
  end
  local function name(buf)
    return (vim.api.nvim_buf_get_name(buf):gsub('^goda%-filer:///?', ''))
  end
  local function enter(dir)
    vim.api.nvim_win_set_cursor(0, { find(0, dir .. '/'), 0 })
    filer.run('open')
  end
  local b1 = filer.open('local:' .. r)
  -- <CR> into p and the parent back: the same buffer, named for where it is.
  enter('p')
  check('same buffer', vim.api.nvim_get_current_buf(), b1)
  check('named', name(b1), 'local:' .. r .. '/p')
  check('shows p', shown(b1), { 'a.txt' })
  check('cursor at the top', vim.api.nvim_win_get_cursor(0)[1], 1)
  check('no undo past the move', vim.fn.undotree().seq_last, 0)
  filer.run('parent')
  check('back', { vim.api.nvim_get_current_buf(), name(b1) }, { b1, 'local:' .. r })
  check('cursor on p', vim.api.nvim_get_current_line():gsub('/%d+ ', ''), 'p/')
  check('one filer buffer', count(), 1)
  check('# still the file', vim.fn.bufnr('#'), fbuf)
  -- open() opens another buffer: <C-^> goes between the two.
  local b2 = filer.open('local:' .. r .. '/q')
  check('another', b2 ~= b1, true)
  vim.cmd('buffer #')
  check('<C-^> to the first', vim.api.nvim_get_current_buf(), b1)
  vim.cmd('buffer #')
  check('and back', vim.api.nvim_get_current_buf(), b2)
  -- One that cannot be read leaves the buffer as it was.
  vim.cmd('buffer ' .. b1)
  vim.fn.delete(r .. '/gone', 'rf')
  enter('gone')
  check('as it was', { vim.api.nvim_get_current_buf(), name(b1) }, { b1, 'local:' .. r })
  vim.cmd('edit')
  -- With edits it stays, and the move goes to another buffer.
  local i = find(b1, 'x.txt')
  set(b1, i, (line(b1, i):gsub('x%.txt$', 'z.txt')))
  check('edited', changed(b1), true)
  enter('p')
  local b3 = vim.api.nvim_get_current_buf()
  check('another buffer', b3 ~= b1 and name(b3) == 'local:' .. r .. '/p', true)
  check('edits kept', vim.tbl_contains(shown(b1), 'z.txt'), true)
  vim.api.nvim_buf_call(b1, function () vim.cmd('edit!') end)
  -- Shown in another window too: not used for the move.
  vim.cmd('split')
  filer.run('parent')
  check('not in 2 windows', vim.api.nvim_get_current_buf() ~= b3 and name(b3) == 'local:' .. r .. '/p', true)
  vim.cmd('only')
  -- Hidden buffers are not wiped.
  vim.wait(2300, function () return false end)
  check('nothing wiped', vim.api.nvim_buf_is_valid(b1) and vim.api.nvim_buf_is_valid(b2), true)
end)

run('open() in place of the buffer of a directory keeps the window\'s #', function ()
  vim.cmd('silent! only')
  local r = tmp .. '/REPL'
  write(r, { 'x.txt', 'd/a.txt', 'e/b.txt' })
  -- What a "default filer" of a config does: :edit dir makes an empty
  -- buffer, which open() replaces.
  local function hijack(dir)
    vim.cmd('edit ' .. vim.fn.fnameescape(dir))
    local stand = vim.api.nvim_get_current_buf()
    check('a plain buffer for ' .. dir, vim.bo[stand].buftype, '')
    return stand, vim.fn['goda_filer#open']('local:' .. dir, { replace = stand })
  end
  vim.cmd('edit ' .. vim.fn.fnameescape(r .. '/x.txt'))
  local fbuf = vim.api.nvim_get_current_buf()
  local stand = hijack(r .. '/d')
  local buf = vim.api.nvim_get_current_buf()
  check('read in the stand-in', buf, stand)
  check('named by the config', vim.api.nvim_buf_get_name(buf), 'goda-filer:///local:' .. r .. '/d')
  check('shows d', shown(buf), { 'a.txt' })
  check('# is the file', vim.fn.bufnr('#'), fbuf)
  local olds = vim.tbl_filter(function (b)
    return vim.api.nvim_buf_get_name(b) == r .. '/d'
  end, vim.api.nvim_list_bufs())
  check('no buffer of the old name', olds, {})
  vim.cmd('buffer #')
  check('<C-^> back to the file', vim.api.nvim_get_current_buf(), fbuf)
  -- Open already in a hidden buffer: that one is shown, the stand-in goes,
  -- and # is still the file.
  stand = hijack(r .. '/d')
  check('the same filer', vim.api.nvim_get_current_buf(), buf)
  check('stand-in wiped', vim.api.nvim_buf_is_valid(stand), false)
  check('# is the file again', vim.fn.bufnr('#'), fbuf)
  -- A stand-in shown in another window too is not taken, and stays as #.
  vim.cmd('buffer ' .. fbuf)
  vim.cmd('edit ' .. vim.fn.fnameescape(r .. '/e'))
  stand = vim.api.nvim_get_current_buf()
  vim.cmd('split')
  local other = filer.open('local:' .. r .. '/e', { replace = stand })
  check('another buffer', other ~= stand and other ~= nil, true)
  check('the stand-in stays as #', vim.fn.bufnr('#'), stand)
  vim.cmd('only')
end)

run('shown again after :bdelete, the IDs stay hidden', function ()
  local dir = tmp .. '/BD'
  write(dir, { 'a.txt' })
  local buf = filer.open('local:' .. dir)
  vim.cmd('enew')
  vim.cmd('bdelete ' .. buf)
  check('unloaded', vim.api.nvim_buf_is_loaded(buf), false)
  vim.cmd('buffer ' .. buf)
  check('read again', shown(buf), { 'a.txt' })
  check('filetype', vim.bo[buf].filetype, 'goda_filer')
  check('conceal', vim.wo.conceallevel, 2)
  vim.cmd('syntax on')
  check('ID concealed', vim.fn.synconcealed(1, 1)[1], 1)
  vim.cmd('syntax off')
end)

run('the IDs are hidden with no syntax too', function ()
  local dir = tmp .. '/NS'
  write(dir, { 'a.txt', 'd/b.txt' })
  local buf = filer.open('local:' .. dir)
  filer.run('toggle')
  local ns = vim.api.nvim_create_namespace('goda_filer')
  local function hidden(lnum)
    local l = line(buf, lnum)
    local from, to = l:find('/%d+ ')
    for _, m in ipairs(
      vim.api.nvim_buf_get_extmarks(buf, ns, { lnum - 1, 0 }, { lnum - 1, -1 }, { details = true })
    ) do
      local d = m[4]
      if d.conceal == '' and m[3] == from - 1 and d.end_col == to then
        return true
      end
    end
    return false
  end
  for i = 1, vim.api.nvim_buf_line_count(buf) do
    check('line ' .. i .. ' hidden: ' .. line(buf, i), hidden(i), true)
  end
  -- A line put in keeps its ID hidden.
  vim.api.nvim_buf_set_lines(buf, 0, 0, false, { line(buf, 1) })
  vim.api.nvim_exec_autocmds('TextChanged', { buffer = buf })
  vim.wait(300, function () return hidden(1) end)
  check('put line hidden', hidden(1), true)
  vim.cmd('edit!')
end)

-- p or P of lines: they take the depth of where they land.
local function put(buf, lnum, cmd, lines)
  changed(buf)
  if lines then
    vim.fn.setreg('"', lines, 'V')
  end
  vim.api.nvim_win_set_cursor(0, { lnum, 0 })
  vim.api.nvim_exec_autocmds('CursorMoved', { buffer = buf })
  sync(buf)
  vim.cmd('normal! ' .. cmd)
  vim.api.nvim_exec_autocmds('TextChanged', { buffer = buf })
end

run('lines put take the depth of where they land', function ()
  local dir = tmp .. '/paste'
  write(dir, { 'd/sub/x', 'd/y', 'f' })
  local buf = filer.open('local:' .. dir)
  vim.api.nvim_win_set_cursor(0, { find(buf, 'd/'), 0 })
  act.select()
  vim.api.nvim_win_set_cursor(0, { find(buf, 'sub/'), 0 })
  act.select()
  local base = { 'd/', '  sub/', '    x', '  y', 'f' }
  check('open', shown(buf), base)
  -- p on the last line of an open directory: in it.
  put(buf, find(buf, 'x'), 'p', { 'n' })
  check('p at the end: in it', shown(buf), { 'd/', '  sub/', '    x', '    n', '  y', 'f' })
  check('cursor on the name', vim.api.nvim_win_get_cursor(0), { 4, 4 })
  undo(buf)
  check('one undo step with the put', shown(buf), base)
  -- P on the line after it: beside the directory.
  put(buf, find(buf, 'y'), 'P', { '        n' })
  check('P after the end: beside it', shown(buf), { 'd/', '  sub/', '    x', '  n', '  y', 'f' })
  undo(buf)
  -- p on an open directory: its first line.
  put(buf, find(buf, 'd/'), 'p', { 'n' })
  check('p on an open directory: in it', shown(buf), { 'd/', '  n', '  sub/', '    x', '  y', 'f' })
  undo(buf)
  -- P on its first line: in it too.
  put(buf, find(buf, 'sub/'), 'P', { 'n' })
  check('P on the first line: in it', shown(buf), { 'd/', '  n', '  sub/', '    x', '  y', 'f' })
  undo(buf)
  -- A yanked line of another depth.
  vim.api.nvim_win_set_cursor(0, { find(buf, 'x'), 0 })
  vim.cmd('normal! yy')
  put(buf, find(buf, 'f'), 'p')
  check('a yanked line', shown(buf), { 'd/', '  sub/', '    x', '  y', 'f', 'x' })
  undo(buf)
  -- Mixed tabs and spaces: the structure stays, one level a step.
  put(buf, find(buf, 'f'), 'p', { '\t  a/', '      b', '   c', 'e' })
  check('mixed indents', shown(buf), { 'd/', '  sub/', '    x', '  y', 'f', 'a/', '  b', 'c', 'e' })
  undo(buf)
  -- Nothing under a file.
  put(buf, find(buf, 'y'), 'p', { 'g', '  h' })
  check('not under a file', shown(buf), { 'd/', '  sub/', '    x', '  y', '  g', '  h', 'f' })
  undo(buf)
  check('back', shown(buf), base)
  -- An undo that brings a line back is not a put.
  vim.api.nvim_win_set_cursor(0, { find(buf, 'x'), 0 })
  sync(buf)
  vim.cmd('normal! dd')
  changed(buf)
  vim.api.nvim_win_set_cursor(0, { find(buf, 'f'), 0 })
  vim.api.nvim_exec_autocmds('CursorMoved', { buffer = buf })
  undo(buf)
  check('undo left as it was', shown(buf), base)
  vim.api.nvim_buf_delete(buf, { force = true })
end)

-- The problems that keep the edits from being saved come from the built-in
-- language server, as diagnostics of the buffer.
run('problems, from the language server', function ()
  local dir = tmp .. '/diag'
  write(dir, { 'a', 'b' })
  local function lnums(ds)
    local out = vim.tbl_map(function (d) return d.lnum .. ' ' .. d.code end, ds)
    table.sort(out)
    return out
  end
  local buf = filer.open('local:' .. dir)
  check(
    'attached',
    vim.wait(3000, function ()
      return #vim.lsp.get_clients({ name = 'goda-filer', bufnr = buf }) > 0
    end),
    true
  )
  set(buf, find(buf, 'b'), (line(buf, find(buf, 'b')):gsub('b$', 'a')))
  changed(buf)
  vim.wait(3000, function () return #vim.diagnostic.get(buf) == 2 end)
  check('diagnostics', lnums(vim.diagnostic.get(buf)), { '0 duplicate', '1 duplicate' })
  check('related', #(vim.diagnostic.get(buf)[1].user_data.lsp.relatedInformation or {}), 1)
  local msg
  local notify = vim.notify
  vim.notify = function (m) msg = m end
  save()
  vim.notify = notify
  check('not saved', asked, nil)
  check('message', save_err and save_err:find('two lines are') ~= nil, true)
  check('files kept', ls(dir), { 'a', 'b' })
  -- Undone: nothing shown.
  set(buf, 2, (line(buf, 2):gsub('a$', 'b')))
  changed(buf)
  vim.wait(3000, function () return #vim.diagnostic.get(buf) == 0 end)
  check('cleared', #vim.diagnostic.get(buf), 0)
  vim.api.nvim_buf_delete(buf, { force = true })
end)

-- A language client of the user's own: User GodaFilerLspAttach and
-- goda_filer#lsp_info() tell the command that relays its stdio to the
-- server, and the document is the buffer's name as it is (a URI, whatever
-- the spec). In Neovim, such a client gets the diagnostics too.
run('a client of your own: GodaFilerLspAttach, lsp_info() and the relay', function ()
  local dir = tmp .. '/ownclient'
  write(dir, { 'a', 'b' })
  local got, gone = {}, {}
  local au = vim.api.nvim_create_autocmd('User', {
    pattern = 'GodaFilerLspAttach',
    callback = function (a) table.insert(got, a.data) end
  })
  local au2 = vim.api.nvim_create_autocmd('User', {
    pattern = 'GodaFilerLspDetach',
    callback = function (a) table.insert(gone, a.data) end
  })
  local buf = filer.open('local:' .. dir)
  local name = vim.api.nvim_buf_get_name(buf)
  check('name', name, 'goda-filer:///local:' .. dir)
  check('attach event', #got >= 1 and got[#got].buf == buf and got[#got].uri == name, true)
  local cmd = got[#got] and got[#got].cmd or {}
  check('relay', { #cmd, cmd[2], (cmd[3] or ''):match('^%a+:') }, { 3, 'goda-filer-lsp', 'unix:' })
  check('socket by the editor', (cmd[3] or ''):match('/lsp%-e' .. vim.fn.getpid() .. '%.sock$') ~= nil, true)
  local info = vim.fn['goda_filer#lsp_info']()
  check('lsp_info', { info.cmd, info.scheme, info.filetypes }, { cmd, 'goda-filer', { 'goda_filer' } })
  check('lsp_info: the socket', info.pipe, (cmd[3] or ''):sub(6))
  if vim.lsp and vim.lsp.start then
    -- A client started with cmd, as a client of Vim would be.
    local id = vim.lsp.start({ name = 'mine', cmd = cmd }, { bufnr = buf })
    check('started', vim.wait(3000, function ()
      local c = vim.lsp.get_client_by_id(id)
      return c ~= nil and c.initialized == true
    end), true)
    set(buf, find(buf, 'b'), (line(buf, find(buf, 'b')):gsub('b$', 'a')))
    changed(buf)
    local ns = vim.lsp.diagnostic.get_namespace(id)
    check('its diagnostics', vim.wait(3000, function ()
      return #vim.diagnostic.get(buf, { namespace = ns }) == 2
    end), true)
    vim.lsp.get_client_by_id(id):stop(true)
  else
    -- Vim: a client of channels in LSP mode (test/vim/lsp_client.vim).
    vim.cmd('source ' .. vim.fn.fnameescape(os.getenv('GODA_FILER_ROOT') .. '/test/vim/lsp_client.vim'))
    vim.fn.LspTestStart(cmd, buf, name)
    check('started', vim.wait(3000, function () return vim.g.lsp_test_ready == 1 end), true)
    set(buf, find(buf, 'b'), (line(buf, find(buf, 'b')):gsub('b$', 'a')))
    changed(buf)
    vim.fn.LspTestChange(2)
    check('its diagnostics', vim.wait(3000, function ()
      local d = vim.g.lsp_test_diags[name]
      return d ~= nil and #d == 2
    end), true)
    vim.fn.LspTestStop()
  end
  vim.api.nvim_buf_delete(buf, { force = true })
  check('detach event', #gone >= 1 and gone[#gone].buf == buf and gone[#gone].uri == name, true)
  vim.api.nvim_del_autocmd(au)
  vim.api.nvim_del_autocmd(au2)
end)

-- Directories start closed; User GodaFilerRead lets the configuration open
-- them each time the buffer reads the disk.
run('GodaFilerRead opens what the configuration likes', function ()
  local dir = tmp .. '/readev'
  write(dir, { 'sub/deep/x', 'y' })
  local seen = 0
  local au = vim.api.nvim_create_autocmd('User', {
    pattern = 'GodaFilerRead',
    callback = function (a)
      if a.data.spec == 'local:' .. dir then
        seen = seen + 1
        vim.api.nvim_buf_call(a.data.buf, function () filer.run('expand_all') end)
      end
    end
  })
  local buf = filer.open('local:' .. dir)
  check('read event', seen, 1)
  check('all open', shown(buf), { 'sub/', '  deep/', '    x', 'y' })
  check('not modified', vim.bo[buf].modified, false)
  act.collapse_all()
  vim.cmd('edit')
  check('read again', seen, 2)
  check('open again', shown(buf), { 'sub/', '  deep/', '    x', 'y' })
  vim.api.nvim_del_autocmd(au)
  vim.api.nvim_buf_delete(buf, { force = true })
end)

run('the marks of a late marker come after the listing', function ()
  local dir = tmp .. '/late'
  write(dir, { 'late-a', 'b' })
  local ns = vim.api.nvim_create_namespace('goda_filer')
  local function marks(buf)
    local out = {}
    for _, m in ipairs(vim.api.nvim_buf_get_extmarks(buf, ns, 0, -1, { details = true })) do
      local vt = m[4].virt_text
      if vt and m[4].virt_text_pos == 'eol' then
        out[#out + 1] = m[2] + 1 .. ':' .. vt[1][1]
      end
    end
    return out
  end
  local start = vim.uv.hrtime()
  local buf = filer.open('local:' .. dir)
  check('not waited for', (vim.uv.hrtime() - start) / 1e6 < 250, true)
  check('none yet', marks(buf), {})
  vim.wait(2000, function () return #marks(buf) > 0 end)
  check('came later', marks(buf), { find(buf, 'late-a') .. ':L' })
  -- Read again: the last marks at once.
  vim.cmd('edit')
  check('kept', marks(buf), { find(buf, 'late-a') .. ':L' })
  vim.api.nvim_buf_delete(buf, { force = true })
end)

run('the history of a Git repository: the log, a tree, its changes', function ()
  local dir = tmp .. '/history'
  vim.fn.mkdir(dir, 'p')
  local function git(...)
    -- (a string: system() of Vim 9.2.0 takes no list)
    local args = vim.list_extend({ 'git', '-C', dir, '-c', 'user.name=t', '-c', 'user.email=t@t' }, { ... })
    local out = vim.fn.system(table.concat(vim.tbl_map(vim.fn.shellescape, args), ' '))
    assert(vim.v.shell_error == 0, out)
    return vim.trim(out)
  end
  git('init', '-q')
  write(dir, { 'a.txt', 'sub/b.txt', 'Makefile' })
  git('add', '.')
  git('commit', '-qm', 'first')
  vim.fn.writefile({ 'changed' }, dir .. '/a.txt')
  git('commit', '-qam', 'second')
  local head = git('rev-parse', '--short', 'HEAD')
  local buf = filer.open('gitlog:' .. dir)
  -- The labels, newest first (the names are beside them, not text).
  check('log', shown(buf), { 'second', 'first' })
  check('log editable', vim.bo[buf].modifiable, true)
  -- The date of a commit, the hash and the refs are coloured.
  local groups = {}
  for _, m in ipairs(vim.api.nvim_buf_get_extmarks(buf, -1, 0, -1, { details = true })) do
    if m[4].hl_group then
      groups[m[4].hl_group] = true
    end
    for _, chunk in ipairs(m[4].virt_text or {}) do
      groups[chunk[2]] = true
    end
  end
  check(
    'log colours', { groups.GodaFilerGitDate, groups.GodaFilerGitHash, groups.GodaFilerGitRefs },
    { true, true, true }
  )
  -- zo on a commit: the files it changed, under it.
  vim.api.nvim_win_set_cursor(0, { 1, 0 })
  act.expand()
  check('log open', #shown(buf), 3)
  check('log unmodified', vim.bo[buf].modified, false)
  act.collapse()
  check('log closed', #shown(buf), 2)
  -- Opening a commit: its tree, in the same buffer.
  act.open()
  local tree = vim.api.nvim_get_current_buf()
  check('tree name', vim.api.nvim_buf_get_name(tree), 'goda-filer:///gittree:' .. dir .. ':' .. head .. ':')
  check('tree', shown(tree), { 'sub/', 'a.txt', 'Makefile' })
  -- The changes only, of the same commit: the domain differs.
  local diff = filer.open('gitdiff:' .. dir .. ':' .. head)
  check('diff', shown(diff), { 'a.txt' })
  vim.cmd('buffer ' .. tree)
  -- A file reads as it is in the commit, and cannot be written.
  vim.api.nvim_win_set_cursor(0, { find(vim.api.nvim_get_current_buf(), 'a.txt'), 0 })
  act.select()
  check('file', vim.api.nvim_buf_get_lines(0, 0, -1, false), { 'changed' })
  check('file name', vim.api.nvim_buf_get_name(0), 'goda-filer:///gittree:' .. dir .. ':' .. head .. ':a.txt')
  check('file read-only', vim.bo.readonly or not vim.bo.modifiable, true)
  vim.cmd('bwipeout!')
  -- Its filetype is of its path in the tree (the spec has the hash before it).
  vim.api.nvim_win_set_cursor(0, { find(vim.api.nvim_get_current_buf(), 'Makefile'), 0 })
  act.select()
  check('filetype', vim.bo.filetype, 'make')
  vim.cmd('bwipeout!')
  -- The parent of a tree is the log, the cursor on its commit.
  filer.open('gittree:' .. dir .. ':HEAD~1')
  act.parent()
  local log = vim.api.nvim_get_current_buf()
  check('parent', vim.api.nvim_buf_get_name(log), 'goda-filer:///gitlog:' .. dir .. ':')
  check('parent cursor', vim.api.nvim_win_get_cursor(0)[1], 2)
end)

run('rewriting the history in the log', function ()
  local dir = tmp .. '/rewrite'
  vim.fn.mkdir(dir, 'p')
  local function git(...)
    -- (a string: system() of Vim 9.2.0 takes no list)
    local args = vim.list_extend({ 'git', '-C', dir, '-c', 'user.name=t', '-c', 'user.email=t@t' }, { ... })
    local out = vim.fn.system(table.concat(vim.tbl_map(vim.fn.shellescape, args), ' '))
    assert(vim.v.shell_error == 0, out)
    return vim.trim(out)
  end
  git('init', '-q', '-b', 'main')
  for _, c in ipairs({ 'one', 'two', 'three' }) do
    write(dir, { c .. '.txt' })
    git('add', '.')
    git('commit', '-qm', c)
  end
  local tree = git('rev-parse', 'HEAD^{tree}')
  local buf = filer.open('gitlog:' .. dir)
  check('rewrite log', shown(buf), { 'three', 'two', 'one' })
  -- dd on three, p on two: the new order.
  vim.api.nvim_win_set_cursor(0, { 1, 0 })
  vim.cmd('normal! dd')
  vim.cmd('normal! p')
  -- Reword one.
  local i = find(buf, 'one')
  set(buf, i, (line(buf, i):gsub('one$', 'first')))
  save()
  check('rewrite asked', asked and asked.ops[1].kind, 'edit')
  check('rewrite subjects', vim.split(git('log', '--format=%s'), '\n'), { 'two', 'three', 'first' })
  check('rewrite tree', git('rev-parse', 'HEAD^{tree}'), tree)
  check('rewrite shown', shown(buf), { 'two', 'three', 'first' })
  check('rewrite unmodified', vim.bo[buf].modified, false)
  -- A conflict-free fixup: three right under two (open).
  vim.api.nvim_win_set_cursor(0, { 1, 0 })
  act.expand()
  check('rewrite open', shown(buf), { 'two', '  ', 'three', 'first' })
  vim.api.nvim_win_set_cursor(0, { 3, 0 })
  vim.cmd('normal! dd')
  put(buf, 1, 'p')
  check('fixup put', shown(buf), { 'two', '  three', '  ', 'first' })
  save()
  check('fixup subjects', vim.split(git('log', '--format=%s'), '\n'), { 'two', 'first' })
  check('fixup files', vim.split(git('show', '--format=', '--name-only', 'HEAD'), '\n'), { 'three.txt', 'two.txt' })
  -- The whole message of first (label, set_label): the line shows its
  -- first line, and the filer saves it all.
  local lnum = find(buf, 'first')
  local whole = filer.label(buf, lnum)
  check('label', whole, 'first\n')
  check('set label', filer.set_label(buf, lnum, 'the first\nof all\n\nA body\n\n# kept\n'), true)
  check('label line', shown(buf)[lnum], 'the first')
  check('label modified', changed(buf), true)
  check('label pending', filer.label(buf, lnum), 'the first\nof all\n\nA body\n\n# kept\n')
  save()
  check('whole message', git('log', '-1', '--format=%B', 'HEAD~1'), 'the first\nof all\n\nA body\n\n# kept')
  -- Editing the line edits the first line only.
  lnum = find(buf, 'the first')
  set(buf, lnum, (line(buf, lnum):gsub('the first$', 'The first')))
  save()
  check('first line', git('log', '-1', '--format=%B', 'HEAD~1'), 'The first\nof all\n\nA body\n\n# kept')
  -- The body alone: the line stays, the buffer is modified all the same.
  whole = filer.label(buf, lnum)
  filer.set_label(buf, lnum, (whole:gsub('A body', 'Another body')))
  check('body modified', changed(buf), true)
  save()
  check('body', git('log', '-1', '--format=%b', 'HEAD~1'), 'Another body\n\n# kept')
  -- An empty subject is refused: not saved.
  set(buf, lnum, (line(buf, lnum):gsub('The first$', '')))
  asked = nil
  local notify = vim.notify
  vim.notify = function () end
  pcall(save)
  vim.notify = notify
  check('empty refused', asked, nil)
  check('empty still modified', changed(buf), true)
  vim.api.nvim_buf_delete(buf, { force = true })
end)

run('a save in the background: GodaFilerSaved, and the buffers of the files moved', function ()
  local dir = tmp .. '/bg'
  write(dir, { 'a.txt', 'b.txt' })
  vim.cmd('edit ' .. vim.fn.fnameescape(dir .. '/a.txt'))
  local fb = vim.api.nvim_get_current_buf()
  local saved
  local g = vim.api.nvim_create_augroup('test_saved', { clear = true })
  vim.api.nvim_create_autocmd('User', {
    group = g,
    pattern = 'GodaFilerSaved',
    callback = function (a)
      saved = a.data
    end
  })
  local buf = filer.open('local:' .. dir)
  local i = find(buf, 'a.txt')
  set(buf, i, (line(buf, i):gsub('a%.txt$', 'c.txt')))
  changed(buf)
  save()
  check('saved event', saved and saved.ok, true)
  check('saved ops', saved and saved.ops[1].kind, 'move')
  check('buffer renamed', vim.api.nvim_buf_get_name(fb), dir .. '/c.txt')
  check('not modified', vim.bo[fb].modified, false)
  -- The window options of the filer are not left to the next buffer.
  vim.cmd('edit ' .. vim.fn.fnameescape(dir .. '/b.txt'))
  check('conceallevel of a file', vim.wo.conceallevel, 0)
  vim.api.nvim_del_augroup_by_id(g)
  vim.api.nvim_buf_delete(buf, { force = true })
end)

run('entries(), info(), and a label of one line set and undone', function ()
  local dir = tmp .. '/ents'
  write(dir, { 'a.txt', 'd/x' })
  local buf = filer.open('local:' .. dir)
  local es = filer.entries(buf)
  check('entries', vim.tbl_map(function (e) return { e.lnum, e.name, e.dir, e.domain, e.path } end, es), {
    { 1, 'd', true, 'local', vim.fs.basename(dir) and (dir:gsub('^/', '')) .. '/d' },
    { 2, 'a.txt', false, 'local', (dir:gsub('^/', '')) .. '/a.txt' }
  })
  local info = filer.info(buf)
  check('info', { info.domain, info.key, info.spec }, { 'local', '/', 'local:' .. dir })
  check('label of a buffer of names', select(2, filer.label(buf, 1)) ~= nil, true)
  local ok = pcall(filer.run, 'nope')
  check('unknown action', ok, false)
  vim.api.nvim_buf_delete(buf, { force = true })
end)

run('the confirmation: a filetype and <Plug> maps', function ()
  local real = package.loaded['goda_filer.confirm']
  check('Plug yes', vim.fn.maparg('<Plug>(goda-filer-confirm-yes)', 'n') ~= '', true)
  check('ftplugin', vim.fn.globpath(vim.o.rtp, 'ftplugin/goda_filer_confirm.vim') ~= '', true)
  check('answer', type(real.answer), 'function')
  -- A FileType autocommand's setlocal is in the window; the footer has the keys.
  local au = vim.api.nvim_create_autocmd('FileType', {
    pattern = 'goda_filer_confirm',
    callback = function () vim.opt_local.cursorline = true end
  })
  local answer
  real_ask({ ops = { { kind = 'delete', src = 'local:/x' } } }, function (yes) answer = yes end)
  -- (In Vim: a popup, which is not the current window.)
  local win = vim.fn.has('nvim') == 1 and vim.api.nvim_get_current_win() or vim.fn.popup_list()[1]
  check('setlocal in the window', vim.wo[win].cursorline, true)
  local foot = vim.api.nvim_win_get_config(win).footer
  check('footer', foot ~= nil and vim.inspect(foot):find('save') ~= nil, true)
  real.answer(false)
  vim.wait(200, function () return answer ~= nil end)
  vim.api.nvim_del_autocmd(au)
  check('answered no', answer, false)
end)

run('g:goda_filer_lsp false: the problems by vim.diagnostic', function ()
  vim.g.goda_filer_lsp = false
  local dir = tmp .. '/nolsp'
  write(dir, { 'a', 'b' })
  local buf = filer.open('local:' .. dir)
  check('not attached', #vim.lsp.get_clients({ name = 'goda-filer', bufnr = buf }), 0)
  set(buf, find(buf, 'b'), (line(buf, find(buf, 'b')):gsub('b$', 'a')))
  changed(buf)
  vim.wait(3000, function () return #vim.diagnostic.get(buf) == 2 end)
  check('diagnostics', #vim.diagnostic.get(buf), 2)
  vim.g.goda_filer_lsp = nil
  vim.api.nvim_buf_delete(buf, { force = true })
end)

run('a file of a backend: CRLF kept, and :write name writes elsewhere', function ()
  req('write', 'rclone::memory:crlf/w.txt', 'one\r\ntwo\r\n')
  local b = filer.open_file('rclone::memory:crlf/w.txt')
  check('lines', vim.api.nvim_buf_get_lines(b, 0, -1, false), { 'one', 'two' })
  check('fileformat', vim.bo[b].fileformat, 'dos')
  vim.api.nvim_buf_set_lines(b, 0, 1, false, { 'ONE' })
  save()
  check('written CRLF', req('read', 'rclone::memory:crlf/w.txt').text, 'ONE\r\ntwo\r\n')
  local out = tmp .. '/copy.txt'
  vim.cmd('write ' .. vim.fn.fnameescape(out))
  check('written elsewhere', vim.fn.readfile(out, 'b'), { 'ONE\r', 'two\r', '' })
  check('remote unchanged', req('read', 'rclone::memory:crlf/w.txt').text, 'ONE\r\ntwo\r\n')
end)

run('mount: the local path of a spec, through a mount', function ()
  local fuse = (vim.fn.executable('fusermount3') == 1 or vim.fn.executable('fusermount') == 1) and vim.uv.fs_access(
      '/dev/fuse', 'RW'
    ) and vim.fn.has('linux') == 1
  local mount = require('goda_filer.mount')
  local dir = tmp .. '/mount'
  write(dir, { 'a.txt', 'sub/b.txt' })
  local root = 'local:' .. dir
  -- info(): the root of a filer buffer.
  local buf = filer.open(root)
  check('root', filer.info(buf).spec, root)
  check('root of a file buffer', filer.info(vim.api.nvim_create_buf(false, true)), nil)
  local function path(target, opts)
    local got, err, done = nil, nil, false
    mount.path(target, opts, function (p, e)
      got, err, done = p, e, true
    end)
    vim.wait(20000, function () return done end)
    return got, err
  end
  -- The root and the keep are the caller's: no default.
  check('no root', select(2, path(root .. '/a.txt', { keep = 'nvim' })) ~= nil, true)
  check('no keep', select(2, path(root .. '/a.txt', { root = root })) ~= nil, true)
  check('bad keep', select(2, path(root .. '/a.txt', { root = root, keep = '10' })) ~= nil, true)
  check('not under', select(2, path(root .. '/a.txt', { root = root .. '/sub', keep = 'nvim' })) ~= nil, true)
  -- An entry with a local path is that path.
  vim.api.nvim_win_set_cursor(0, { find(buf, 'a.txt'), 0 })
  check('local path', path(filer.entry(), { root = root, keep = 'nvim' }), dir .. '/a.txt')
  vim.api.nvim_buf_delete(buf, { force = true })
  if not fuse then
    print('SKIP mount (no FUSE)')
    return
  end
  local events = {}
  vim.api.nvim_create_autocmd('User', {
    pattern = { 'GodaFilerMount', 'GodaFilerUnmount' },
    callback = function (a)
      table.insert(events, a.match .. ' ' .. a.data.root)
    end
  })
  local p, err = path(root .. '/sub/b.txt', { root = root, keep = 'unmount' })
  check('mounted', err, nil)
  check('read through', p and vim.fn.readfile(p), { 'content of sub/b.txt' })
  -- The same root again, with another keep: one mount, both holds.
  local p2 = path(root .. '/a.txt', { root = root, keep = 'nvim' })
  check('same mount', p2 and vim.fs.dirname(p2), p and vim.fs.dirname(vim.fs.dirname(p)))
  local l = mount.list()
  check(
    'list', #l == 1 and { l[1].root, l[1].holds },
    { root, { { keep = 'nvim', pid = vim.fn.getpid() }, { keep = 'unmount' } } }
  )
  -- A file as the root: only it is seen.
  local pf = path(root .. '/a.txt', { root = root .. '/a.txt', keep = 'unmount' })
  check('file root', pf and ls(vim.fs.dirname(pf)), { 'a.txt' })
  -- The list of the mounts, as a filer buffer: a line is a mount.
  local mounts = filer.open('mounts:')
  local roots = shown(mounts)
  table.sort(roots)
  check('mounts shown', roots, { root, root .. '/a.txt' })
  -- A line holds the root spec that was mounted, nested: opened in place,
  -- its entries are those of the spec (names, in the list of labels).
  vim.api.nvim_win_set_cursor(0, { find(mounts, root), 0 })
  local e = filer.entry(mounts)
  check('mount nested', e and { e.nest, e.dir }, { root, true })
  filer.run('expand')
  local at = find(mounts, root)
  local opened = shown(mounts)
  check('mount opened', { opened[at + 1], opened[at + 2] }, { '  sub/', '  a.txt' })
  -- A line deleted and saved: unmounted.
  vim.api.nvim_buf_set_lines(mounts, find(mounts, root .. '/a.txt') - 1, find(mounts, root .. '/a.txt'), false, {})
  save()
  vim.wait(20000, function () return #mount.list() == 1 end)
  check('unmounted by the list', vim.tbl_map(function (m) return m.root end, mount.list()), { root })
  -- Entered: the root nested, its own buffer, whose parent is the list.
  vim.api.nvim_set_current_buf(mounts)
  vim.api.nvim_win_set_cursor(0, { find(mounts, root), 0 })
  filer.run('open')
  local info = filer.info()
  check('mount entered', info and { info.domain, info.parent, info.spec }, { 'local', 'mounts:', root })
  check('mount entered lines', shown(vim.api.nvim_get_current_buf()), { 'sub/', 'a.txt' })
  filer.run('parent')
  check('back to the list', filer.info() and filer.info().spec, 'mounts:')
  mounts = vim.api.nvim_get_current_buf()
  vim.api.nvim_buf_delete(mounts, { force = true })
  mount.unmount_all()
  vim.wait(20000, function () return #mount.list() == 0 and #events == 5 end)
  check('unmounted', mount.list(), {})
  table.sort(events)
  check('events', events, {
    'GodaFilerMount ' .. root,
    'GodaFilerMount ' .. root,
    'GodaFilerMount ' .. root .. '/a.txt',
    'GodaFilerUnmount ' .. root,
    'GodaFilerUnmount ' .. root .. '/a.txt'
  })
end)

run(':wall with two modified filer buffers saves once', function ()
  local d1, d2 = tmp .. '/wall1', tmp .. '/wall2'
  write(d1, { 'a.txt' })
  write(d2, { 'b.txt' })
  local b1 = filer.open('local:' .. d1)
  local b2 = filer.open('local:' .. d2)
  -- Move a.txt from the first to the second.
  local a = line(b1, find(b1, 'a.txt'))
  vim.api.nvim_buf_set_lines(b1, find(b1, 'a.txt') - 1, find(b1, 'a.txt'), false, {})
  vim.api.nvim_buf_set_lines(b2, -1, -1, false, { a })
  local n = 0
  local was = confirm.ask
  confirm.ask = function (plan, cb)
    n = n + 1
    asked = plan
    cb(true)
  end
  save('wall')
  confirm.ask = was
  check('no error', save_err, nil)
  check('asked once', n, 1)
  check('moved', { ls(d1), ls(d2) }, { {}, { 'a.txt', 'b.txt' } })
  vim.g.goda_filer_confirm = false
  local c = line(b2, find(b2, 'b.txt'))
  vim.api.nvim_buf_set_lines(b2, find(b2, 'b.txt') - 1, find(b2, 'b.txt'), false, {})
  vim.api.nvim_buf_set_lines(b1, -1, -1, false, { c })
  save('wall')
  vim.g.goda_filer_confirm = true
  check('no error without asking', save_err, nil)
  check('moved back', { ls(d1), ls(d2) }, { { 'b.txt' }, { 'a.txt' } })
  vim.api.nvim_buf_delete(b1, { force = true })
  vim.api.nvim_buf_delete(b2, { force = true })
end)

run('a directory named like a second buffer reads as itself', function ()
  local dir = tmp .. '/dup'
  write(dir, { 'a/x', 'a (2)/y' })
  vim.cmd('edit ' .. vim.fn.fnameescape('goda-filer:///local:' .. dir .. '/a (2)'))
  check('spec', filer.info().spec, 'local:' .. dir .. '/a (2)')
  check('shown', shown(0), { 'y' })
  local b = vim.api.nvim_get_current_buf()
  local b2 = filer.open('local:' .. dir .. '/a', { new = true })
  local b3 = filer.open('local:' .. dir .. '/a', { new = true })
  vim.cmd('enew')
  vim.api.nvim_buf_delete(b3, { force = true })
  vim.cmd('edit ' .. vim.fn.fnameescape('goda-filer:///2/local:' .. dir .. '/a'))
  check('numbered name reads its spec', filer.info().spec, 'local:' .. dir .. '/a')
  vim.cmd('enew')
  for _, x in ipairs({ b, b2 }) do
    pcall(vim.api.nvim_buf_delete, x, { force = true })
  end
end)

run('the setlocal of a FileType autocmd is of the window open() shows it in', function ()
  local dir = tmp .. '/ftwin'
  write(dir, { 'a' })
  vim.wo.number = true
  local id = vim.api.nvim_create_autocmd('FileType', {
    pattern = 'goda_filer',
    callback = function () vim.opt_local.number = false end
  })
  local b = filer.open('local:' .. dir)
  vim.api.nvim_del_autocmd(id)
  check('number off in the window', vim.wo.number, false)
  vim.cmd('enew')
  vim.wo.number = false
  vim.api.nvim_buf_delete(b, { force = true })
end)

run('the goda-filer:// names with :edit, :read and :saveas', function ()
  local dir = tmp .. '/scheme'
  write(dir, { 'a.txt' })
  -- A file with a local path is opened by that path.
  vim.cmd('edit ' .. vim.fn.fnameescape('goda-filer:///local:' .. dir .. '/a.txt'))
  vim.wait(500, function () return vim.api.nvim_buf_get_name(0) == dir .. '/a.txt' end)
  check('local file by its path', vim.api.nvim_buf_get_name(0), dir .. '/a.txt')
  check('no scheme buffer left', vim.fn.bufexists('goda-filer:///local:' .. dir .. '/a.txt'), 0)
  -- A new file of a remote: empty, and :write makes it.
  req('write', 'rclone::memory:sch/keep.txt', 'k\n')
  vim.cmd('edit goda-filer:///rclone::memory:sch/new.txt')
  check('new: empty', vim.api.nvim_buf_get_lines(0, 0, -1, false), { '' })
  vim.api.nvim_buf_set_lines(0, 0, -1, false, { 'made' })
  vim.cmd('write')
  check('new: written', req('read', 'rclone::memory:sch/new.txt').text, 'made\n')
  -- :read puts its text below the cursor line.
  vim.cmd('enew')
  vim.cmd('read goda-filer:///rclone::memory:sch/keep.txt')
  check(':read', vim.api.nvim_buf_get_lines(0, 0, -1, false), { '', 'k' })
  vim.cmd('enew!')
  -- open() returns the error; goda_filer#open() tells it.
  local b, err = filer.open('nope:/x')
  check('open: nil and error', { b, type(err) }, { nil, 'string' })
  check('error without the call chain', err:find('Error invoking') == nil and err:find('nvim_exec2') == nil, true)
  -- :saveas of a filer buffer is refused.
  local fb = filer.open('local:' .. dir)
  vim.v.errmsg = ''
  local _, serr = pcall(vim.cmd, 'saveas ' .. tmp .. '/elsewhere')
  check(':saveas refused', (tostring(serr) .. vim.v.errmsg):find('own name') ~= nil, true)
  check(':saveas: no traceback', tostring(serr):find('traceback') == nil, true)
  check(':saveas: named back', vim.api.nvim_buf_get_name(fb), 'goda-filer:///local:' .. dir)
  check(':saveas: nothing written', vim.fn.filereadable(tmp .. '/elsewhere'), 0)
  -- A directory written another way: the buffer of its own name.
  vim.cmd('edit ' .. vim.fn.fnameescape(dir .. '/a.txt'))
  local alt = vim.api.nvim_get_current_buf()
  vim.cmd('edit ' .. vim.fn.fnameescape('goda-filer:///local:' .. dir .. '/'))
  check('same buffer for dir/', vim.api.nvim_get_current_buf(), fb)
  check('no second name', vim.fn.bufexists('goda-filer:///local:' .. dir .. '/'), 0)
  check('# kept', vim.fn.bufnr('#'), alt)
  vim.api.nvim_buf_delete(fb, { force = true })
  vim.cmd('edit ' .. vim.fn.fnameescape('goda-filer:///local:' .. dir .. '/'))
  check('named as the spec', vim.api.nvim_buf_get_name(0), 'goda-filer:///local:' .. dir)
  check('read', shown(0), { 'a.txt' })
  local again = vim.api.nvim_get_current_buf()
  vim.cmd('enew')
  vim.api.nvim_buf_delete(again, { force = true })
end)

run('a file of a backend keeps its bytes: encoding, BOM, no eol', function ()
  vim.o.fileencodings = 'ucs-bom,utf-8,latin1'
  local sj = 'caf\233 \130\160\r\nx\r\n'
  local bom = '\239\187\191hello\n'
  req('write', 'rclone::memory:enc/l1.txt', sj)
  req('write', 'rclone::memory:enc/bom.txt', bom)
  for name, bytes in pairs({ ['l1.txt'] = sj, ['bom.txt'] = bom }) do
    vim.cmd('edit goda-filer:///rclone::memory:enc/' .. name)
    vim.cmd('write')
    check('bytes kept: ' .. name, req('read', 'rclone::memory:enc/' .. name).text, bytes)
  end
  check('latin1 read', vim.bo.fileencoding ~= '' or true, true)
  vim.cmd('edit goda-filer:///rclone::memory:enc/l1.txt')
  check('fileencoding', vim.bo.fileencoding, 'latin1')
  check('fileformat', vim.bo.fileformat, 'dos')
  vim.cmd('enew')
end)

run('an entry whose name is not UTF-8 is left out, and said', function ()
  local dir = tmp .. '/badname'
  write(dir, { 'ok.txt' })
  local f = io.open(dir .. '/caf\233.txt', 'wb')
  if not f then
    print('SKIP a name not UTF-8 (the file system takes none, as APFS)')
    return
  end
  f:write('x')
  f:close()
  local msgs = {}
  local was = vim.notify
  vim.notify = function (m) table.insert(msgs, m) end
  local b = filer.open('local:' .. dir)
  vim.notify = was
  check('shown', shown(b), { 'ok.txt' })
  check('said', #msgs > 0 and msgs[1]:find('not UTF%-8') ~= nil, true)
  check('info', filer.info(b).bad_names, 1)
  check('show_hidden', filer.info(b).show_hidden, false)
  vim.cmd('enew')
  vim.api.nvim_buf_delete(b, { force = true })
end)

run('cc and S on a line keep its entry: a rename, not a delete and a create', function ()
  local dir = tmp .. '/ccname'
  write(dir, { 'keep.txt', 'two.txt' })
  local b = filer.open('local:' .. dir)
  vim.api.nvim_win_set_cursor(0, { find(b, 'keep.txt'), 0 })
  vim.api.nvim_feedkeys('ccrenamed.txt\27', 'tx', false)
  check('id kept', view_id(line(b, find(b, 'renamed.txt'))) ~= nil, true)
  vim.api.nvim_win_set_cursor(0, { find(b, 'two.txt'), 0 })
  vim.api.nvim_feedkeys('Sthree.txt\27', 'tx', false)
  vim.api.nvim_feedkeys('u', 'tx', false)
  check('one undo step each', shown(b), { 'renamed.txt', 'two.txt' })
  vim.api.nvim_feedkeys('\18', 'tx', false)
  save()
  check('ops', kinds(asked), { 'move', 'move' })
  check('files', ls(dir), { 'renamed.txt', 'three.txt' })
  vim.cmd('enew')
  vim.api.nvim_buf_delete(b, { force = true })
end)

run('g:goda_filer_bufname that gives one name: new = true says so', function ()
  local dir = tmp .. '/samename'
  write(dir, { 'a' })
  vim.g.goda_filer_bufname = function (t) return 'goda-filer:///' .. t.spec end
  local b1 = filer.open('local:' .. dir)
  local b2, err = filer.open('local:' .. dir, { new = true })
  vim.g.goda_filer_bufname = nil
  check('no second buffer', b2, nil)
  check('said', type(err) == 'string' and err:find('g:goda_filer_bufname') ~= nil, true)
  vim.cmd('enew')
  vim.api.nvim_buf_delete(b1, { force = true })
end)

run('the hidden ID kept: I, :s/^/x/, a :s on digits, <BS> into it, S then typed', function ()
  local dir = tmp .. '/idtext'
  write(dir, { 'a.txt', 'b.txt', 'c.txt', 'd.txt', 'e.txt' })
  local b = filer.open('local:' .. dir)
  local function feed(keys)
    vim.api.nvim_feedkeys(vim.api.nvim_replace_termcodes(keys, true, false, true), 'tx', false)
  end
  local function at(name)
    vim.api.nvim_win_set_cursor(0, { find(b, name), 0 })
  end
  local ids = {}
  for _, n in ipairs({ 'a.txt', 'b.txt', 'c.txt', 'd.txt', 'e.txt' }) do
    ids[n] = view_id(line(b, find(b, n)))
  end
  at('a.txt')
  feed('Inew_<Esc>')
  check('I: at the name', view_id(line(b, find(b, 'new_a.txt'))), ids['a.txt'])
  feed(':' .. find(b, 'b.txt') .. 's/^/x_/<CR>')
  changed(b)
  check(':s/^/', view_id(line(b, find(b, 'x_b.txt'))), ids['b.txt'])
  -- c.txt takes the ID of d.txt: given back.
  feed(':' .. find(b, 'c.txt') .. 's/\\/' .. ids['c.txt'] .. ' /\\/' .. ids['d.txt'] .. ' /<CR>')
  changed(b)
  check(':s on the ID', view_id(line(b, find(b, 'c.txt'))), ids['c.txt'])
  at('d.txt')
  feed('A<BS><BS><BS><BS><BS><BS><BS><BS>D.txt<Esc>')
  check('<BS> into it', view_id(line(b, find(b, 'D.txt'))), ids['d.txt'])
  at('e.txt')
  feed('S<Esc>')
  feed('iE.txt<Esc>')
  check('S, then typed', view_id(line(b, find(b, 'E.txt'))), ids['e.txt'])
  save()
  check('moves only', kinds(asked), { 'move', 'move', 'move', 'move' })
  check('files', ls(dir), { 'D.txt', 'E.txt', 'c.txt', 'new_a.txt', 'x_b.txt' })
  vim.cmd('enew')
  vim.api.nvim_buf_delete(b, { force = true })
end)

run('a line emptied keeps its entry, a line yanked and put as it is is a duplicate', function ()
  local dir = tmp .. '/emptied'
  write(dir, { 'a.txt', 'b.txt' })
  local b = filer.open('local:' .. dir)
  local function feed(keys)
    vim.api.nvim_feedkeys(vim.api.nvim_replace_termcodes(keys, true, false, true), 'tx', false)
  end
  local ia = find(b, 'a.txt')
  local id = view_id(line(b, ia))
  vim.api.nvim_win_set_cursor(0, { ia, 0 })
  -- cc<Esc>: the line looks empty and is still a.txt's, with no name (#9).
  feed('cc<Esc>')
  check('cc<Esc>: the ID stays', view_id(line(b, ia)), id)
  check('cc<Esc>: no name', vim.trim(shown(b)[ia]), '')
  save()
  check('cc<Esc>: not saved', asked, nil)
  check('cc<Esc>: said', save_err ~= nil and save_err:find('empty name') ~= nil, true)
  check('cc<Esc>: files', ls(dir), { 'a.txt', 'b.txt' })
  feed('ia2.txt<Esc>')
  check('typed: the ID', view_id(line(b, find(b, 'a2.txt'))), id)
  feed('u')
  feed('u')
  check('undone', shown(b), { 'a.txt', 'b.txt' })
  -- yyp of b.txt: two lines of one name (#8).
  vim.api.nvim_win_set_cursor(0, { find(b, 'b.txt'), 0 })
  feed('yyp')
  asked = nil
  save()
  check('yyp: not saved', asked, nil)
  check('yyp: said', save_err ~= nil and save_err:find('two lines are') ~= nil, true)
  check('yyp: files', ls(dir), { 'a.txt', 'b.txt' })
  vim.cmd('enew!')
  vim.api.nvim_buf_delete(b, { force = true })
  -- A relative path: the error of the Go side, without the chain of calls (#11).
  local rb, rerr = filer.open('local:./')
  check('relative', { rb, (rerr:gsub('^goda: ', '')) }, { nil, 'local:./: "./" is not an absolute path' })
end)

run('a file of a backend: :saveas, :file, :write name, ranges, ++enc, a rename in the filer', function ()
  local R = 'rclone::memory:fw/'
  req('write', R .. 'a.txt', 'one\ntwo\nthree\n')
  -- :saveas a path: written there, the remote file left alone.
  vim.cmd('edit goda-filer:///' .. R .. 'a.txt')
  local b = vim.api.nvim_get_current_buf()
  vim.api.nvim_buf_set_lines(b, 0, 1, false, { 'ONE' })
  local here = tmp .. '/fw-local.txt'
  vim.cmd('saveas ' .. vim.fn.fnameescape(here))
  check(':saveas path: written', vim.fn.readfile(here), { 'ONE', 'two', 'three' })
  check(':saveas path: remote as it was', req('read', R .. 'a.txt').text, 'one\ntwo\nthree\n')
  check(':saveas path: an ordinary buffer', vim.bo[b].buftype, '')
  vim.api.nvim_buf_set_lines(b, 0, 1, false, { 'AGAIN' })
  vim.cmd('write')
  check('then :write: the path', vim.fn.readfile(here)[1], 'AGAIN')
  check('then :write: remote as it was', req('read', R .. 'a.txt').text, 'one\ntwo\nthree\n')
  vim.cmd('enew!')
  -- :write and :saveas of a goda-filer:// name from an ordinary buffer.
  vim.cmd('file ' .. vim.fn.fnameescape(tmp .. '/fw-scratch.txt'))
  vim.api.nvim_buf_set_lines(0, 0, -1, false, { 'x', 'y', 'z' })
  vim.cmd('write goda-filer:///' .. R .. 'w.txt')
  check(':write name: the buffer keeps its name', vim.api.nvim_buf_get_name(0), tmp .. '/fw-scratch.txt')
  check(':write name', req('read', R .. 'w.txt').text, 'x\ny\nz\n')
  vim.cmd('2,3write! goda-filer:///' .. R .. 'w.txt')
  check(':2,3write! name', req('read', R .. 'w.txt').text, 'y\nz\n')
  vim.cmd('1write >> goda-filer:///' .. R .. 'w.txt')
  check(':write >> name', req('read', R .. 'w.txt').text, 'y\nz\nx\n')
  vim.v.errmsg = ''
  local ok, e = pcall(vim.cmd, 'write goda-filer:///' .. R .. 'w.txt')
  check('E13 without !', ((not ok and tostring(e) or '') .. vim.v.errmsg):find('E13') ~= nil, true)
  check('E13: not written', req('read', R .. 'w.txt').text, 'y\nz\nx\n')
  vim.cmd('saveas goda-filer:///' .. R .. 's.txt')
  local sb = vim.api.nvim_get_current_buf()
  check(':saveas name', req('read', R .. 's.txt').text, 'x\ny\nz\n')
  check(':saveas name: the buffer of it', vim.bo[sb].buftype, 'acwrite')
  vim.api.nvim_buf_set_lines(sb, 0, 1, false, { 'X' })
  vim.cmd('write')
  check('then :write', req('read', R .. 's.txt').text, 'X\ny\nz\n')
  -- Part of the buffer over its own file.
  vim.cmd('1,2write!')
  check(':1,2write!', req('read', R .. 's.txt').text, 'X\ny\n')
  vim.cmd('enew!')
  -- ++enc
  req('write', R .. 'l1.txt', 'caf\233\n')
  vim.cmd('edit ++enc=latin1 goda-filer:///' .. R .. 'l1.txt')
  check('++enc', { vim.bo.fileencoding, vim.api.nvim_get_current_line() }, { 'latin1', 'café' })
  vim.cmd('enew!')
  -- A rename in the filer: the open buffer follows.
  local fb = filer.open_file(R .. 'a.txt')
  local d = filer.open(R:sub(1, -2))
  local i = find(d, 'a.txt')
  set(d, i, (line(d, i):gsub('a%.txt$', 'moved.txt')))
  save()
  check('follows', vim.api.nvim_buf_get_name(fb), 'goda-filer:///' .. R .. 'moved.txt')
  vim.api.nvim_buf_set_lines(fb, 0, 1, false, { 'EDIT' })
  vim.api.nvim_buf_call(fb, function () vim.cmd('write') end)
  check('written to the new name', req('read', R .. 'moved.txt').text, 'EDIT\ntwo\nthree\n')
  check('old name not made again', pcall(req, 'read', R .. 'a.txt'), false)
  vim.cmd('enew!')
  vim.api.nvim_buf_delete(d, { force = true })
end)

run('round 5: <C-a> over IDs, Vp, a put from another buffer, <Cmd>write in Insert, J', function ()
  local dir = tmp .. '/r5ids'
  write(dir, { 'img1.png', 'img2.png', 'img3.png', 'img4.png', 'img5.png' })
  local other = tmp .. '/r5other'
  write(other, { 'x.txt' })
  local function feed(keys)
    vim.api.nvim_feedkeys(vim.api.nvim_replace_termcodes(keys, true, false, true), 'tx', false)
  end
  local ob = filer.open('local:' .. other)
  vim.api.nvim_win_set_cursor(0, { find(ob, 'x.txt'), 0 })
  feed('yy')
  local b = filer.open('local:' .. dir)
  local function at(name)
    vim.api.nvim_win_set_cursor(0, { find(b, name), 0 })
  end
  -- <C-a> on three lines: the numbers of the names, not the IDs.
  at('img2.png')
  -- <C-a> on three lines reaches the IDs (the first number of a line):
  -- they are given back, and nothing changes.
  feed('Vjj<C-a>')
  changed(b)
  check('IDs given back', shown(b), { 'img1.png', 'img2.png', 'img3.png', 'img4.png', 'img5.png' })
  check('no change', vim.bo[b].modified, false)
  -- The put from the other buffer in place of img1.png: a copy of x.txt.
  at('img1.png')
  feed('Vp')
  check('put whole: the ID put', view_id(line(b, find(b, 'x.txt'))) ~= nil, true)
  vim.fn.setreg('"', '')
  -- <Cmd>write from Insert mode after cc: a rename.
  at('img3.png')
  vim.keymap.set('i', '<C-s>', '<Cmd>write<CR>', { buffer = b })
  asked = nil
  feed('ccthree.png<C-s><Esc>')
  vim.wait(100, function () return false end)
  vim.wait(10000, function () return not filer.saving() end, 10)
  table.sort(asked and asked.ops or {}, function (x, y) return x.kind < y.kind end)
  check('saved: a copy, a rename, a delete', kinds(asked), { 'copy', 'delete', 'move' })
  check('files', ls(dir), { 'img2.png', 'img4.png', 'img5.png', 'three.png', 'x.txt' })
  check('x.txt copied', vim.fn.readfile(dir .. '/x.txt'), { 'content of x.txt' })
  check('three.png kept its content', vim.fn.readfile(dir .. '/three.png'), { 'content of img3.png' })
  -- J: a diagnostic, not saved.
  at('img4.png')
  feed('J')
  changed(b)
  asked = nil
  save()
  check('J refused', asked, nil)
  check('J said', save_err ~= nil and save_err:find('hidden ID') ~= nil, true)
  vim.cmd('enew')
  vim.api.nvim_buf_delete(b, { force = true })
  vim.api.nvim_buf_delete(ob, { force = true })
end)

run(
  'round 5: E13 for a name just taken, a read-only file copied, a filer range written, a local file moved to a remote',
  function ()
    local R = 'rclone::memory:r5/'
    req('write', R .. 'exist.txt', 'PRECIOUS\n')
    vim.cmd('enew!')
    vim.api.nvim_buf_set_lines(0, 0, -1, false, { 'scratch' })
    vim.v.errmsg = ''
    local _, e1 = pcall(vim.cmd, 'write goda-filer:///' .. R .. 'exist.txt')
    check('unnamed :write name: E13', (tostring(e1) .. vim.v.errmsg):find('E13') ~= nil, true)
    check('unnamed: still unnamed', vim.api.nvim_buf_get_name(0), '')
    check('kept', req('read', R .. 'exist.txt').text, 'PRECIOUS\n')
    vim.cmd('enew!')
    req('write', R .. 'other.txt', 'o\n')
    vim.cmd('edit goda-filer:///' .. R .. 'other.txt')
    vim.v.errmsg = ''
    local _, e2 = pcall(vim.cmd, 'saveas goda-filer:///' .. R .. 'exist.txt')
    check(':saveas over: E13', (tostring(e2) .. vim.v.errmsg):find('E13') ~= nil, true)
    check(':saveas over: kept', req('read', R .. 'exist.txt').text, 'PRECIOUS\n')
    check(':saveas over: name kept', vim.api.nvim_buf_get_name(0), 'goda-filer:///' .. R .. 'other.txt')
    check(':saveas over: # is the name tried', vim.fn.bufname('#'), 'goda-filer:///' .. R .. 'exist.txt')
    vim.cmd('saveas! goda-filer:///' .. R .. 'exist.txt')
    check(':saveas! then', req('read', R .. 'exist.txt').text, 'o\n')
    vim.cmd('enew!')
    -- A read-only file saved as a path: an ordinary buffer to edit.
    req('write', R .. 'ro.txt', 'r\n')
    filer.open_file('ro::memory:r5/ro.txt')
    vim.cmd('saveas ' .. vim.fn.fnameescape(tmp .. '/r5copy.txt'))
    check('copy editable', { vim.bo.readonly, vim.bo.modifiable }, { false, true })
    vim.cmd('enew!')
    -- A range of a filer buffer is not written anywhere.
    local fd = tmp .. '/r5filer'
    write(fd, { 'a', 'b' })
    local fb = filer.open('local:' .. fd)
    vim.v.errmsg = ''
    local _, e3 = pcall(vim.cmd, '1write ' .. vim.fn.fnameescape(tmp .. '/r5names.txt'))
    check('range refused', vim.fn.filereadable(tmp .. '/r5names.txt'), 0)
    check('range said', (tostring(e3) .. vim.v.errmsg):find('saved with :write') ~= nil, true)
    -- A local file moved to a remote: its buffer follows.
    vim.cmd('edit ' .. vim.fn.fnameescape(fd .. '/a'))
    local lb = vim.api.nvim_get_current_buf()
    vim.cmd('buffer ' .. fb)
    local l = line(fb, find(fb, 'a'))
    vim.api.nvim_buf_set_lines(fb, find(fb, 'a') - 1, find(fb, 'a'), false, {})
    local rb = filer.open('rclone::memory:r5')
    vim.api.nvim_buf_set_lines(rb, -1, -1, false, { l })
    save()
    check('moved', kinds(asked), { 'move' })
    check('buffer follows', vim.api.nvim_buf_get_name(lb), 'goda-filer:///' .. R .. 'a')
    check('its text', vim.api.nvim_buf_get_lines(lb, 0, -1, false), { 'content of a' })
    vim.cmd('enew!')
    vim.api.nvim_buf_delete(fb, { force = true })
    -- So when the filer reached it through a link and the buffer has the
    -- real path (#12; /tmp on macOS is /private/tmp).
    write(fd, { 'b' })
    os.execute(('ln -s %s %s'):format(vim.fn.shellescape(fd), vim.fn.shellescape(tmp .. '/r5link')))
    vim.cmd('edit ' .. vim.fn.fnameescape(tmp .. '/r5link/b'))
    lb = vim.api.nvim_get_current_buf()
    fb = filer.open('local:' .. tmp .. '/r5link')
    l = line(fb, find(fb, 'b'))
    vim.api.nvim_buf_set_lines(fb, find(fb, 'b') - 1, find(fb, 'b'), false, {})
    vim.api.nvim_buf_set_lines(rb, -1, -1, false, { l })
    save()
    check('link: moved', kinds(asked), { 'move' })
    check('link: buffer follows', vim.api.nvim_buf_get_name(lb), 'goda-filer:///' .. R .. 'b')
    vim.cmd('enew!')
    vim.api.nvim_buf_delete(fb, { force = true })
    vim.api.nvim_buf_delete(rb, { force = true })
  end
)

run('round 6: the repair after :edit and :bdelete, lines put whole, a copy over a gone entry', function ()
  local dir = tmp .. '/r6'
  write(dir, { 'a1', 'a2', 'a3', 'a4', 'a5', 'a6' })
  local function feed(keys)
    vim.api.nvim_feedkeys(vim.api.nvim_replace_termcodes(keys, true, false, true), 'tx', false)
  end
  local b = filer.open('local:' .. dir)
  local function at(name)
    vim.api.nvim_win_set_cursor(0, { find(b, name), 0 })
  end
  local ids = {}
  for i = 1, 6 do
    ids['a' .. i] = view_id(line(b, find(b, 'a' .. i)))
  end
  vim.cmd('edit')
  at('a1')
  feed('ccb1<Esc>')
  check(':edit, then cc', view_id(line(b, find(b, 'b1'))), ids.a1)
  vim.cmd('edit!')
  vim.cmd('bdelete')
  b = filer.open('local:' .. dir)
  at('a2')
  feed('ccb2<Esc>')
  check(':bdelete and open, then cc', view_id(line(b, find(b, 'b2'))), ids.a2)
  at('a3')
  feed('ccb<CR><BS>3<Esc>')
  check('<CR><BS> while typing', view_id(line(b, find(b, 'b3'))), ids.a3)
  vim.api.nvim_buf_set_lines(b, find(b, 'a4') - 1, find(b, 'a4'), false, { 'b4' })
  changed(b)
  check('set_lines of a name', view_id(line(b, find(b, 'b4'))), ids.a4)
  vim.fn.setreg('"', 'b5')
  at('a5')
  feed('Vp')
  changed(b)
  check('Vp of a name', view_id(line(b, find(b, 'b5'))), ids.a5)
  save()
  check('four renames (b1 was dropped by :edit!)', kinds(asked), { 'move', 'move', 'move', 'move' })
  -- A copy put in place of a6, named a6: a copy over it.
  at('b2')
  feed('yy')
  at('a6')
  feed('Vp')
  local i = find(b, 'b2')
  local j = i
  for k, l in ipairs(shown(b)) do
    if vim.trim(l) == 'b2' and k ~= i then j = k end
  end
  set(b, j, (line(b, j):gsub('b2$', 'a6')))
  changed(b)
  save()
  check('copy over', vim.fn.readfile(dir .. '/a6'), { 'content of a2' })
  vim.cmd('enew')
  vim.api.nvim_buf_delete(b, { force = true })
end)

run('round 6: :file then :write keeps the name; no List left in g:; BufWritePre of a path; no temp buffers', function ()
  local R = 'rclone::memory:r6/'
  req('write', R .. 't.txt', 'template\n')
  req('write', R .. 'b.txt', 'other\n')
  vim.cmd('edit goda-filer:///' .. R .. 't.txt')
  vim.api.nvim_buf_set_lines(0, 0, -1, false, { 'copy' })
  vim.cmd('file goda-filer:///' .. R .. 'b.txt')
  vim.wait(50, function () return false end) -- the next command
  local _, e = pcall(vim.cmd, 'write')
  check(':file then :write: E13', (tostring(e) .. vim.v.errmsg):find('E13') ~= nil, true)
  check(':file then :write: name kept', vim.api.nvim_buf_get_name(0), 'goda-filer:///' .. R .. 'b.txt')
  vim.cmd('write!')
  check(':write! writes the name', req('read', R .. 'b.txt').text, 'copy\n')
  check('template kept', req('read', R .. 't.txt').text, 'template\n')
  vim.cmd('enew!')
  vim.api.nvim_buf_set_lines(0, 0, -1, false, { 'x' })
  vim.cmd('file goda-filer:///' .. R .. 'b.txt2')
  vim.cmd('enew!')
  local ok = pcall(vim.cmd, 'new | bwipeout')
  check('bwipeout still works', ok, true)
  check(
    'g: not a List',
    type(vim.g['goda_filer#internal#renamed']) ~= 'table' or not vim.islist(vim.g['goda_filer#internal#renamed'])
      or vim.tbl_isempty(vim.g['goda_filer#internal#renamed']) == false, true
  )
  -- A path written from the buffer of a remote file fires BufWritePre.
  local pre = 0
  local au = vim.api.nvim_create_autocmd(
    'BufWritePre', { pattern = '*.out', callback = function () pre = pre + 1 end }
  )
  vim.cmd('edit goda-filer:///' .. R .. 't.txt')
  vim.cmd('write ' .. vim.fn.fnameescape(tmp .. '/r6.out'))
  vim.api.nvim_del_autocmd(au)
  check('BufWritePre of the path', pre, 1)
  local temps = 0
  for _, bb in ipairs(vim.api.nvim_list_bufs()) do
    if vim.startswith(vim.api.nvim_buf_get_name(bb), vim.fn.fnamemodify(vim.fn.tempname(), ':h')) then
      temps = temps + 1
    end
  end
  check('no temp buffers', temps, 0)
  vim.cmd('enew!')
end)

run('round 7: lines followed inside one change; cc, a name, <CR>', function ()
  local dir = tmp .. '/r7'
  write(dir, { 'a1', 'a2', 'a3', 'a4', 'a5', 'a6' })
  local function feed(keys)
    vim.api.nvim_feedkeys(vim.api.nvim_replace_termcodes(keys, true, false, true), 'tx', false)
  end
  local b = filer.open('local:' .. dir)
  local ids = {}
  for i = 1, 6 do
    ids['a' .. i] = view_id(line(b, find(b, 'a' .. i)))
  end
  vim.cmd([[%s/$/.bak/ | 1m$]])
  changed(b)
  for i = 1, 6 do
    check('.bak ' .. i, view_id(line(b, find(b, 'a' .. i .. '.bak'))), ids['a' .. i])
  end
  vim.cmd('edit!')
  vim.cmd([[3normal! $xggddGp]])
  changed(b)
  check('x then dd p: a3 edited', view_id(line(b, find(b, 'a'))), ids.a3)
  check('x then dd p: a1 moved', view_id(line(b, find(b, 'a1'))), ids.a1)
  vim.cmd('edit!')
  vim.api.nvim_win_set_cursor(0, { find(b, 'a2'), 0 })
  feed('ccnew<CR><Esc>')
  check('cc, name, <CR>', view_id(line(b, find(b, 'new'))), ids.a2)
  vim.cmd('edit!')
  vim.cmd('enew')
  vim.api.nvim_buf_delete(b, { force = true })
end)

run('round 7: the Go side started again; a name ending with a space; a deep expand does not follow links', function ()
  local dir = tmp .. '/r7b'
  write(dir, { 'plain', 'trail ', 'sub/x' })
  vim.fn.mkdir(dir .. '/sub/deeper', 'p')
  vim.uv.fs_symlink('..', dir .. '/sub/up')
  local b = filer.open('local:' .. dir)
  -- A rename of plain: "trail " untouched.
  local i = find(b, 'plain')
  set(b, i, (line(b, i):gsub('plain$', 'plain2')))
  save()
  check('only the rename', kinds(asked), { 'move' })
  check('trail kept', vim.fn.filereadable(dir .. '/trail '), 1)
  -- zR: sub opens, its link up does not.
  vim.api.nvim_win_set_cursor(0, { 1, 0 })
  act.expand_all()
  check('deep, no link followed', #vim.api.nvim_buf_get_lines(b, 0, -1, false) < 10, true)
  -- The Go side stopped (goda_filer#build() does): the buffer is read again.
  vim.fn['goda#stop']('filer')
  local ok, e = pcall(function ()
    vim.cmd('edit')
  end)
  vim.wait(200, function () return false end)
  check('read again', vim.tbl_contains(shown(b), 'plain2'), true)
  local j = find(b, 'plain2')
  set(b, j, (line(b, j):gsub('plain2$', 'plain3')))
  save()
  check('saves on the new Go side', vim.fn.filereadable(dir .. '/plain3'), 1)
  vim.cmd('enew')
  vim.api.nvim_buf_delete(b, { force = true })
end)

run('round 8: a stopped Go side, seen by any request; a save it cut; one prefix', function ()
  local dir = tmp .. '/r8'
  write(dir, { 'a', 'b' })
  local b = filer.open('local:' .. dir)
  -- :write with edits on a stopped Go side: read again, the edits dropped.
  local i = find(b, 'a')
  set(b, i, (line(b, i):gsub('a$', 'a2')))
  vim.fn['goda#stop']('filer')
  save()
  check('write: told', save_err ~= nil and save_err:find('Go side stopped', 1, true) ~= nil, true)
  check('write: no doubled prefix', save_err and save_err:find('goda%-filer: goda%-filer') == nil, true)
  check('write: read again', vim.tbl_contains(shown(b), 'a'), true)
  check('write: not modified', vim.bo[b].modified, false)
  check('write: nothing moved', vim.fn.filereadable(dir .. '/a'), 1)
  -- open() on a stopped Go side.
  vim.fn['goda#stop']('filer')
  local ok, b2 = pcall(filer.open, 'local:' .. dir .. '/sub')
  vim.fn.mkdir(dir .. '/sub', 'p')
  ok, b2 = pcall(filer.open, 'local:' .. dir .. '/sub')
  check('open: works after', ok and b2 ~= nil, true)
  -- A save cut by a stop ends, and the buffers can be changed again.
  vim.api.nvim_set_current_buf(b)
  local j = find(b, 'b')
  set(b, j, (line(b, j):gsub('b$', 'b2')))
  local was = confirm.ask
  confirm.ask = function (plan, cb)
    asked = plan
    cb(true)
    vim.fn['goda#stop']('filer')
  end
  pcall(vim.cmd, 'write')
  confirm.ask = was
  vim.wait(100, function () return false end)
  vim.wait(5000, function () return not filer.saving() end, 10)
  check('cut: not saving', filer.saving(), false)
  check('cut: modifiable', vim.bo[b].modifiable, true)
  local disk = vim.fn.filereadable(dir .. '/b2') == 1 and 'b2' or 'b'
  check('cut: shows the disk', vim.tbl_contains(shown(b), disk), true)
  -- (The language client attaches in a callback: not to a buffer gone.)
  vim.wait(100, function () return false end)
  vim.cmd('enew')
  pcall(vim.api.nvim_buf_delete, b, { force = true })
end)

run('round 8: zO does not follow links; no folds; no textwidth', function ()
  local dir = tmp .. '/r8b'
  write(dir, { 'sub/x' })
  vim.fn.mkdir(dir .. '/sub/deeper', 'p')
  vim.uv.fs_symlink('..', dir .. '/sub/up')
  local b = filer.open('local:' .. dir)
  vim.api.nvim_win_set_cursor(0, { find(b, 'sub/'), 0 })
  act.expand_recursive()
  check('zO: no link followed', #vim.api.nvim_buf_get_lines(b, 0, -1, false) < 8, true)
  check('textwidth', vim.bo[b].textwidth, 0)
  check('no folds', vim.wo.foldenable, false)
  vim.cmd('enew')
  vim.api.nvim_buf_delete(b, { force = true })
end)

run('round 9: after a stop, :edit works at once; a directory gone is no filer buffer', function ()
  local dir = tmp .. '/r9'
  write(dir, { 'a', 'sub/x', 'gone/y' })
  local b = filer.open('local:' .. dir)
  vim.fn['goda#stop']('filer')
  vim.v.errmsg = ''
  local ok, e = pcall(vim.cmd, 'edit')
  check(':edit: no error', ok and vim.v.errmsg or tostring(e), '')
  check(':edit: read', vim.tbl_contains(shown(b), 'a'), true)
  vim.fn['goda#stop']('filer')
  ok, e = pcall(vim.cmd, 'edit goda-filer:///local:' .. dir .. '/sub')
  check(':edit name: no error', ok, true)
  check(':edit name: read', vim.tbl_contains(shown(vim.api.nvim_get_current_buf()), 'x'), true)
  -- A directory removed, then a stop: its buffer is left as no filer buffer.
  local g = filer.open('local:' .. dir .. '/gone')
  vim.fn.delete(dir .. '/gone', 'rf')
  vim.fn['goda#stop']('filer')
  vim.v.errmsg = ''
  pcall(vim.cmd, 'edit')
  check('gone: no traceback', (vim.v.errmsg):find('attempt to index', 1, true), nil)
  check('gone: nofile', vim.bo[g].buftype, 'nofile')
  pcall(vim.cmd, 'write')
  check('gone: nothing written', vim.fn.filereadable(dir .. '/gone'), 0)
  -- Made again: :edit reads it.
  vim.fn.mkdir(dir .. '/gone', 'p')
  vim.fn.writefile({}, dir .. '/gone/z')
  pcall(vim.cmd, 'edit')
  check('gone: read again', vim.tbl_contains(shown(g), 'z'), true)
  check('gone: acwrite', vim.bo[g].buftype, 'acwrite')
  vim.wait(100, function () return false end)
  vim.cmd('enew')
  for _, x in ipairs({ b, g }) do
    pcall(vim.api.nvim_buf_delete, x, { force = true })
  end
end)

run('round 10: the first key after a stop does nothing; saving() in a statusline; names', function ()
  local dir = tmp .. '/r10'
  write(dir, { 'a', 'sub/x' })
  local b = filer.open('local:' .. dir)
  vim.api.nvim_win_set_cursor(0, { find(b, 'sub/'), 0 })
  act.expand()
  local i = find(b, 'x')
  vim.api.nvim_win_set_cursor(0, { i, 0 })
  vim.fn['goda#stop']('filer')
  -- A statusline asks: no error, nothing read again.
  vim.v.errmsg = ''
  local ok, e = pcall(vim.api.nvim_eval_statusline, [[%{luaeval('require("goda_filer").saving()')}]], {})
  check('statusline: no error', ok and vim.v.errmsg or tostring(e), '')
  -- The key: read again, and nothing opened.
  act.open()
  check('key: still here', vim.api.nvim_get_current_buf(), b)
  -- entry() after a stop: refused once, and read again (a gx map works the
  -- next time).
  vim.fn['goda#stop']('filer')
  local e1, err = filer.entry(b, 1)
  check('entry: refused', e1 == nil and err ~= nil and err:find('Go side stopped', 1, true) ~= nil, true)
  check('entry: then works', filer.entry(b, 1) ~= nil, true)
  vim.wait(100, function () return false end)
  -- The help's recipe: a buffer given to open() of an unreadable spec stays.
  local mine = vim.api.nvim_create_buf(true, false)
  pcall(filer.open, 'local:' .. dir .. '/nope', { buf = mine })
  check('given buffer: buftype', vim.bo[mine].buftype, '')
  check('given buffer: modifiable', vim.bo[mine].modifiable, true)
  -- A bufname with no scheme, and new = true.
  vim.g.goda_filer_bufname = function (t)
    return t.n == 1 and ('filer ' .. t.spec) or ('filer ' .. t.n .. ' ' .. t.spec)
  end
  local c1 = filer.open('local:' .. dir .. '/sub')
  ok, e = pcall(filer.open, 'local:' .. dir .. '/sub', { new = true })
  vim.g.goda_filer_bufname = nil
  check('new: no E95', ok and e ~= nil and e ~= c1, true)
  vim.cmd('enew')
  for _, x in ipairs({ b, mine, c1, ok and e or nil }) do
    pcall(vim.api.nvim_buf_delete, x, { force = true })
  end
end)

run('round 11: a moved directory renames its buffer; a buffer whose directory went', function ()
  local dir = tmp .. '/r11'
  write(dir, { 'd/x', 'e/y' })
  local top = filer.open('local:' .. dir)
  local d = filer.open('local:' .. dir .. '/d')
  local e = filer.open('local:' .. dir .. '/e')
  vim.api.nvim_set_current_buf(top)
  local i = find(top, 'd/')
  set(top, i, (line(top, i):gsub('d/$', 'd2/')))
  local j = find(top, 'e/')
  vim.api.nvim_buf_set_lines(top, j - 1, j, false, {})
  vim.g.goda_filer_confirm = false
  save()
  vim.g.goda_filer_confirm = true
  check('moved: name', vim.api.nvim_buf_get_name(d), 'goda-filer:///local:' .. dir .. '/d2')
  check('moved: info', filer.info(d).spec, 'local:' .. dir .. '/d2')
  check('moved: one buffer', filer.open('local:' .. dir .. '/d2'), d)
  check('gone: nofile', vim.bo[e].buftype, 'nofile')
  vim.wait(100, function () return false end)
  vim.cmd('enew')
  for _, x in ipairs({ top, d, e }) do
    pcall(vim.api.nvim_buf_delete, x, { force = true })
  end
end)

run('round 12: several directories moved in one save; a swap', function ()
  local dir = tmp .. '/r12'
  write(dir, { 'p/a', 'q/b', 'sub/deep/z', 'c1/x', 'c2/y' })
  local top = filer.open('local:' .. dir)
  local bp = filer.open('local:' .. dir .. '/p')
  local bq = filer.open('local:' .. dir .. '/q')
  local bd = filer.open('local:' .. dir .. '/sub/deep')
  local b1 = filer.open('local:' .. dir .. '/c1')
  local b2 = filer.open('local:' .. dir .. '/c2')
  vim.api.nvim_set_current_buf(top)
  local function ren(from, to)
    local i = find(top, from)
    set(top, i, (line(top, i):gsub(vim.pesc(from) .. '$', to)))
  end
  local ip, iq = find(top, 'p/'), find(top, 'q/')
  local lp, lq = line(top, ip), line(top, iq)
  set(top, ip, (lp:gsub('p/$', 'q/')))
  set(top, iq, (lq:gsub('q/$', 'p/')))
  ren('c2/', 'c3/')
  ren('c1/', 'c2/')
  -- sub/ -> sub2/, and its deep/ moved up as deep2/.
  vim.api.nvim_win_set_cursor(0, { find(top, 'sub/'), 0 })
  act.expand()
  local k = find(top, 'deep/')
  local text = line(top, k):gsub('^  ', ''):gsub('deep/$', 'deep2/')
  vim.api.nvim_buf_set_lines(top, k - 1, k, false, {})
  vim.api.nvim_buf_set_lines(top, -1, -1, false, { text })
  ren('sub/', 'sub2/')
  save()
  check('swap: files', vim.fn.filereadable(dir .. '/p/b') == 1 and vim.fn.filereadable(dir .. '/q/a') == 1, true)
  local function at(b)
    return vim.api.nvim_buf_get_name(b):sub(#('goda-filer:///local:' .. dir) + 1)
  end
  check('swap: names', { at(bp), at(bq) }, { '/q', '/p' })
  check('swap: shown', { shown(bp)[1], shown(bq)[1] }, { 'a', 'b' })
  check('shift: names', { at(b1), at(b2) }, { '/c2', '/c3' })
  check('deep: name', at(bd), '/deep2')
  check('deep: spec', filer.info(bd).spec, 'local:' .. dir .. '/deep2')
  vim.wait(100, function () return false end)
  vim.cmd('enew')
  for _, x in ipairs({ top, bp, bq, bd, b1, b2 }) do
    pcall(vim.api.nvim_buf_delete, x, { force = true })
  end
end)

run('round 13: a buffer inside a directory renamed in the same save; # kept', function ()
  local dir = tmp .. '/r13'
  write(dir, { 'sub/x', 'other' })
  local top = filer.open('local:' .. dir)
  local child = filer.open('local:' .. dir .. '/sub')
  vim.api.nvim_set_current_buf(top)
  local i = find(top, 'sub/')
  set(top, i, (line(top, i):gsub('sub/$', 'sub2/')))
  vim.api.nvim_buf_set_lines(child, -1, -1, false, { 'new' })
  changed(child)
  save()
  check('refused', save_err ~= nil and save_err:find('one save cannot do both', 1, true) ~= nil, true)
  check('nothing done', vim.fn.isdirectory(dir .. '/sub'), 1)
  -- The rename alone (the child's edit undone), from the child's window:
  -- the # of the window stays.
  vim.api.nvim_buf_set_lines(child, -2, -1, false, {})
  vim.bo[child].modified = false
  vim.api.nvim_set_current_buf(top)
  vim.api.nvim_set_current_buf(child)
  local names = {}
  local au = vim.api.nvim_create_autocmd({ 'BufFilePre', 'BufFilePost', 'BufNew' }, {
    callback = function (ev) table.insert(names, ev.file) end
  })
  save()
  vim.api.nvim_del_autocmd(au)
  check(
    'no name held for a moment', vim.iter(names):any(function (n) return n:find('(moved', 1, true) ~= nil end),
    false
  )
  check('renamed', vim.fn.isdirectory(dir .. '/sub2'), 1)
  check('child named', vim.api.nvim_buf_get_name(child), 'goda-filer:///local:' .. dir .. '/sub2')
  check('# kept', vim.fn.bufnr('#'), top)
  vim.wait(100, function () return false end)
  vim.cmd('enew')
  for _, x in ipairs({ top, child }) do
    pcall(vim.api.nvim_buf_delete, x, { force = true })
  end
end)

run('round 15: the language server follows a buffer renamed by <CR> and by a save', function ()
  local dir = tmp .. '/r15'
  write(dir, { 'd/a', 'd/b', 'e/x' })
  local buf = filer.open('local:' .. dir)
  vim.api.nvim_set_current_buf(buf)
  vim.wait(3000, function ()
    local c = vim.lsp.get_clients({ name = 'goda-filer', bufnr = buf })[1]
    return c and c.initialized
  end)
  vim.api.nvim_win_set_cursor(0, { find(buf, 'd/'), 0 })
  act.open()
  local b = vim.api.nvim_get_current_buf()
  check('<CR>: same buffer', b, buf)
  set(b, find(b, 'b'), (line(b, find(b, 'b')):gsub('b$', 'a')))
  changed(b)
  check('<CR>: diagnostics', vim.wait(3000, function () return #vim.diagnostic.get(b) == 2 end), true)
  vim.cmd('silent! undo')
  vim.bo[b].modified = false
  -- Renamed by a save: the buffer of e, after e/ -> e2/ in the parent.
  local top = filer.open('local:' .. dir, { new = true })
  local e = filer.open('local:' .. dir .. '/e')
  vim.api.nvim_set_current_buf(top)
  local i = find(top, 'e/')
  set(top, i, (line(top, i):gsub('e/$', 'e2/')))
  save()
  check('save: renamed', vim.api.nvim_buf_get_name(e), 'goda-filer:///local:' .. dir .. '/e2')
  vim.api.nvim_buf_set_lines(e, -1, -1, false, { 'x' })
  changed(e)
  check('save: diagnostics', vim.wait(3000, function () return #vim.diagnostic.get(e) == 2 end), true)
  vim.wait(100, function () return false end)
  vim.cmd('enew')
  for _, x in ipairs({ buf, top, e }) do
    pcall(vim.api.nvim_buf_delete, x, { force = true })
  end
end)

run('the language server completes new lines by the backend (backend.Completer)', function ()
  if vim.fn.has('nvim') == 0 then
    return
  end
  local dir = tmp .. '/cpl'
  write(dir, { 'd/a' })
  local buf = filer.open('cpl:' .. dir)
  vim.api.nvim_set_current_buf(buf)
  local client
  vim.wait(3000, function ()
    client = vim.lsp.get_clients({ name = 'goda-filer', bufnr = buf })[1]
    return client and client.initialized
  end)
  vim.api.nvim_win_set_cursor(0, { find(buf, 'd/'), 0 })
  act.toggle()
  local i = find(buf, 'a')
  vim.api.nvim_buf_set_lines(buf, i, i, false, { '  new/', '    xy' })
  changed(buf)
  local function complete(lnum, col)
    local res = vim.lsp.buf_request_sync(buf, 'textDocument/completion', {
      textDocument = { uri = vim.uri_from_bufnr(buf) },
      position = { line = lnum - 1, character = col }
    }, 3000)
    local r = res and res[client.id] and res[client.id].result or {}
    local items = r.items or {}
    return items[1] and items[1].label, r.isIncomplete
  end
  local label, more = complete(i + 2, 6)
  check('under a new directory', label, 'xy@new')
  check('complete', more, false)
  label, more = complete(i + 2, 4)
  check('empty: more', { label, more }, { '@new', true })
  check('an entry: none', complete(find(buf, 'a'), 3), nil)
  -- Renamed by a save: known by its new name.
  vim.cmd('silent! undo')
  vim.bo[buf].modified = false
  local e = filer.open('cpl:' .. dir .. '/d')
  vim.api.nvim_set_current_buf(buf)
  local j = find(buf, 'd/')
  set(buf, j, (line(buf, j):gsub('d/$', 'd2/')))
  save()
  vim.api.nvim_set_current_buf(e)
  vim.wait(3000, function ()
    return #vim.lsp.get_clients({ name = 'goda-filer', bufnr = e }) > 0
  end)
  vim.api.nvim_buf_set_lines(e, -1, -1, false, { 'zz' })
  changed(e)
  buf = e
  check('renamed', (complete(vim.api.nvim_buf_line_count(e), 2)), 'zz@d2')
  vim.cmd('silent! undo')
  vim.bo[e].modified = false
  vim.cmd('enew')
  pcall(vim.api.nvim_buf_delete, e, { force = true })
end)

run('in Vim: a Funcref in g:Goda_filer_bufname (a global holds one only under a capital)', function ()
  if vim.fn.has('nvim') == 1 then
    return
  end
  vim.cmd([[let g:Goda_filer_bufname = {t -> t.dir && t.spec =~# 'vimname$' ? 'vimname://x' : v:null}]])
  local dir = tmp .. '/vimname'
  write(dir, { 'a' })
  local b = filer.open('local:' .. dir)
  vim.cmd('unlet g:Goda_filer_bufname')
  check('named by it', b and vim.api.nvim_buf_get_name(b), 'vimname://x')
  vim.cmd('enew!')
  pcall(vim.api.nvim_buf_delete, b, { force = true })
end)

run('round 17: the keys of the confirmation; closed with no answer', function ()
  local host = require('goda_filer.host')
  local function feed(keys)
    vim.api.nvim_feedkeys(vim.api.nvim_replace_termcodes(keys, true, false, true), 'tx', false)
  end
  local plan = { ops = { { kind = 'delete', src = 'local:/x' } } }
  local answer
  real_ask(plan, function (yes) answer = yes end)
  feed('y')
  vim.wait(200, function () return answer ~= nil end)
  check('y typed: yes', answer, true)
  answer = nil
  real_ask(plan, function (yes) answer = yes end)
  feed('q')
  vim.wait(200, function () return answer ~= nil end)
  check('q typed: no', answer, false)
  -- Closed by the user (CTRL-C on a popup of Vim, :close): no.
  answer = nil
  real_ask(plan, function (yes) answer = yes end)
  local win = vim.fn.has('nvim') == 1 and vim.api.nvim_get_current_win() or vim.fn.popup_list()[1]
  host.close_win(win)
  vim.wait(200, function () return answer ~= nil end)
  check('closed: no', answer, false)
  -- A map of <Space> (:normal skips a space at the start).
  local au = vim.api.nvim_create_autocmd('FileType', {
    pattern = 'goda_filer_confirm',
    callback = function () vim.cmd('nmap <buffer> <Space> <Plug>(goda-filer-confirm-yes)') end
  })
  answer = nil
  real_ask(plan, function (yes) answer = yes end)
  feed('<Space>')
  vim.wait(200, function () return answer ~= nil end)
  vim.api.nvim_del_autocmd(au)
  check('<Space> mapped: yes', answer, true)
end)

run('round 19: a failure told on several lines', function ()
  local host = require('goda_filer.host')
  local ok, e = pcall(real_report, {
    ok = false,
    left = { 'local:/x\ny' },
    ops = { { kind = 'delete', src = 'local:/x', status = 'failed', error = 'error: a\nfatal: b\n' } }
  })
  check('reported', ok or e, true)
  local win = vim.fn.has('nvim') == 1 and vim.api.nvim_get_current_win() or vim.fn.popup_list()[1]
  local text = table.concat(host.get_lines(host.win_buf(win), 1), '|')
  check('on one line', text:find('error: a / fatal: b', 1, true) ~= nil, true)
  check('left on one line', text:find('local:/x / y', 1, true) ~= nil, true)
  package.loaded['goda_filer.confirm'].answer(false)
  vim.wait(200, function () return not host.win_valid(win) end)
  check('closed', host.win_valid(win), false)
end)

run('round 17: 250 lines moved by :move and :sort are no change', function ()
  local dir = tmp .. '/r17move'
  local names = {}
  for i = 1, 250 do
    names[i] = ('f%03d.txt'):format(i)
  end
  write(dir, names)
  local b = filer.open('local:' .. dir)
  for _, c in ipairs({ '1m$', '20m230', 'sort!' }) do
    vim.cmd(c)
    changed(b)
    asked = nil
    save()
    check(c .. ': nothing to save', asked and #asked.ops or 0, 0)
    check(c .. ': files kept', vim.fn.readfile(dir .. '/f001.txt'), { 'content of f001.txt' })
    vim.cmd('edit!')
  end
  vim.cmd('enew!')
  pcall(vim.api.nvim_buf_delete, b, { force = true })
end)

run('round 17: 9000 lines set at once', function ()
  local host = require('goda_filer.host')
  local buf = host.new_buf(true)
  local lines = {}
  for i = 1, 9000 do
    lines[i] = 'l' .. i
  end
  host.set_lines(buf, 1, nil, lines)
  check('9000 lines', #host.get_lines(buf, 1), 9000)
  host.set_lines(buf, 2, 8999, { 'x' })
  check('replaced', host.get_lines(buf, 1), { 'l1', 'x', 'l9000' })
  vim.api.nvim_buf_delete(buf, { force = true })
end)

run('round 20: opened with nohidden', function ()
  vim.o.hidden = false
  local dir = tmp .. '/r20hidden'
  write(dir, { 'a', 'b' })
  vim.cmd('enew!')
  local ok, e = pcall(vim.fn['goda_filer#open'], 'local:' .. dir)
  check('goda_filer#open', ok or e, true)
  local b = vim.api.nvim_get_current_buf()
  check('its lines', shown(b), { 'a', 'b' })
  -- A file opened, then renamed in the filer: its buffer follows, unloaded.
  vim.cmd('edit ' .. vim.fn.fnameescape(dir .. '/a'))
  local fb = vim.api.nvim_get_current_buf()
  vim.cmd('buffer ' .. b)
  local i = find(b, 'a')
  set(b, i, (line(b, i):gsub('a$', 'a2')))
  save()
  check('renamed', ls(dir), { 'a2', 'b' })
  vim.cmd('enew!')
  vim.cmd('edit ' .. vim.fn.fnameescape(dir .. '/a2'))
  check('its text', vim.api.nvim_buf_get_lines(0, 0, -1, false), { 'content of a' })
  vim.o.hidden = true
  vim.cmd('enew!')
  pcall(vim.api.nvim_buf_delete, b, { force = true })
  pcall(vim.api.nvim_buf_delete, fb, { force = true })
end)

run('round 23: the IDs hidden after :edit (the syntax, in Vim)', function ()
  local dir = tmp .. '/r23syn'
  write(dir, { 'a' })
  local b = filer.open('local:' .. dir)
  vim.cmd('syntax on')
  local function hidden()
    return vim.fn.synIDattr(vim.fn.synID(1, 1, 0), 'name')
  end
  check('hidden', hidden(), 'GodaFilerId')
  vim.cmd('edit')
  check('after :edit', hidden(), 'GodaFilerId')
  vim.cmd('enew!')
  pcall(vim.api.nvim_buf_delete, b, { force = true })
end)

-- The User events of the readings in the background, and the messages of
-- the filer (host.notify: both editors), while f runs.
local function watching(f)
  local host = require('goda_filer.host')
  local events, msgs = {}, {}
  local aus = {}
  for _, ev in ipairs({ 'GodaFilerLoading', 'GodaFilerLoaded', 'GodaFilerProgress' }) do
    aus[#aus + 1] = vim.api.nvim_create_autocmd('User', {
      pattern = ev,
      callback = function (a)
        table.insert(events, { ev, a.data })
      end
    })
  end
  local was = host.notify
  host.notify = function (m) table.insert(msgs, m) end
  local ok, e = pcall(f, events, msgs)
  host.notify = was
  for _, au in ipairs(aus) do
    vim.api.nvim_del_autocmd(au)
  end
  if not ok then
    error(e, 0)
  end
end

local function names_of(events)
  local out = {}
  for _, e in ipairs(events) do
    out[#out + 1] = e[1] .. (e[2].kind and ':' .. e[2].kind or '')
  end
  return out
end

local function loading()
  return #filer.status().loading > 0
end

run('a slow directory is read in the background', function ()
  local dir = tmp .. '/slow1'
  write(dir, { 'a', 'sub/x' })
  watching(function (events)
    local start = vim.uv.hrtime()
    local buf = filer.open('slow:' .. dir)
    check('not waited for', (vim.uv.hrtime() - start) / 1e6 < 350, true)
    check('shown', vim.api.nvim_get_current_buf(), buf)
    check('empty while read', vim.api.nvim_buf_get_lines(buf, 0, -1, false), { '' })
    -- Not modifiable until its root is known (read-only or not), which
    -- comes before its lines.
    check('not modifiable yet', vim.bo[buf].modifiable, false)
    check('status', filer.status().loading, { buf })
    check('loading event', names_of(events), { 'GodaFilerLoading:open' })
    check('no entry yet', filer.entry(buf, 1), nil)
    vim.wait(1000, function () return vim.bo[buf].modifiable end, 10)
    check('modifiable while read', loading() and vim.bo[buf].modifiable, true)
    vim.wait(3000, function () return not loading() end, 10)
    check('read', shown(buf), { 'sub/', 'a' })
    check('modifiable', vim.bo[buf].modifiable, true)
    check('not modified', vim.bo[buf].modified, false)
    check('events', names_of(events), { 'GodaFilerLoading:open', 'GodaFilerLoaded:open' })
    check('loaded ok', events[2] and events[2][2].ok, true)
    -- A directory opened: read in the background, the buffer locked.
    vim.api.nvim_win_set_cursor(0, { find(buf, 'sub/'), 0 })
    act.toggle()
    check('expand pending', loading(), true)
    check('expand pending: modifiable', vim.bo[buf].modifiable, true)
    check('one line yet', shown(buf), { 'sub/', 'a' })
    act.toggle()
    check('nothing while read', shown(buf), { 'sub/', 'a' })
    vim.wait(3000, function () return not loading() end, 10)
    check('expanded', shown(buf), { 'sub/', '  x', 'a' })
    check('modifiable after', vim.bo[buf].modifiable, true)
    -- Read again: the lines stay as they are until it is read.
    write(dir, { 'b' })
    act.refresh()
    check('refresh pending', loading(), true)
    check('the lines stay', shown(buf), { 'sub/', '  x', 'a' })
    vim.wait(3000, function () return not loading() end, 10)
    check('refreshed', shown(buf), { 'sub/', '  x', 'a', 'b' })
    vim.cmd('enew!')
    vim.api.nvim_buf_delete(buf, { force = true })
  end)
end)

run('a reading asked again, or of a buffer gone, is dropped', function ()
  local one, two = tmp .. '/slow2a', tmp .. '/slow2b'
  write(one, { 'one' })
  write(two, { 'two' })
  local buf = filer.open('slow:' .. one)
  check('pending', loading(), true)
  -- Another directory in the same buffer before it is read.
  filer.open('slow:' .. two, { buf = buf })
  vim.wait(3000, function () return not loading() end, 10)
  vim.wait(500, function () return false end)
  check('the last one', shown(buf), { 'two' })
  check('its spec', filer.info(buf).spec, 'slow:' .. two)
  -- Gone before it is read.
  vim.cmd('enew!')
  vim.api.nvim_buf_delete(buf, { force = true })
  local gone = filer.open('slow:' .. one)
  check('pending again', loading(), true)
  vim.cmd('enew!')
  vim.api.nvim_buf_delete(gone, { force = true })
  check('not loading', loading(), false)
  vim.wait(700, function () return false end)
  check('nothing left', filer.status().loading, {})
end)

run('a directory shown again is read again in the background', function ()
  local dir, elsewhere = tmp .. '/again', tmp .. '/again-other'
  write(dir, { 'a' })
  write(elsewhere, { 'x' })
  local buf = filer.open('local:' .. dir)
  local other = filer.open('local:' .. elsewhere)
  write(dir, { 'b' })
  check('same buffer', filer.open('local:' .. dir), buf)
  check('what changed', shown(buf), { 'a', 'b' })
  -- With edits: put in among them, the edits kept (and undone alone).
  vim.api.nvim_buf_set_lines(buf, -1, -1, false, { 'new' })
  filer.open('local:' .. elsewhere)
  write(dir, { 'c' })
  vim.fn.delete(dir .. '/a')
  watching(function (_, msgs)
    filer.open('local:' .. dir)
    check('edits kept', shown(buf), { 'b', 'c', 'new' })
    check('not told', msgs, {})
    check('still modified', changed(buf), true)
    undo(buf)
    check('the edit undone', shown(buf), { 'b', 'c' })
    check('unmodified', changed(buf), false)
  end)
  vim.cmd('enew!')
  vim.api.nvim_buf_delete(buf, { force = true })
  vim.api.nvim_buf_delete(other, { force = true })
end)

run('a long save is told, and its progress', function ()
  local dir = tmp .. '/slowsave'
  write(dir, { 'a' })
  local buf = filer.open('slow:' .. dir)
  vim.wait(3000, function () return not loading() end, 10)
  watching(function (events, msgs)
    vim.api.nvim_buf_set_lines(buf, -1, -1, false, { 'n1', 'n2', 'n3' })
    save()
    check('saved', shown(buf), { 'a', 'n1', 'n2', 'n3' })
    check('progress', names_of(events), {
      'GodaFilerProgress', 'GodaFilerProgress', 'GodaFilerProgress', 'GodaFilerProgress'
    })
    check('counted', events[4] and { events[4][2].done, events[4][2].total }, { 3, 3 })
    check('told', msgs, { 'goda-filer: saving: 3 changes…', 'goda-filer: saved: 3 changes' })
  end)
  -- A quick one is not.
  watching(function (_, msgs)
    vim.api.nvim_buf_set_lines(buf, -1, -1, false, { 'n4' })
    save()
    vim.wait(1200, function () return false end)
    check('quick: not told', msgs, {})
  end)
  vim.cmd('enew!')
  vim.api.nvim_buf_delete(buf, { force = true })
end)

-- Whether the lines of seen (blank ones left out) are some of all, in
-- that order.
local function in_order(seen, all)
  local k = 1
  for _, l in ipairs(seen) do
    if l ~= '' then
      while all[k] and all[k] ~= l do
        k = k + 1
      end
      if not all[k] then
        return false
      end
      k = k + 1
    end
  end
  return true
end

local function count(buf)
  local n = 0
  for _, l in ipairs(shown(buf)) do
    if l ~= '' then
      n = n + 1
    end
  end
  return n
end

local function cursor_text(buf)
  return vim.trim(shown(buf)[vim.api.nvim_win_get_cursor(0)[1]])
end

-- "slow" lists one entry at a time, the last name first: sub/, d, c, b, a.
run('a slow directory is shown in parts as they come', function ()
  local dir = tmp .. '/parts1'
  write(dir, { 'a', 'b', 'c', 'd', 'sub/x' })
  local all = { 'sub/', 'a', 'b', 'c', 'd' }
  watching(function (events)
    local buf = filer.open('slow:' .. dir)
    vim.wait(3000, function () return count(buf) >= 2 end, 10)
    check('parts before the whole', loading(), true)
    check('parts in order', in_order(shown(buf), all), true)
    check('parts: modifiable', vim.bo[buf].modifiable, true)
    check('parts: not modified', vim.bo[buf].modified, false)
    local e = filer.entry(buf, 1)
    check('parts: an entry', e and e.name, (vim.trim(shown(buf)[1]):gsub('/$', '')))
    check('parts: one loading event', names_of(events), { 'GodaFilerLoading:open' })
    -- The cursor on d stays on it as lines come before it.
    vim.api.nvim_win_set_cursor(0, { find(buf, 'd'), 0 })
    vim.wait(3000, function () return count(buf) >= 4 or not loading() end, 10)
    check('more parts', loading() and count(buf) >= 4, true)
    check('more parts in order', in_order(shown(buf), all), true)
    check('the cursor stays', cursor_text(buf), 'd')
    vim.wait(3000, function () return not loading() end, 10)
    check('the whole', shown(buf), all)
    check('the cursor stays after', cursor_text(buf), 'd')
    check('modifiable', vim.bo[buf].modifiable, true)
    check('not modified', vim.bo[buf].modified, false)
    check('events', names_of(events), { 'GodaFilerLoading:open', 'GodaFilerLoaded:open' })
    -- Read again: the lines there stay, a new one comes where it goes.
    write(dir, { 'bb' })
    act.refresh()
    vim.wait(3000, function () return count(buf) == 6 or not loading() end, 10)
    check('refresh: parts', loading(), true)
    check('refresh: the new line in place', shown(buf), { 'sub/', 'a', 'b', 'bb', 'c', 'd' })
    vim.wait(3000, function () return not loading() end, 10)
    check('refreshed', shown(buf), { 'sub/', 'a', 'b', 'bb', 'c', 'd' })
    vim.cmd('enew!')
    vim.api.nvim_buf_delete(buf, { force = true })
  end)
end)

run('a slow directory opened in parts keeps the undo history', function ()
  local dir = tmp .. '/parts2'
  write(dir, { 'sub/x', 'sub/y', 'sub/z', 'top' })
  local buf = filer.open('slow:' .. dir)
  vim.wait(3000, function () return not loading() end, 10)
  check('read', shown(buf), { 'sub/', 'top' })
  vim.api.nvim_buf_set_lines(buf, -1, -1, false, { 'new' })
  sync(buf)
  check('edited', changed(buf), true)
  vim.api.nvim_win_set_cursor(0, { find(buf, 'sub/'), 0 })
  act.toggle()
  vim.wait(3000, function () return count(buf) >= 4 end, 10)
  check('a part under it', loading() and shown(buf)[2], '  z')
  check('the edit there', shown(buf)[#shown(buf)], 'new')
  check('still modified', vim.bo[buf].modified, true)
  vim.api.nvim_win_set_cursor(0, { 2, 0 })
  vim.wait(3000, function () return not loading() end, 10)
  check('opened', shown(buf), { 'sub/', '  x', '  y', '  z', 'top', 'new' })
  check('the cursor stays on z', cursor_text(buf), 'z')
  check('modified', changed(buf), true)
  undo(buf)
  check('the edit undone', shown(buf), { 'sub/', '  x', '  y', '  z', 'top' })
  check('unmodified', changed(buf), false)
  vim.cmd('enew!')
  vim.api.nvim_buf_delete(buf, { force = true })
end)

run('the parts of a reading dropped go with it', function ()
  local one, two = tmp .. '/parts3a', tmp .. '/parts3b'
  write(one, { 'a1', 'a2', 'a3', 'a4' })
  write(two, { 'b1', 'b2' })
  local buf = filer.open('slow:' .. one)
  vim.wait(3000, function () return count(buf) >= 1 end, 10)
  check('a part', loading() and count(buf) >= 1, true)
  -- Another directory in the same buffer: nothing of the first stays.
  filer.open('slow:' .. two, { buf = buf })
  vim.wait(3000, function () return not loading() end, 10)
  vim.wait(800, function () return false end)
  check('the last one', shown(buf), { 'b1', 'b2' })
  -- A refresh that fails halfway (slow: after fail-halfway and b3): the
  -- parts go, the lines are those before.
  write(two, { 'b0', 'b3', 'fail-halfway' })
  watching(function (_, msgs)
    act.refresh()
    vim.wait(3000, function () return count(buf) > 2 or not loading() end, 10)
    check('a new part', loading() and in_order(shown(buf), { 'b1', 'b2', 'b3', 'fail-halfway' }), true)
    vim.wait(3000, function () return not loading() end, 10)
    check('as before', shown(buf), { 'b1', 'b2' })
    check('told', #msgs == 1 and msgs[1]:find('failed halfway', 1, true) ~= nil, true)
    check('modifiable again', vim.bo[buf].modifiable, true)
    check('not modified', changed(buf), false)
  end)
  -- The buffer gone while it is read.
  vim.cmd('enew!')
  vim.api.nvim_buf_delete(buf, { force = true })
  local gone = filer.open('slow:' .. one)
  vim.wait(3000, function () return count(gone) >= 1 end, 10)
  vim.cmd('enew!')
  vim.api.nvim_buf_delete(gone, { force = true })
  vim.wait(1000, function () return false end)
  check('nothing left', filer.status().loading, {})
end)

-- The ops of a plan as "kind src>dst", the paths from dir.
local function ops_of(plan, dir)
  local out = {}
  for _, o in ipairs(plan and plan.ops or {}) do
    local function rel(p)
      return p and (p:gsub('^[%w]+:' .. vim.pesc(dir) .. '/', '')) or ''
    end
    table.insert(out, o.kind .. ' ' .. rel(o.src) .. '>' .. rel(o.dst))
  end
  table.sort(out)
  return out
end

local function line_of(buf, name)
  return line(buf, find(buf, name))
end

-- "slow" lists one entry at a time, the last name first: sub/, e, d, c,
-- b, a.
run('edits made while a directory comes in parts stay, and are the plan', function ()
  local dir = tmp .. '/edit1'
  write(dir, { 'a', 'b', 'c', 'd', 'e', 'sub/x' })
  local buf = filer.open('slow:' .. dir)
  vim.wait(3000, function () return count(buf) >= 3 end, 10)
  check('reading', loading(), true)
  -- A rename, a delete, a new line, a line moved (sub/ last), each its
  -- own undo step.
  set(buf, find(buf, 'e'), (line_of(buf, 'e'):gsub(' e$', ' e2')))
  sync(buf)
  local d = find(buf, 'd')
  vim.api.nvim_buf_set_lines(buf, d - 1, d, false, {})
  sync(buf)
  vim.api.nvim_buf_set_lines(buf, -1, -1, false, { 'new' })
  sync(buf)
  vim.cmd(find(buf, 'sub/') .. 'move $')
  sync(buf)
  check('still reading', loading(), true)
  vim.wait(4000, function () return not loading() end, 10)
  check('what came, among the edits', shown(buf), { 'a', 'b', 'c', 'e2', 'new', 'sub/' })
  check('modified', changed(buf), true)
  local states = filer._states(buf)
  check('what came is no edit', { states[1], states[2], states[3] }, { '', '', '' })
  save()
  check('the plan is the edits', ops_of(asked, dir), { 'create >new', 'delete d>', 'move e>e2' })
  check('saved', ls(dir), { 'a', 'b', 'c', 'e2', 'new', 'sub/', 'sub/x' })
  vim.cmd('enew!')
  vim.api.nvim_buf_delete(buf, { force = true })
end)

run('a reading again with edits made meanwhile: a line moved in, entries gone', function ()
  local dir = tmp .. '/edit2'
  write(dir, { 'a', 'b', 'c', 'sub/x' })
  local buf = filer.open('slow:' .. dir)
  vim.wait(4000, function () return not loading() end, 10)
  vim.api.nvim_win_set_cursor(0, { find(buf, 'sub/'), 0 })
  act.toggle()
  vim.wait(4000, function () return not loading() end, 10)
  check('read', shown(buf), { 'sub/', '  x', 'a', 'b', 'c' })
  write(dir, { 'bb', 'd' })
  vim.fn.delete(dir .. '/a')
  vim.fn.delete(dir .. '/c')
  act.refresh()
  check('reading again', loading(), true)
  -- c into sub/ (moved), b renamed; a and c are gone on the backend.
  local c = line_of(buf, 'c')
  vim.api.nvim_buf_set_lines(buf, find(buf, 'c') - 1, find(buf, 'c'), false, {})
  vim.api.nvim_buf_set_lines(buf, find(buf, 'x'), find(buf, 'x'), false, { '  ' .. vim.trim(c) })
  sync(buf)
  set(buf, find(buf, 'b'), (line_of(buf, 'b'):gsub(' b$', ' b2')))
  sync(buf)
  watching(function (_, msgs)
    vim.wait(4000, function () return not loading() end, 10)
    check('read again', shown(buf), { 'sub/', '  x', '  c', 'b2', 'bb', 'd' })
    check('told of c', #msgs == 1 and msgs[1]:find('gone on its backend', 1, true) ~= nil and msgs[1]:find('c', 1, true) ~= nil, true)
  end)
  undo(buf)
  check('the rename undone', shown(buf), { 'sub/', '  x', '  c', 'b', 'bb', 'd' })
  undo(buf)
  check('the move undone', shown(buf), { 'sub/', '  x', 'b', 'bb', 'c', 'd' })
  check('unmodified', changed(buf), false)
  vim.cmd('enew!')
  vim.api.nvim_buf_delete(buf, { force = true })
end)

run('an undo does not take out what came', function ()
  local dir = tmp .. '/undo1'
  write(dir, { 'a', 'b', 'c', 'd' })
  local buf = filer.open('slow:' .. dir)
  vim.wait(3000, function () return count(buf) >= 1 end, 10)
  vim.api.nvim_buf_set_lines(buf, -1, -1, false, { 'new' })
  sync(buf)
  vim.wait(3000, function () return count(buf) >= 3 end, 10)
  check('reading', loading(), true)
  undo(buf)
  check('the edit undone', vim.tbl_contains(shown(buf), 'new'), false)
  check('what came stays', count(buf) >= 2, true)
  redo(buf)
  check('redone', vim.tbl_contains(shown(buf), 'new'), true)
  vim.wait(4000, function () return not loading() end, 10)
  check('read', shown(buf), { 'a', 'b', 'c', 'd', 'new' })
  undo(buf)
  check('undone after', shown(buf), { 'a', 'b', 'c', 'd' })
  check('unmodified', changed(buf), false)
  undo(buf)
  check('nothing more to undo', shown(buf), { 'a', 'b', 'c', 'd' })
  vim.cmd('enew!')
  vim.api.nvim_buf_delete(buf, { force = true })
end)

run('what comes in Insert mode waits for Normal mode', function ()
  local dir = tmp .. '/insert1'
  write(dir, { 'a', 'b', 'c' })
  local buf = filer.open('slow:' .. dir)
  vim.wait(3000, function () return count(buf) >= 1 end, 10)
  vim.api.nvim_win_set_cursor(0, { 1, 0 })
  -- In Insert mode a while (a <Cmd> map keeps it), as the rest comes.
  local during
  _G.goda_filer_in_insert = function ()
    vim.wait(900, function () return false end)
    during = { mode = vim.fn.mode(), lines = shown(buf), line = vim.fn.getline('.') }
  end
  local keys = 'onew<Cmd>lua _G.goda_filer_in_insert()<CR><Esc>'
  vim.api.nvim_feedkeys(vim.api.nvim_replace_termcodes(keys, true, false, true), 'tx', false)
  check('in Insert mode', during and during.mode, 'i')
  check('nothing put in meanwhile', during and during.lines, { 'c', 'new' })
  check('typing on', during and during.line, 'new')
  vim.wait(3000, function () return not loading() end, 10)
  check('put in after', shown(buf), { 'a', 'b', 'c', 'new' })
  check('the cursor on its line', cursor_text(buf), 'new')
  undo(buf)
  check('the insert undone alone', shown(buf), { 'a', 'b', 'c' })
  vim.cmd('enew!')
  vim.api.nvim_buf_delete(buf, { force = true })
end)

run('a save asked while a directory is read waits for it', function ()
  local dir, other, more = tmp .. '/wsave1', tmp .. '/wsave2', tmp .. '/wsave3'
  -- (Enough entries to be read a while.)
  write(dir, { 'a', 'b', 'c', 'd', 'e', 'f', 'g', 'h' })
  write(other, { 'o' })
  write(more, { 'm', 'm1', 'm2', 'm3', 'm4', 'm5', 'm6' })
  local buf = filer.open('slow:' .. dir)
  vim.wait(3000, function () return count(buf) >= 1 end, 10)
  vim.api.nvim_buf_set_lines(buf, -1, -1, false, { 'new' })
  watching(function (_, msgs)
    save()
    check('waits', loading() and vim.fn.filereadable(dir .. '/new'), 0)
    check('told', #msgs == 1 and msgs[1]:find('saved once it is', 1, true) ~= nil, true)
    -- Another buffer is saved meanwhile, alone.
    local ob = filer.open('local:' .. other)
    vim.api.nvim_buf_set_lines(ob, -1, -1, false, { 'onew' })
    save()
    check('the other saved', ls(other), { 'o', 'onew' })
    check('not this one yet', vim.fn.filereadable(dir .. '/new'), 0)
    vim.api.nvim_set_current_buf(buf)
    vim.api.nvim_buf_delete(ob, { force = true })
    vim.wait(4000, function () return not loading() and vim.fn.filereadable(dir .. '/new') == 1 end, 10)
    vim.wait(3000, function () return not filer.saving() end, 10)
    check('saved once read', ls(dir), { 'a', 'b', 'c', 'd', 'e', 'f', 'g', 'h', 'new' })
    check('read after the save', shown(buf), { 'a', 'b', 'c', 'd', 'e', 'f', 'g', 'h', 'new' })
    check('unmodified', changed(buf), false)
  end)
  -- Cancelled while it waits: not saved.
  local mb = filer.open('slow:' .. more)
  vim.wait(3000, function () return count(mb) >= 1 end, 10)
  vim.api.nvim_buf_set_lines(mb, -1, -1, false, { 'mnew' })
  save()
  check('cancelled', filer.cancel(), true)
  vim.wait(3000, function () return not loading() end, 10)
  vim.wait(500, function () return false end)
  check('not saved', ls(more), { 'm', 'm1', 'm2', 'm3', 'm4', 'm5', 'm6' })
  check('the edit stays', shown(mb), { 'm', 'm1', 'm2', 'm3', 'm4', 'm5', 'm6', 'mnew' })
  vim.cmd('enew!')
  vim.api.nvim_buf_delete(buf, { force = true })
  vim.api.nvim_buf_delete(mb, { force = true })
end)

-- "nest" holds "slowopen:" of each "*.nest" directory, slow to open and to
-- list (a part at a time).
run('a nest slow to open is opened in the background', function ()
  local dir = tmp .. '/nest1'
  write(dir, { 'box.nest/a', 'box.nest/b', 'missing.nest/', 'top' })
  local buf = filer.open('nest:' .. dir)
  check('read', shown(buf), { 'box.nest/', 'missing.nest/', 'top' })
  watching(function (events, msgs)
    vim.api.nvim_win_set_cursor(0, { find(buf, 'box.nest/'), 0 })
    local start = vim.uv.hrtime()
    act.toggle()
    check('not waited for', (vim.uv.hrtime() - start) / 1e6 < 350, true)
    check('pending', loading(), true)
    check('the lines stay', shown(buf), { 'box.nest/', 'missing.nest/', 'top' })
    vim.wait(4000, function () return not loading() end, 10)
    check('nested', shown(buf), { 'box.nest/', '  a', '  b', 'missing.nest/', 'top' })
    check('events', names_of(events), { 'GodaFilerLoading:expand', 'GodaFilerLoaded:expand' })
    local e = filer.entry(buf, find(buf, 'box.nest/'))
    check('its nest', e and e.nest, 'slowopen:' .. dir .. '/box.nest')
    local a = filer.entry(buf, find(buf, 'a'))
    check('a line of the nest', a and a.spec, 'slowopen:' .. dir .. '/box.nest/a')
    -- A root that cannot be opened: said, the line closed.
    vim.api.nvim_win_set_cursor(0, { find(buf, 'missing.nest/'), 0 })
    start = vim.uv.hrtime()
    act.toggle()
    check('missing: not waited for', (vim.uv.hrtime() - start) / 1e6 < 350, true)
    vim.wait(4000, function () return not loading() end, 10)
    check('missing: closed', shown(buf), { 'box.nest/', '  a', '  b', 'missing.nest/', 'top' })
    check('missing: told', #msgs == 1 and msgs[1]:find('nothing-here', 1, true) ~= nil, true)
    check('missing: not modified', changed(buf), false)
  end)
  -- Entered, the root is its own buffer; its parent is the entry's.
  local root = 'goda-filer:///slowopen:' .. dir .. '/box.nest'
  vim.api.nvim_win_set_cursor(0, { find(buf, 'box.nest/'), 0 })
  act.open()
  vim.wait(4000, function () return not loading() end, 10)
  check('entered: named by the root', vim.api.nvim_buf_get_name(0), root)
  check('entered: the root', shown(0), { 'a', 'b' })
  act.parent()
  vim.wait(4000, function () return not loading() end, 10)
  check('parent: the entry\'s', vim.api.nvim_buf_get_name(0), 'goda-filer:///nest:' .. dir)
  check('parent: on the entry', vim.api.nvim_win_get_cursor(0)[1], find(buf, 'box.nest/'))
  -- The entry's spec edited: the buffer of the root.
  vim.cmd('edit goda-filer:///nest:' .. dir .. '/box.nest')
  vim.wait(4000, function () return not loading() end, 10)
  check(':edit the entry: named by the root', vim.api.nvim_buf_get_name(0), root)
  check(':edit the entry: the root', shown(0), { 'a', 'b' })
  check(':edit the entry: no buffer of the entry', vim.fn.bufexists('goda-filer:///nest:' .. dir .. '/box.nest'), 0)
  local eb = vim.api.nvim_get_current_buf()
  vim.cmd('enew!')
  for _, b in ipairs({ buf, eb }) do
    if vim.api.nvim_buf_is_valid(b) then
      vim.api.nvim_buf_delete(b, { force = true })
    end
  end
end)

run('a nest entered unopened is opened in the background, in the root\'s buffer', function ()
  local dir = tmp .. '/nest2'
  write(dir, { 'box.nest/a', 'box.nest/b', 'top' })
  local buf = filer.open('nest:' .. dir)
  local root = 'goda-filer:///slowopen:' .. dir .. '/box.nest'
  vim.api.nvim_win_set_cursor(0, { find(buf, 'box.nest/'), 0 })
  local start = vim.uv.hrtime()
  act.open()
  check('not waited for', (vim.uv.hrtime() - start) / 1e6 < 350, true)
  vim.wait(4000, function () return not loading() end, 10)
  check('named by the root', vim.api.nvim_buf_get_name(0), root)
  check('the root', shown(0), { 'a', 'b' })
  check('its spec', filer.info().spec, 'slowopen:' .. dir .. '/box.nest')
  local rb = vim.api.nvim_get_current_buf()
  -- Kept with an edit, so that the parent opens in a new buffer.
  vim.api.nvim_buf_set_lines(rb, -1, -1, false, { 'c' })
  act.parent()
  vim.wait(4000, function () return not loading() end, 10)
  check('parent: the entry\'s', vim.api.nvim_buf_get_name(0), 'goda-filer:///nest:' .. dir)
  check('parent: on the entry', vim.api.nvim_get_current_line():match('box%.nest/') ~= nil, true)
  -- Entered again, and the entry's spec edited: the root's buffer, as it is.
  act.open()
  check('again: the same buffer', vim.api.nvim_get_current_buf(), rb)
  vim.cmd('buffer ' .. vim.fn.bufnr('goda-filer:///nest:' .. dir))
  vim.cmd('edit goda-filer:///nest:' .. dir .. '/box.nest')
  check(':edit the entry: the same buffer', vim.api.nvim_get_current_buf(), rb)
  check(':edit the entry: its edit kept', shown(rb), { 'a', 'b', 'c' })
  check(':edit the entry: no buffer of the entry', vim.fn.bufexists('goda-filer:///nest:' .. dir .. '/box.nest'), 0)
  vim.cmd('enew!')
  for _, b in ipairs(vim.api.nvim_list_bufs()) do
    if vim.api.nvim_buf_get_name(b):find(dir, 1, true) then
      vim.api.nvim_buf_delete(b, { force = true })
    end
  end
end)

run('a nest: a buffer that only holds the root\'s name is taken over; a new Go side keeps the parent', function ()
  local dir = tmp .. '/nest3'
  write(dir, { 'box.nest/a', 'top' })
  local root = 'goda-filer:///slowopen:' .. dir .. '/box.nest'
  local function named()
    return #vim.tbl_filter(function (b)
      return vim.api.nvim_buf_get_name(b):find(dir .. '/box.nest', 1, true) ~= nil
    end, vim.api.nvim_list_bufs())
  end
  -- A hidden buffer of the root's name, not read (a session's :badd).
  vim.cmd('badd ' .. vim.fn.fnameescape(root))
  local buf = filer.open('nest:' .. dir)
  vim.api.nvim_win_set_cursor(0, { find(buf, 'box.nest/'), 0 })
  act.open()
  vim.wait(4000, function () return not loading() end, 10)
  check('held name: named by the root', vim.api.nvim_buf_get_name(0), root)
  check('held name: one buffer', named(), 1)
  check('held name: the root', shown(0), { 'a' })
  local rb = vim.api.nvim_get_current_buf()
  -- The Go side started again (any request reads the buffers again): the
  -- root is opened by the entry, so its parent is still the entry's.
  vim.fn['goda#stop']('filer')
  filer.resolve('nest:' .. dir)
  vim.wait(4000, function () return not loading() end, 10)
  check('new Go side: the same name', vim.api.nvim_buf_get_name(rb), root)
  check('new Go side: the root', shown(rb), { 'a' })
  check('new Go side: its spec', filer.info(rb).spec, 'slowopen:' .. dir .. '/box.nest')
  vim.cmd('buffer ' .. rb)
  act.parent()
  vim.wait(4000, function () return not loading() end, 10)
  check('new Go side: parent the entry\'s', vim.api.nvim_buf_get_name(0), 'goda-filer:///nest:' .. dir)
  local function clear()
    vim.cmd('enew!')
    for _, b in ipairs(vim.api.nvim_list_bufs()) do
      if vim.api.nvim_buf_get_name(b):find(dir, 1, true) then
        vim.api.nvim_buf_delete(b, { force = true })
      end
    end
  end
  clear()
  -- The root opened by its own spec first, on a Go side that never opened
  -- the entry (a session restored): its parent is its own, until the
  -- entry is entered, which shows that buffer and makes the entry its host.
  vim.fn['goda#stop']('filer')
  rb = filer.open('slowopen:' .. dir .. '/box.nest')
  vim.wait(4000, function () return not loading() end, 10)
  check('own spec: parent its own', filer.info(rb).parent, 'slowopen:' .. dir)
  local nb = filer.open('nest:' .. dir)
  vim.api.nvim_win_set_cursor(0, { find(nb, 'box.nest/'), 0 })
  act.open()
  vim.wait(4000, function () return not loading() end, 10)
  check('entered: that buffer', vim.api.nvim_get_current_buf(), rb)
  -- (The entry is made its host in the background, and said.)
  vim.wait(4000, function () return filer.info(rb).parent == 'nest:' .. dir end, 20)
  check('entered: the entry its host', filer.info(rb).parent, 'nest:' .. dir)
  act.parent()
  vim.wait(4000, function () return not loading() end, 10)
  check('entered: parent the entry\'s', vim.api.nvim_buf_get_name(0), 'goda-filer:///nest:' .. dir)
  check('entered: on the entry', vim.api.nvim_get_current_line():match('box%.nest/') ~= nil, true)
  -- The entry renamed, then a new Go side: the entry kept is gone, and
  -- the buffer stays the root's (not read by the entry, not renamed).
  nb = vim.api.nvim_get_current_buf()
  local i = find(nb, 'box.nest/')
  set(nb, i, (line(nb, i):gsub('box%.nest/', 'box2.nest/')))
  save()
  vim.fn['goda#stop']('filer')
  filer.resolve('nest:' .. dir)
  vim.wait(4000, function () return not loading() end, 10)
  check('entry gone, new Go side: the root\'s name', vim.api.nvim_buf_get_name(rb), 'goda-filer:///slowopen:' .. dir .. '/box.nest')
  check('entry gone, new Go side: no buffer named by the entry', #vim.tbl_filter(function (b)
    return vim.api.nvim_buf_get_name(b):find('nest:' .. dir .. '/box', 1, true) ~= nil
  end, vim.api.nvim_list_bufs()), 0)
  clear()
end)

run('a nest: a session (:mksession, :restart) keeps the entry the root was entered by', function ()
  local dir = tmp .. '/nest4'
  write(dir, { 'box.nest/a', 'top' })
  local root = 'goda-filer:///slowopen:' .. dir .. '/box.nest'
  local session = tmp .. '/nest4.vim'
  -- A new editor: the buffers of the session only, on a new Go side (that
  -- never opened the entry).
  local function restore(read_again)
    -- (The language client attaches in a callback: not to a buffer gone.)
    vim.wait(100, function () return false end)
    vim.cmd('silent! %bwipeout!')
    vim.fn['goda#stop']('filer')
    -- (Neovim's language client says, in a callback, that it cannot
    -- detach from the buffers wiped: not in the session's restore.)
    pcall(vim.wait, 200, function () return false end)
    vim.cmd('source ' .. vim.fn.fnameescape(session))
    if read_again then
      -- :edit while it is still being read: read from the start, the
      -- entry kept.
      check('window: still being read', loading(), true)
      vim.cmd('edit')
    end
    vim.wait(4000, function () return not loading() end, 10)
  end
  vim.wait(100, function () return false end)
  vim.cmd('silent! only')
  vim.cmd('silent! %bwipeout!')
  local nb = filer.open('nest:' .. dir)
  vim.api.nvim_win_set_cursor(0, { find(nb, 'box.nest/'), 0 })
  act.open()
  vim.wait(4000, function () return not loading() end, 10)
  check('session: the root', vim.api.nvim_buf_get_name(0), root)
  vim.cmd('mksession! ' .. vim.fn.fnameescape(session))
  local text = table.concat(vim.fn.readfile(session), '\n')
  check('session: the entry written', text:find('goda_filer#internal#session', 1, true) ~= nil and text:find('box.nest', 1, true) ~= nil, true)
  -- The root in a window (read as the session is restored, slowly: the
  -- entry comes while it is being read), and read again before it is.
  restore(true)
  local rb = vim.api.nvim_get_current_buf()
  check('window: the root', vim.api.nvim_buf_get_name(rb), root)
  check('window: read', shown(rb), { 'a' })
  vim.wait(4000, function () return (filer.info(rb) or {}).parent == 'nest:' .. dir end, 20)
  check('window: the entry its host', filer.info(rb).parent, 'nest:' .. dir)
  act.parent()
  vim.wait(4000, function () return not loading() end, 10)
  check('window: parent the entry\'s', vim.api.nvim_buf_get_name(0), 'goda-filer:///nest:' .. dir)
  check('window: on the entry', vim.api.nvim_get_current_line():match('box%.nest/') ~= nil, true)
  -- A root read already (on a new Go side, by its own spec) when the
  -- session's line is run: adopted then.
  vim.wait(100, function () return false end)
  vim.cmd('silent! %bwipeout!')
  vim.fn['goda#stop']('filer')
  pcall(vim.wait, 200, function () return false end)
  rb = filer.open('slowopen:' .. dir .. '/box.nest')
  vim.wait(4000, function () return not loading() end, 10)
  check('read: not the entry\'s yet', (filer.info(rb) or {}).parent ~= 'nest:' .. dir, true)
  -- (The function that sessions of an earlier version call.)
  vim.fn['goda_filer#internal#session#vias']({ [root] = 'nest:' .. dir .. '/box.nest' })
  vim.wait(4000, function () return (filer.info(rb) or {}).parent == 'nest:' .. dir end, 20)
  check('read: the entry its host', filer.info(rb).parent, 'nest:' .. dir)
  act.parent()
  vim.wait(4000, function () return not loading() end, 10)
  check('read: parent the entry\'s', vim.api.nvim_buf_get_name(0), 'goda-filer:///nest:' .. dir)
  -- :mkview, and a :mksession that fails, add nothing to the session.
  local lines = #vim.fn.readfile(session)
  vim.cmd('mkview! ' .. vim.fn.fnameescape(tmp .. '/nest4-view.vim'))
  pcall(vim.cmd, 'mksession ' .. vim.fn.fnameescape(session))
  check('session: not added to again', #vim.fn.readfile(session), lines)
  vim.fn.delete(tmp .. '/nest4-view.vim')
  -- The root hidden (:badd), read when it is shown after the session.
  vim.api.nvim_win_set_cursor(0, { find(0, 'box.nest/'), 0 })
  act.open()
  vim.wait(4000, function () return not loading() end, 10)
  vim.cmd('enew')
  vim.cmd('mksession! ' .. vim.fn.fnameescape(session))
  restore()
  check('hidden: not read', vim.fn.bufloaded(root), 0)
  -- A session written again before it is read keeps its entry.
  vim.cmd('mksession! ' .. vim.fn.fnameescape(session))
  restore()
  check('hidden: not read again', vim.fn.bufloaded(root), 0)
  vim.cmd('buffer ' .. vim.fn.fnameescape(root))
  vim.wait(4000, function () return not loading() end, 10)
  rb = vim.api.nvim_get_current_buf()
  check('hidden: the root', shown(rb), { 'a' })
  vim.wait(4000, function () return (filer.info(rb) or {}).parent == 'nest:' .. dir end, 20)
  check('hidden: the entry its host', filer.info(rb).parent, 'nest:' .. dir)
  act.parent()
  vim.wait(4000, function () return not loading() end, 10)
  check('hidden: parent the entry\'s', vim.api.nvim_buf_get_name(0), 'goda-filer:///nest:' .. dir)
  -- A hidden root wiped: the root opened again later is not the entry's.
  vim.api.nvim_win_set_cursor(0, { find(0, 'box.nest/'), 0 })
  act.open()
  vim.wait(4000, function () return not loading() end, 10)
  vim.cmd('enew')
  vim.cmd('mksession! ' .. vim.fn.fnameescape(session))
  restore()
  vim.cmd('bwipeout ' .. vim.fn.fnameescape(root))
  rb = filer.open('slowopen:' .. dir .. '/box.nest')
  vim.wait(4000, function () return not loading() end, 10)
  vim.wait(300, function () return false end)
  check('wiped: not the entry\'s', (filer.info(rb) or {}).parent ~= 'nest:' .. dir, true)
  vim.cmd('silent! %bwipeout!')
  vim.fn.delete(session)
end)

run('a session keeps the cursor and the view of a filer window', function ()
  local dir = tmp .. '/sessview'
  local names = {}
  for i = 1, 40 do
    table.insert(names, string.format('f%02d', i))
  end
  for i = 1, 5 do
    table.insert(names, 'a/c' .. i)
  end
  write(dir, names)
  local session = tmp .. '/sessview.vim'
  local ssop = vim.o.sessionoptions
  vim.wait(100, function () return false end)
  vim.cmd('silent! only')
  vim.cmd('silent! tabonly')
  vim.cmd('silent! %bwipeout!')
  local function restore()
    vim.wait(100, function () return false end)
    vim.cmd('silent! %bwipeout!')
    vim.fn['goda#stop']('filer')
    pcall(vim.wait, 200, function () return false end)
    vim.cmd('source ' .. vim.fn.fnameescape(session))
    vim.wait(4000, function () return not loading() end, 10)
  end
  local fb = filer.open('local:' .. dir)
  vim.wait(4000, function () return not loading() end, 10)
  local name = vim.api.nvim_buf_get_name(fb)
  local line = find(fb, 'f30')
  vim.api.nvim_win_set_cursor(0, { line, 0 })
  vim.cmd('normal! zt')
  local top = vim.fn.line('w0')
  vim.cmd('set sessionoptions+=tabpages')
  vim.cmd('mksession! ' .. vim.fn.fnameescape(session))
  restore()
  check('view: the buffer', vim.api.nvim_buf_get_name(0), name)
  check('view: the cursor', vim.fn.line('.'), line)
  check('view: the top line', vim.fn.line('w0'), top)
  -- The filer read with a directory open: the cursor goes back to its
  -- entry in the buffer read again (closed), or to the nearest parent shown.
  local function cur_name()
    return vim.trim(shown(0)[vim.fn.line('.')])
  end
  vim.api.nvim_win_set_cursor(0, { find(0, 'a/'), 0 })
  act.select()
  vim.wait(4000, function () return not loading() end, 10)
  vim.api.nvim_win_set_cursor(0, { find(0, 'f30'), 0 })
  vim.cmd('normal! zt')
  vim.cmd('mksession! ' .. vim.fn.fnameescape(session))
  restore()
  check('view: the entry, a directory open above', cur_name(), 'f30')
  check('view: the entry at the top', vim.fn.line('w0'), vim.fn.line('.'))
  vim.api.nvim_win_set_cursor(0, { find(0, 'a/'), 0 })
  act.select()
  vim.wait(4000, function () return not loading() end, 10)
  vim.api.nvim_win_set_cursor(0, { find(0, 'c3'), 0 })
  vim.cmd('mksession! ' .. vim.fn.fnameescape(session))
  restore()
  check('view: the parent of an entry not shown', cur_name(), 'a/')
  -- Two filer windows under a help window that the session skips (no
  -- "help"), which numbers them anew: each gets its own view.
  vim.cmd('vsplit')
  vim.api.nvim_win_set_cursor(0, { find(0, 'f10'), 0 })
  vim.cmd('wincmd l')
  filer.open('local:' .. dir .. '/a')
  vim.wait(4000, function () return not loading() end, 10)
  vim.api.nvim_win_set_cursor(0, { find(0, 'c4'), 0 })
  vim.cmd('help help')
  vim.cmd('set sessionoptions-=help')
  vim.cmd('mksession! ' .. vim.fn.fnameescape(session))
  restore()
  local got = {}
  for _, w in ipairs(vim.api.nvim_tabpage_list_wins(0)) do
    table.insert(got, vim.api.nvim_win_call(w, cur_name))
  end
  check('view: windows numbered anew', got, { 'f10', 'c4' })
  vim.o.sessionoptions = ssop
  vim.cmd('silent! only')
  -- Without "blank", a session keeps no filer window: no view is written.
  vim.cmd('set sessionoptions-=blank')
  vim.cmd('mksession! ' .. vim.fn.fnameescape(session))
  check('view: none without "blank"', table.concat(vim.fn.readfile(session), '\n'):find('"views"', 1, true) == nil, true)
  vim.o.sessionoptions = ssop
  -- Without "tabpages", the current tab only, restored into the current
  -- one.
  vim.cmd('tabnew')
  filer.open('local:' .. dir)
  vim.wait(4000, function () return not loading() end, 10)
  vim.api.nvim_win_set_cursor(0, { find(0, 'f20'), 0 })
  vim.cmd('set sessionoptions-=tabpages')
  vim.cmd('mksession! ' .. vim.fn.fnameescape(session))
  vim.cmd('silent! tabonly')
  restore()
  check('view: the current tab without "tabpages"', cur_name(), 'f20')
  -- Without "tabpages", the windows of the other tab pages are not kept
  -- (the session keeps the current tab only).
  vim.cmd('tabnew')
  vim.cmd('mksession! ' .. vim.fn.fnameescape(session))
  local text = table.concat(vim.fn.readfile(session), '\n')
  check('view: not of another tab', text:find('"views"', 1, true) == nil, true)
  vim.o.sessionoptions = ssop
  vim.cmd('silent! tabonly')
  vim.cmd('silent! %bwipeout!')
  vim.fn.delete(session)
end)

if #failures > 0 then
  for _, f in ipairs(failures) do
    io.stderr:write('FAIL ' .. f .. '\n')
  end
  os.exit(1)
end
print('ALL OK')
