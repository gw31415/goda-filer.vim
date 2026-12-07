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
  set('GodaFilerOpFailed', 'DiagnosticError')
  set('GodaFilerOpNotRun', 'Comment')
end
hl()
vim.api.nvim_create_autocmd('ColorScheme', { callback = hl })

local labels = {
  create = { 'Create', 'GodaFilerOpCreate' },
  move = { 'Move', 'GodaFilerOpMove' },
  copy = { 'Copy', 'GodaFilerOpCopy' },
  relabel = { 'Change', 'GodaFilerOpMove' },
  arrange = { 'Rewrite', 'GodaFilerOpMove' },
  remove = { 'Remove', 'GodaFilerOpDelete' },
  trash = { 'Trash', 'GodaFilerOpTrash' },
  delete = { 'Delete for good', 'GodaFilerOpDelete' },
}

local function dirmark(op, p)
  return p .. (op.dir and '/' or '')
end

-- The label of an op: a delete that the backend says is not a plain one
-- (it gives a note) is a "Remove".
local function label_of(op)
  if op.kind == 'delete' and (op.note or '') ~= '' then
    return labels.remove
  end
  return labels[op.kind]
end

local function describe(op)
  local text
  if op.kind == 'move' or op.kind == 'copy' then
    text = dirmark(op, op.src) .. ' → ' .. dirmark(op, op.dst)
  elseif op.kind == 'create' then
    text = dirmark(op, op.dst)
  elseif op.kind == 'relabel' then
    text = dirmark(op, op.src) .. '  ' .. (op.from or '') .. ' → ' .. (op.to or '')
  elseif op.kind == 'arrange' then
    -- A step of a new arrangement (backend.Arranger): the backend says it.
    return op.note or ''
  else
    text = dirmark(op, op.src)
  end
  if (op.note or '') ~= '' then
    text = text .. '  (' .. op.note .. ')'
  end
  return text
end

local function lines_of(ops, with_status)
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
    border = 'rounded', style = 'minimal',
    title = ' ' .. title .. ' ', title_pos = 'center',
    footer = footer and (' ' .. footer .. ' ') or nil, footer_pos = footer and 'center' or nil,
  })
  vim.wo[win].wrap = false
  return buf, win
end

-- Ask about plan; cb(true) to apply it.
function M.ask(plan, cb)
  local lines, marks = lines_of(plan.ops, false)
  local n = #plan.ops
  local buf, win = float(n .. (n == 1 and ' change' or ' changes'), lines, marks, 'y: apply  n: cancel')
  local done = false
  local function finish(yes)
    if done then
      return
    end
    done = true
    if vim.api.nvim_win_is_valid(win) then
      vim.api.nvim_win_close(win, true)
    end
    cb(yes)
  end
  for _, k in ipairs({ 'y', 'Y', '<CR>' }) do
    vim.keymap.set('n', k, function() finish(true) end, { buffer = buf, nowait = true })
  end
  for _, k in ipairs({ 'n', 'N', 'q', '<Esc>' }) do
    vim.keymap.set('n', k, function() finish(false) end, { buffer = buf, nowait = true })
  end
  vim.api.nvim_create_autocmd('WinLeave', {
    buffer = buf, once = true,
    callback = function() vim.schedule(function() finish(false) end) end,
  })
end

-- Show what a plan that failed did.
function M.report(res)
  local lines, marks = lines_of(res.ops, true)
  for _, l in ipairs(res.left or {}) do
    table.insert(lines, 'Left behind: ' .. l)
    table.insert(marks, { 0, 'Normal' })
  end
  local buf = float('Stopped at a failure', lines, marks, 'q: close')
  for _, k in ipairs({ 'q', '<Esc>', '<CR>' }) do
    vim.keymap.set('n', k, '<Cmd>close<CR>', { buffer = buf, nowait = true })
  end
end

return M
