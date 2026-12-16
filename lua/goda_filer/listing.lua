-- Asynchronous directory listings and the lifecycle of their pages.
local config = require('goda_filer.config')
local host = require('goda_filer.host')
local merge = require('goda_filer.merge')
local util = require('goda_filer.util')
local view = require('goda_filer.view')

return function (out, M, file_badges, buffer_setup, buffer_state, directory, host_session, lsp_attach, rpc, save_plan, session, tree)
  -- Listings (the directories a buffer shows) are made by the Go side in
  -- the background (its request list). One done within LIST_WAIT
  -- milliseconds is the answer of the request, and is shown at once (no
  -- flicker for a quick one, as the local files); a slower one is pending:
  -- the buffer says it is being read (begin_loading), and the result comes
  -- later (M._listed), its lines before it as they come from a backend that
  -- lists a part at a time (M._listed_part). The buffer can be edited
  -- meanwhile: what comes is put in among the edits (reconcile). Each
  -- listing has a number; a new one of a buffer drops the one before (as the
  -- Go side does), parts and all, and so does the buffer gone.
  local LIST_WAIT = 100

  -- What a listing brings is put into a buffer in Normal mode only: in
  -- Insert mode (or Visual, Operator-pending, the command line) the text
  -- the user is changing is not changed under them, nor its undo history
  -- (which a change out of the history rebuilds: history.lua). It waits
  -- until then, looked at every DEFER milliseconds, in the order it came.
  local DEFER = 50

  local function normal_mode()
    return host.mode() == 'n' and host.fn.getcmdwintype() == ''
  end

  local for_normal, polling = {}, false

  -- f(), now in Normal mode, else once in it.
  local function when_normal(f)
    if normal_mode() and not polling then
      return f()
    end
    table.insert(for_normal, f)
    if polling then
      return
    end
    polling = true
    local function poll()
      if not normal_mode() then
        return host.defer(DEFER, poll)
      end
      polling = false
      local fs = for_normal
      for_normal = {}
      for _, g in ipairs(fs) do
        g()
      end
    end
    host.defer(DEFER, poll)
  end

  -- The listings pending: seq -> {buf, done, part, asking, early, parts (the
  -- parts come and not put in yet), dropped}.
  local lists, last_seq = {}, 0

  -- Callbacks of listings that came while a save was being done (no
  -- request can be made then): run after it.
  local after_saving = {}

  local function drop_lists(buf)
    for seq, l in pairs(lists) do
      if l.buf == buf then
        l.dropped = true
        lists[seq] = nil
      end
    end
  end

  -- List for buf (kind "open", "render" or "expand", args as the Go side's
  -- listReq has them): done(result, err) once it is done. true when it was
  -- done (done was called) before this returns; false when it is pending.
  -- part (optional): part(lines, ordered, root) with the lines of each part
  -- that comes while it is pending (in the main loop, after this returns,
  -- in Normal mode), none after done; root: the root opened (kind "open",
  -- once). A part may come after done, or not at all: the whole has it.
  local function list(buf, kind, args, done, part)
    drop_lists(buf)
    last_seq = last_seq + 1
    local seq = last_seq
    local l = { buf = buf, done = done, part = part, asking = true }
    lists[seq] = l
    args.wait = LIST_WAIT
    args.parts = part ~= nil
    local ok, res = pcall(rpc.req, 'list', seq, buf, kind, args)
    l.asking = false
    if not ok then
      lists[seq] = nil
      done(nil, rpc.errmsg(res))
      return true
    end
    if not res.done and not l.early then
      if l.parts then
        host.schedule(l.put_parts)
      end
      return false
    end
    lists[seq] = nil
    local r, e = res.result, res.error
    if not res.done then
      r, e = l.early[1], l.early[2]
    end
    done(r ~= host.NIL and r or nil, e ~= nil and e ~= host.NIL and e ~= '' and e or nil)
    return true
  end

  -- The Go side, when a listing that was pending is done
  -- (goda_filer#internal#goda#listed). In Vim it may come while the request
  -- list waits for its answer: kept for it.
  function out.listed(seq, res, err)
    local l = lists[seq]
    if not l then
      return
    end
    if l.asking then
      l.early = { res, err }
      return
    end
    lists[seq] = nil
    local function run()
      if l.dropped then
        return
      end
      if host_session.state.saving then
        table.insert(after_saving, run)
        return
      end
      if not normal_mode() then
        return when_normal(run)
      end
      local ok, e = pcall(l.done, res ~= host.NIL and res or nil, err ~= host.NIL and err ~= '' and err or nil)
      if not ok then
        host.notify('goda-filer: ' .. tostring(e), host.levels.ERROR)
      end
    end
    host.schedule(run)
  end

  -- The Go side, with a part of a listing pending
  -- (goda_filer#internal#goda#listed_part): {lines, ordered, root}. The
  -- parts that come before they are put in go in together. Their lines are
  -- dropped when the listing is done before they are put in (the whole has
  -- them), or during a save (the whole comes after it).
  function out.listed_part(seq, p)
    local l = lists[seq]
    if not (l and l.part) or p == host.NIL then
      return
    end
    local first = not l.parts
    l.parts = l.parts or {}
    table.insert(l.parts, p)
    if not first then
      return
    end
    local function run()
      if l.dropped or lists[seq] ~= l then
        l.parts = nil
        return
      end
      if not host_session.state.saving and not normal_mode() then
        return when_normal(run)
      end
      local ps = l.parts or {}
      l.parts = nil
      local lines, root, ordered = {}, nil, false
      for _, q in ipairs(ps) do
        if q.root ~= nil and q.root ~= host.NIL then
          root = q.root
        end
        ordered = q.ordered == true
        if not host_session.state.saving and type(q.lines) == 'table' then
          util.list_extend(lines, q.lines)
        end
      end
      if #ps > 1 and not ordered then
        merge.sort(lines)
      end
      if #lines == 0 and not root then
        return
      end
      local ok, e = pcall(l.part, lines, ordered, root)
      if not ok then
        host.notify('goda-filer: ' .. tostring(e), host.levels.ERROR)
      end
    end
    l.put_parts = run
    if not l.asking then
      host.schedule(run)
    end
  end

  -- The buffers being read in the background: buf -> {kind, spec, text and
  -- under (where it says so: after the line of the entry under, else after
  -- the first line), added (id -> true: the entries its parts put in)}.
  local loading = {}

  local load_ns = host.namespace('goda_filer_loading')

  -- buf is being read in the background (kind: "open", "render" or
  -- "expand"): it says so after line lnum (text; the line of the entry
  -- under, when given, as lines come before it), and User GodaFilerLoading
  -- is fired. It can be edited meanwhile, but a buffer being opened only
  -- once its root is known (whether it is read-only: the first part says).
  local function begin_loading(buf, kind, lnum, text, under)
    loading[buf] = { kind = kind, spec = buffer_state.bufs[buf] and buffer_state.bufs[buf].spec, text = text, under = under, added = {} }
    if kind == 'open' then
      host.bo[buf].modifiable = false
    end
    host.clear_marks(buf, load_ns)
    pcall(host.mark_after, buf, load_ns, lnum, { { text, 'GodaFilerLoading' } }, 5000)
    host.fire_user('GodaFilerLoading', { buf = buf, spec = loading[buf].spec, kind = kind })
  end

  -- The mark of buf being read, where it goes now (its lines moved).
  local function mark_loading(buf)
    local l = loading[buf]
    if not l then
      return
    end
    local at = 1
    if l.under then
      for i, t in ipairs(host.get_lines(buf, 1)) do
        if view.parse(t).id == l.under then
          at = i
          break
        end
      end
    end
    host.clear_marks(buf, load_ns)
    pcall(host.mark_after, buf, load_ns, at, { { l.text, 'GodaFilerLoading' } }, 5000)
  end

  -- buf is no longer being read: the mark goes. Returns what begin_loading
  -- noted (nil when it was not being read), for loaded(). A save waiting
  -- for it starts once what was read is shown.
  local function stop_loading(buf)
    local l = loading[buf]
    if not l then
      return nil
    end
    loading[buf] = nil
    if host.buf_valid(buf) then
      host.clear_marks(buf, load_ns)
    end
    if save_plan.waiting[buf] then
      host.schedule(function () save_plan.save_waited(buf) end)
    end
    return l
  end
  -- User GodaFilerLoaded, data {buf, spec, kind, ok, error}, after a
  -- reading in the background (l, from stop_loading) is done and shown.
  local function loaded(buf, l, err)
    if l and err and save_plan.waiting[buf] then
      save_plan.waiting[buf].failed = err
    end
    if l then
      host.fire_user('GodaFilerLoaded', {
        buf = buf,
        spec = buffer_state.bufs[buf] and buffer_state.bufs[buf].spec or l.spec,
        kind = l.kind,
        ok = err == nil,
        error = err or ''
      })
    end
  end

  local function exp_of(lines)
    local exp = {}
    for _, l in ipairs(lines) do
      if l.expanded then
        exp[l.id] = true
      end
    end
    return exp
  end

  -- exp_of(lines), keeping from old the directories not on lines: those
  -- inside a closed directory, which open again with it as they were.
  local function exp_kept(old, lines)
    local exp, shown = exp_of(lines), {}
    for _, l in ipairs(lines) do
      shown[l.id] = true
    end
    for id in pairs(old or {}) do
      if not shown[id] then
        exp[id] = true
      end
    end
    return exp
  end

  -- User GodaFilerRead, data {buf, spec, reason}: buf read the disk, for
  -- reason: "open" (opened), "reload" (:edit, refresh), "hidden" (the dot
  -- files shown or hidden) or "save" (after a save). Which directories to
  -- open then is the user's: the Git status all open, say (run('expand_all',
  -- buf)).
  local function read_event(buf, reason)
    local st = buffer_state.bufs[buf]
    if st then
      host.fire_user('GodaFilerRead', { buf = buf, spec = st.spec, reason = reason })
    end
  end

  -- Said when a read leaves out n entries for their names.
  local function warn_bad(n)
    if (n or 0) > 0 then
      rpc.notify(
        ('%d entries are not shown: their names are not UTF-8, hold a line break, or are given to two entries of one directory that the backend cannot tell apart'):format(n),
        host.levels.WARN
      )
    end
  end

  -- A save moved the directory (or one it is in): the buffer shows it where
  -- it is now (root: as page.root has it).
  local function root_moved(st, root)
    if root.spec and root.spec ~= st.spec then
      st.spec = root.spec
      st.moved = true
    end
  end

  -- A render can have taken its root snapshot before the Go host adopted a
  -- new parent, then arrive after the adoption notification. Do not let that
  -- older snapshot replace the parent. A new root or a render begun later
  -- must still be able to update it normally.
  local function apply_page_root(st, root, adoption)
    if st.adoption_revision ~= adoption and st.root and st.root.spec == root.spec then
      root.parent, root.parent_name, root.parent_id = st.root.parent, st.root.parent_name, st.root.parent_id
    end
    st.root = root
  end

  -- Show page (of the Go side's render) in buf, read with state.
  local function show_page(buf, page, state, adoption)
    local st = buffer_state.bufs[buf]
    apply_page_root(st, page.root, adoption)
    root_moved(st, page.root)
    st.labels = {}
    local texts = view.texts(page.lines, st)
    view.reset(buf, texts)
    st.holds = {}
    buffer_state.set_base(buf, exp_kept(st.base and st.base.exp, page.lines), state.hidden, texts)
    host.bo[buf].modifiable = not page.root.read_only
    view.decorate(buf, st)
  end

  -- Put page (of the Go side's render), read in the background with state,
  -- into buf among the edits made meanwhile (reconcile).
  local function merge_page(buf, page, state, adoption)
    local st = buffer_state.bufs[buf]
    apply_page_root(st, page.root, adoption)
    root_moved(st, page.root)
    tree.reconcile(buf, {
      lines = page.lines,
      whole = true,
      exp = exp_kept(st.base.exp, page.lines),
      hidden = state.hidden
    })
    host.bo[buf].modifiable = not page.root.read_only
  end

  -- The lines of a part of the listing of buf (lines, ordered) put in among
  -- the lines under the entry under (nil: the root), each where it goes;
  -- exp: the directories open then. The entries put in are noted, to take
  -- them out again if the listing fails (drop_added).
  local function merge_part(buf, under, lines, ordered, exp)
    local l = loading[buf]
    if #lines == 0 or not l then
      return
    end
    local new = tree.reconcile(buf, { under = under, lines = lines, ordered = ordered, exp = exp })
    for id in pairs(new) do
      l.added[id] = true
    end
    mark_loading(buf)
  end

  -- The listing of buf (l, as stop_loading returned it) failed: the lines
  -- its parts put in go, unless they were edited.
  local function drop_added(buf, l)
    if l and next(l.added) then
      tree.reconcile(buf, { under = l.under, lines = {}, gone = l.added, quiet = true })
    end
  end

  -- Read buf again in the background, as the user is shown what was read
  -- before (a listing kept, or the buffer shown again): what changed is put
  -- in among the edits (reconcile), unless the buffer was read again,
  -- opened or closed a directory in the meantime.
  local function revalidate(buf)
    local st = buffer_state.bufs[buf]
    if host_session.state.saving or not (st and st.base) or loading[buf] or not buffer_state.live(buf) then
      return
    end
    local gen, state, adoption = st.gen, buffer_state.state_of(st.base), st.adoption_revision
    list(buf, 'render', { state = state, fresh = true }, function (page, err)
      if err or buffer_state.bufs[buf] ~= st or not buffer_state.live(buf) or st.gen ~= gen or loading[buf] then
        return
      end
      file_badges.update_badges(page)
      local texts = {}
      for i, l in ipairs(page.lines) do
        texts[i] = l.text
      end
      if util.deep_equal(texts, st.base.lines) then
        -- The same lines: their marks may be new.
        for _, l in ipairs(page.lines) do
          st.meta[l.id] = l
        end
        apply_page_root(st, page.root, adoption)
        view.decorate(buf, st)
        return
      end
      merge_page(buf, page, state, adoption)
      directory.rename_moved({ buf })
      read_event(buf, 'reload')
    end)
  end

  -- sync: read it before this returns (no background); else it may be
  -- pending, and true is returned (the buffer is shown read when it is).
  -- Pending, the read starts at once: the edits are dropped (:edit!), and
  -- the undo history; what is edited while it is read stays, among what
  -- comes.
  local function reload(buf, reason, flip_hidden, quiet, sync)
    local st = buffer_state.bufs[buf]
    local adoption = st.adoption_revision
    local state = buffer_state.state_of(st.base)
    if flip_hidden then
      state.hidden = not state.hidden
    end
    local function finish(page, err)
      local l = stop_loading(buf)
      if buffer_state.bufs[buf] ~= st or not buffer_state.live(buf) then
        return false
      end
      if err then
        drop_added(buf, l)
        buffer_state.update_modified(buf)
        rpc.notify(err, host.levels.ERROR)
        loaded(buf, l, err)
        return false
      end
      file_badges.update_badges(page)
      if l then
        merge_page(buf, page, state, adoption)
      else
        show_page(buf, page, state, adoption)
      end
      if reason ~= 'save' then
        warn_bad(page.root.bad_names)
      end
      if not quiet then
        directory.rename_moved({ buf })
        read_event(buf, reason)
      end
      loaded(buf, l)
      if page.kept then
        revalidate(buf)
      end
      return true
    end
    if sync then
      local ok, page = pcall(rpc.req_wait, 'render', buf, state, reason == 'reload')
      return finish(ok and page or nil, not ok and rpc.errmsg(page) or nil)
    end
    local result
    -- The dot files shown or hidden: what was read before, read again
    -- after. :edit and a refresh: what the backend has now.
    local args = { state = state, kept = reason == 'hidden', fresh = reason == 'reload' }
    local function part(lines, ordered)
      if buffer_state.bufs[buf] == st and loading[buf] and buffer_state.live(buf) then
        merge_part(buf, nil, lines, ordered)
      end
    end
    if list(buf, 'render', args, function (page, err) result = finish(page, err) end, part) then
      return result
    end
    st.labels = {}
    st.holds = {}
    view.reset(buf, st.base.lines)
    buffer_state.settle(buf)
    view.decorate(buf, st)
    begin_loading(buf, 'render', 1, 'reading again…')
    return true
  end

  -- Read the directory of buf again (refused when it has edits).
  local function refresh(buf)
    buffer_state.update_modified(buf)
    if host.bo[buf].modified then
      rpc.notify('save or undo the changes before reading the directory again', host.levels.WARN)
      return false
    end
    return reload(buf, 'reload')
  end

  -- Open a spec in a buffer (set below).
  local load

  -- Show page in buf, just opened (set below).
  local show_opened

  -- Open spec in buf, with no undo history. Returns the buffer or nil.
  -- The listing may be pending (see list): buf is returned, empty, and says
  -- that it is being read; its lines come as they are read, and it can be
  -- edited once its root is known. ready(buf or nil) once it is read (or
  -- could not be), before this returns when it was quick.
  load = function (buf, spec, reason, ready, via)
    local was = buffer_state.bufs[buf] ~= nil
    -- A buffer of a session, read now: the entry it was entered by then,
    -- made the root's host once it is read (show_opened: the host's backend
    -- does not hold up the listing of the root).
    local prev = buffer_state.bufs[buf]
    local kept = session.take_session_via(buf)
    local adopt = not via and (kept or prev and prev.adopt and prev.spec == spec and prev.via) or nil
    if M._files and M._files[buf] then
      file_badges.clear_badge(buf)
      M._files[buf], M._file_ids[buf] = nil, nil
      pcall(host.del_augroup, 'goda_filer_file_' .. buf)
    end
    local st = { meta = {}, spec = spec, via = via or adopt, adopt = adopt and true or nil }
    buffer_state.bufs[buf] = st
    local hidden = config.get('show_hidden')
    local restored, out = session.is_restoring(), nil
    local function finish(page, err)
      local l = stop_loading(buf)
      if buffer_state.bufs[buf] ~= st then
        return
      end
      if not host.buf_valid(buf) then
        buffer_state.bufs[buf] = nil
        return
      end
      st.reading = nil
      if err then
        -- (A session's view is not given to a read of later.)
        session.forget_view(buf)
        -- (What came of it goes with it.)
        if l and host.buf_loaded(buf) then
          view.reset(buf, {})
        end
        buffer_state.bufs[buf] = nil
        -- A filer buffer that cannot be read (any more: gone, or out of
        -- reach) is not one: nothing in it is written anywhere, and :edit
        -- tries again. (A buffer the user gave to open() is left as it is,
        -- unless it was being read.)
        if was or l or util.startswith(host.buf_name(buf), 'goda-filer://') then
          buffer_setup.unreadable(buf)
        end
        rpc.notify(err, host.levels.ERROR)
        loaded(buf, l, err)
        if ready then
          ready(nil)
        end
        return
      end
      out = buf
      file_badges.update_badges(page)
      show_opened(buf, st, page, was, restored, hidden, reason, l and host.buf_loaded(buf))
      loaded(buf, l)
      if ready then
        ready(buf)
      end
      if page.kept then
        revalidate(buf)
      end
    end
    local args = { spec = spec, via = via, state = { hidden = hidden, expanded = {} }, kept = true }
    local function part(lines, ordered, root)
      if buffer_state.bufs[buf] ~= st or not loading[buf] or not buffer_state.live(buf) then
        return
      end
      if root and not st.root then
        -- Known: it can be edited, unless read-only (or a save is being
        -- done: after_save says).
        st.root = root
        if not host_session.state.saving then
          host.bo[buf].modifiable = not root.read_only
        end
      end
      merge_part(buf, nil, lines, ordered)
    end
    if list(buf, 'open', args, finish, part) then
      return out
    end
    -- Pending: an empty filer buffer that says it is being read, and has
    -- read nothing yet.
    buffer_setup.setup_buffer(buf, not was and not session.is_restoring())
    view.reset(buf, {})
    st.reading = true
    buffer_state.set_base(buf, {}, hidden, {})
    begin_loading(buf, 'open', 1, 'reading ' .. spec .. '…')
    return buf
  end

  -- The page of a buffer just opened (load) shown in it; merged: put in
  -- among what came before it and the edits made meanwhile (it was read in
  -- the background).
  show_opened = function (buf, st, page, was, restored, hidden, reason, merged)
    host.bo[buf].modifiable = true
    apply_page_root(st, page.root, nil)
    st.opened = true
    buffer_setup.setup_buffer(buf, not was and not restored)
    if merged then
      tree.reconcile(buf, { lines = page.lines, whole = true, exp = exp_of(page.lines), hidden = hidden })
    else
      local texts = view.texts(page.lines, st)
      view.reset(buf, texts)
      st.holds = {}
      buffer_state.set_base(buf, exp_of(page.lines), hidden, texts)
    end
    host.bo[buf].modifiable = not page.root.read_only
    view.decorate(buf, st)
    -- A buffer already in a window (a session that gives a filer its name
    -- with :file and reads it later) gets no BufWinEnter: hide the IDs there.
    for _, win in ipairs(host.fn.win_findbuf(buf)) do
      view.window_options(win)
      session.session_view_back(win, buf)
    end
    lsp_attach.attach_lsp(buf)
    buffer_state.bufs[buf].name = host.buf_name(buf)
    -- An entry that holds the root of another backend was opened: the
    -- buffer is the root's, named by its spec (and goes by it from now).
    -- The entry is kept (via), and made the root's host again when the Go
    -- side starts again (M._rehost), so that the root's parent stays the
    -- entry's (when it still holds the root: Session.Adopt).
    if page.root.spec and page.root.spec ~= st.spec then
      st.via = st.spec
    end
    root_moved(st, page.root)
    directory.rename_moved({ buf })
    -- An entry given back by a session while the buffer was being read:
    -- made the root's host now that the Go side knows the buffer.
    if st.adopt then
      st.adopt = nil
      pcall(rpc.req, 'adopt', buf, st.via)
    end
    warn_bad(page.root.bad_names)
    read_event(buf, reason or 'open')
  end

  -- The marks of entries that a late marker (git, say) of the Go side gave
  -- after their listing: put them on the lines of those entries.
  -- An entry made the host of the root that buf shows (the adopt sent when
  -- it was entered): the root's parent is that entry's now.
  function out.adopted(buf, root)
    local st = buffer_state.bufs[buf]
    if st and st.root and type(root) == 'table' and root.spec == st.root.spec then
      st.adoption_revision = (st.adoption_revision or 0) + 1
      st.root.parent, st.root.parent_name, st.root.parent_id = root.parent, root.parent_name, root.parent_id
    end
  end

  function out.marks(updates)
    local by = {}
    for _, u in ipairs(updates or {}) do
      by[u.id] = u.mark
    end
    for buf, st in pairs(buffer_state.bufs) do
      local changed = false
      for id, mark in pairs(by) do
        local meta = st.meta[id]
        if meta and not util.deep_equal(meta.mark, mark) then
          meta.mark = mark
          changed = true
        end
      end
      if changed and buffer_state.live(buf) then
        view.decorate(buf, st)
      end
    end
  end

  out.begin_loading = begin_loading
  out.drop_added = drop_added
  out.drop_lists = drop_lists
  out.exp_of = exp_of
  out.flush_after_saving = function ()
    local later = after_saving
    after_saving = {}
    for _, f in ipairs(later) do
      f()
    end
  end
  out.list = list
  out.load = load
  out.loaded = loaded
  out.loading = loading
  out.merge_part = merge_part
  out.read_event = read_event
  out.refresh = refresh
  out.reload = reload
  out.revalidate = revalidate
  out.stop_loading = stop_loading
  out.warn_bad = warn_bad
end
