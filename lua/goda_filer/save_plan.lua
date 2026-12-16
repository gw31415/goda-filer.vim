-- Plan, confirm and apply the edits of the filer buffers together.
local config = require('goda_filer.config')
local confirm = require('goda_filer.confirm')
local host = require('goda_filer.host')
local util = require('goda_filer.util')

return function (out, M, buffer_setup, buffer_state, directory, host_session, listing, rpc)
  -- The saves asked (:write) in a buffer being read, waiting for it: buf ->
  -- {quit, win, failed}.
  local waiting = {}

  -- A save waiting for buf to be read (set below).
  local save_waited

  -- Save every filer buffer (set below).
  local save
  -- Save once buf is read (set below).
  local wait_save

  -- After a save (done or not), every filer buffer reads the disk again,
  -- with no undo history: a save cannot be undone.
  local function after_save(done)
    local read, named = {}, {}
    for buf, st in pairs(buffer_state.bufs) do
      -- (One being read is read after the save: what it read is put in
      -- among the edits.)
      if buffer_state.live(buf) and listing.loading[buf] then
        host.bo[buf].modifiable = st.root ~= nil and not st.root.read_only
      elseif buffer_state.live(buf) and st.base then
        if listing.reload(buf, 'save', false, true, true) then
          table.insert(read, buf)
          table.insert(named, buf)
        else
          -- Where it is now (the save may have moved it), as the Go side has it.
          local st = buffer_state.bufs[buf]
          local okr, root = pcall(rpc.req, 'root', buf)
          if okr and root.spec and root.spec ~= st.spec then
            st.spec = root.spec
            st.root = root
            st.moved = true
            table.insert(named, buf)
          end
          local r = (done or not host.bo[buf].modified) and M.resolve(st.spec)
          if r and r.exists == false then
            -- Gone (deleted by the save, or from outside).
            buffer_setup.unreadable(buf)
          else
            -- Out of reach for now: the edits left stay, to save again or
            -- undo, and :edit reads it again.
            host.bo[buf].modifiable = not (st.root and st.root.read_only)
          end
        end
      end
    end
    -- Names once every spec is known (two directories may trade names), then
    -- the events.
    directory.rename_moved(named)
    for _, buf in ipairs(read) do
      listing.read_event(buf, 'save')
    end
    buffer_state.recolor()
  end

  -- A :write that quits (:wq, :x, :exit, :wqall, :xall, :w | q, ZZ): the save
  -- is confirmed (or done in the background) after the command, so Vim
  -- refuses to quit, and the quit is done once the save is. What the command
  -- was is read when the command line is left (CmdlineLeave, parsed as Vim
  -- parses it), and from ZZ typed; quitting holds it until the command is
  -- over. (A :wq run from a mapping or a script is not seen: it saves, and
  -- the window stays.)
  local quitting

  local quit_cmds = {
    wq = 'quit',
    xit = 'quit',
    exit = 'quit',
    wqall = 'qall',
    xall = 'qall',
    quit = 'quit',
    close = 'quit',
    qall = 'qall',
    quitall = 'qall'
  }
  local function note_quit(what)
    quitting = what
    host.schedule(function () quitting = nil end)
  end
  local quit_group = host.augroup('goda_filer_quit')
  host.autocmd('CmdlineLeave', {
    group = quit_group,
    pattern = ':',
    callback = function ()
      -- Nothing to do while there is no filer buffer.
      if host.v.event.abort or next(buffer_state.bufs) == nil then
        return
      end
      local line = host.fn.getcmdline()
      local ok, name, rest = pcall(host.command_name, line)
      if not ok then
        return
      end
      local what = name ~= 'quit' and name ~= 'close' and name ~= 'qall' and name ~= 'quitall' and quit_cmds[name]
      -- :w | q, :update | q
      if not what and (name == 'write' or name == 'update' or name == 'wall') and rest ~= '' then
        local ok2, next = pcall(host.command_name, rest)
        what = ok2 and quit_cmds[next] or nil
      end
      if what then
        note_quit(what)
      end
    end
  })
  local zz = ''
  host.on_typed(function (typed)
    -- ZZ saves the buffer it is typed in: only a filer buffer matters.
    if not buffer_state.bufs[host.current_buf()] then
      zz = ''
      return
    end
    if typed ~= '' and host.mode() == 'n' then
      zz = (zz .. typed):sub(-2)
      if zz == 'ZZ' then
        note_quit('quit')
      end
    end
  end)

  -- Whether the current window is the last that :quit counts: as Vim's
  -- only_one_window(), the windows of help (unless in one), preview and
  -- popup (a floating window) are not.
  local function only_window()
    if host.fn.tabpagenr('$') > 1 then
      return false
    end
    local help = host.bo[host.current_buf()].buftype == 'help'
    local n = 0
    for w = 1, host.fn.winnr('$') do
      local ty = host.fn.win_gettype(w)
      local bt = host.fn.getbufvar(host.fn.winbufnr(w), '&buftype')
      if w == host.fn.winnr() or ty ~= 'popup' and ty ~= 'preview' and (help or bt ~= 'help') then
        n = n + 1
      end
    end
    return n == 1
  end

  -- The whole of a plan being saved: {id, win, quit}.
  local function finish_save(res, err)
    local s = host_session.state.saving
    host_session.state.saving = nil
    host.echo('')
    after_save(res ~= nil and res.ok and not (err and err ~= ''))
    if err and err ~= '' then
      rpc.notify(err, host.levels.ERROR)
    elseif s and s.told and res and res.ok then
      -- Its start was told: so is its end.
      rpc.notify(('saved: %d changes'):format(s.total), host.levels.INFO)
    end
    local ops = res and res.ops or {}
    M._rename_buffers(ops)
    host.fire_user('GodaFilerSaved', { ok = res ~= nil and res.ok or false, ops = ops, left = res and res.left or {} })
    -- The listings that came during the save.
    listing.flush_after_saving()
    if not res or err and err ~= '' then
      return
    end
    if not res.ok then
      return confirm.report(res)
    end
    if s and s.quit and host.current_win() == s.win then
      -- (why not, when another buffer is not saved: E37, E162)
      -- Looked at here: a :quit that fails waits for a key in Neovim. Not
      -- with 'confirm' (it asks) or 'autowriteall' (it writes): :quit does.
      -- With 'autowriteall' a buffer with no name is not written: still told.
      local confirm_on, autowrite = host.o.confirm, host.o.autowriteall
      local last = not confirm_on and (s.quit:match('^qa') ~= nil or only_window())
      local other
      for _, b in ipairs(host.fn.getbufinfo({ bufmodified = 1 })) do
        local bt = host.bo[b.bufnr].buftype
        if last and b.bufnr ~= host.current_buf() and (bt == '' or bt == 'acwrite') and (not autowrite or b.name == '') then
          other = b
          break
        end
      end
      if other then
        rpc.notify(
          ('saved; E162: No write since last change for buffer "%s"'):format(
            other.name ~= '' and other.name or '[No Name]'
          ), host.levels.WARN
        )
      else
        local ok, e = pcall(host.cmd, s.quit)
        if not ok then
          rpc.notify('saved; ' .. rpc.errmsg(e), host.levels.WARN)
        end
      end
    end
  end

  -- The Go side, as a plan is applied (goda_filer#internal#goda#progress):
  -- User GodaFilerProgress, data {done, total, op} (op: the change done
  -- last, as GodaFilerSaved has them).
  function out.progress(id, done, total, op)
    if host_session.state.saving and host_session.state.saving.id == id then
      host_session.state.saving.done, host_session.state.saving.total = done, total
      host.echo(('goda-filer: saving %d/%d %s'):format(done, total, op.dst or op.src or ''))
      host.fire_user('GodaFilerProgress', { done = done, total = total, op = op })
    end
  end
  -- A save that takes longer than this (milliseconds) is told when it
  -- starts, and when it ends.
  local TELL_SAVE = 1000
  -- The Go side, when a plan is applied (goda_filer#internal#goda#applied).
  function out.applied(id, res, err)
    if not host_session.state.saving or host_session.state.saving.id ~= id then
      return
    end
    finish_save(res ~= host.NIL and res or nil, err)
  end

  -- Rename the buffers of the local files that a save moved (ops of
  -- GodaFilerSaved), as the files are now named. An unchanged buffer reads
  -- the file again there; one with changes gets the new name only, and
  -- :write! saves them there (Vim's E13: the file exists).
  function out.rename_buffers(ops)
    M._rename_files(ops)
    M._local_to_backend(ops)
    for _, op in ipairs(ops or {}) do
      if op.kind == 'move' and op.status == 'done' and op.src_local and op.dst_local then
        local from = directory.real_path(op.src_local)
        for _, b in ipairs(host.list_bufs()) do
          local name = host.buf_name(b)
          if host.bo[b].buftype == '' and name ~= '' then
            name = directory.real_path(host.fn.fnamemodify(name, ':p'))
            local rel = name == from and '' or (util.startswith(name, from .. '/') and name:sub(#from + 1))
            if rel then
              host.set_buf_name(b, op.dst_local .. rel)
              host.buf_call(b, function ()
                if not host.bo[b].modified then
                  host.cmd('silent! keepalt keepjumps edit!')
                else
                  rpc.notify(
                    ('%s moved to %s with changes: :write! saves them there'):format(
                      op.src_local .. rel, op.dst_local .. rel
                    ), host.levels.WARN
                  )
                end
              end)
            end
          end
        end
      end
    end
  end

  -- Whether to ask before saving plan (g:goda_filer_confirm). A change that
  -- cannot be undone, or that its backend warns about, is always asked.
  local function ask_first(plan)
    for _, op in ipairs(plan.ops) do
      if op.kind == 'warning' or op.kind == 'edit' and not op.undoable then
        return true
      end
    end
    local c = config.raw('confirm')
    if type(c) == 'function' then
      local ok, yes = pcall(c, util.deepcopy(plan))
      if not ok then
        rpc.notify('g:goda_filer_confirm: ' .. rpc.errmsg(yes), host.levels.ERROR)
        return true
      end
      -- (0 is false, as a Funcref of Vim script answers)
      return yes ~= nil and yes ~= false and yes ~= 0
    end
    return c ~= false and c ~= 0
  end

  -- Apply plan in the background: the filer buffers cannot be changed until
  -- it is done (finish_save), and :write in one says so.
  local function apply(plan, quit, win)
    local ok, err = pcall(rpc.req, 'apply', plan.id)
    if not ok then
      rpc.notify(rpc.errmsg(err), host.levels.ERROR)
      return after_save()
    end
    local s = { id = plan.id, quit = quit, win = win, bufs = plan.bufs, done = 0, total = #plan.ops }
    host_session.state.saving = s
    for buf in pairs(buffer_state.bufs) do
      if buffer_state.live(buf) then
        host.bo[buf].modifiable = false
      end
    end
    host.fire_user('GodaFilerProgress', { done = 0, total = s.total })
    host.defer(TELL_SAVE, function ()
      if host_session.state.saving == s then
        s.told = true
        rpc.notify(('saving: %d changes…'):format(s.total), host.levels.INFO)
      end
    end)
  end

  -- A plan waiting for its confirmation, or a save begun in this tick: a
  -- second write of the same command (:wall writes each modified buffer)
  -- has nothing more to save, as the first took the edits of every buffer.
  local pending, this_tick = false, false
  -- Save the edits of every filer buffer together (:write, :update, ZZ in
  -- any of them). quit and win: of a :write that waited (save_waited).
  save = function (quit, win)
    if pending or this_tick then
      return
    end
    if host_session.host_gone() then
      error(host_session.restarted, 0)
    end
    if host_session.state.saving then
      error('goda-filer: a save is being done: wait for it, or cancel it (require("goda_filer").cancel())', 0)
    end
    -- A save from Insert mode (a <Cmd> map) comes before InsertLeave.
    for b in pairs(buffer_state.bufs) do
      if buffer_state.live(b) then
        buffer_state.keep_ids(b)
        buffer_state.settle(b)
      end
    end
    local es = buffer_state.edits()
    for _, b in ipairs(util.tbl_keys(buffer_state.bufs)) do
      buffer_state.update_modified(b)
    end
    if #es == 0 then
      return
    end
    if quit == nil then
      quit, win = quitting, host.current_win()
    end
    this_tick = true
    host.schedule(function () this_tick = false end)
    local ok, plan = pcall(rpc.req_wait, 'plan', es)
    if not ok then
      error('goda-filer: ' .. rpc.errmsg(plan), 0)
    end
    if plan.problems then
      -- Not saved: shown on their lines (the Go side keeps what only a plan
      -- finds while the buffer is as it is).
      buffer_state.recolor()
      error('goda-filer: not saved: ' .. plan.message, 0)
    end
    if #plan.ops == 0 then
      pcall(rpc.req, 'discard', plan.id)
      after_save()
      if quit then
        host.schedule(function ()
          if host.current_win() == win then
            pcall(host.cmd, quit)
          end
        end)
      end
      return
    end
    if not ask_first(plan) then
      return apply(plan, quit, win)
    end
    -- After the write command: a window entered inside BufWriteCmd does not
    -- keep the focus, and the keys would go to the filer.
    pending = true
    host.schedule(function ()
      local asked, err = pcall(confirm.ask, plan, function (yes)
        pending = false
        if yes then
          apply(plan, quit, win)
        else
          pcall(rpc.req, 'discard', plan.id)
        end
      end)
      if not asked then
        pending = false
        pcall(rpc.req, 'discard', plan.id)
        rpc.notify(rpc.errmsg(err), host.levels.ERROR)
      end
    end)
  end

  -- A save asked in buf (:write) while it is being read: it waits for it,
  -- and its quit with it (:wq).
  wait_save = function (buf)
    waiting[buf] = { quit = quitting, win = host.current_win() }
    rpc.notify(('%s is being read: saved once it is'):format(buffer_state.bufs[buf].spec), host.levels.INFO)
  end

  -- The save asked in buf while it was being read, now that it is (from
  -- stop_loading): done, after a save being done or asked; not when the
  -- reading failed.
  save_waited = function (buf)
    local w = waiting[buf]
    if not w or listing.loading[buf] then
      return
    end
    if host_session.state.saving or pending or this_tick then
      host.defer(100, function () save_waited(buf) end)
      return
    end
    waiting[buf] = nil
    local st = buffer_state.bufs[buf]
    if not st then
      return
    end
    if w.failed then
      return rpc.notify(('%s not saved: it could not be read'):format(st.spec), host.levels.WARN)
    end
    local ok, e = pcall(save, w.quit or false, w.win)
    if not ok then
      rpc.notify(rpc.errmsg(e), host.levels.ERROR)
    end
  end

  -- Stop the save being done, before its next change (what is done stays
  -- done), and the saves waiting for a buffer to be read. false when there
  -- is none.
  function out.cancel()
    local had = host_session.state.saving ~= nil or next(waiting) ~= nil
    for b in pairs(waiting) do
      waiting[b] = nil
    end
    if host_session.host_gone() then
      return had
    end
    if not host_session.state.saving then
      return had
    end
    pcall(rpc.req, 'cancel', host_session.state.saving.id)
    return true
  end

  -- What the filer does in the background, for a 'statusline': {loading =
  -- the buffers being read, saving = {done, total} while a save is being
  -- done}. goda_filer#status() in Vim script.
  function out.status()
    local out = { loading = {} }
    for b in pairs(listing.loading) do
      if host.buf_valid(b) then
        table.insert(out.loading, b)
      end
    end
    table.sort(out.loading)
    if host_session.state.saving and not host_session.state.stale then
      out.saving = { done = host_session.state.saving.done or 0, total = host_session.state.saving.total or 0 }
    end
    return out
  end

  -- Whether a save is being done in the background.
  function out.saving()
    -- A save of a Go side that stopped is over (it is ended in a moment).
    if host_session.seen_gone() and not host_session.text_locked() then
      host_session.host_gone()
    end
    return host_session.state.saving ~= nil and not host_session.state.stale
  end

  out.save = save
  out.save_waited = save_waited
  out.wait_save = wait_save
  out.waiting = waiting
end
