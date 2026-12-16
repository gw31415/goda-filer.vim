-- Filer buffer contents, edit tracking and the entries they present.
local config = require('goda_filer.config')
local host = require('goda_filer.host')
local paste = require('goda_filer.paste')
local util = require('goda_filer.util')
local view = require('goda_filer.view')

return function (out, host_session, listing, rpc)
  -- The state of the filer buffers: buf -> {spec, root, meta (id -> line),
  -- base}.
  --
  -- The base of a buffer is what it read of the disk, shown with the
  -- directories that are open: {exp (id -> true), hidden, lines}. Its text
  -- against its base is its edits, like oil.nvim: each buffer holds its own,
  -- and :write saves the edits of every filer buffer together (so a line cut
  -- in one and put in another is a move). An entry the buffer did not read
  -- (made since by something else) is in no base and is never deleted. A
  -- buffer deleted with :bdelete! drops its edits: a line put elsewhere from
  -- it is then a copy, and an entry cut from it stays.
  --
  -- Undo is for edits only. Like oil.nvim, a buffer drops its undo history
  -- when it reads the disk (opened, read again with <C-l>, :edit or dot files
  -- shown or hidden, and after every save), so an undo never goes back past a
  -- save. Opening and closing a directory is not an edit: it changes the
  -- base, and leaves no undo step. The history is built again with the
  -- directory opened or closed in each state (history.lua).
  local bufs = {}

  local function is_filer(buf)
    return bufs[buf] ~= nil and host.buf_valid(buf)
  end

  -- A filer buffer with its text: one unloaded (:bdelete) has none, and is
  -- read again when it is shown.
  local function live(buf)
    return is_filer(buf) and host.buf_loaded(buf)
  end

  local function lines_of(buf)
    return host.get_lines(buf, 1)
  end

  -- Whether the text of buf is lines. A buffer holds at least one line, so
  -- an empty listing ({}) shows as one empty line ({ '' }): that is no edit.
  local function same_text(buf, lines)
    local now = lines_of(buf)
    if #lines == 0 and #now == 1 and now[1] == '' then
      return true
    end
    return util.deep_equal(now, lines)
  end
  -- The base of buf, or nil and an error.
  local function current(buf)
    local s = bufs[buf].base
    if not s then
      return nil, 'not loaded'
    end
    return s
  end

  -- Whole labels of entries of buf set apart from their lines
  -- (M.set_label), not saved yet.
  local function has_labels(buf)
    return next(bufs[buf].labels or {}) ~= nil
  end

  -- 'modified' of buf: its text is not its base, or a whole label was set.
  -- (Vim's own flag would say that a directory opened is a change.)
  local function update_modified(buf)
    if not live(buf) then
      return
    end
    local s = bufs[buf].base
    if s then
      host.bo[buf].modified = not same_text(buf, s.lines) or has_labels(buf)
    end
  end

  local watch

  -- Note the text of buf as it is now, so that the next change can be told
  -- apart (lines put in, see paste.lua), with its cursor line.
  local function settle(buf)
    local st = bufs[buf]
    if not (st and live(buf)) then
      return
    end
    st.prev = lines_of(buf)
    st.rows = {}
    for i = 1, #st.prev do
      st.rows[i] = { o = i }
    end
    watch(buf)
    st.prev_seq = host.buf_call(buf, function () return host.fn.undotree().seq_last end)
    if host.current_buf() == buf then
      st.cur = (host.cursor(0))
    end
  end

  -- The open directories of lines (exp) with no line under them: they were
  -- read empty. Without this, an open empty directory would look closed (no
  -- line under it) and open again on a toggle.
  local function empty_of(exp, lines)
    local out = {}
    for i, l in ipairs(lines) do
      local p = view.parse(l)
      if p.id and exp[p.id] then
        local j = i + 1
        while lines[j] and util.trim(lines[j]) == '' do
          j = j + 1
        end
        if not (lines[j] and view.parse(lines[j]).indent > p.indent) then
          out[p.id] = true
        end
      end
    end
    return out
  end

  local function set_base(buf, exp, hidden, lines)
    bufs[buf].base = { exp = exp, hidden = hidden, lines = lines, empty = empty_of(exp, lines) }
    -- (A listing asked before is of another base: revalidate.)
    bufs[buf].gen = (bufs[buf].gen or 0) + 1
    settle(buf)
  end

  local function is_dir(st, p)
    local meta = p.id and st.meta[p.id]
    return p.dir or (meta and (meta.type == 'dir' or meta.linkdir)) and true or false
  end

  -- The cursor and the view of every window of buf: win -> winsaveview().
  local function views_of(buf)
    local out = {}
    for _, win in ipairs(host.fn.win_findbuf(buf)) do
      out[win] = host.win_call(win, function () return host.fn.winsaveview() end)
    end
    return out
  end

  -- Every window of buf back at its view, its lines moved as map says (index
  -- of the was lines before -> index of the n now, nil for a line taken
  -- out: the next line left): the cursor on its line, and the top line too
  -- (unless at the top of the buffer, where it stays, so that what comes
  -- before is seen).
  local function views_back(views, map, was, n)
    n = math.max(1, n)
    local function moved(lnum)
      for k = lnum, was do
        if map[k] then
          return map[k]
        end
      end
      return n
    end
    for win, v in pairs(views) do
      if host.win_valid(win) then
        v.lnum = math.min(moved(v.lnum), n)
        if v.topline > 1 then
          v.topline = math.min(moved(v.topline), v.lnum)
        end
        host.win_call(win, function () host.fn.winrestview(v) end)
      end
    end
  end

  -- Lines just put into buf take the indent of where they land (paste.lua).
  -- Only a new change (not an undo or a redo) that only puts lines in.
  local function reindent_put(buf)
    local st = bufs[buf]
    if not (st and st.prev) or not host.bo[buf].modifiable then
      return
    end
    local ut = host.fn.undotree()
    if ut.seq_cur ~= ut.seq_last or ut.seq_last <= (st.prev_seq or 0) then
      return
    end
    local new = lines_of(buf)
    local s, k = paste.inserted(st.prev, new, host.mark(buf, '['))
    if not s then
      return
    end
    local block = paste.reindent(st.prev, new, s, k, st.cur, function (p) return is_dir(st, p) end)
    if not block then
      return
    end
    -- One undo step with the put.
    pcall(host.cmd, 'undojoin')
    host.set_lines(buf, s, s - 1 + k, block)
    local row = (host.cursor(0))
    if row >= s and row < s + k then
      host.set_cursor(0, row, view.parse(block[row - s + 1]).col)
    end
  end

  -- Where each line of buf came from since settle(), told by watch_lines:
  -- st.rows[i] = {o = the index of the line in st.prev it is (nil for a line
  -- put in), inline = true when text changed inside it (cc, :s, <C-a>,
  -- <BS>, I)}. A change of whole lines (dd, p, Vp, O) removes and puts in
  -- lines; a change inside lines (J, <CR> in a name, o) keeps the first.
  local function touch(st, lnum, inside, removed, added)
    local rows = st.rows
    if not rows then
      return
    end
    local first = lnum
    if inside then
      if rows[lnum] then
        rows[lnum].inline = true
      end
      first = lnum + 1
    end
    for _ = 1, removed do
      table.remove(rows, first)
    end
    for _ = 1, added do
      table.insert(rows, math.min(first, #rows + 1), {})
    end
  end

  -- Watch the changes of buf (touch), again after :edit or :bdelete, which
  -- end the watch.
  local watching = {}

  watch = function (buf)
    if watching[buf] or not host.buf_loaded(buf) then
      return
    end
    watching[buf] = host.watch_lines(
      buf,
      function (b, lnum, inside, removed, added)
        local st = bufs[b]
        if st then
          touch(st, lnum, inside, removed, added)
        end
      end,
      function (b)
        watching[b] = nil
        host.schedule(function ()
          if bufs[b] and host.buf_valid(b) then
            watch(b)
          end
        end)
      end
    ) or nil
  end

  -- The hidden ID is text, and standard commands reach it: cc, S and :s
  -- rewrite it away, :s/^/x/ and :normal I put text before it, a :s on
  -- digits or <C-a> changes it, <BS> and X at the start of the name eat into
  -- it. A line changed inside itself gets back the ID it had (in front, the
  -- rest of the line as its name), wherever it moved in the same change: a
  -- rename stays a rename. A line put whole in place of another (Vp) keeps
  -- the ID it was put with; one put with no ID (a name put from text) gets
  -- the ID of the line it replaced, when no line has it. A line emptied
  -- inside itself by an insert (cc<Esc>, S<Esc>: left) keeps its ID with no
  -- name: it is still the line of its entry, which the save refuses with an
  -- empty name (dd deletes it).
  local function keep_ids(buf, left)
    local st = bufs[buf]
    if not (st and st.prev) or not host.bo[buf].modifiable then
      return
    end
    -- Not after an undo (a redo to the tip brings the IDs back itself).
    local ut = host.buf_call(buf, host.fn.undotree)
    if ut.seq_cur ~= ut.seq_last then
      return
    end
    local new = lines_of(buf)
    local rows = watching[buf] and st.rows and #st.rows == #new and st.rows or nil
    local same = #new == #st.prev
    local has = {}
    for _, l in ipairs(new) do
      local id = view.parse(l).id
      if id then
        has[id] = true
      end
    end
    local fix = {}
    for i, l in ipairs(new) do
      -- The line it was, and how it changed.
      local o, inline
      if rows then
        o, inline = rows[i].o, rows[i].inline
      elseif same then
        o = i
      end
      local prev = o and st.prev[o]
      if not prev and same and not view.parse(l).id then
        -- Put whole with no ID in place of the line there.
        o, prev = i, st.prev[i]
      end
      local was = view.parse(prev or '')
      local now = view.parse(l)
      if was.id and l ~= prev and (inline or (not now.id and not has[was.id])) then
        local tag = '/' .. was.id .. ' '
        local indent = l:match('^[ \t]*')
        local rest = l:sub(#indent + 1)
        local name
        if util.trim(l) == '' then
          -- Emptied by an insert on the cursor line (not the last line
          -- deleted, which leaves an empty one): the ID stays, with no name.
          if inline and left and i == (host.cursor(0)) and host.current_buf() == buf then
            name = ''
          end
        elseif now.id then
          if now.id ~= was.id then
            name = l:sub(now.col + 1)
          end
        else
          local at = rest:find(tag, 2, true)
          if at then
            -- Text put before the ID.
            name = rest:sub(1, at - 1) .. rest:sub(at + #tag)
          else
            -- What is left of the ID, if anything.
            local k = 0
            while k < #tag and rest:sub(k + 1, k + 1) == tag:sub(k + 1, k + 1) do
              k = k + 1
            end
            name = rest:sub(k >= 2 and k + 1 or 1)
          end
        end
        if name then
          fix[i] = prev:sub(1, was.col - #tag) .. tag .. name
          has[was.id] = true
        end
      end
    end
    if next(fix) == nil then
      return
    end
    host.buf_call(buf, function ()
      pcall(host.cmd, 'undojoin')
      local here = host.current_buf() == buf
      local row, col = host.cursor(0)
      for i, l in pairs(fix) do
        local old = new[i]
        host.set_lines(buf, i, i, { l })
        if here and i == row then
          host.set_cursor(0, row, math.max(col + #l - #old, view.parse(l).col))
        end
      end
    end)
  end

  -- {hidden, expanded} of a base, for the Go side.
  local function state_of(s)
    local ids = {}
    for id in pairs(s.exp) do
      table.insert(ids, id)
    end
    table.sort(ids)
    return { hidden = s.hidden, expanded = ids }
  end

  -- The IDs on lines.
  local function ids_of(lines)
    local out = {}
    for _, l in ipairs(lines) do
      local id = view.parse(l).id
      if id then
        table.insert(out, id)
      end
    end
    return out
  end

  -- The edits of the modified filer buffers, for the Go side. Those of a
  -- buffer being read are left out of a save (it waits for the whole: see
  -- save_waited), not out of a check (all; once the Go side has its view).
  local function edits(all)
    local out = {}
    for buf, st in pairs(bufs) do
      local read = not listing.loading[buf] or all and st.root
      if live(buf) and st.base and read and (not same_text(buf, st.base.lines) or has_labels(buf)) then
        local labels = {}
        for id, text in pairs(st.labels or {}) do
          table.insert(labels, { id = id, text = text })
        end
        table.insert(out, {
          buf = buf,
          uri = host.buf_uri(buf),
          lines = lines_of(buf),
          visible = ids_of(st.base.lines),
          labels = labels
        })
      end
    end
    return out
  end
  -- The problems of each filer buffer, as the last check found them: buf ->
  -- list (for the tests: the language server shows them).
  local problems = {}

  -- Colour the lines of every filer buffer by what saving does (new, a copy,
  -- moved or renamed): st.states, line text -> state. The check sends the
  -- problems that keep the edits from being saved to the language server.
  -- What a line is can hang on the edits of another buffer (a line cut
  -- there and put here is a move), so all of them are read again. The Go
  -- side is asked even when no buffer has edits once there were problems: it
  -- tells the language server that they are gone.
  local function recolor()
    if host_session.state.saving then
      return
    end
    local es = edits(true)
    local ok, res = true, { states = {}, problems = {} }
    if #es > 0 or next(problems) then
      ok, res = pcall(rpc.req, 'check', es)
    end
    local by = {}
    for _, e in ipairs(es) do
      by[e.buf] = e.lines
    end
    for _, st in pairs(bufs) do
      st.states = nil
    end
    for _, r in ipairs(ok and res.states or {}) do
      local st, lines = bufs[r.buf], by[r.buf]
      if st and lines then
        st.states = {}
        for i, state in ipairs(r.states) do
          if lines[i] then
            st.states[lines[i]] = state
          end
        end
      end
    end
    local probs = {}
    for buf, st in pairs(bufs) do
      if live(buf) then
        view.decorate(buf, st)
        probs[buf] = {}
      end
    end
    for _, p in ipairs(ok and res.problems or {}) do
      if probs[p.buf] then
        table.insert(probs[p.buf], p)
      end
    end
    local now = {}
    for buf, list in pairs(probs) do
      if #list > 0 then
        now[buf] = list
      end
    end
    problems = now
    -- Without the language server (g:goda_filer_lsp false), the problems go
    -- to the editor directly (host.set_diagnostics: vim.diagnostic in
    -- Neovim, text properties in Vim). With it, only its clients show them.
    if not config.get('lsp') then
      for buf in pairs(probs) do
        local ds = {}
        for _, p in ipairs(probs[buf]) do
          table.insert(ds, {
            lnum = p.line + 1,
            col = p.col,
            end_col = p.end_col,
            severity = p.severity,
            code = p.code,
            message = p.message,
            source = 'goda-filer'
          })
        end
        host.set_diagnostics(buf, ds)
      end
    end
  end

  local recolor_pending = false

  local function recolor_later()
    if recolor_pending then
      return
    end
    recolor_pending = true
    host.schedule(function ()
      recolor_pending = false
      recolor()
    end)
  end

  local function entry(id)
    local ok, e = pcall(rpc.req, 'entry', id)
    if not ok then
      rpc.notify(rpc.errmsg(e), host.levels.ERROR)
      return nil
    end
    return e
  end

  -- buf, or the current buffer for nil and 0.
  local function bufnr(buf)
    return (buf == nil or buf == 0) and host.current_buf() or buf
  end

  -- The cursor line of buf: that of the current window when it shows buf (the
  -- same buffer can be in more windows, such as a float), else of a window
  -- with it.
  local function cursor_line(buf)
    local win = host.win_buf(0) == buf and 0 or host.fn.bufwinid(buf)
    return (host.cursor(win ~= -1 and win or 0))
  end

  -- The entry of line lnum of buf (the cursor line of the current window by
  -- default): {id, spec, domain, key, path, name, dir, type, local_path,
  -- label, enter, nest, lnum}, or nil for a line that is not an entry (a new line,
  -- not saved yet) or a buffer that is not a filer buffer.
  function out.entry(buf, lnum)
    buf = bufnr(buf)
    if not is_filer(buf) then
      return nil
    end
    -- After a stop the line is another entry: read again, and say so.
    if host_session.seen_gone() then
      if not host_session.text_locked() then
        host_session.host_gone()
      end
      return nil, (host_session.restarted:gsub('^goda%-filer: ', ''))
    end
    if host_session.state.saving then
      return nil, 'a save is being done'
    end
    lnum = lnum or cursor_line(buf)
    local line = host.get_lines(buf, lnum, lnum)[1] or ''
    local p = view.parse(line)
    if not p.id then
      return nil
    end
    local ok, e = pcall(rpc.req, 'entry', p.id)
    if not ok then
      return nil
    end
    e.lnum = lnum
    return e
  end
  -- The entries of the lines of buf (the current buffer by default), in the
  -- order of the lines, as entry() gives them: one request for all. A line
  -- that is not an entry is left out.
  function out.entries(buf)
    buf = bufnr(buf)
    if not is_filer(buf) then
      return {}
    end
    -- After a stop the line is another entry: read again, and say so.
    if host_session.seen_gone() then
      if not host_session.text_locked() then
        host_session.host_gone()
      end
      return {}, (host_session.restarted:gsub('^goda%-filer: ', ''))
    end
    if host_session.state.saving then
      return {}, 'a save is being done'
    end
    local lnums, ids = {}, {}
    for i, l in ipairs(lines_of(buf)) do
      local id = view.parse(l).id
      if id then
        table.insert(ids, id)
        lnums[#ids] = i
      end
    end
    local ok, es = pcall(rpc.req, 'entries', ids)
    if not ok then
      return {}
    end
    local by = {}
    for _, e in ipairs(es) do
      by[e.id] = e
    end
    local out = {}
    for k, id in ipairs(ids) do
      local e = by[id]
      if e then
        e = util.deepcopy(e)
        e.lnum = lnums[k]
        table.insert(out, e)
      end
    end
    return out
  end

  -- What the filer buffer buf (the current buffer by default) shows: {spec,
  -- domain, key, path, backend, read_only, labeled, parent, parent_name,
  -- parent_id, local_path, show_hidden, hidden_count, bad_names, bad_count},
  -- as it was last read; nil when buf is not a filer buffer. spec is "domain:" .. key .. path.
  function out.info(buf)
    buf = bufnr(buf)
    local st = is_filer(buf) and bufs[buf]
    if not (st and st.root) then
      return nil
    end
    local out = util.deepcopy(st.root)
    out.show_hidden = st.base and st.base.hidden or false
    return out
  end

  -- Whole labels. A label of more than one line (the message of a commit)
  -- shows its first line, and editing the line edits the first line; the
  -- whole is read and set with these two, to be edited as the user likes (a
  -- buffer of its own, a float, a prompt): the filer has no UI for it.

  -- The line lnum of a labeled filer buffer buf (the current buffer and its
  -- cursor line by default): the buffer, the index of the line, the parse
  -- of it and the state, or nil and an error.
  local function label_line(buf, lnum)
    buf = bufnr(buf)
    if not live(buf) then
      return nil, 'not a filer buffer'
    end
    local st = bufs[buf]
    if not (st.root and st.root.labeled) then
      return nil, 'the lines of this buffer are names, not labels'
    end
    lnum = lnum or cursor_line(buf)
    local line = host.get_lines(buf, lnum, lnum)[1]
    local p = view.parse(line)
    if not (line and p.id and st.meta[p.id]) then
      return nil, 'no entry on this line'
    end
    if st.meta[p.id].labeled == false then
      -- Nested from a backend whose lines are names.
      return nil, 'the line is a name, not a label'
    end
    return buf, lnum, p, st, line
  end

  -- The whole label of the entry of line lnum of the filer buffer buf: the
  -- text as the line says it (its first line) after the label set
  -- (set_label) or read. nil and an error when the line is not an entry of
  -- a labeled buffer.
  function out.label(buf, lnum)
    local b, _, p, st, line = label_line(buf, lnum)
    if not b then
      return nil, _
    end
    local whole = st.labels and st.labels[p.id] or st.meta[p.id].label or ''
    local rest = whole:match('^[^\n]*(\n.*)$') or ''
    return line:sub(p.col + 1):gsub('%s+$', '') .. rest
  end

  -- Set the whole label of the entry of line lnum of the filer buffer buf to
  -- text, to be saved with the buffer (:write, the confirmation as for any
  -- edit): its line shows the first line (an undoable change of the
  -- buffer), and the lines after it are kept apart. true, or nil and an
  -- error. The backend checks it as it checks the lines.
  function out.set_label(buf, lnum, text)
    local b, i, p, st, line = label_line(buf, lnum)
    if not b then
      return nil, i
    end
    local new = line:sub(1, p.col) .. text:match('^[^\n]*')
    if new ~= line then
      host.set_lines(b, i, i, { new })
    end
    st.labels = st.labels or {}
    local read = st.meta[p.id].label or ''
    if read == text or (not text:find('\n') and not read:find('\n')) then
      -- All on the line: the line says it (and an undo takes it back).
      st.labels[p.id] = nil
    else
      st.labels[p.id] = text
    end
    update_modified(b)
    recolor()
    return true
  end

  -- The problems of buf as the last check found them, for a test (the
  -- language server shows them).
  function out.problems(buf)
    return util.deepcopy(problems[buf] or {})
  end
  -- What saving does to each line of buf, for a test: line -> state.
  function out.states(buf)
    recolor()
    local st, out = bufs[buf], {}
    for i, l in ipairs(lines_of(buf)) do
      out[i] = st.states and st.states[l] or (view.parse(l).id and '' or 'new')
    end
    return out
  end

  out.bufnr = bufnr
  out.bufs = bufs
  out.current = current
  out.edits = edits
  out.entry_by_id = entry
  out.is_dir = is_dir
  out.is_filer = is_filer
  out.keep_ids = keep_ids
  out.lines_of = lines_of
  out.live = live
  out.recolor = recolor
  out.recolor_later = recolor_later
  out.reindent_put = reindent_put
  out.set_base = set_base
  out.settle = settle
  out.state_of = state_of
  out.update_modified = update_modified
  out.views_back = views_back
  out.views_of = views_of
  out.watch = watch
end
