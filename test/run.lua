-- e2e tests in a headless Neovim (go test ./test). Prints ALL OK, or the
-- failures and exits with an error.
local tmp = assert(os.getenv('GODA_FILER_TMP'))
vim.opt.rtp:prepend(assert(os.getenv('GODA_FILER_GODA')))
vim.opt.rtp:prepend(assert(os.getenv('GODA_FILER_ROOT')))
vim.g['goda_filer#binary'] = assert(os.getenv('GODA_FILER_BIN'))
vim.cmd('runtime plugin/goda_filer.vim')
vim.cmd('filetype plugin on')
vim.o.hidden = true

local filer = require('goda_filer')
local confirm = require('goda_filer.confirm')
vim.g.goda_filer_auto_confirm_simple = false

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

-- :write, and the confirmation it asks after the command.
local function save(cmd)
  vim.cmd(cmd or 'write')
  vim.wait(100, function() return false end)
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
  local buf = filer.open('local:' .. dir)
  check('shown', shown(buf), { 'sub/', 'a.txt' })
  check('name', vim.api.nvim_buf_get_name(buf), 'goda-filer://local:' .. dir)
  local i = find(buf, 'a.txt')
  set(buf, i, (line(buf, i):gsub('a%.txt$', 'b.txt')))
  vim.api.nvim_buf_set_lines(buf, -1, -1, false, { 'new/' })
  save()
  check('ops', asked and #asked.ops, 2)
  check('files', ls(dir), { '.hidden', 'b.txt', 'new/', 'sub/', 'sub/x.txt' })
  check('modified', vim.bo[buf].modified, false)
  check('shown after', shown(buf), { 'new/', 'sub/', 'b.txt' })
end)

run('expand, move into it, collapse', function()
  local dir = tmp .. '/two'
  write(dir, { 'f', 'd/x' })
  local buf = filer.open('local:' .. dir)
  vim.api.nvim_win_set_cursor(0, { find(buf, 'd/'), 0 })
  filer.actions.select()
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
  filer.actions.select()
  check('collapsed', shown(buf), { 'd/' })
end)

run('a move between two buffers', function()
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
  check('ops', asked and vim.tbl_map(function(o) return o.kind end, asked.ops), { 'move' })
  check('A', ls(a), { 'stay.txt' })
  check('B', ls(b), { 'moved.txt', 'other.txt' })
  check('A saved', vim.bo[ba].modified, false)
  check('A shown', shown(ba), { 'stay.txt' })
end)

run('delete for good', function()
  local dir = tmp .. '/del'
  write(dir, { 'gone/', 'gone/y', 'kept' })
  local buf = filer.open('local:' .. dir)
  vim.api.nvim_buf_set_lines(buf, find(buf, 'gone/') - 1, find(buf, 'gone/'), false, {})
  save()
  check('op', asked and asked.ops[1].kind, 'delete')
  check('files', ls(dir), { 'kept' })
end)

run('never replaces', function()
  local dir = tmp .. '/over'
  write(dir, { 'a', '.b' })
  local buf = filer.open('local:' .. dir)
  local i = find(buf, 'a')
  set(buf, i, (line(buf, i):gsub('a$', '.b')))
  save()
  check('reported', reported and reported.ops[1].status, 'failed')
  check('kept', vim.fn.readfile(dir .. '/.b'), { 'content of .b' })
end)

run('an rclone remote', function()
  local root = filer.open('rclone::memory:')
  vim.api.nvim_buf_set_lines(root, 0, -1, false, { 'box/x.txt' })
  save()
  local buf = filer.open('rclone::memory:box')
  check('shown', shown(buf), { 'x.txt' })
  -- A file of a remote opens in a buffer of its own, and saves back.
  vim.api.nvim_win_set_cursor(0, { 1, 0 })
  filer.actions.select()
  check('file buffer', vim.api.nvim_buf_get_name(0), 'goda-filer-file://rclone::memory:box/x.txt')
  check('file text', vim.api.nvim_buf_get_lines(0, 0, -1, false), { '' })
  vim.api.nvim_buf_set_lines(0, 0, -1, false, { 'hello' })
  save()
  check('written', filer._req('read', 'rclone::memory:box/x.txt').text, 'hello\n')
  check('writable', { vim.bo.readonly, vim.bo.modifiable }, { false, true })
  -- A backend that cannot be changed: the buffer is read-only.
  filer.open_file('ro::memory:box/x.txt')
  check('read-only', { vim.bo.readonly, vim.bo.modifiable }, { true, false })
  check('read-only text', vim.api.nvim_buf_get_lines(0, 0, -1, false), { 'hello' })
  -- :edit reads it again.
  filer._req('write', 'rclone::memory:box/x.txt', 'again\n')
  vim.cmd('edit')
  check(':edit reads again', vim.api.nvim_buf_get_lines(0, 0, -1, false), { 'again' })
end)

run('no URL-style open: a BufReadCmd of your own uses buf', function()
  check('no goda-filer:// handler', vim.fn.exists('#BufReadCmd#goda-filer://x'), 0)
  check('no goda-filer-file:// handler', vim.fn.exists('#BufReadCmd#goda-filer-file://x'), 0)
  local dir = tmp .. '/router'
  write(dir, { 'a.txt' })
  local b = vim.api.nvim_create_buf(true, false)
  vim.api.nvim_buf_set_name(b, 'goda-filer://local:' .. dir)
  check('open into buf', filer.open('local:' .. dir, { buf = b }), b)
  check('shown', shown(b), { 'a.txt' })
  check('again: left as it is', filer.open('local:' .. dir, { buf = b }), b)
  filer._req('write', 'rclone::memory:box/y.txt', 'why\n')
  -- A router of your own, through the Vim functions, as a user config writes it.
  local g = vim.api.nvim_create_augroup('test_router', {})
  vim.api.nvim_create_autocmd('BufReadCmd', { group = g, pattern = 'goda-filer://*', callback = function(a)
    vim.fn['goda_filer#open'](a.match:gsub('^goda%-filer://', ''):gsub(' %(%d+%)$', ''), { buf = a.buf })
  end })
  vim.api.nvim_create_autocmd('BufReadCmd', { group = g, pattern = 'goda-filer-file://*', callback = function(a)
    vim.fn['goda_filer#open_file'](a.match:gsub('^goda%-filer%-file://', ''), { buf = a.buf })
  end })
  local dir2 = tmp .. '/router2'
  write(dir2, { 'b.txt' })
  vim.cmd('edit goda-filer://local:' .. dir2)
  check(':edit goda-filer://', shown(vim.api.nvim_get_current_buf()), { 'b.txt' })
  vim.cmd('edit goda-filer-file://rclone::memory:box/y.txt')
  check(':edit goda-filer-file://', vim.api.nvim_buf_get_lines(0, 0, -1, false), { 'why' })
  vim.api.nvim_del_augroup_by_id(g)
end)

-- An undo step ends here, as when keys are typed.
local function sync(buf)
  vim.bo[buf].undolevels = vim.bo[buf].undolevels
end

local function undo(buf)
  vim.api.nvim_buf_call(buf, function() vim.cmd('silent undo') end)
  vim.api.nvim_exec_autocmds('TextChanged', { buffer = buf })
end

-- Fire TextChanged in buf: whether there are edits not saved (the tree's,
-- or text of buf not taken yet). 'modified' is on the last filer buffer only.
local function changed(buf)
  vim.api.nvim_exec_autocmds('TextChanged', { buffer = buf })
  return vim.bo[buf].modified or filer.dirty
end

local function kinds(plan)
  return plan and vim.tbl_map(function(o) return o.kind end, plan.ops)
end

run('opening and closing a directory is not an undo step', function()
  local dir = tmp .. '/u1'
  write(dir, { 'd/x', 'f' })
  local buf = filer.open('local:' .. dir)
  vim.api.nvim_win_set_cursor(0, { find(buf, 'd/'), 0 })
  filer.actions.select()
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
  filer.actions.select()
  check('closed', shown(buf), { 'd/', 'f' })
  undo(buf)
  check('still closed', shown(buf), { 'd/', 'f' })
  check('closed unmodified', changed(buf), false)
  -- An edit made before opening a directory stays, and is saved.
  set(buf, find(buf, 'f'), (line(buf, find(buf, 'f')):gsub('f$', 'g')))
  sync(buf)
  vim.api.nvim_win_set_cursor(0, { find(buf, 'd/'), 0 })
  filer.actions.select()
  undo(buf)
  check('open with the edit', shown(buf), { 'd/', '  x', 'g' })
  check('modified', changed(buf), true)
  save()
  check('saved', ls(dir), { 'd/', 'd/x', 'g' })
end)

run(':edit! drops the edits', function()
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

run('the maps are Vim maps', function()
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
  vim.cmd('execute "normal \\<Plug>(goda-filer-select)"')
  check('no error', vim.api.nvim_buf_get_name(0), '')
end)

run('plugins on the runtimepath give the icons', function()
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
    'return { icon = function(e) return e.dir and (e.open and "O" or "D") or "A", "Directory" end }',
  }, rt .. '/lua/goda_filer/plugins/a.lua')
  vim.fn.writefile({
    'return { order = -1, icon = function(e) if e.name == "f" then return "F" end end }',
  }, rt .. '/lua/goda_filer/plugins/b.lua')
  vim.opt.rtp:append(rt)
  vim.cmd('normal ' .. find(buf, 'd/') .. 'Gza')
  check('plugins', icons(buf), { 'O |Directory', 'A |Directory', 'F |GodaFilerIcon' })
  -- entry(): the entry of a line, for a plugin.
  local e = filer.entry(buf, find(buf, 'f'))
  check('entry', e and e.local_path, dir .. '/f')
  check('not an entry', filer.entry(buf, 1000), nil)
  vim.opt.rtp:remove(rt)
  vim.cmd('normal ' .. find(buf, 'd/') .. 'Gza')
  check('gone with the runtimepath', icons(buf), { '▸ |GodaFilerDirIcon', '  |GodaFilerIcon' })
end)

run('a save cannot be undone', function()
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

run('undo of a delete before saving', function()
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

run('closing a directory with edits in it', function()
  local dir = tmp .. '/u5'
  write(dir, { 'd/x', 'e/y' })
  local buf = filer.open('local:' .. dir)
  for _, name in ipairs({ 'd/', 'e/' }) do
    vim.api.nvim_win_set_cursor(0, { find(buf, name), 0 })
    filer.actions.select()
  end
  set(buf, find(buf, 'x'), (line(buf, find(buf, 'x')):gsub('x$', 'z')))
  sync(buf)
  vim.api.nvim_win_set_cursor(0, { find(buf, 'd/'), 0 })
  filer.actions.select()
  check('refused', shown(buf), { 'd/', '  z', 'e/', '  y' })
  filer.actions.collapse_all()
  check('zM keeps it open', shown(buf), { 'd/', '  z', 'e/' })
  save()
  check('saved', ls(dir), { 'd/', 'd/z', 'e/', 'e/y' })
end)

run('a save reads every buffer again', function()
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

run('leaving a buffer with edits keeps them', function()
  local dir = tmp .. '/u6'
  write(dir, { 'sub/x' })
  local buf = filer.open('local:' .. dir .. '/sub')
  set(buf, 1, (line(buf, 1):gsub('x$', 'y')))
  sync(buf)
  filer.actions.parent()
  check('parent', vim.api.nvim_buf_get_name(0), 'goda-filer://local:' .. dir)
  check('kept', shown(buf), { 'y' })
  save()
  check('saved from the parent', ls(dir), { 'sub/', 'sub/y' })
end)

run('what came from outside is not deleted', function()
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

run('reading the disk again drops the history', function()
  local dir = tmp .. '/u9'
  write(dir, { 'd/x', 'f' })
  local buf = filer.open('local:' .. dir)
  vim.api.nvim_win_set_cursor(0, { find(buf, 'd/'), 0 })
  filer.actions.select()
  write(dir, { 'g' })
  filer.actions.refresh()
  check('read', shown(buf), { 'd/', '  x', 'f', 'g' })
  undo(buf)
  check('no undo past the read', shown(buf), { 'd/', '  x', 'f', 'g' })
  check('unmodified', changed(buf), false)

end)

run('edits kept while another buffer reads the disk', function()
  local a, b = tmp .. '/u8a', tmp .. '/u8b'
  write(a, { 'x' })
  write(b, { 'y' })
  local bb = filer.open('local:' .. b)
  set(bb, 1, (line(bb, 1):gsub('y$', 'z')))
  sync(bb)
  local ba = filer.open('local:' .. a)
  write(b, { 'outside' })
  filer.actions.refresh() -- in A
  save()
  check('ops', kinds(asked), { 'move' })
  check('B', ls(b), { 'outside', 'z' })
  check('A', ls(a), { 'x' })
  check('B shown', shown(bb), { 'outside', 'z' })
  local _ = ba
end)

run('an edit shows in every buffer of the same entries', function()
  local dir = tmp .. '/share'
  write(dir, { 'd/x', 'f', 'g' })
  local ba = filer.open('local:' .. dir)
  local bb = filer.open('local:' .. dir, { new = true })
  local bd = filer.open('local:' .. dir .. '/d')
  -- Deleted in A: gone from B at once.
  local i = find(ba, 'g')
  vim.api.nvim_buf_set_lines(ba, i - 1, i, false, {})
  check('A edited', changed(ba), true)
  check('B follows', shown(bb), { 'd/', 'f' })
  check('B: another filer buffer is there, so no [+]', vim.bo[bb].modified, false)
  -- Renamed in B: A, and the buffer of what is in it, follow.
  i = find(bb, 'd/')
  set(bb, i, (line(bb, i):gsub('d/$', 'e/')))
  changed(bb)
  check('A follows', shown(ba), { 'e/', 'f' })
  check('D still shows it', shown(bd), { 'x' })
  -- A copy has an ID of its own, and the colours say what saving does.
  vim.api.nvim_buf_set_lines(ba, -1, -1, false, { (line(ba, find(ba, 'f')):gsub('f$', 'f2')) })
  vim.api.nvim_buf_set_lines(ba, -1, -1, false, { 'n' })
  changed(ba)
  local ids = {}
  for _, l in ipairs(vim.api.nvim_buf_get_lines(ba, 0, -1, false)) do
    ids[#ids + 1] = require('goda_filer.view').parse(l).id
  end
  check('every line has its own ID', #ids, 4)
  check('no ID twice', #vim.fn.uniq(vim.fn.sort(vim.deepcopy(ids), 'n')), 4)
  local ns = vim.api.nvim_create_namespace('goda_filer')
  local function hl(buf, name)
    local row = find(buf, name) - 1
    for _, m in ipairs(vim.api.nvim_buf_get_extmarks(buf, ns, { row, 0 }, { row, -1 }, { details = true })) do
      if m[4].hl_group then
        return m[4].hl_group
      end
    end
  end
  check('moved', hl(ba, 'e/'), 'GodaFilerMoved')
  check('copy', hl(ba, 'f2'), 'GodaFilerCopy')
  check('new', hl(ba, 'n'), 'GodaFilerNew')
  check('unchanged', hl(ba, 'f'), nil)
  check('copy in B', hl(bb, 'f2'), 'GodaFilerCopy')
  save()
  check('ops', kinds(asked), { 'move', 'copy', 'create', 'delete' })
  check('files', ls(dir), { 'e/', 'e/x', 'f', 'f2', 'n' })
  check('saved', { changed(ba), changed(bb) }, { false, false })
end)

run('a buffer read again after :bdelete! shows the edits', function()
  local dir = tmp .. '/unload'
  write(dir, { 'f', 'g' })
  local ba = filer.open('local:' .. dir)
  local bb = filer.open('local:' .. dir, { new = true })
  local i = find(ba, 'g')
  vim.api.nvim_buf_set_lines(ba, i - 1, i, false, {})
  changed(ba)
  vim.cmd('bdelete! ' .. bb)
  check('unloaded', vim.api.nvim_buf_is_loaded(bb), false)
  -- An edit while it is unloaded is shown when it is read again.
  i = find(ba, 'f')
  set(ba, i, (line(ba, i):gsub('f$', 'f2')))
  changed(ba)
  vim.cmd('buffer ' .. bb)
  check('B read again', shown(bb), { 'f2' })
  vim.cmd('buffer ' .. ba)
  check('A kept', shown(ba), { 'f2' })
  check('not saved', filer.dirty, true)
  save()
  check('ops', kinds(asked), { 'move', 'delete' })
  check('files', ls(dir), { 'f2' })
end)

run('a buffer wiped keeps its edits; text not sent yet is merged', function()
  local dir, other = tmp .. '/wipe', tmp .. '/wipe2'
  write(dir, { 'f', 'g', 'h' })
  write(other, { 'z' })
  local ba = filer.open('local:' .. dir)
  local bc = filer.open('local:' .. other)
  local i = find(ba, 'g')
  vim.api.nvim_buf_set_lines(ba, i - 1, i, false, {})
  changed(ba)
  vim.cmd('bwipeout! ' .. ba)
  check('edits kept', filer.dirty, true)
  local again = filer.open('local:' .. dir)
  check('shown again', shown(again), { 'f', 'h' })
  -- Two buffers with text not sent: both edits are kept.
  local bb = filer.open('local:' .. dir, { new = true })
  i = find(again, 'f')
  vim.api.nvim_buf_set_lines(again, i - 1, i, false, {})
  i = find(bb, 'h')
  set(bb, i, (line(bb, i):gsub('h$', 'h2')))
  changed(bb)
  check('merged in B', shown(bb), { 'h2' })
  check('A follows', shown(again), { 'h2' })
  -- The same line edited in both: B shows the tree, its edit dropped.
  i = find(again, 'h2')
  set(again, i, (line(again, i):gsub('h2$', 'h3')))
  i = find(bb, 'h2')
  set(bb, i, (line(bb, i):gsub('h2$', 'h4')))
  changed(bb)
  check('conflict: tree shown', shown(bb), { 'h3' })
  save()
  check('ops', kinds(asked), { 'move', 'delete', 'delete' })
  check('files', ls(dir), { 'h3' })
  check('other', ls(other), { 'z' })
end)

run('a filer buffer is deleted without ! until it is the last one', function()
  for b in pairs(filer.bufs) do
    pcall(vim.api.nvim_buf_delete, b, { force = true })
  end
  local dir = tmp .. '/last'
  write(dir, { 'f', 'g' })
  local ba = filer.open('local:' .. dir)
  local bb = filer.open('local:' .. dir, { new = true })
  local i = find(ba, 'g')
  vim.api.nvim_buf_set_lines(ba, i - 1, i, false, {})
  changed(ba)
  check('two: no [+]', { vim.bo[ba].modified, vim.bo[bb].modified }, { false, false })
  -- Quitting is refused while edits are not saved.
  vim.api.nvim_exec_autocmds('QuitPre', {})
  check('quit: [+] on all', { vim.bo[ba].modified, vim.bo[bb].modified }, { true, true })
  vim.wait(50, function() return false end)
  check('after quit refused', vim.bo[ba].modified, false)
  vim.api.nvim_win_set_buf(0, ba)
  check(':bd B', pcall(vim.cmd, 'bdelete ' .. bb), true)
  vim.wait(50, function() return false end)
  check('last: [+]', vim.bo[ba].modified, true)
  check(':bd last refused', pcall(vim.cmd, 'bdelete ' .. ba), false)
  -- B read again: not the last one any more.
  vim.cmd('buffer ' .. bb)
  check('B read again', shown(bb), { 'f' })
  check('two again', { vim.bo[ba].modified, vim.bo[bb].modified }, { false, false })
  save()
  check('files', ls(dir), { 'f' })
end)

run('no user command or map; open by the function with a domain', function()
  check('no :GodaFiler', vim.fn.exists(':GodaFiler'), 0)
  check('no Plug map', vim.fn.maparg('<Plug>(goda-filer-open)', 'n'), '')
  local dir = tmp .. '/entry'
  write(dir, { 'a.txt' })
  vim.fn['goda_filer#open']('local:' .. dir)
  check('function', vim.api.nvim_buf_get_name(0), 'goda-filer://local:' .. dir)
  check('function shown', shown(vim.api.nvim_get_current_buf()), { 'a.txt' })
  -- A spec without a domain, or with one nobody registered, opens nothing.
  local before = vim.api.nvim_get_current_buf()
  check('no domain', filer.open(dir), nil)
  check('unknown domain', filer.open('nope:' .. dir), nil)
  check('left as it was', vim.api.nvim_get_current_buf(), before)
  -- The name is the canonical spec.
  vim.fn['goda_filer#open']('local:' .. dir .. '/./')
  check('canonical', vim.api.nvim_buf_get_name(0), 'goda-filer://local:' .. dir)
end)

if #failures > 0 then
  for _, f in ipairs(failures) do
    io.stderr:write('FAIL ' .. f .. '\n')
  end
  os.exit(1)
end
print('ALL OK')
