-- The lines of a filer buffer: setting them, and their decorations (icons,
-- marks, link targets) as extmarks. The IDs are hidden by the syntax
-- (syntax/goda_filer.vim).
local M = {}

local plugin = require('goda_filer.plugin')
local host = require('goda_filer.host')
local util = require('goda_filer.util')

local ns = host.namespace('goda_filer')

-- The highlight groups of the core, and those that the plugins give
-- (the capability highlights: name -> group to link to), as defaults.
local function hl()
  local set = host.hl_default_link
  set('GodaFilerDirectory', 'Directory')
  set('GodaFilerIcon', 'Special')
  set('GodaFilerBadge', 'Special')
  set('GodaFilerDirIcon', 'Directory')
  set('GodaFilerLink', 'Constant')
  set('GodaFilerLinkTarget', 'Comment')
  set('GodaFilerEmpty', 'Comment')
  set('GodaFilerExecutable', 'Function')
  set('GodaFilerNew', 'DiffAdd')
  set('GodaFilerCopy', 'DiffChange')
  set('GodaFilerMoved', 'DiffText')
  set('GodaFilerLabelName', 'Normal')
  set('GodaFilerLoading', 'Comment')
  for _, p in ipairs(plugin.list()) do
    if type(p.highlights) == 'table' then
      for name, link in pairs(p.highlights) do
        set(name, link)
      end
    end
  end
end
local hl_rtp
-- Define the highlight groups once, again after :colorscheme or when a
-- plugin came ('runtimepath').
function M.highlights()
  if hl_rtp ~= host.o.runtimepath then
    hl_rtp = host.o.runtimepath
    hl()
  end
end
host.autocmd('ColorScheme', {
  group = host.augroup('goda_filer_highlights'),
  callback = function ()
    hl_rtp = nil
    M.highlights()
  end
})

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

-- The plugins whose icon failed, told once.
local failed = {}

-- The icon of an entry: from the first plugin with the capability icon
-- (lua/goda_filer/plugin.lua) that gives one, else a triangle for a
-- directory and a space for a file.
local function icon(plugins, e)
  for _, p in ipairs(plugins) do
    local ok, text, group = pcall(p.icon, e)
    if not ok then
      if not failed[p.name] then
        failed[p.name] = true
        host.notify('goda-filer: the icon of the plugin ' .. p.name .. ' failed: ' .. tostring(text), host.levels.WARN)
      end
    elseif type(text) == 'string' and text ~= '' then
      return text, type(group) == 'string' and group or 'GodaFilerIcon'
    end
  end
  local dir, open = e.dir, e.open
  if dir then
    return open and '▾' or '▸', 'GodaFilerDirIcon'
  end
  return ' ', 'GodaFilerIcon'
end

-- Decorate every line of buf from its text, st.meta (id -> line of the Go
-- side) for what the text does not say, and st.states (line text -> what
-- saving does to it: "new", "copy", "moved" or "").
--
-- The text of a line is the label of its entry: its name, or, when the
-- backend has labels of its own (st.root.labeled: the Git status, say),
-- the first line of that label, the name then shown after it (not text).
-- The lines nested from another backend (under an entry that holds its
-- root) are as that backend has them (meta.labeled).
-- The mark of an entry (meta.mark, of the backend or a marker) gives its
-- icon, a text before the line's (prefix) and after it, and colours parts
-- of the line (spans, as read).
function M.decorate(buf, st)
  if not host.buf_valid(buf) then
    return
  end
  M.highlights()
  host.clear_marks(buf, ns)
  local icons = plugin.with('icon')
  local root_labeled = st.root and st.root.labeled
  local lines = host.get_lines(buf, 1)
  -- The root read empty, and nothing typed: say so on its one line (not
  -- while it is being opened: nothing came yet).
  if #lines == 1 and lines[1] == '' and st.base and #st.base.lines == 0 and not st.reading then
    pcall(host.mark_after, buf, ns, 1, { { M.empty_text(st.root and st.root.hidden_count, st.root and st.root.bad_count), 'GodaFilerEmpty' } }, 4096)
  end
  for i, line in ipairs(lines) do
    if util.trim(line) ~= '' then
      local p = M.parse(line)
      -- The ID, hidden here too (not only by syntax/goda_filer.vim): with
      -- no syntax (:syntax off, a syntax file that could not be read, a
      -- FileType that never came) it would show.
      if p.id then
        local from = #line:match('^[ \t]*')
        pcall(host.mark_hide, buf, ns, i, from, p.col)
      end
      local meta = p.id and st.meta[p.id]
      local labeled = root_labeled
      if meta and meta.labeled ~= nil then
        labeled = meta.labeled
      end
      local dir = p.dir or (meta and (meta.type == 'dir' or meta.linkdir))
      local next = lines[i + 1]
      -- Open: lines under it, or open and read empty (st.base.empty).
      local open = dir
        and (next and util.trim(next) ~= '' and M.parse(next).indent > p.indent
          or p.id and st.base and st.base.empty and st.base.empty[p.id])
      local name = labeled and meta and meta.name or p.name
      local ic, ichl = icon(icons, {
        name = name,
        dir = dir and true or false,
        open = open and true or false,
        type = meta and meta.type or (p.dir and 'dir' or nil),
        kind = meta and meta.mark and meta.mark.kind or nil,
        link = meta and meta.target or nil,
        exec = meta and meta.exec or nil,
        label = labeled and p.name or nil,
        root = st.root and st.root.spec or nil
      })
      local eol = {}
      if labeled then
        if meta then
          table.insert(eol, { ic .. ' ', ichl })
          local ng = meta.mark and meta.mark.name_group
          if not ng or ng == '' then
            ng = dir and 'GodaFilerDirectory' or 'GodaFilerLabelName'
          end
          table.insert(eol, { name .. (dir and '/' or ''), ng })
        end
      end
      local before = {}
      if not labeled then
        table.insert(before, { ic .. ' ', ichl })
      end
      if meta and meta.mark and (meta.mark.prefix or '') ~= '' then
        table.insert(
          before, { meta.mark.prefix, (meta.mark.prefix_group or '') ~= '' and meta.mark.prefix_group or 'Comment' }
        )
      end
      if #before > 0 then
        pcall(host.mark_inline, buf, ns, i, p.col, before, 100)
      end
      -- What saving does to it: new, a copy, moved or renamed.
      local state = st.states and st.states[line] or (p.id and '' or 'new')
      local group
      if state == 'new' then
        group = 'GodaFilerNew'
      elseif state == 'copy' then
        group = 'GodaFilerCopy'
      elseif state == 'moved' then
        group = 'GodaFilerMoved'
      elseif labeled and meta
        and ((line:sub(p.col + 1):gsub('%s+$', '')) ~= (meta.label or ''):match('^[^\n]*')
          or st.labels and st.labels[p.id]) then
        group = 'GodaFilerMoved'
      elseif meta and meta.type == 'symlink' then
        group = 'GodaFilerLink'
      elseif meta and meta.exec then
        group = 'GodaFilerExecutable'
      end
      if group then
        pcall(host.mark_highlight, buf, ns, i, p.col, #line, group, 90)
      elseif meta and meta.mark and meta.mark.spans then
        -- Parts of the text the mark colours (as read).
        for _, s in ipairs(meta.mark.spans) do
          pcall(host.mark_highlight, buf, ns, i, p.col + s.col, math.min(p.col + s['end'], #line), s.group, 90)
        end
      end
      if meta and meta.badge and meta.badge ~= '' then
        table.insert(eol, { (#eol > 0 and ' ' or '') .. '[' .. meta.badge .. ']', 'GodaFilerBadge' })
      end
      if meta and meta.mark and meta.mark.text and meta.mark.text ~= '' then
        table.insert(eol, { (#eol > 0 and ' ' or '') .. meta.mark.text, meta.mark.group })
      end
      if meta and meta.target and meta.target ~= '' then
        table.insert(eol, { (#eol > 0 and ' ' or '') .. '→ ' .. meta.target, 'GodaFilerLinkTarget' })
      end
      if #eol > 0 then
        pcall(host.mark_after, buf, ns, i, eol, 80)
      end
      -- An open directory read empty, with no line under it yet (a line
      -- being typed in it, even blank, is one): a line that says so.
      if p.id and st.base and st.base.empty and st.base.empty[p.id] and not (next and M.parse(next).indent > p.indent) then
        pcall(
          host.mark_below, buf, ns, i,
          { { string.rep(' ', p.indent + 2) .. M.empty_text(meta and meta.hidden, meta and meta.bad), 'GodaFilerEmpty' } }
        )
      end
    end
  end
end

-- What an empty directory shows: "(empty)", or how many entries it has
-- that are not shown: dot files (hidden), and those of names that cannot
-- be shown (bad: two entries of one name that the backend cannot tell
-- apart, say).
function M.empty_text(hidden, bad)
  local parts = {}
  if hidden and hidden > 0 then
    table.insert(parts, ('%d hidden'):format(hidden))
  end
  if bad and bad > 0 then
    table.insert(parts, ('%d not shown'):format(bad))
  end
  if #parts == 0 then
    return '(empty)'
  end
  return '(' .. table.concat(parts, ', ') .. ')'
end

local pending = {}

function M.decorate_later(buf, st)
  if pending[buf] or not st then
    return
  end
  pending[buf] = true
  host.schedule(function ()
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
  local old = host.get_lines(buf, 1)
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
  host.set_lines(buf, a + 1, #old - b, util.list_slice(texts, a + 1, #texts - b))
  return true
end

-- Run f, which changes the lines of buf, out of its undo history. Vim
-- cannot leave a change out and keep the history: a change with
-- 'undolevels' -1 drops it.
function M.unrecorded(buf, f)
  local modifiable = host.bo[buf].modifiable
  local ul = host.bo[buf].undolevels
  host.bo[buf].modifiable = true
  host.bo[buf].undolevels = -1
  f()
  host.bo[buf].undolevels = ul
  host.bo[buf].modifiable = modifiable
end

-- Set the lines of buf to texts read from the disk, and drop its undo
-- history: an undo does not go back past a read of the disk.
function M.reset(buf, texts)
  M.unrecorded(buf, function ()
    if not M.replace(buf, texts) then
      -- No change: one that changes nothing, to drop the history.
      host.set_lines(buf, 1, 1, host.get_lines(buf, 1, 1))
    end
  end)
  host.bo[buf].modified = false
end

-- The IDs ("/12 ") are hidden by conceal (syntax and extmarks), set as
-- :setlocal does: for this buffer in win, not for the next buffer the
-- window shows. The rest of the look of the window is the user's
-- (ftplugin/goda_filer). Folds are off: the directories open and close
-- as lines (zo, zc), and a fold of 'foldmethod' would hide them.
function M.window_options(win)
  host.setlocal(win, 'conceallevel', 2)
  host.setlocal(win, 'concealcursor', 'nvic')
  host.setlocal(win, 'foldenable', false)
end

-- Put the cursor (in the windows of buf) on the first line of the name.
-- meta (st.meta, optional) gives the names of the lines whose text is a
-- label. id (optional): the entry's ID, whose line is taken first (two
-- entries can have one name).
function M.cursor_to_name(buf, name, meta, id)
  local at
  for i, line in ipairs(host.get_lines(buf, 1)) do
    local p = M.parse(line)
    local m = meta and p.id and meta[p.id]
    -- Of two entries of one name, the one of id.
    if id and p.id == id then
      at = i
      break
    end
    if not at and (m and m.depth == 0 and m.name or p.name) == name then
      at = i
    end
  end
  if at then
    for _, win in ipairs(host.fn.win_findbuf(buf)) do
      host.set_cursor(win, at, 0)
    end
  end
end

return M
