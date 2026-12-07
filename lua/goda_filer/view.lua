-- The lines of a filer buffer: setting them, and their decorations (icons,
-- marks, link targets) as extmarks. The IDs are hidden by the syntax
-- (syntax/goda_filer.vim).
local M = {}

local ns = vim.api.nvim_create_namespace('goda_filer')

local function hl()
  local set = function(name, link)
    vim.api.nvim_set_hl(0, name, { default = true, link = link })
  end
  set('GodaFilerDirectory', 'Directory')
  set('GodaFilerIcon', 'Special')
  set('GodaFilerDirIcon', 'Directory')
  set('GodaFilerLink', 'Constant')
  set('GodaFilerLinkTarget', 'Comment')
  set('GodaFilerExecutable', 'Function')
  set('GodaFilerNew', 'DiffAdd')
  set('GodaFilerGitModified', 'DiagnosticWarn')
  set('GodaFilerGitAdded', 'DiagnosticOk')
  set('GodaFilerGitStaged', 'DiagnosticOk')
  set('GodaFilerGitDeleted', 'DiagnosticError')
  set('GodaFilerGitConflict', 'DiagnosticError')
  set('GodaFilerGitUntracked', 'DiagnosticHint')
  set('GodaFilerGitIgnored', 'Comment')
end
hl()
vim.api.nvim_create_autocmd('ColorScheme', { callback = hl })

-- parse(line) -> {indent, id (or nil), name, dir, col (byte column of the
-- name)}
function M.parse(line)
  line = line or ''
  local ws = line:match('^[ \t]*')
  local indent = 0
  for c in ws:gmatch('.') do
    indent = indent + (c == '\t' and 2 or 1)
  end
  local rest = line:sub(#ws + 1)
  local col = #ws
  local id
  local idtext = rest:match('^/(%d+) ')
  if idtext then
    id = tonumber(idtext)
    rest = rest:sub(#idtext + 3)
    col = col + #idtext + 2
  end
  local dir = rest:match('/%s*$') ~= nil
  local name = rest:gsub('/*%s*$', '')
  return { indent = indent, id = id, name = name, dir = dir, col = col }
end

-- The icon of an entry. An icon plugin gives it with g:goda_filer_icon: a
-- Lua function, or the name of a Vim function (a g: variable cannot hold a
-- Funcref in Vim script), called with a dict:
--
--   name  the name of the entry
--   dir   v:true for a directory (or a link to one)
--   open  v:true for a directory shown open
--
-- that returns the icon text, or [text, highlight group]; '' or v:null for
-- the default (a triangle for a directory, a space for a file). Read at
-- each drawing, so it can be set or changed at any time.
local function icon(name, dir, open)
  local f = vim.g.goda_filer_icon
  if type(f) == 'string' and f ~= '' then
    f = vim.fn[f]
  end
  if type(f) == 'function' then
    local ok, r = pcall(f, { name = name, dir = dir and true or false, open = open and true or false })
    if ok and type(r) == 'table' and type(r[1]) == 'string' and r[1] ~= '' then
      return r[1], type(r[2]) == 'string' and r[2] or 'GodaFilerIcon'
    elseif ok and type(r) == 'string' and r ~= '' then
      return r, 'GodaFilerIcon'
    end
  end
  if dir then
    return open and '▾' or '▸', 'GodaFilerDirIcon'
  end
  return ' ', 'GodaFilerIcon'
end

-- Decorate every line of buf from its text, and st.meta (id -> line of the
-- Go side) for what the text does not say.
function M.decorate(buf, st)
  if not vim.api.nvim_buf_is_valid(buf) then
    return
  end
  vim.api.nvim_buf_clear_namespace(buf, ns, 0, -1)
  local lines = vim.api.nvim_buf_get_lines(buf, 0, -1, false)
  for i, line in ipairs(lines) do
    if vim.trim(line) ~= '' then
      local p = M.parse(line)
      local meta = p.id and st.meta[p.id]
      local dir = p.dir or (meta and (meta.type == 'dir' or meta.linkdir))
      local next = lines[i + 1]
      local open = dir and next and vim.trim(next) ~= '' and M.parse(next).indent > p.indent
      local ic, ichl = icon(p.name, dir, open)
      local opts = {
        virt_text = { { ic .. ' ', ichl } },
        virt_text_pos = 'inline',
        priority = 100,
      }
      pcall(vim.api.nvim_buf_set_extmark, buf, ns, i - 1, p.col, opts)
      local group
      if not p.id then
        group = 'GodaFilerNew'
      elseif meta and meta.type == 'link' then
        group = 'GodaFilerLink'
      elseif meta and meta.exec then
        group = 'GodaFilerExecutable'
      end
      if group then
        pcall(vim.api.nvim_buf_set_extmark, buf, ns, i - 1, p.col, {
          end_col = #line, hl_group = group, priority = 90,
        })
      end
      local eol = {}
      if meta and meta.mark and meta.mark.text and meta.mark.text ~= '' then
        table.insert(eol, { meta.mark.text, meta.mark.group })
      end
      if meta and meta.target and meta.target ~= '' then
        table.insert(eol, { (#eol > 0 and ' ' or '') .. '→ ' .. meta.target, 'GodaFilerLinkTarget' })
      end
      if #eol > 0 then
        pcall(vim.api.nvim_buf_set_extmark, buf, ns, i - 1, 0, {
          virt_text = eol, virt_text_pos = 'eol', priority = 80,
        })
      end
    end
  end
end

local pending = {}

function M.decorate_later(buf, st)
  if pending[buf] or not st then
    return
  end
  pending[buf] = true
  vim.schedule(function()
    pending[buf] = nil
    M.decorate(buf, st)
  end)
end

-- The texts of lines from the Go side, their metadata kept in st.meta.
function M.texts(lines, st)
  local out = {}
  for i, l in ipairs(lines) do
    out[i] = l.text
    st.meta[l.id] = l
  end
  return out
end

-- Set the lines of buf to texts, changing only the lines between the
-- common start and end (so that marks and the cursor stay where they are).
-- Returns false when nothing changed.
function M.replace(buf, texts)
  local old = vim.api.nvim_buf_get_lines(buf, 0, -1, false)
  local a = 0
  while a < #old and a < #texts and old[a + 1] == texts[a + 1] do
    a = a + 1
  end
  if a == #old and a == #texts then
    return false
  end
  local b = 0
  while b < #old - a and b < #texts - a and old[#old - b] == texts[#texts - b] do
    b = b + 1
  end
  vim.api.nvim_buf_set_lines(buf, a, #old - b, false, vim.list_slice(texts, a + 1, #texts - b))
  return true
end

-- Run f, which changes the lines of buf, out of its undo history. Vim
-- cannot leave a change out and keep the history: a change with
-- 'undolevels' -1 drops it.
function M.unrecorded(buf, f)
  local modifiable = vim.bo[buf].modifiable
  local ul = vim.bo[buf].undolevels
  vim.bo[buf].modifiable = true
  vim.bo[buf].undolevels = -1
  f()
  vim.bo[buf].undolevels = ul
  vim.bo[buf].modifiable = modifiable
end

-- Set the lines of buf to texts read from the disk, and drop its undo
-- history: an undo does not go back past a read of the disk.
function M.reset(buf, texts)
  M.unrecorded(buf, function()
    if not M.replace(buf, texts) then
      -- No change: one that changes nothing, to drop the history.
      vim.api.nvim_buf_set_lines(buf, 0, 1, false, vim.api.nvim_buf_get_lines(buf, 0, 1, false))
    end
  end)
  vim.bo[buf].modified = false
end

-- The IDs ("/12 ") are hidden by conceal. The rest of the look of the
-- window is the user's (ftplugin/goda_filer).
function M.window_options(win)
  vim.wo[win].conceallevel = 2
  vim.wo[win].concealcursor = 'nvic'
end

function M.cursor_to_name(buf, name)
  for i, line in ipairs(vim.api.nvim_buf_get_lines(buf, 0, -1, false)) do
    if M.parse(line).name == name then
      for _, win in ipairs(vim.fn.win_findbuf(buf)) do
        vim.api.nvim_win_set_cursor(win, { i, 0 })
      end
      return
    end
  end
end

return M
