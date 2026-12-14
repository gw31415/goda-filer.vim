-- From the repository root: nvim --headless -u NONE -i NONE -l test/duplicate_badges.lua
vim.opt.rtp = { '.', vim.env.VIMRUNTIME }
local api = vim.api
local view = require('goda_filer.view')
local buf = api.nvim_get_current_buf()
local st = { meta = { [41] = { badge = 'A' }, [42] = { badge = 'B' }, [43] = {} } }
local function check_rows(lines, first, second)
  api.nvim_buf_set_lines(buf, 0, -1, false, lines)
  view.decorate(buf, st)
  local badges = {}
  for _, m in ipairs(api.nvim_buf_get_extmarks(buf, -1, 0, -1, { details = true })) do
    for _, chunk in ipairs(m[4].virt_text or {}) do
      if chunk[2] == 'GodaFilerBadge' then
        badges[m[2] + 1] = chunk[1]
      end
    end
  end
  assert(vim.deep_equal(badges, { first, second }), vim.inspect(badges))
  assert(vim.deep_equal(lines, api.nvim_buf_get_lines(buf, 0, -1, false)))
end
check_rows({ '/41 a.txt', '/42 a.txt', '/43 literal@3' }, '[A]', '[B]')
check_rows({ '/42 a.txt', '/41 a.txt', '/43 literal@3' }, '[B]', '[A]')
check_rows({ '/42 a.txt', '  /41 edited@4', '/43 literal@3' }, '[B]', '[A]')
print('PASS row identity and edited text')

-- Stub only the transport. Exercise open_file and the real window options.
local host = require('goda_filer.host')
vim.g.goda_filer_lsp = false
local failed, target, attempted, listing, pending, node, complete, selection, read, missing
local candidate_local, candidate_pending
local data = { ['1'] = 'original A', ['2'] = 'original B' }
local function wipes()
  return #api.nvim_get_autocmds({ event = 'BufWipeout' })
end
local function dialog()
  local scratch = api.nvim_create_buf(false, true)
  local win = host.dialog(scratch, 'test', 20, 3, function () end, true)
  api.nvim_win_close(win, true)
  api.nvim_buf_delete(scratch, { force = true })
end
local before = wipes()
dialog()
assert(wipes() == before)
host.fn = setmetatable({
  ['goda#is_running'] = function () return 1 end,
  ['goda_filer#internal#goda#request'] = function (method, args)
    if method == 'entry' then
      return { id = args[1], domain = 'twins', key = '/', entry_id = selection, spec = 'twins:/literal@1', local_path = candidate_local, identity_pending = candidate_pending }
    end
    if method == 'resolve' then
      local spec = args[1] == 'twins:/alias' and 'twins:/literal@1' or args[1]
      return { spec = spec, exists = true, dir = spec == 'twins:/' }
    end
    if method == 'list' then
      if pending then
        pending = args[1]
        return { done = false }
      end
      return { done = true, result = { root = { spec = 'twins:/', read_only = false }, lines = listing, complete = complete } }
    end
    if method == 'close' then return true end
    if method == 'write' then
      attempted = args
      if args[3] ~= '' and args[3] ~= target then error('entry changed') end
      data[target] = vim.base64.decode(args[2])
      return { id = target, key = 'twins:/' }
    end
    assert(method == 'read', method)
    read = args
    if failed then error('fake read failed') end
    if args[1] == 'twins:/different' or args[1] == 'twins:/native-bridge' then
      return { path = 'different', id = '2', key = 'twins:/', data = vim.base64.encode(data['2']), read_only = false }
    end
    return { path = 'literal@3%f', display_name = 'literal@3%f', badge = 'A',
      id = not missing and not node and '1' or nil, node_id = node, key = 'twins:/', data = vim.base64.encode(data['1']), read_only = false }
  end
}, { __index = host.fn })
local filer = require('goda_filer')
vim.cmd('enew')
local file = api.nvim_get_current_buf()
local canonical = 'goda-filer://twins:/opaque-ref'
api.nvim_buf_set_name(file, canonical)
vim.wo[0][0].statusline = 'personal %f'
assert(filer.open_file('twins:/opaque-ref', { buf = file }) == file)
local function label(badge)
  assert(vim.go.winbar == '')
  local bar = vim.wo[0][0].winbar
  assert(api.nvim_eval_statusline(bar, { use_winbar = true }).str == 'literal@3%f [' .. (badge or 'A') .. ']', bar)
  assert(api.nvim_buf_get_name(file) == canonical)
  assert(vim.wo[0][0].statusline == 'personal %f')
end
label()
print('PASS opened label and canonical name')
local original = api.nvim_get_current_win()
vim.cmd('enew')
assert(vim.wo[0][0].winbar == '', vim.wo[0][0].winbar)
vim.cmd('buffer ' .. file)
label()
vim.cmd('split')
label()
vim.cmd('buffer ' .. buf)
assert(vim.wo[0][0].winbar == '', vim.wo[0][0].winbar)
assert(vim.wo[original][0].winbar ~= '')
vim.cmd('buffer ' .. file)
label()
vim.wo[0][0].winbar = 'user %f'
vim.cmd('buffer ' .. buf)
assert(vim.wo[0][0].winbar == '') -- Neovim restores this buffer's local option
vim.cmd('buffer ' .. file)
assert(vim.wo[0][0].winbar == 'user %f')
api.nvim_set_current_win(original)
label()
vim.cmd('buffer ' .. buf)
assert(vim.wo[0][0].winbar == '')
vim.go.winbar = 'global %f'
vim.cmd('buffer ' .. file)
assert(vim.go.winbar == 'global %f' and vim.wo[0][0].winbar == '')
print('PASS split, switch, restore and user formats')
vim.go.winbar = ''
vim.cmd('buffer ' .. buf)
vim.cmd('buffer ' .. file)
label()
vim.cmd('new')
assert(vim.wo[0][0].winbar == '', vim.wo[0][0].winbar)
vim.cmd('close')
label()
vim.go.winbar = 'new global'
assert(vim.wo[0][0].winbar == '' and vim.go.winbar == 'new global')
print('PASS global format set during display')

vim.go.winbar = ''
vim.cmd('buffer ' .. buf)
vim.cmd('buffer ' .. file)
label()
local notified
local notify = host.notify
host.notify = function (msg) notified = msg end
failed = true
vim.cmd('edit!')
host.notify = notify
assert(notified and notified:find('fake read failed', 1, true), notified)
target = '2'
api.nvim_buf_set_lines(file, 0, -1, false, { 'unsaved A' })
pcall(vim.cmd, 'silent write')
assert(attempted and attempted[1] == 'twins:/opaque-ref' and attempted[3] == '1' and attempted[4] == 'literal@3%f')
assert(data['2'] == 'original B' and vim.bo[file].modified)
label()
failed = false
print('PASS failed reread retains A write guard and protects B')

local function row(id, entry, badge, key)
  return { id = id, entry_id = entry, key = key or 'twins:/', badge = badge,
    text = '/' .. id .. ' literal@3%f', name = 'literal@3%f', type = 'file', depth = 0 }
end
local function listed(lines)
  listing = lines
  local dir = api.nvim_create_buf(true, false)
  local opened, err = filer.open('twins:/', { buf = dir })
  assert(opened == dir, err)
  api.nvim_buf_delete(dir, { force = true })
  assert(vim.bo[file].modified and api.nvim_buf_get_lines(file, 0, -1, false)[1] == 'unsaved A')
  assert(api.nvim_buf_get_name(file) == canonical)
end
listed({ row(77, '1', 'B'), row(41, '2', 'A') })
label('B')
listed({ row(77, '1', nil, 'other:/'), row(41, '2') })
label('B')
pending = true
local partial = api.nvim_create_buf(true, false)
assert(filer.open('twins:/', { buf = partial }) == partial)
filer._listed_part(pending, { root = { spec = 'twins:/', read_only = false }, lines = { row(77, '1') } })
assert(vim.wait(1000, function () return api.nvim_buf_get_lines(partial, 0, 1, false)[1] == '/77 literal@3%f' end))
label('B')
api.nvim_buf_delete(partial, { force = true })
pending = nil
listed({ row(88, '1') })
assert(vim.wo[0][0].winbar == '')
listed({ row(99, '1', 'A'), row(100, '2', 'B') })
label()
complete = { { key = 'twins:/', path = 'elsewhere' } }
listed({ row(100, '2') })
label()
complete[1].path = ''
listed({ row(100, '2') })
assert(vim.wo[0][0].winbar == '' and filer._file_ids[file].id == '1')
listed({ row(99, '1', 'A'), row(100, '2', 'B') })
label()
complete = nil
print('PASS missing entry only cleared by its own complete parent')
print('PASS existing modified file follows duplicate membership by backend identity')

vim.cmd('only!')
node = 62
vim.cmd('edit!')
assert(filer._file_ids[file] == nil)
api.nvim_buf_set_lines(file, 0, -1, false, { 'unsaved A' })
vim.cmd('new')
local another = api.nvim_get_current_buf()
assert(filer.open_file('twins:/opaque-ref', { buf = another }) == another)
listed({ row(62, nil, 'B'), row(61, nil, 'A') })
assert(vim.wo[0][0].winbar:find('[B]', 1, true))
api.nvim_buf_delete(another, { force = true })
api.nvim_set_current_win(original)
label('B')
filer._rehost()
assert(vim.wo[0][0].winbar == '')
listed({ row(62, nil, 'B'), row(61, nil, 'A') })
assert(vim.wo[0][0].winbar == '')
node = nil
print('PASS rehost drops session-only badges')
print('PASS successful reread resets write identity and both buffers follow the session node')
vim.cmd('bwipeout! ' .. file)
local function check_cleanup()
  assert(wipes() == before + 1, wipes())
  assert(#api.nvim_get_autocmds({ group = 'goda_filer_badges', event = 'BufWipeout' }) == 1)
end
check_cleanup()
for i = 1, 3 do
  dialog()
  vim.cmd('enew')
  file = api.nvim_get_current_buf()
  api.nvim_buf_set_name(file, canonical)
  vim.wo[0][0].statusline = 'personal %f'
  assert(filer.open_file('twins:/opaque-ref', { buf = file }) == file)
  label()
  vim.cmd('split')
  label()
  vim.wo[0][0].winbar = 'custom %f'
  vim.cmd('buffer ' .. buf)
  vim.cmd('buffer ' .. file)
  assert(vim.wo[0][0].winbar == 'custom %f')
  vim.cmd('close')
  label()
  vim.cmd('bwipeout! ' .. file)
  assert(not filer._files[file] and not filer._file_ids[file])
  check_cleanup()
end
print('PASS repeated dialog, attach, split, switch and wipe cleanup')

local function bar()
  return vim.wo[0][0].winbar
end
vim.cmd('enew')
local hidden = api.nvim_get_current_buf()
api.nvim_buf_set_name(hidden, 'hidden')
vim.go.winbar = 'global'
host.file_badge(hidden, 'same', 'A')
assert(bar() == '')
vim.go.winbar = ''
local owned = bar()
assert(owned:find('[A]', 1, true))
vim.cmd('buffer ' .. buf)
host.file_badge(hidden, 'same', 'B')
vim.cmd('split')
vim.cmd('buffer ' .. hidden)
assert(bar():find('[B]', 1, true), bar())
host.file_badge(hidden)
assert(bar() == '', bar())
vim.cmd('close')
vim.cmd('buffer ' .. hidden)
assert(bar() == '', bar())
print('PASS global cleared, hidden A to B in split and singleton')

host.file_badge(hidden, 'same', 'A')
vim.cmd('split')
vim.wo[0][0].winbar = owned
host.file_badge(hidden, 'same', 'B')
assert(bar() == owned)
host.file_badge(hidden)
assert(bar() == owned)
vim.cmd('close')
host.file_badge(hidden, 'same', 'A')
vim.cmd('setlocal winbar=')
host.file_badge(hidden, 'same', 'B')
vim.cmd('buffer ' .. buf)
vim.cmd('buffer ' .. hidden)
assert(bar() == '')
host.file_badge(hidden)
assert(bar() == '')
print('PASS explicit empty and identical user local options')

vim.cmd('runtime plugin/goda_filer.vim')
listing = { row(31, '1', 'A'), row(32, '2', 'B') }
local dir = api.nvim_create_buf(true, false)
api.nvim_set_current_buf(dir)
assert(filer.open('twins:/', { buf = dir }) == dir)
selection = '1'
host.notify = function (msg) notified = msg end
candidate_local = vim.env.TMPDIR .. '/no-read-selected-local-path'
filer.run('open')
assert(api.nvim_get_current_buf() == dir and notified:find('selected entry through a local path'))
candidate_local, notified = nil, nil
print('PASS a backend ID cannot fall through to a native local edit')
candidate_pending, read, notified = true, nil, nil
filer.run('open')
assert(api.nvim_get_current_buf() == dir and not read and notified:find('identify the moved entry'))
candidate_pending = nil
print('PASS moved row with unresolved identity cannot open via the ordinary path')
local set_name = host.set_buf_name
host.set_buf_name = function (b, name)
  set_name(b, name)
  if name:find('literal@1', 1, true) then
    assert(filer._read(b) and read[3] == '1')
  end
end
filer.run('open')
host.set_buf_name = set_name
print('PASS a newly named row buffer reads only with the selected identity')
local selected = api.nvim_get_current_buf()
assert(selected ~= dir, notified)
local spelling = 'goda-filer:///twins:/literal@1'
assert(api.nvim_buf_get_name(selected) == spelling)
assert(vim.deep_equal(read, { 'twins:/literal@1', 'twins:/', '1' }), vim.inspect(read))
vim.cmd('buffer ' .. dir)
selection, read, notified = '2', nil, nil
filer.run('open')
assert(api.nvim_get_current_buf() == dir and not read and notified:find('cannot verify'))
selection = '1'
filer.run('open')
assert(api.nvim_get_current_buf() == selected and not read)
print('PASS selected row checks backend identity before reuse')

missing = true
data['1'] = 'unverified bytes'
vim.cmd('edit!')
assert(api.nvim_get_current_line() == 'original A' and filer._file_ids[selected].id == '1')
assert(read[3] == '1' and notified:find('cannot verify'))
attempted = nil
local echo, write_message = host.echo
host.echo = function (msg) write_message = msg end
pcall(vim.cmd, 'silent write!')
host.echo = echo
assert(not attempted and write_message and write_message:find('until it has been reread'))
assert(data['1'] == 'unverified bytes' and data['2'] == 'original B')
missing, data['1'] = false, 'original A'
vim.cmd('edit!')
api.nvim_buf_set_lines(selected, 0, -1, false, { 'modified' })
local previous = bar()
assert(previous:find('[A]', 1, true))
pcall(vim.cmd, 'silent saveas goda-filer:///twins:/exists')
assert(api.nvim_buf_get_name(selected) == spelling and bar() == previous, bar())
assert(vim.bo.modified and api.nvim_get_current_line() == 'modified')
attempted = nil
pcall(vim.cmd, 'silent write!')
assert(attempted[1] == 'twins:/literal@1' and attempted[3] == '1' and attempted[6] == 'twins:/')
assert(vim.bo.modified and data['1'] == 'original A' and data['2'] == 'original B')
print('PASS missing metadata and refused saveas preserve badge, bytes and write guard')
target = '3'
vim.cmd('silent saveas! goda-filer:///twins:/new')
assert(attempted[1] == 'twins:/new' and attempted[3] == '' and not attempted[6])
assert(data['3']:match('modified') and data['1'] == 'original A' and bar() == '')
host.notify = notify
print('PASS explicit saveas destination gets no old ID')

vim.cmd('buffer ' .. dir)
local manual = assert(filer.open_file('twins:/different'))
assert(not filer._file_ids[manual].selected)
vim.cmd('file ' .. spelling)
api.nvim_buf_set_lines(manual, 0, -1, false, { 'manually edited' })
vim.cmd('buffer ' .. dir)
selection, read, notified = '1', nil, nil
host.notify = function (msg) notified = msg end
filer.run('open')
assert(api.nvim_get_current_buf() == dir and not read and notified:find('cannot verify'))
vim.bo[manual].modified = false
filer.run('open')
assert(api.nvim_get_current_buf() == manual and filer._file_ids[manual].selected and read[3] == '1')
assert(api.nvim_get_current_line() == 'original A')
print('PASS manual buffer requires a fresh pinned read without losing edits')

vim.cmd('buffer ' .. dir)
vim.cmd('bunload ' .. manual)
assert(not api.nvim_buf_is_loaded(manual))
read = nil
filer.run('open')
assert(api.nvim_get_current_buf() == manual and read[3] == '1' and api.nvim_get_current_line() == 'original A')
print('PASS unloaded selected buffer reopens through the pinned read')

api.nvim_create_autocmd('BufReadPost', {
  buffer = manual, once = true, callback = function () error('mock failing read callback') end
})
data['1'], notified = 'temporary read data', nil
pcall(vim.cmd, 'edit!')
assert(api.nvim_get_current_line() == 'original A' and filer._file_ids[manual].id == '1')
assert(notified and notified:find('mock failing read callback'))
attempted, write_message = nil, nil
host.echo = function (msg) write_message = msg end
pcall(vim.cmd, 'silent write!')
host.echo = echo
assert(not attempted and write_message:find('until it has been reread'))
data['1'] = 'original A'
vim.cmd('edit!')
print('PASS read installation exception restores bytes and blocks write')

vim.cmd('file goda-filer:///twins:/different')
assert(not filer._file_ids[manual])
vim.cmd('file ' .. spelling)
assert(filer._files[manual] == 'twins:/literal@1' and filer._file_ids[manual].id == '1')
assert(filer._file_ids[manual].selected and bar():find('[A]', 1, true))
attempted = nil
pcall(vim.cmd, 'silent write!')
assert(attempted and attempted[3] == '1' and attempted[6] == 'twins:/')
print('PASS returning to the selected name retains the guarded write destination')

vim.cmd('file goda-filer:///twins:/different')
vim.cmd('edit!')
assert(api.nvim_get_current_line() == 'original B')
vim.cmd('file ' .. spelling)
assert(api.nvim_buf_get_name(manual):find('different', 1, true) and api.nvim_get_current_line() == 'original B')
attempted, write_message = nil, nil
host.echo = function (msg) write_message = msg end
pcall(vim.cmd, 'silent write! ' .. spelling)
host.echo = echo
assert(not attempted and write_message:find('selected file'))
vim.cmd('buffer ' .. dir)
filer.run('open')
manual = api.nvim_get_current_buf()
assert(manual ~= dir and api.nvim_get_current_line() == 'original A' and read[3] == '1', notified)
print('PASS returning after a different read preserves that file and requires a verified selection')

filer._rename_files({ { kind = 'move', status = 'done', src = 'twins:/literal@1',
  dst = 'other:/moved', src_key = 'twins:/', dst_key = 'other:/', src_id = '1', dst_id = '' } })
assert(filer._files[manual] == 'other:/moved' and not filer._file_ids[manual])
attempted, read, notified, write_message = nil, nil, nil, nil
host.echo = function (msg) write_message = msg end
pcall(vim.cmd, 'silent write!')
host.echo = echo
assert(not attempted and write_message:find('until it has been reread'))
pcall(vim.cmd, 'edit!')
assert(not read and notified:find('destination by its filer line'))
assert(api.nvim_get_current_line() == 'original A')
host.notify = notify
print('PASS moved selected buffer with unknown destination identity is write-blocked')

vim.cmd('buffer ' .. dir)
local unloaded_manual = assert(filer.open_file('twins:/literal@1'))
assert(not filer._file_ids[unloaded_manual].selected)
vim.cmd('buffer ' .. dir)
vim.cmd('bunload ' .. unloaded_manual)
assert(not api.nvim_buf_is_loaded(unloaded_manual))
missing, attempted = true, nil
filer.run('open')
assert(api.nvim_get_current_buf() == dir and filer._file_ids[unloaded_manual].selected)
vim.cmd('buffer ' .. unloaded_manual)
host.echo = function (msg) write_message = msg end
pcall(vim.cmd, 'silent write!')
host.echo = echo
assert(not attempted and write_message:find('until it has been reread'))
missing = false
vim.cmd('buffer ' .. dir)
read = nil
filer.run('open')
assert(api.nvim_get_current_buf() == unloaded_manual and read[3] == '1')
assert(filer._file_ids[unloaded_manual].selected and api.nvim_get_current_line() == 'original A')
print('PASS unloaded manually opened file is verified before row selection')

attempted, target = nil, '2'
pcall(vim.cmd, 'silent 1write! goda-filer:///twins:/alias')
assert(attempted and attempted[1] == 'twins:/literal@1' and attempted[3] == '1' and attempted[6] == 'twins:/')
assert(data['2'] == 'original B')
attempted, missing = nil, true
pcall(vim.cmd, 'silent write >> goda-filer:///twins:/alias')
assert(not attempted and read[3] == '1')
print('PASS alternate spelling preserves selected write and append guard')

missing, attempted, write_message = false, nil, nil
api.nvim_create_autocmd('BufReadPost', {
  buffer = unloaded_manual, once = true, nested = true,
  callback = function () vim.cmd('file goda-filer:///twins:/callback-read') end,
})
pcall(vim.cmd, 'edit!')
assert(api.nvim_buf_get_name(unloaded_manual) == spelling and api.nvim_get_current_line() == 'original A')
host.echo = function (msg) write_message = msg end
pcall(vim.cmd, 'silent write!')
host.echo = echo
assert(not attempted and write_message and write_message:find('until it has been reread'), write_message)
vim.cmd('edit!')
print('PASS read callback cannot relabel selected bytes or discard the write guard')

missing, attempted, write_message, target = false, nil, nil, '1'
api.nvim_create_autocmd('BufWritePost', {
  buffer = unloaded_manual, once = true, nested = true,
  callback = function () vim.cmd('file goda-filer:///twins:/callback-postwrite') end,
})
vim.cmd('silent write!')
assert(api.nvim_buf_get_name(unloaded_manual):find('callback%-postwrite'))
vim.cmd('file ' .. spelling)
assert(filer._file_ids[unloaded_manual].selected and filer._file_ids[unloaded_manual].id == '1')
target, attempted = '2', nil
pcall(vim.cmd, 'silent write!')
assert(attempted and attempted[3] == '1' and attempted[6] == 'twins:/' and data['2'] == 'original B')
print('PASS a post-write rename cannot erase the guarded return destination')

-- A temporary local name never authorizes a path-only write to the old
-- backend destination. There is no local write in this fixture.
vim.cmd('file ' .. vim.fn.fnameescape(vim.env.TMPDIR .. '/temporary-selected-name'))
vim.cmd('file ' .. spelling)
attempted, write_message = nil, nil
host.echo = function (msg) write_message = msg end
pcall(vim.cmd, 'silent write!')
host.echo = echo
assert(not attempted and write_message and write_message:find('selected destination'), write_message)
vim.cmd('edit!')
assert(filer._file_ids[unloaded_manual].selected and read[3] == '1')
print('PASS a local-name round trip requires a verified backend reread')

vim.cmd('file goda-filer:///twins:/native-detour')
vim.cmd('file ' .. vim.fn.fnameescape(vim.env.TMPDIR .. '/temporary-selected-name'))
vim.cmd('file goda-filer:///twins:/native-bridge')
vim.cmd('edit!')
assert(api.nvim_get_current_line() == 'original B' and not filer._file_ids[unloaded_manual].selected)
vim.cmd('file ' .. spelling)
attempted, write_message = nil, nil
host.echo = function (msg) write_message = msg end
pcall(vim.cmd, 'silent write!')
host.echo = echo
assert(not attempted and write_message and write_message:find('selected destination'), write_message)
vim.cmd('edit!')
assert(filer._file_ids[unloaded_manual].selected and read[3] == '1' and api.nvim_get_current_line() == 'original A')
print('PASS an intervening ordinary backend attachment cannot remove the original guard')

local disk_open = io.open
for _, failure in ipairs({ 'write', 'close' }) do
  local label = 'mock temp ' .. failure .. ' failed'
  io.open = function (path, mode)
    if mode == 'wb' then
      return {
        write = function () if failure == 'write' then return nil, label end return true end,
        close = function () if failure == 'close' then return nil, label end return true end,
      }
    end
    return disk_open(path, mode)
  end
  notified = nil
  host.notify = function (msg) notified = msg end
  pcall(vim.cmd, 'edit!')
  io.open, host.notify = disk_open, notify
  assert(notified and notified:find(label, 1, true) and api.nvim_get_current_line() == 'original A')
  attempted, write_message = nil, nil
  host.echo = function (msg) write_message = msg end
  pcall(vim.cmd, 'silent write!')
  host.echo = echo
  assert(not attempted and write_message:find('until it has been reread'))
  vim.cmd('edit!')
end
print('PASS temporary write and close errors preserve verified bytes and block writes')

missing, attempted, write_message = false, nil, nil
api.nvim_create_autocmd('BufWritePre', {
  buffer = unloaded_manual, once = true, nested = true,
  callback = function () vim.cmd('file goda-filer:///twins:/callback-rename') end,
})
host.echo = function (msg) write_message = msg end
pcall(vim.cmd, 'silent write!')
host.echo = echo
assert(not attempted and write_message and write_message:find('selected file changed'), write_message)
print('PASS write callback cannot redirect a selected entry save')


vim.cmd('buffer ' .. dir)
local descendant = assert(filer.open_file('twins:/old/leaf'))
assert(bar():find('[A]', 1, true))
filer._rename_files({ { kind = 'move', status = 'done', src = 'twins:/old',
  dst = 'twins:/new', src_key = 'twins:/', dst_key = 'twins:/', dir = true } })
assert(filer._files[descendant] == 'twins:/new/leaf' and bar():find('[A]', 1, true))
print('PASS an opened duplicate keeps its badge below a moved collapsed directory')
