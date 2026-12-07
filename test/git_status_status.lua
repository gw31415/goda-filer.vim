-- Tests of lua/goda_filer/git_status/status.lua (no editor API), run from
-- git_status_test.go or: nvim -l test/git_status_status.lua (from the top).
package.path = './lua/?.lua;' .. package.path
local status = require('goda_filer.git_status.status')

local failed = 0
local function eq(got, want, what)
  if got ~= want then
    failed = failed + 1
    print(('FAIL %s: got %q, want %q'):format(what, tostring(got), tostring(want)))
  end
end

local function z(...)
  return table.concat({ ... }, '\0') .. '\0'
end

local st = status.parse(z(
  'M  a/staged.txt',
  ' M a/changed.txt',
  'MM a/b/both.txt',
  'A  new.txt',
  'R  c/to.txt', 'c/from.txt',
  ' D gone.txt',
  'UU d/conflict.txt',
  '?? e/untracked.txt',
  '?? f/',
  '!! node_modules/',
  '!! g/x.log',
  'D  h/staged-delete.txt'
))

eq(status.lookup(st, 'a/staged.txt', false), 'M ', 'staged file')
eq(status.lookup(st, 'a/changed.txt', false), ' M', 'changed file')
eq(status.lookup(st, 'a/b/both.txt', false), 'MM', 'both')
eq(status.lookup(st, 'a', true), 'MM', 'dir rolls up')
eq(status.lookup(st, 'a/b', true), 'MM', 'subdir rolls up')
eq(status.lookup(st, 'c/to.txt', false), 'R ', 'renamed')
eq(status.lookup(st, 'c/from.txt', false), nil, 'source of a rename')
eq(status.lookup(st, 'c', true), 'R ', 'dir of a rename')
eq(status.lookup(st, 'd', true), 'UU', 'conflict wins')
eq(status.lookup(st, 'e', true), ' ?', 'untracked inside')
eq(status.lookup(st, 'f', true), '??', 'untracked dir')
eq(status.lookup(st, 'f/deep/x.txt', false), '??', 'inside an untracked dir')
eq(status.lookup(st, 'node_modules', true), '!!', 'ignored dir')
eq(status.lookup(st, 'node_modules/x/y.js', false), '!!', 'inside an ignored dir')
eq(status.lookup(st, 'g', true), nil, 'ignored files do not mark their dir')
eq(status.lookup(st, 'g/x.log', false), '!!', 'ignored file')
eq(status.lookup(st, 'h', true), 'D ', 'staged delete')
eq(status.lookup(st, 'clean.txt', false), nil, 'clean')
eq(status.lookup(st, 'a', false), nil, 'a file named like a dir')

-- Mixed letters roll up to M.
local st2 = status.parse(z('A  x/a', 'D  x/b', ' D x/c', '?? x/d'))
eq(status.lookup(st2, 'x', true), 'MM', 'mixed')
eq(status.lookup(status.parse(''), 'x', true), nil, 'empty')

if failed > 0 then
  print(failed .. ' failed')
  os.exit(1)
end
print('ALL OK')
