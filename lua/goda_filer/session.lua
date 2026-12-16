-- Keep and restore a session's roots, views and cursor positions.
local host = require('goda_filer.host')

return function (out, M, buffer_state, directory, file_buffers, host_session, rpc)
  -- Set while a session is restored: the session file set the filetype, and
  -- so the syntax, of the buffer just before.
  local restoring = false

  -- The entries that the roots of buffers of the sessions restored were
  -- entered by (via), by the numbers of those buffers (a number is not
  -- given again to another buffer): kept by M._vias for the buffers read
  -- later (a hidden buffer of the session, read when it is shown).
  local session_vias = {}

  -- The cursor and the view of each window of a filer buffer that a session
  -- restored: win -> { buf, view, entry } (winsaveview(), and the path of the
  -- entry under the cursor), given to the window once its buffer is read
  -- (show_opened), as the session makes the buffer with :file and does not
  -- read it.
  local session_views = {}

  -- A path with no trailing slash.
  local function bare_path(p)
    return (tostring(p or ''):gsub('/+$', ''))
  end

  -- The line of buf that shows the entry at path, or of the nearest of its
  -- parents that is shown (the buffer is read with its directories closed):
  -- nil when none is.
  local function line_of_path(buf, path)
    local at = {}
    for _, e in ipairs((M.entries(buf))) do
      if e.path and e.lnum then
        at[bare_path(e.path)] = at[bare_path(e.path)] or e.lnum
      end
    end
    path = bare_path(path)
    while path ~= '' do
      if at[path] then
        return at[path]
      end
      path = path:match('^(.*)/[^/]*$') or ''
    end
    return nil
  end

  -- The view a session restored for win, given back now (buf read): on the
  -- line of its entry (or of the nearest parent shown) when the session kept
  -- one, the top line as far above it as it was.
  local function session_view_back(win, buf)
    local p = session_views[win]
    session_views[win] = nil
    if not (p and p.buf == buf and host.win_valid(win) and host.win_buf(win) == buf) then
      return
    end
    local v = p.view
    local lnum = tonumber(v.lnum) or 1
    local above = tonumber(v.topline) and math.max(0, lnum - v.topline) or nil
    if type(p.entry) == 'string' then
      lnum = line_of_path(buf, p.entry) or lnum
    end
    v.lnum = math.max(1, math.min(lnum, host.line_count(buf)))
    if above then
      v.topline = math.max(1, v.lnum - above)
    end
    pcall(host.win_call, win, function () host.fn.winrestview(v) end)
  end

  -- The entry kept for the buffer buf by a session restored, taken.
  local function take_session_via(buf)
    local via = session_vias[buf]
    session_vias[buf] = nil
    return via
  end

  -- A session restored (:mksession): a buffer of the filer that a
  -- window shows is named but empty, as the session makes it with :file and
  -- no read. Read them. state: what the session kept of the filer
  -- (M._session_state), given back: the entries the roots were entered by,
  -- and the cursor and the view of each window, once its buffer is read.
  function out.restore(state)
    state = type(state) == 'table' and state or {}
    if type(state.vias) == 'table' then
      M._vias(state.vias)
    end
    for win in pairs(session_views) do
      if not host.win_valid(win) then
        session_views[win] = nil
      end
    end
    local cur = host.fn.tabpagenr()
    for _, v in ipairs(type(state.views) == 'table' and state.views or {}) do
      if type(v) == 'table' and type(v.name) == 'string' and type(v.view) == 'table' then
        -- The window: the nth of the windows of its tab page that show the
        -- buffer of its name (a session skips some windows, help or terminal
        -- ones, and so numbers the others anew). Tab 0: the session kept the
        -- current tab only, restored into the current one.
        local tab = (tonumber(v.tab) or 0) > 0 and v.tab or cur
        local info = host.fn.gettabinfo(tab)[1]
        local nth, win = tonumber(v.nth) or 1, nil
        for _, w in ipairs(info and info.windows or {}) do
          if host.fn.win_gettype(w) ~= 'popup' and host.buf_name(host.win_buf(w)) == v.name then
            nth = nth - 1
            if nth == 0 then
              win = w
              break
            end
          end
        end
        if win then
          session_views[win] = { buf = host.win_buf(win), view = v.view, entry = v.entry }
        end
      end
    end
    for win, p in pairs(session_views) do
      -- (A buffer read already: its view now.)
      if buffer_state.bufs[p.buf] and buffer_state.bufs[p.buf].opened then
        session_view_back(win, p.buf)
      end
    end
    for _, win in ipairs(host.list_wins()) do
      local buf = host.win_buf(win)
      if not buffer_state.is_filer(buf) and not file_buffers.files[buf] and M._spec_of_name(host.buf_name(buf)) then
        restoring = true
        local ok, e = pcall(host.win_call, win, function () M._read(buf) end)
        restoring = false
        if not ok then
          -- (Its view is not given to a read of later.)
          for w, p in pairs(session_views) do
            if p.buf == buf then
              session_views[w] = nil
            end
          end
          error(e, 0)
        end
      end
    end
  end

  -- A session written (:mksession): what it keeps of the filer, for the end
  -- of the session file (plugin/goda_filer.vim), which a session restored
  -- gives to M._restore. A buffer of a session is made by its name with
  -- :file and no cursor: vias, the entries the roots of the buffers were
  -- entered by (via), by the names of those buffers (the name, the root's
  -- spec, says nothing of the entry); views, the cursor and the view
  -- (winsaveview()) and the entry under the cursor of each window of a
  -- filer buffer that the session keeps (with "blank" in 'sessionoptions'),
  -- of the tabs it keeps (all with "tabpages", the current one otherwise:
  -- tab 0), each by its place among the windows of its tab that show its
  -- buffer. A buffer or a window of a session restored that is
  -- not read yet keeps them too. Nil: nothing to keep.
  function out.session_state()
    local vias, n = {}, 0
    for b, st in pairs(buffer_state.bufs) do
      if st.via and host.buf_valid(b) then
        vias[host.buf_name(b)] = st.via
        n = n + 1
      end
    end
    for b, via in pairs(session_vias) do
      if host.buf_valid(b) then
        local name = host.buf_name(b)
        if not vias[name] then
          vias[name] = via
          n = n + 1
        end
      end
    end
    local views = {}
    local ssop = ',' .. host.o.sessionoptions .. ','
    -- A session keeps a window of a filer buffer (a buffer with no file,
    -- 'buftype' acwrite) only with "blank" in 'sessionoptions'.
    local blank = ssop:find(',blank,', 1, true) ~= nil
    local tabs = ssop:find(',tabpages,', 1, true) ~= nil
    local cur = host.fn.tabpagenr()
    local wins = blank and host.fn.getwininfo() or {}
    table.sort(wins, function (a, b)
      return a.tabnr < b.tabnr or (a.tabnr == b.tabnr and a.winnr < b.winnr)
    end)
    -- The paths of the entries of a buffer by line (one request a buffer;
    -- none once the Go side has stopped, as a session written may be the
    -- last thing before the editor quits).
    local paths = {}
    local function path_at(b, lnum)
      if host_session.seen_gone() then
        return nil
      end
      if not paths[b] then
        paths[b] = {}
        for _, e in ipairs((M.entries(b))) do
          if e.lnum and type(e.path) == 'string' then
            paths[b][e.lnum] = e.path
          end
        end
      end
      local p = paths[b][lnum]
      -- (A name that is not UTF-8 is not kept: json_encode() refuses it.)
      return p and pcall(host.fn.json_encode, p) and p or nil
    end
    local seen = {}
    for _, w in ipairs(wins) do
      local b, win = w.bufnr, w.winid
      local st = buffer_state.bufs[b]
      if (tabs or w.tabnr == cur) and st and buffer_state.is_filer(b) and host.fn.win_gettype(win) ~= 'popup' then
        local name = host.buf_name(b)
        local k = w.tabnr .. '\n' .. name
        seen[k] = (seen[k] or 0) + 1
        local p = session_views[win] and session_views[win].buf == b and session_views[win]
        local view, entry
        if p then
          view, entry = p.view, p.entry
        elseif st.opened then
          view = host.win_call(win, function () return host.fn.winsaveview() end)
          entry = path_at(b, view.lnum)
        end
        if view then
          table.insert(views, { tab = tabs and w.tabnr or 0, nth = seen[k], name = name, view = view, entry = entry })
        end
      end
    end
    if n == 0 and #views == 0 then
      return nil
    end
    local out = {}
    if n > 0 then
      out.vias = vias
    end
    if #views > 0 then
      out.views = views
    end
    return out
  end

  -- A session restored that had entries (M._session_state): each made the host
  -- of the root of the buffer of its name again, as entering the entry
  -- would (the Go side checks that it still holds that root:
  -- Session.Adopt). A buffer read already (a window of the session) is
  -- adopted now, one being read once it is read, and one not read yet
  -- (hidden) when it is read (load).
  function out.vias(vias)
    for b in pairs(session_vias) do
      if not host.buf_valid(b) then
        session_vias[b] = nil
      end
    end
    for name, via in pairs(type(vias) == 'table' and vias or {}) do
      local b = type(name) == 'string' and type(via) == 'string' and directory.buf_named(name)
      if b then
        session_vias[b] = via
      end
    end
    for b, st in pairs(buffer_state.bufs) do
      local via = host.buf_valid(b) and take_session_via(b)
      if via and not st.via then
        st.via = via
        if st.opened then
          pcall(rpc.req, 'adopt', b, via)
        else
          st.adopt = true
        end
      end
    end
  end

  out.forget_view = function (buf)
    for win, p in pairs(session_views) do
      if p.buf == buf then
        session_views[win] = nil
      end
    end
  end
  out.is_restoring = function () return restoring end
  out.session_view_back = session_view_back
  out.take_session_via = take_session_via
end
