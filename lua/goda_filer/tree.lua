-- Expand, close and reconcile subtrees, and dispatch the filer actions.
local history = require('goda_filer.history')
local host = require('goda_filer.host')
local merge = require('goda_filer.merge')
local util = require('goda_filer.util')
local view = require('goda_filer.view')

return function (out, M, file_badges, buffer_state, directory, host_session, listing, rpc)
  -- Put what a listing read into buf, among its edits (set below).
  local reconcile

  -- Open the directories that the current undo state holds closed (set
  -- below).
  local reopen

  -- The entry of the cursor line: {id, depth, line} or nil.
  local function cursor_entry()
    local buf = host.current_buf()
    local lnum = (host.cursor(0))
    local line = host.get_lines(buf, lnum, lnum)[1] or ''
    local p = view.parse(line)
    return buf, lnum, p
  end
  local function next_is_child(buf, lnum, indent)
    local next = host.get_lines(buf, lnum + 1, lnum + 1)[1]
    if not next or util.trim(next) == '' then
      return false
    end
    return view.parse(next).indent > indent
  end

  -- Is the directory of line lnum (p) of buf open: lines under it, or open
  -- and read empty.
  local function is_open(buf, lnum, p)
    if next_is_child(buf, lnum, p.indent) then
      return true
    end
    local s = buffer_state.bufs[buf] and buffer_state.bufs[buf].base
    return p.id ~= nil and s ~= nil and s.empty[p.id] == true
  end
  -- The line of id in lines: its index, and how many lines have it.
  local function find(lines, id)
    local at, n = nil, 0
    for i, l in ipairs(lines) do
      if view.parse(l).id == id then
        at = at or i
        n = n + 1
      end
    end
    return at, n
  end

  -- The lines under line i (of indent) in lines: the index of the last one
  -- (i when none), and their texts with the indent from line i, blank lines
  -- left out.
  local function subtree(lines, i, indent)
    local last, out = i, {}
    for j = i + 1, #lines do
      local l = lines[j]
      if util.trim(l) ~= '' then
        local c = view.parse(l)
        if c.indent <= indent then
          break
        end
        table.insert(out, string.rep(' ', c.indent - indent) .. l:gsub('^[ \t]*', ''))
        last = j
      end
    end
    return last, out
  end
  -- The text of an undo state with its hold: the lines with the directories
  -- that it holds closed opened (real), and the IDs of those (hidden).
  local function held(text, hold)
    if hold then
      return util.deepcopy(hold.real), util.deepcopy(hold.hidden)
    end
    return text, {}
  end

  -- The lines shown for real with the directories of hidden closed, and the
  -- hold to keep (nil when none is closed).
  local function shown_of(real, hidden)
    if next(hidden) == nil then
      return real, nil
    end
    local drop = {}
    for id in pairs(hidden) do
      local at, n = find(real, id)
      if n == 1 then
        for j = at + 1, subtree(real, at, view.parse(real[at]).indent) do
          drop[j] = true
        end
      end
    end
    local out, line = {}, nil
    for j, l in ipairs(real) do
      if not drop[j] then
        table.insert(out, l)
        local id = view.parse(l).id
        if not line and id and hidden[id] then
          line = #out
        end
      end
    end
    return out, { real = real, hidden = hidden, line = line }
  end

  -- Put the lines read under a directory opened (set below).
  local put_expanded

  -- Open the directory of line lnum (p) of buf: every directory in it too,
  -- deep. sync: read before this returns, else it may be pending (the buffer
  -- says it is being read, and its lines come under it as they are read,
  -- among the edits). ready(opened) when it is done (opened or not).
  local function expand(buf, lnum, p, deep, sync, ready)
    local function out(v)
      if ready then
        ready(v)
      end
    end
    local st = buffer_state.bufs[buf]
    local s, err = buffer_state.current(buf)
    if not s then
      rpc.notify(err, host.levels.ERROR)
      return out(false)
    end
    local bi = find(s.lines, p.id)
    local _, n = find(buffer_state.lines_of(buf), p.id)
    if not bi then
      rpc.warn(p.name .. '/ is not on the disk yet: save first')
      return out(false)
    elseif n > 1 then
      rpc.warn(p.name .. '/ is on ' .. n .. ' lines: save first')
      return out(false)
    end
    local bp = view.parse(s.lines[bi])
    if subtree(s.lines, bi, bp.indent) > bi then
      rpc.warn('the lines in ' .. p.name .. '/ were deleted: save or undo first')
      return out(false)
    end
    local exp_was = s.exp[p.id]
    local exp = util.deepcopy(s.exp)
    exp[p.id] = true
    local state = buffer_state.state_of({ exp = exp, hidden = s.hidden })
    local depth = math.floor(bp.indent / 2) + 1
    -- The directories open with it, as the base has them now (the lines
    -- that came put in already).
    local function open_now(lines)
      local now = util.deepcopy(st.base.exp)
      now[p.id] = true
      for id in pairs(listing.exp_of(lines or {})) do
        now[id] = true
      end
      return now
    end
    local function finish(res, e)
      local l = listing.stop_loading(buf)
      if buffer_state.bufs[buf] ~= st or not buffer_state.live(buf) then
        return out(false)
      end
      if e then
        listing.drop_added(buf, l)
        local bl = st.base.lines
        local at = find(bl, p.id)
        if st.base.exp[p.id] and not exp_was and at and subtree(bl, at, view.parse(bl[at]).indent) == at then
          -- Nothing of it is left: closed, as it was.
          local now = util.deepcopy(st.base.exp)
          now[p.id] = nil
          buffer_state.set_base(buf, now, st.base.hidden, bl)
        end
        buffer_state.update_modified(buf)
        rpc.notify(e, host.levels.ERROR)
        listing.loaded(buf, l, e)
        return out(false)
      end
      file_badges.update_badges(res)
      if st.meta[p.id] then
        st.meta[p.id].hidden = res.hidden
        st.meta[p.id].bad = res.bad
      end
      local bad = res.bad or 0
      for _, x in ipairs(res.lines) do
        bad = bad + (x.bad or 0)
      end
      listing.warn_bad(bad)
      if l then
        -- Read in the background: put in among what came and the edits.
        reconcile(buf, { under = p.id, depth = depth, lines = res.lines, whole = true, exp = open_now(res.lines) })
      else
        if st.base ~= s then
          return out(false)
        end
        put_expanded(buf, st, s, lnum, p, bp, exp, res)
      end
      listing.loaded(buf, l)
      if res.kept then
        listing.revalidate(buf)
      end
      return out(true)
    end
    if sync then
      local ok, res = pcall(rpc.req_wait, 'expand', buf, p.id, depth, state, deep and true or false)
      return finish(ok and res or nil, not ok and rpc.errmsg(res) or nil)
    end
    local args = { id = p.id, depth = depth, state = state, deep = deep and true or false, kept = true }
    local function part(lines, ordered)
      if buffer_state.bufs[buf] == st and listing.loading[buf] and buffer_state.live(buf) then
        listing.merge_part(buf, p.id, lines, ordered, open_now())
      end
    end
    if not listing.list(buf, 'expand', args, finish, part) then
      listing.begin_loading(buf, 'expand', lnum, 'reading…', p.id)
    end
  end
  -- The lines of res (of the Go side's expand) put under the directory of
  -- line lnum (p; bp its parse in the base s) of buf, exp the directories
  -- open then.
  put_expanded = function (buf, st, s, lnum, p, bp, exp, res)
    local lines = res.lines
    local add = view.texts(lines, st)
    for id in pairs(listing.exp_of(lines)) do
      exp[id] = true
    end
    -- Put the lines under the directory in a text (the base, the lines and
    -- every state of the undo history), indented as the directory is there.
    -- A text where it is not on one line, or open already, is kept as it is.
    local function put(text)
      local at, n = find(text, p.id)
      if n ~= 1 then
        return text
      end
      local next = text[at + 1]
      if next and util.trim(next) ~= '' and view.parse(next).indent > view.parse(text[at]).indent then
        return text
      end
      local shift = view.parse(text[at]).indent - bp.indent
      local out = util.list_slice(text, 1, at)
      for _, t in ipairs(add) do
        local ws = t:match('^ *')
        table.insert(out, string.rep(' ', math.max(0, #ws + shift)) .. t:sub(#ws + 1))
      end
      return util.list_extend(out, text, at + 1)
    end
    -- A state that holds the directory closed shows the lines it held.
    local function open(text, hold)
      local real, hidden = held(text, hold)
      if hidden[p.id] then
        hidden[p.id] = nil
      else
        real = put(real)
      end
      return shown_of(real, hidden)
    end
    local col = select(2, host.cursor(0))
    st.holds = history.rebuild(buf, open, st.holds)
    if host.current_buf() == buf then
      host.set_cursor(0, lnum, col)
    end
    buffer_state.set_base(buf, exp, s.hidden, put(s.lines))
    buffer_state.update_modified(buf)
    view.decorate(buf, st)
  end

  -- Put what a listing read (o.lines, of the Go side, in the order they are
  -- shown) into buf, among the edits made meanwhile (merge.lua): into its
  -- base, its text and every state of its undo history (history.rebuild,
  -- as opening a directory does: an undo does not take them out, and no
  -- step is lost), each window's cursor on its line. o:
  --   under   the directory they are under (nil: the root), at depth
  --   whole   the whole listing of it: the entries of the base there that are
  --           not in it are gone (their lines go, unless edited: then they
  --           stay, the base keeping them, and the user is told, unless
  --           quiet; the save then fails on them)
  --   gone    id -> true: entries to take out as well
  --   ordered the backend's order (a part: after the others)
  --   exp, hidden  the base's now (default: as they were)
  -- Returns the IDs put in (id -> true).
  reconcile = function (buf, o)
    local st = buffer_state.bufs[buf]
    local s = st.base
    local depth = o.depth
    if not depth then
      depth = o.lines[1] and tonumber(o.lines[1].depth) or 0
    end
    local btext, bparent = merge.index(s.lines)
    local new, gone, texts, listed = {}, {}, {}, {}
    for _, l in ipairs(o.lines) do
      st.meta[l.id] = l
      listed[l.id] = true
      if btext[l.id] == nil then
        new[l.id] = true
      elseif btext[l.id] ~= l.text then
        texts[l.id] = l.text
      end
    end
    if o.whole then
      for id in pairs(merge.region(s.lines, o.under)) do
        if not listed[id] then
          gone[id] = true
        end
      end
    end
    for id in pairs(o.gone or {}) do
      gone[id] = true
    end
    local ch = {
      under = o.under,
      depth = depth,
      add = o.lines,
      new = new,
      gone = gone,
      texts = texts,
      btext = btext,
      bparent = bparent,
      meta = st.meta,
      ordered = o.ordered,
      part = not o.whole
    }
    local text = buffer_state.lines_of(buf)
    -- An entry gone whose lines were edited stays, in the base too.
    local _, _, kept = merge.apply(text, ch)
    for id in pairs(kept) do
      gone[id] = nil
    end
    local now, map = merge.apply(text, ch)
    local base = merge.apply(s.lines, ch)
    local views = buffer_state.views_of(buf)
    local has_history = host.buf_call(buf, function () return host.fn.undotree().seq_last end) > 0
    if has_history and (not util.deep_equal(base, s.lines) or not util.deep_equal(now, text)) then
      local function change(t, hold)
        local real, hidden = held(t, hold)
        return shown_of((merge.apply(real, ch)), hidden)
      end
      st.holds = history.rebuild(buf, change, st.holds)
    elseif not util.deep_equal(now, text) then
      view.unrecorded(buf, function () view.replace(buf, now) end)
    end
    buffer_state.set_base(buf, o.exp or s.exp, o.hidden == nil and s.hidden or o.hidden, base)
    buffer_state.views_back(views, map, #text, host.line_count(buf))
    buffer_state.update_modified(buf)
    view.decorate(buf, st)
    if not o.quiet and next(kept) then
      local names = {}
      for id in pairs(kept) do
        table.insert(names, view.parse(btext[id]).name)
      end
      table.sort(names)
      rpc.notify(
        ('%s: gone on its backend, but edited here: %s (the save fails on them: undo or delete them)'):format(
          st.spec, table.concat(names, ', ')
        ), host.levels.WARN
      )
    end
    return new
  end

  -- An undo or redo onto a state that holds directories closed (their lines
  -- changed by an edit there) opens them, so the edit shows. The cursor goes
  -- to the first line that the opening brings and the base does not have.
  local reopening = false

  reopen = function (buf)
    local st = buffer_state.bufs[buf]
    if reopening or not (st and st.holds and next(st.holds)) or host.current_buf() ~= buf then
      return
    end
    local seq = host.fn.undotree().seq_cur
    if not st.holds[seq] then
      return
    end
    reopening = true
    local before = {}
    for _, l in ipairs(buffer_state.lines_of(buf)) do
      before[l] = true
    end
    local lnum, col = host.cursor(0)
    for _ = 1, 100 do
      local hold = st.holds[host.fn.undotree().seq_cur]
      if not hold then
        break
      end
      local text, opened = buffer_state.lines_of(buf), false
      for id in pairs(hold.hidden) do
        local at, n = find(text, id)
        if n == 1 then
          expand(buf, at, view.parse(text[at]), false, true)
          opened = true
          break
        end
      end
      if not opened then
        st.holds[host.fn.undotree().seq_cur] = nil
        break
      end
    end
    local base = {}
    for _, l in ipairs(st.base and st.base.lines or {}) do
      base[l] = true
    end
    local text = buffer_state.lines_of(buf)
    for j, l in ipairs(text) do
      if not before[l] and not base[l] then
        lnum, col = j, 0
        break
      end
    end
    host.set_cursor(0, math.min(lnum, #text), col)
    reopening = false
  end

  -- Can the directory of line i (p) of text be closed? Returns the index of
  -- its last line in text, and the index of its line in base (nil when it
  -- is not there), or nil when the lines in it were edited.
  local function closable(text, i, p, base)
    local last, inside = subtree(text, i, p.indent)
    local bi = p.id and find(base, p.id)
    local was = {}
    if bi then
      was = select(2, subtree(base, bi, view.parse(base[bi]).indent))
    end
    if not util.deep_equal(inside, was) then
      return nil
    end
    return last, bi
  end

  -- Close the directories of lines (text index -> parse of the line, none
  -- inside another). The directories inside them stay open or closed as they
  -- were, to show so when they open again (as a fold does), or close too
  -- when all.
  local function close(buf, s, dirs, all)
    local text = buffer_state.lines_of(buf)
    local exp = util.deepcopy(s.exp)
    local cut = {} -- base indexes to drop
    for i, d in pairs(dirs) do
      if d.bi then
        local blast = subtree(s.lines, d.bi, view.parse(s.lines[d.bi]).indent)
        for j = d.bi + 1, blast do
          cut[j] = true
          local id = view.parse(s.lines[j]).id
          if id and all then
            exp[id] = nil
          end
        end
      end
      exp[d.p.id] = nil
    end
    local base = {}
    for j, l in ipairs(s.lines) do
      if not cut[j] then
        table.insert(base, l)
      end
    end
    -- The lines to drop from a text (the lines and every state of the undo
    -- history): those under each directory that is on one line there.
    local function dropped(text)
      local drop = {}
      for _, d in pairs(dirs) do
        local at, n = find(text, d.p.id)
        if n == 1 then
          local last = subtree(text, at, view.parse(text[at]).indent)
          for j = at + 1, last do
            drop[j] = true
          end
        end
      end
      return drop
    end
    -- The lines under each directory in the base, as subtree gives them.
    local was = {}
    for _, d in pairs(dirs) do
      was[d.p.id] = d.bi and select(2, subtree(s.lines, d.bi, view.parse(s.lines[d.bi]).indent)) or {}
    end
    -- A state whose lines under a directory are not those of the base (an
    -- edit undone, or one to redo) keeps them in its hold, and the
    -- directory opens again when the state is shown (reopen).
    local function shut(text, hold)
      local real, hidden = held(text, hold)
      local drop = {}
      for _, d in pairs(dirs) do
        local at, n = find(real, d.p.id)
        if n == 1 then
          local last, inside = subtree(real, at, view.parse(real[at]).indent)
          if util.deep_equal(inside, was[d.p.id]) then
            for j = at + 1, last do
              drop[j] = true
            end
          else
            hidden[d.p.id] = true
          end
        end
      end
      local out = {}
      for j, l in ipairs(real) do
        if not drop[j] then
          table.insert(out, l)
        end
      end
      return shown_of(out, hidden)
    end
    -- The cursor stays on its line, or goes to the line above the ones
    -- dropped.
    local lnum, col = host.cursor(0)
    local drop, row = dropped(text), 0
    for j = 1, lnum do
      if not drop[j] then
        row = row + 1
      end
    end
    local st = buffer_state.bufs[buf]
    st.holds = history.rebuild(buf, shut, st.holds)
    if host.current_buf() == buf then
      host.set_cursor(0, math.max(1, row), drop[lnum] and 0 or col)
    end
    buffer_state.set_base(buf, exp, s.hidden, base)
    buffer_state.update_modified(buf)
    view.decorate(buf, buffer_state.bufs[buf])
    return #text
  end

  local function collapse(buf, lnum, p, all)
    local s, err = buffer_state.current(buf)
    if not s then
      return rpc.notify(err, host.levels.ERROR)
    end
    local last, bi = closable(buffer_state.lines_of(buf), lnum, p, s.lines)
    if not last then
      return rpc.warn('the lines in ' .. p.name .. '/ were edited: save or undo them first')
    end
    close(buf, s, { [lnum] = { p = p, last = last, bi = bi } }, all)
  end

  local actions = {}

  -- Open the entry of the cursor line: go into a directory (as netrw's <CR>,
  -- in the same buffer when it has no edits), open a file.
  function actions.open()
    local _, _, p = cursor_entry()
    if not p.id then
      return
    end
    local e = buffer_state.entry_by_id(p.id)
    if e then
      directory.open_entry(e)
    end
  end
  -- Open or close the directory of the cursor line in place; open a file.
  function actions.toggle_or_open()
    local buf, lnum, p = cursor_entry()
    if not p.id then
      return
    end
    local st = buffer_state.bufs[buf]
    local meta = st.meta[p.id]
    if meta and (meta.type == 'dir' or meta.linkdir) then
      if listing.loading[buf] then
        return rpc.warn('the directory is being read: wait for it')
      end
      if is_open(buf, lnum, p) then
        collapse(buf, lnum, p)
      else
        expand(buf, lnum, p)
      end
      return
    end
    local e = buffer_state.entry_by_id(p.id)
    if e then
      directory.open_entry(e)
    end
  end
  function actions.toggle()
    local buf, lnum, p = cursor_entry()
    local meta = p.id and buffer_state.bufs[buf].meta[p.id]
    if not (meta and (meta.type == 'dir' or meta.linkdir)) then
      return actions.collapse()
    end
    if is_open(buf, lnum, p) then
      collapse(buf, lnum, p)
    else
      expand(buf, lnum, p)
    end
  end

  -- The indent of a new line lnum of the current buffer ('indentexpr' of
  -- indent/goda_filer.vim), in the way of a put (paste.lua): a line opened
  -- after an open directory (o on it) goes into it, as its first line, even
  -- when it is empty. -1 (keep the indent, 'autoindent') for any other line:
  -- a line opened above another (O) goes beside it. Which one it was is told
  -- by the cursor line before the change (st.cur), as for a put.
  function out.indent(lnum)
    lnum = lnum or host.v.lnum
    local buf = host.current_buf()
    local st = buffer_state.bufs[buf]
    if not (st and st.base) or lnum < 2 or st.cur ~= lnum - 1 then
      return -1
    end
    local p = view.parse(host.get_lines(buf, lnum - 1, lnum - 1)[1])
    if not (p.id and buffer_state.is_dir(st, p)) then
      return -1
    end
    -- Under the directory: the line after the new one, or nothing when it
    -- was read empty.
    local after = host.get_lines(buf, lnum + 1, lnum + 1)[1]
    if (after and util.trim(after) ~= '' and view.parse(after).indent > p.indent) or st.base.empty[p.id] then
      return p.indent + 2
    end
    return -1
  end

  -- Open the directory of the cursor line (nothing when it is open).
  function actions.expand()
    local buf, lnum, p = cursor_entry()
    local meta = p.id and buffer_state.bufs[buf].meta[p.id]
    if meta and (meta.type == 'dir' or meta.linkdir) and not is_open(buf, lnum, p) then
      expand(buf, lnum, p)
    end
  end

  -- Open the directories of the lines lnums of buf (from the last line up),
  -- every directory in them too, one after the other, then done(). Each is
  -- found by its entry when its turn comes (the lines may have been edited
  -- while the one before was read).
  local function expand_lines(buf, lnums, done)
    local ids, text = {}, buffer_state.lines_of(buf)
    for _, lnum in ipairs(lnums) do
      table.insert(ids, view.parse(text[lnum]).id)
    end
    local i = 0
    local function step()
      i = i + 1
      local id = ids[i]
      if not id or not buffer_state.live(buf) then
        return done and done()
      end
      local lnum, n = find(buffer_state.lines_of(buf), id)
      if n ~= 1 then
        return step()
      end
      expand(buf, lnum, view.parse(host.get_lines(buf, lnum, lnum)[1]), true, false, step)
    end
    step()
  end
  -- The lines from last up to first of buf that are directories not open
  -- (not links to them: a link may lead up; nor nests, the roots of other
  -- backends, |goda-filer-nest|).
  local function closed_dirs(buf, first, last)
    local text, out = buffer_state.lines_of(buf), {}
    for i = last, first, -1 do
      local q = view.parse(text[i])
      local m = q.id and buffer_state.bufs[buf].meta[q.id]
      if m and m.type == 'dir' and not m.nest and not is_open(buf, i, q) then
        table.insert(out, i)
      end
    end
    return out
  end
  -- Open the directory of the cursor line and every directory in it (as zO
  -- opens the folds under the cursor).
  function actions.expand_recursive()
    local buf, lnum, p = cursor_entry()
    local meta = p.id and buffer_state.bufs[buf].meta[p.id]
    if not (meta and (meta.type == 'dir' or meta.linkdir)) then
      return
    end
    if is_open(buf, lnum, p) then
      -- Open: the directories closed in it.
      expand_lines(buf, closed_dirs(buf, lnum + 1, subtree(buffer_state.lines_of(buf), lnum, p.indent)))
    else
      expand(buf, lnum, p, true)
    end
  end
  -- Open every directory of the buffer (as zR opens every fold).
  function actions.expand_all()
    local buf = host.current_buf()
    local win = host.current_win()
    local lnum, col = host.cursor(0)
    expand_lines(buf, closed_dirs(buf, 1, host.line_count(buf)), function ()
      if host.win_valid(win) and host.win_buf(win) == buf then
        host.set_cursor(win, math.min(lnum, host.line_count(buf)), col)
      end
    end)
  end

  -- Close the directory of the cursor line, or the one it is in (all: every
  -- directory in it too, as zC closes the folds under the cursor).
  local function collapse_here(all)
    local buf, lnum, p = cursor_entry()
    if p.id and is_open(buf, lnum, p) then
      return collapse(buf, lnum, p, all)
    end
    for l = lnum - 1, 1, -1 do
      local q = view.parse(host.get_lines(buf, l, l)[1])
      if q.indent < p.indent and q.id then
        host.set_cursor(0, l, 0)
        return collapse(buf, l, q, all)
      end
    end
  end

  function actions.collapse()
    collapse_here(false)
  end

  function actions.collapse_recursive()
    collapse_here(true)
  end

  -- Close every directory whose lines were not edited, and say how many were
  -- left open.
  function actions.collapse_all()
    local buf = host.current_buf()
    local s, err = buffer_state.current(buf)
    if not s then
      return rpc.notify(err, host.levels.ERROR)
    end
    local text = buffer_state.lines_of(buf)
    local dirs, left, any = {}, {}, false
    local i = 1
    while i <= #text do
      local p = view.parse(text[i])
      if util.trim(text[i]) ~= '' and is_open(buf, i, p) then
        local last, bi = closable(text, i, p, s.lines)
        if last then
          dirs[i] = { p = p, last = last, bi = bi }
          any = true
          i = last
        else
          table.insert(left, p.name .. '/')
        end
      end
      i = i + 1
    end
    if any then
      close(buf, s, dirs, true)
    end
    if #left > 0 then
      rpc.warn('left open, with edits inside: ' .. table.concat(left, ' '))
    end
  end

  function actions.parent()
    local buf = host.current_buf()
    local st = buffer_state.bufs[buf]
    -- The parent as the Go side has it now: an entry that holds the root
    -- (entered or expanded since it was read) is its host.
    local root = st.root
    local ok, now = pcall(rpc.req, 'root', buf)
    if ok and type(now) == 'table' and root and now.spec == root.spec then
      root = now
    end
    if not (root and root.parent) then
      return
    end
    local name, id = root.parent_name, root.parent_id
    directory.open_dir(root.parent, {}, true, function (nb)
      if name then
        view.cursor_to_name(nb, name, buffer_state.bufs[nb] and buffer_state.bufs[nb].meta, id)
      end
    end)
  end

  function actions.toggle_hidden()
    local buf = host.current_buf()
    buffer_state.update_modified(buf)
    if host.bo[buf].modified then
      return rpc.warn('save or undo the changes before showing or hiding dot files')
    end
    listing.reload(buf, 'hidden', true)
  end

  -- Open the entry of the cursor line (the root on a line with none) with
  -- the application of the OS (vim.ui.open), when it has a local path.
  function actions.system_open()
    local buf, _, p = cursor_entry()
    local e = p.id and buffer_state.entry_by_id(p.id)
    local path = e and e.local_path or (not p.id and buffer_state.bufs[buf].root.local_path)
    if not path then
      return rpc.warn((e and e.spec or buffer_state.bufs[buf].root.spec) .. ' has no local path to open (see :help goda-filer-mount)')
    end
    local _, e = host.open_external(path)
    if e then
      rpc.warn(tostring(e))
    end
  end

  function actions.refresh()
    listing.refresh(host.current_buf())
  end

  -- The names of the actions, for run().
  local action_names = util.tbl_keys(actions)

  table.sort(action_names)
  out.action_names = action_names

  -- The actions that run in a buffer being read (on the lines that came).
  local while_read = { open = true, toggle_or_open = true, parent = true, system_open = true }

  -- Run the action name ("open", "parent", "toggle", ...: the
  -- <Plug>(goda-filer-...) maps of plugin/goda_filer.vim) in the filer buffer
  -- buf (the current buffer by default; another runs in a window that shows
  -- it). An error for a name that is not an action.
  function out.run(name, buf)
    local f = actions[name]
    if not f then
      error(('goda-filer: no action %q (%s)'):format(tostring(name), table.concat(M._action_names, ', ')), 2)
    end
    buf = buffer_state.bufnr(buf)
    if not buffer_state.is_filer(buf) then
      return
    end
    if host_session.host_gone() then
      return rpc.warn((host_session.restarted:gsub('^goda%-filer: ', '')))
    end
    if host_session.state.saving then
      return rpc.warn('a save is being done: wait for it, or cancel it (require("goda_filer").cancel())')
    end
    -- Being read: the lines that came are entries, but what is shown does
    -- not change until it is read (a directory opened or closed, the dot
    -- files, a reading again).
    if listing.loading[buf] and not (while_read[name] and buffer_state.bufs[buf].root) then
      return rpc.warn('the directory is being read: wait for it')
    end
    if buf == host.current_buf() then
      return f()
    end
    local win = host.fn.bufwinid(buf)
    if win == -1 then
      return host.buf_call(buf, f)
    end
    host.win_call(win, f)
  end

  out.reconcile = reconcile
  out.reopen = reopen
end
