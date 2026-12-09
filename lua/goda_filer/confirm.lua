-- The window that asks before a plan is applied, and the report of a plan
-- that failed.
local host = require('goda_filer.host')

local M = {}

local ns = host.namespace('goda_filer_confirm')

local function hl()
  local set = host.hl_default_link
  set('GodaFilerOpCreate', 'DiagnosticOk')
  set('GodaFilerOpMove', 'DiagnosticWarn')
  set('GodaFilerOpCopy', 'DiagnosticInfo')
  set('GodaFilerOpTrash', 'DiagnosticWarn')
  set('GodaFilerOpDelete', 'DiagnosticError')
  set('GodaFilerOpWarning', 'DiagnosticWarn')
  set('GodaFilerOpFailed', 'DiagnosticError')
  set('GodaFilerOpNotRun', 'Comment')
end
hl()
host.autocmd('ColorScheme', { callback = hl })

local labels = {
  create = { 'Create', 'GodaFilerOpCreate' },
  move = { 'Move', 'GodaFilerOpMove' },
  copy = { 'Copy', 'GodaFilerOpCopy' },
  edit = { 'Change', 'GodaFilerOpMove' },
  warning = { 'Warning', 'GodaFilerOpWarning' },
  trash = { 'Trash', 'GodaFilerOpTrash' },
  delete = { 'Delete for good', 'GodaFilerOpDelete' }
}

local function dirmark(op, p)
  return p .. (op.dir and '/' or '')
end

-- The label of an op: a change of a backend that saves its buffers
-- itself (backend.Editor) that cannot be undone is coloured as a delete.
local function label_of(op)
  if op.kind == 'edit' and not op.undoable then
    return { labels.edit[1], 'GodaFilerOpDelete' }
  end
  return labels[op.kind] or { op.kind, 'GodaFilerOpMove' }
end

-- What a backend says, on one line (git's errors have several).
local function one_line(s)
  return (s:gsub('%s+$', ''):gsub('%s*\n%s*', ' / '))
end

local function describe(op)
  local text
  if op.kind == 'move' or op.kind == 'copy' then
    text = dirmark(op, op.src) .. ' → ' .. dirmark(op, op.dst)
  elseif op.kind == 'create' then
    text = dirmark(op, op.dst)
  elseif op.kind == 'edit' or op.kind == 'warning' then
    -- What the backend says.
    return one_line(op.note or '')
  else
    text = dirmark(op, op.src)
  end
  if (op.note or '') ~= '' then
    text = text .. '  (' .. one_line(op.note) .. ')'
  end
  return text
end

-- The ops in the order they are done: the delete of an entry whose name
-- another op takes (a line put in its place) comes before that op.
local function in_order(ops)
  local frees = {}
  for _, op in ipairs(ops) do
    if (op.kind == 'delete' or op.kind == 'trash') and op.src then
      frees[op.src] = op
    end
  end
  local out, done = {}, {}
  for _, op in ipairs(ops) do
    local first = op.dst and frees[op.dst]
    if first and not done[first] then
      table.insert(out, first)
      done[first] = true
    end
    if not done[op] then
      table.insert(out, op)
      done[op] = true
    end
  end
  return out
end

local function lines_of(ops, with_status)
  ops = in_order(ops)
  local width = 0
  for _, op in ipairs(ops) do
    width = math.max(width, host.fn.strdisplaywidth(label_of(op)[1]))
  end
  local lines, marks = {}, {}
  for i, op in ipairs(ops) do
    local label = label_of(op)
    local text = label[1] .. string.rep(' ', width - host.fn.strdisplaywidth(label[1]) + 2) .. describe(op)
    local group = label[2]
    if with_status then
      if op.status == 'failed' then
        text = text .. '  ✗ ' .. one_line(op.error or '')
        group = 'GodaFilerOpFailed'
      elseif op.status == 'not_run' then
        text = text .. '  (not run)'
        group = 'GodaFilerOpNotRun'
      else
        text = text .. '  ✓'
      end
    end
    lines[i] = text
    marks[i] = { #label[1], group }
  end
  return lines, marks
end

-- The window of the confirmation (filetype goda_filer_confirm, whose
-- ftplugin maps its keys): the answer goes to M.answer().
local current

-- The keys mapped to plug in buf, for the footer ("y", "n").
local function keys_of(buf, plug)
  local out = {}
  for _, m in ipairs(host.buf_maps(buf, 'n')) do
    if m.rhs == plug then
      table.insert(out, m.lhs)
    end
  end
  return table.concat(out, '/')
end

-- on_close: the window closed (by the answer, or by the user). asked: by
-- a command of the user (host.dialog).
local function float(title, lines, marks, footer, on_close, asked)
  local buf = host.new_buf(true)
  host.set_lines(buf, 1, nil, lines)
  for i, m in ipairs(marks) do
    host.mark_highlight(buf, ns, i, 0, m[1], m[2], 4096)
  end
  host.bo[buf].modifiable = false
  host.bo[buf].bufhidden = 'wipe'
  local width = #title + 4
  for _, l in ipairs(lines) do
    width = math.max(width, host.fn.strdisplaywidth(l) + 2)
  end
  width = math.min(width, host.o.columns - 4)
  local height = math.min(#lines, host.o.lines - 6)
  local win = host.dialog(buf, title, width, height, on_close, asked)
  -- In the window, so that a FileType autocommand's setlocal is in it; the
  -- footer names the keys the ftplugin maps.
  host.bo[buf].filetype = 'goda_filer_confirm'
  local foot = footer and footer(buf)
  if (foot or '') ~= '' and host.win_valid(win) then
    host.dialog_footer(win, foot)
  end
  return buf, win
end

-- Answer the confirmation shown (<Plug>(goda-filer-confirm-yes) and
-- <Plug>(goda-filer-confirm-no)).
-- In the main loop: the key runs in the window that asks (in Vim a popup,
-- where a save could not open the windows it needs, E994).
function M.answer(yes)
  host.schedule(function ()
    if current then
      current(yes)
    end
  end)
end

-- Ask about plan; cb(true) to apply it.
function M.ask(plan, cb)
  -- (a save from Insert mode, by a <Cmd> map: the keys answer)
  host.cmd('stopinsert')
  local lines, marks = lines_of(plan.ops, false)
  local n = #plan.ops
  local finish
  local buf, win = float(n .. (n == 1 and ' change' or ' changes'), lines, marks, function (b)
    local y, no = keys_of(b, '<Plug>(goda-filer-confirm-yes)'), keys_of(b, '<Plug>(goda-filer-confirm-no)')
    return (y ~= '' and y .. ': save  ' or '') .. (no ~= '' and no .. ': cancel' or '')
  end, function () finish(false) end, true
  )
  local done = false
  function finish(yes)
    if done then
      return
    end
    done = true
    if current == finish then
      current = nil
    end
    if host.win_valid(win) then
      host.close_win(win)
    end
    cb(yes)
  end
  current = finish
  host.autocmd('WinLeave', {
    buffer = buf,
    once = true,
    callback = function () host.schedule(function () finish(false) end) end
  })
end

-- Show what a plan that failed did (closed by either answer, or :close).
function M.report(res)
  -- Also in :messages: the window may be closed before it is read.
  for _, op in ipairs(res.ops or {}) do
    if op.status == 'failed' then
      host.notify(
        'goda-filer: the save stopped at a failure: ' .. label_of(op)[1] .. ' ' .. describe(op) .. ': '
          .. one_line(op.error or ''), host.levels.ERROR
      )
    end
  end
  local lines, marks = lines_of(res.ops, true)
  for _, l in ipairs(res.left or {}) do
    table.insert(lines, 'Left behind: ' .. one_line(l))
    table.insert(marks, { 0, 'Normal' })
  end
  local close
  local _, win = float(
    'Stopped at a failure', lines, marks,
    function (b)
      local no = keys_of(b, '<Plug>(goda-filer-confirm-no)')
      return no ~= '' and no .. ': close' or ''
    end,
    function ()
      if current == close then
        current = nil
      end
    end,
    false
  )
  function close()
    current = nil
    if host.win_valid(win) then
      host.close_win(win)
    end
  end
  current = close
end

return M
