-- The Go host's lifetime, including the save attached to its current instance.
local host = require('goda_filer.host')

return function (out, M, file_badges, buffer_state, listing, lsp_attach, rpc, save_plan)
  -- A save pins the current Go host until its reply (or recovery).
  -- The other fields track observations of that host across requests.
  local state = { hosted = false, rehosting = false, stale = false }
  out.state = state

  -- Read the filer buffers again on a new Go side, and end the save the old
  -- one was doing. true when it was to be done.
  local function rehost_now()
    if not state.stale or state.rehosting then
      return false
    end
    state.rehosting = true
    -- Goda won't start a replacement inside a callback during a stop.
    -- Start it before touching any live buffers, but do not start one just
    -- to clear stale state when there is no buffer to read.
    for buf, st in pairs(buffer_state.bufs) do
      if st.spec and buffer_state.live(buf) then
        local ready = pcall(host.fn['goda_filer#internal#goda#request'], 'status', {}, false)
        if not ready then
          state.rehosting = false
          return true
        end
        state.hosted = true
        break
      end
    end
    state.stale = false
    local ok, err = pcall(M._rehost)
    state.rehosting = false
    if not ok then
      host.notify('goda-filer: ' .. tostring(err), host.levels.ERROR)
    end
    return true
  end

  -- Whether the Go side stopped and the buffers are to be read again. It
  -- changes no buffer (a 'statusline' may ask): host_gone() reads them, at
  -- the next request or key. (Not in a callback of vim.schedule: one may run
  -- while goda.vim waits for the new Go side to start.)
  local function seen_gone()
    if not state.stale and state.hosted and not state.rehosting and host.fn['goda#is_running']('filer') == 0 then
      state.stale = true
      state.hosted = false
    end
    return state.stale
  end
  -- Whether no buffer can be changed now (E565 in an expression map or statusline).
  -- Probe with the scratch buffer kept by the host lifecycle.
  local function text_locked()
    if not (state.probe and host.buf_valid(state.probe)) then
      local ok, b = pcall(host.new_buf, true)
      if not ok then
        return true
      end
      state.probe = b
    end
    local ok, err = pcall(host.set_lines, state.probe, 1, nil, {})
    return not ok and tostring(err):find('E565', 1, true) ~= nil
  end

  -- The Go side stopped: read the filer buffers again now (from a request,
  -- a command or a key; not where the text cannot change). true when it had.
  local function host_gone()
    -- Reject old ids even in a callback that ran during the readiness probe.
    return seen_gone() and (state.rehosting or rehost_now())
  end

  local restarted = 'goda-filer: the Go side stopped (goda_filer#build(), or it ended): the filer buffers are read again on a new one; do it again'

  -- Every filer buffer read again on a Go side that does not know them (it
  -- was started again), and the language server joined again. Edits are
  -- dropped, and told.
  function out.rehost()
    for buf in pairs(file_badges.badge_nodes) do file_badges.clear_badge(buf) end
    for buf, saved in pairs(file_badges.renamed_badges) do
      if saved.node then file_badges.renamed_badges[buf] = nil end
    end
    local cut = state.saving
    state.saving = nil
    lsp_attach.reset()
    -- (The Go side that was to answer them is gone.)
    for b in pairs(buffer_state.bufs) do
      listing.drop_lists(b)
      listing.stop_loading(b)
      save_plan.waiting[b] = nil
    end
    host.lsp_stop_all()
    local lost = {}
    for b, st in pairs(buffer_state.bufs) do
      if host.buf_valid(b) and host.buf_loaded(b) and st.spec then
        if host.bo[b].modified then
          table.insert(lost, host.buf_name(b))
        end
        listing.load(b, st.spec, 'reload', nil, st.via)
      else
        buffer_state.bufs[b] = nil
      end
    end
    if #lost > 0 then
      rpc.notify('the edits of ' .. table.concat(lost, ', ') .. ' are dropped: make them again', host.levels.WARN)
    end
    if cut then
      state.saving = cut
      M._applied(
        cut.id, nil,
        'the save was cut (the Go side stopped): what was done stays done, and a file being copied or moved may be left as a hidden .goda-filer-… beside its place'
      )
    end
  end

  out.host_gone = host_gone
  out.restarted = restarted
  out.seen_gone = seen_gone
  out.text_locked = text_locked
end
