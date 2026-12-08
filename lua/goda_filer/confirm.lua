-- The window that asks before a plan is applied, and the report of a plan
-- that failed.
local M = {}

local ns = vim.api.nvim_create_namespace('goda_filer_confirm')

local function hl()
  local set = function(name, link)
    vim.api.nvim_set_hl(0, name, { default = true, link = link })
  end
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
vim.api.nvim_create_autocmd('ColorScheme', { callback = hl })

local labels = {
  create = { 'Create', 'GodaFilerOpCreate' },
  move = { 'Move', 'GodaFilerOpMove' },
  copy = { 'Copy', 'GodaFilerOpCopy' },
  edit = { 'Change', 'GodaFilerOpMove' },
  warning = { 'Warning', 'GodaFilerOpWarning' },
  trash = { 'Trash', 'GodaFilerOpTrash' },
  delete = { 'Delete for good', 'GodaFilerOpDelete' },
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

local function describe(op)
  local text
  if op.kind == 'move' or op.kind == 'copy' then
    text = dirmark(op, op.src) .. ' → ' .. dirmark(op, op.dst)
  elseif op.kind == 'create' then
    text = dirmark(op, op.dst)
  elseif op.kind == 'edit' or op.kind == 'warning' then
    -- What the backend says.
    return op.note or ''
  else
    text = dirmark(op, op.src)
  end
  if (op.note or '') ~= '' then
    text = text .. '  (' .. op.note .. ')'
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
    width = math.max(width, vim.fn.strdisplaywidth(label_of(op)[1]))
  end
  local lines, marks = {}, {}
  for i, op in ipairs(ops) do
    local label = label_of(op)
    local text = label[1] .. string.rep(' ', width - vim.fn.strdisplaywidth(label[1]) + 2) .. describe(op)
    local group = label[2]
    if with_status then
      if op.status == 'failed' then
        text = text .. '  ✗ ' .. (op.error or '')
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
  for _, m in ipairs(vim.api.nvim_buf_get_keymap(buf, 'n')) do
    if m.rhs == plug then
      table.insert(out, vim.fn.keytrans(m.lhs))
    end
  end
  return table.concat(out, '/')
end

local function float(title, lines, marks, footer)
  local buf = vim.api.nvim_create_buf(false, true)
  vim.api.nvim_buf_set_lines(buf, 0, -1, false, lines)
  for i, m in ipairs(marks) do
    vim.api.nvim_buf_set_extmark(buf, ns, i - 1, 0, { end_col = m[1], hl_group = m[2] })
  end
  vim.bo[buf].modifiable = false
  vim.bo[buf].bufhidden = 'wipe'
  local width = #title + 4
  for _, l in ipairs(lines) do
    width = math.max(width, vim.fn.strdisplaywidth(l) + 2)
  end
  width = math.min(width, vim.o.columns - 4)
  local height = math.min(#lines, vim.o.lines - 6)
  local win = vim.api.nvim_open_win(buf, true, {
    relative = 'editor', width = width, height = height,
    row = math.floor((vim.o.lines - height) / 2) - 1, col = math.floor((vim.o.columns - width) / 2),
    -- 'winborder' when it is set; a title needs a border.
    border = (vim.o.winborder or '') == '' and 'rounded' or nil, style = 'minimal',
    title = ' ' .. title .. ' ', title_pos = 'center',
  })
  vim.wo[win].wrap = false
  -- In the window, so that a FileType autocommand's setlocal is in it; the
  -- footer names the keys the ftplugin maps.
  vim.bo[buf].filetype = 'goda_filer_confirm'
  local foot = footer and footer(buf)
  if (foot or '') ~= '' and vim.api.nvim_win_is_valid(win) then
    vim.api.nvim_win_set_config(win, { footer = ' ' .. foot .. ' ', footer_pos = 'center' })
  end
  return buf, win
end

-- Answer the confirmation shown (<Plug>(goda-filer-confirm-yes) and
-- <Plug>(goda-filer-confirm-no)).
function M.answer(yes)
  if current then
    current(yes)
  end
end

-- Ask about plan; cb(true) to apply it.
function M.ask(plan, cb)
  local lines, marks = lines_of(plan.ops, false)
  local n = #plan.ops
  local buf, win = float(n .. (n == 1 and ' change' or ' changes'), lines, marks, function(b)
    local y, no = keys_of(b, '<Plug>(goda-filer-confirm-yes)'), keys_of(b, '<Plug>(goda-filer-confirm-no)')
    return (y ~= '' and y .. ': save  ' or '') .. (no ~= '' and no .. ': cancel' or '')
  end)
  local done = false
  local function finish(yes)
    if done then
      return
    end
    done = true
    if current == finish then
      current = nil
    end
    if vim.api.nvim_win_is_valid(win) then
      vim.api.nvim_win_close(win, true)
    end
    cb(yes)
  end
  current = finish
  vim.api.nvim_create_autocmd('WinLeave', {
    buffer = buf, once = true,
    callback = function() vim.schedule(function() finish(false) end) end,
  })
end

-- Show what a plan that failed did (closed by either answer, or :close).
function M.report(res)
  local lines, marks = lines_of(res.ops, true)
  for _, l in ipairs(res.left or {}) do
    table.insert(lines, 'Left behind: ' .. l)
    table.insert(marks, { 0, 'Normal' })
  end
  local _, win = float('Stopped at a failure', lines, marks, function(b)
    local no = keys_of(b, '<Plug>(goda-filer-confirm-no)')
    return no ~= '' and no .. ': close' or ''
  end)
  current = function()
    current = nil
    if vim.api.nvim_win_is_valid(win) then
      vim.api.nvim_win_close(win, true)
    end
  end
end

return M
