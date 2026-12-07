-- e2e tests of the built-in plugin git_status in a headless Neovim, run from
-- git_status_test.go (with the environment of e2e_test.go). Prints ALL OK,
-- or the failures and exits with an error.
local tmp = assert(os.getenv('GODA_FILER_TMP'))
vim.opt.rtp:prepend(assert(os.getenv('GODA_FILER_GODA')))
vim.opt.rtp:prepend(assert(os.getenv('GODA_FILER_ROOT')))
vim.g['goda_filer#binary'] = assert(os.getenv('GODA_FILER_BIN'))
vim.cmd('runtime plugin/goda_filer.vim')
vim.cmd('runtime plugin/goda_filer_git_status.lua')
vim.cmd('filetype plugin on')
vim.o.hidden = true
vim.g.goda_filer_hidden = true
vim.g.goda_filer_git_status = true

local failures = {}
local function check(name, got, want)
  if not vim.deep_equal(got, want) then
    table.insert(failures, name .. ': got ' .. vim.inspect(got) .. ', want ' .. vim.inspect(want))
  end
end

local function sh(cmd)
  local r = vim.system({ 'sh', '-c', cmd }, { cwd = tmp }):wait()
  assert(r.code == 0, cmd .. ': ' .. (r.stderr or ''))
end

-- A work tree with every kind of status, and a repository inside it.
local dir = tmp .. '/repo'
sh(([[
mkdir -p %s && cd %s && git init -q && git config user.email t@t && git config user.name t &&
printf 'ign/\n' > .gitignore && printf a > a.txt && printf b > b.txt &&
mkdir -p sub/deep && printf c > sub/c.txt && printf d > sub/deep/d.txt &&
git add -A && git commit -qm init &&
printf a2 > a.txt && printf b2 > b.txt && git add b.txt && printf b3 > b.txt &&
printf c2 > sub/c.txt && git add sub/c.txt &&
mkdir -p u ign && printf x > u/x && printf i > ign/i && printf n > new.txt && git add new.txt &&
mkdir nested && cd nested && git init -q && printf q > q.txt]]):format(dir, dir))

local ns = vim.api.nvim_create_namespace('goda_filer_git_status')
local buf = vim.api.nvim_get_current_buf()
vim.fn['goda_filer#open']('local:' .. dir, { buf = buf })

-- The signs of each name: the index's and the work tree's ("M ").
local function signs()
  local out = {}
  local stack = {}
  for i, l in ipairs(vim.api.nvim_buf_get_lines(buf, 0, -1, false)) do
    local p = require('goda_filer.view').parse(l)
    while #stack > 0 and stack[#stack].indent >= p.indent do
      table.remove(stack)
    end
    local path = (stack[#stack] and stack[#stack].path .. '/' or '') .. p.name
    if p.dir then
      table.insert(stack, { indent = p.indent, path = path })
    end
    local ms = vim.api.nvim_buf_get_extmarks(buf, ns, { i - 1, 0 }, { i - 1, -1 }, { details = true })
    table.sort(ms, function(a, b) return a[4].priority > b[4].priority end)
    local s = ''
    for _, m in ipairs(ms) do
      s = s .. (m[4].sign_text or ''):sub(1, 1)
    end
    out[path .. (p.dir and '/' or '')] = s
  end
  return out
end

local function wait(want_path, want)
  vim.wait(10000, function()
    return signs()[want_path] == want
  end, 50)
end

local function open(name)
  for i, l in ipairs(vim.api.nvim_buf_get_lines(buf, 0, -1, false)) do
    if vim.trim(l:gsub('/%d+ ', '')) == name .. '/' then
      vim.api.nvim_win_set_cursor(0, { i, 0 })
      require('goda_filer').run('toggle')
      vim.wait(5000, function()
        local next = vim.api.nvim_buf_get_lines(buf, i, i + 1, false)[1] or ''
        return require('goda_filer.view').parse(next).indent > 0
      end, 20)
      return
    end
  end
  error('no directory ' .. name)
end

wait('a.txt', ' M')
for _, d in ipairs({ 'sub', 'u', 'ign', 'nested' }) do
  open(d)
end
open('deep') -- sub/deep
wait('sub/c.txt', 'M ')
wait('nested/q.txt', '??') -- the inner repository answers on its own

check('signs', signs(), {
  ['.git/'] = '',
  ['nested/.git/'] = '',
  ['.gitignore'] = '',
  ['a.txt'] = ' M',
  ['b.txt'] = 'MM',
  ['new.txt'] = 'A ',
  ['sub/'] = 'M ', -- rolled up from sub/c.txt
  ['sub/c.txt'] = 'M ',
  ['sub/deep/'] = '',
  ['sub/deep/d.txt'] = '',
  ['u/'] = '??',
  ['u/x'] = '??',
  ['ign/'] = '!!',
  ['ign/i'] = '!!',
  ['nested/'] = '??', -- the outer repository's status
  ['nested/q.txt'] = '??', -- the inner one's
})

-- git run from elsewhere: seen from the .git directory.
sh(('cd %s && git add a.txt'):format(dir))
wait('a.txt', 'M ')
check('after git add', signs()['a.txt'], 'M ')

-- Off: the signs go at the next refresh.
vim.g.goda_filer_git_status = false
require('goda_filer.git_status').refresh()
vim.wait(1000, function()
  return #vim.api.nvim_buf_get_extmarks(buf, ns, 0, -1, {}) == 0
end, 20)
check('off', #vim.api.nvim_buf_get_extmarks(buf, ns, 0, -1, {}), 0)

if #failures > 0 then
  print(table.concat(failures, '\n'))
  os.exit(1)
end
print('ALL OK')
os.exit(0)
