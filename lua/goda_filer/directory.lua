-- Directory navigation and the names used for filer buffers.
local config = require('goda_filer.config')
local host = require('goda_filer.host')
local util = require('goda_filer.util')

return function (out, M, buffer_state, file_buffers, listing, lsp_attach, rpc)
  -- Read the disk again for buf, with the directories of its state open
  -- (and the dot files flipped when flip_hidden). The edits are dropped, and
  -- so is the undo history: an undo does not go back past a read.
  local rename_moved

  -- The buffer named name exactly (bufnr() would take a part of a name), or
  -- nil.
  local function buf_named(name)
    -- A name with no scheme ("filer local:/x") is kept by Vim as a path.
    local full = name:match('^%a[%w+.-]*://') and name or host.fn.fnamemodify(name, ':p')
    for _, b in ipairs(host.list_bufs()) do
      local n = host.buf_name(b)
      if n == name or n == full then
        return b
      end
    end
    return nil
  end

  -- What every name of the filer's own starts with, the old ones
  -- (goda-filer://{spec}, before 2026-12) too: the autocommands read both.
  local scheme_prefix = 'goda-filer://'

  -- The name of the buffer for target ({spec, dir, local_path, n}: the n-th
  -- buffer of spec, from 1): g:goda_filer_bufname when it gives one, else
  -- goda-filer:///{spec} (goda-filer:///{n}/{spec} from the second: a spec
  -- starts with its domain, never with a number, so the name reads back the
  -- one way), or the local path of a file that has one, as :edit would name
  -- it.
  local function bufname(target)
    local f = config.raw('bufname')
    if type(f) == 'function' then
      local ok, name = pcall(f, util.deepcopy(target))
      if not ok then
        rpc.notify('g:goda_filer_bufname: ' .. rpc.errmsg(name), host.levels.ERROR)
      elseif type(name) == 'string' and name ~= '' then
        return name
      end
    end
    if not target.dir and target.local_path then
      return host.fn.fnamemodify(target.local_path, ':~:.')
    end
    if target.n > 1 then
      return ('%s%d/%s'):format(M._scheme, target.n, target.spec)
    end
    return M._scheme .. target.spec
  end

  -- A buffer that only holds its name (a hidden one of a session, added
  -- with :badd, or one whose read failed): no filer or file buffer, unedited
  -- and in no window. A filer buffer that is to have that name takes it.
  local function leftover(o)
    return not buffer_state.bufs[o] and not (M._files and M._files[o]) and not host.bo[o].modified
      and #host.fn.win_findbuf(o) == 0 and (not host.buf_loaded(o) or host.bo[o].buftype == 'nofile')
  end

  -- A name for spec that no buffer has: the first of n = 1, 2, ... (only 1
  -- unless new). own: the buffer that is to have the name, whose own name is
  -- free for it.
  local function free_name(target, new, own)
    local n = 1
    local last
    while true do
      target.n = n
      local name = bufname(target)
      local o = new and buf_named(name)
      if not o or o == own then
        return name
      end
      if name == last or n > 99 then
        error(
          'g:goda_filer_bufname gives the name ' .. name .. ' again for n = ' .. n
            .. ': a buffer with new = true needs a name of its n', 0
        )
      end
      last = name
      n = n + 1
    end
  end

  -- Name the buffers of list whose directory moved (st.moved) as their spec
  -- is now: every old name is given up first, so that two buffers can trade
  -- names (a swap).
  -- :file name in buf, keeping the # of its windows (quiet: no autocommand,
  -- for a name only held for a moment). false when it cannot.
  local function set_name(b, name, quiet)
    -- The language server knows a buffer by its name, given when it is
    -- attached (didOpen): detached here, attached again after (attach_lsp).
    if buffer_state.bufs[b] then
      lsp_attach.detach_lsp(b)
    end
    return pcall(host.buf_call, b, function ()
      host.cmd((quiet and 'noautocmd ' or '') .. 'silent keepalt file ' .. host.fn.fnameescape(name))
    end)
  end

  rename_moved = function (list)
    local olds, held = {}, {}
    for _, b in ipairs(list) do
      local st = buffer_state.bufs[b]
      if st and st.moved and host.buf_valid(b) then
        st.moved = nil
        olds[b] = host.buf_name(b)
        held[olds[b]] = b
      end
    end
    -- The buffers of the names given up (:file leaves them, unread).
    local function wipe(gone)
      for _, o in ipairs(host.list_bufs()) do
        if gone[host.buf_name(o)] and not host.buf_loaded(o) then
          pcall(host.wipe_buf, o)
        end
      end
    end
    local function target(b)
      local st = buffer_state.bufs[b]
      return { spec = st.spec, dir = true, local_path = st.root and st.root.local_path }
    end
    -- A name another of them takes (two directories traded names, or moved
    -- one after the other) is given up first, under a name held for a moment
    -- (no autocommand for it).
    local gone = {}
    for b in pairs(olds) do
      local t = target(b)
      t.n = 1
      local o = held[bufname(t)]
      if o and o ~= b and host.buf_name(o) == olds[o] then
        gone[olds[o]] = true
        set_name(o, ('%s (moved %d)'):format(olds[o], o), true)
      end
    end
    wipe(gone)
    gone = {}
    for b, old in pairs(olds) do
      local st = buffer_state.bufs[b]
      gone[host.buf_name(b)] = true
      gone[old] = true
      -- (The first name, held by a leftover, is taken: other windows that
      -- had that one as # lose it.)
      local first = target(b)
      first.n = 1
      local o = buf_named(bufname(first))
      if o and o ~= b and leftover(o) then
        pcall(host.wipe_buf, o)
      end
      local ok, name = pcall(free_name, target(b), true, b)
      if ok and name == host.buf_name(b) then
        -- Named so already (a nest, named by its root before it was read).
      elseif not ok or not set_name(b, name) then
        set_name(b, old)
      end
      st.name = host.buf_name(b)
      if not lsp_attach.has_uri(b) then
        lsp_attach.attach_lsp(b)
      end
    end
    wipe(gone)
  end

  -- The spec a name of the filer's own (goda-filer:///{spec} or
  -- goda-filer:///{n}/{spec}, or the same with two slashes, as the names
  -- were before) stands for, or nil.
  function out.spec_of_name(name)
    if not util.startswith(name, scheme_prefix) then
      return nil
    end
    local rest = name:sub(#scheme_prefix + 1):gsub('^/', '', 1)
    return rest:match('^%d+/(%a.*)$') or rest
  end
  -- Show buf in the current window, as :buffer does (the window's # and
  -- jumps stay as they would).
  local function show(buf)
    if host.current_buf() ~= buf then
      host.cmd('buffer ' .. buf)
    end
  end

  -- The filer buffer of the current window, when a move inside the filer
  -- (<CR>, the parent) to spec may read spec in it in place of a new buffer:
  -- it has no edits, no other window shows it, and no buffer shows spec yet.
  -- A buffer with edits stays, so that a line cut from it can be put in the
  -- next one. Opening a filer from outside (open()) never reuses one.
  local function reusable(spec)
    local buf = host.current_buf()
    if not buffer_state.live(buf) or listing.loading[buf] or buffer_state.bufs[buf].spec == spec or #host.fn.win_findbuf(buf) ~= 1 then
      return nil
    end
    for b, st in pairs(buffer_state.bufs) do
      if st.spec == spec and buffer_state.is_filer(b) then
        return nil
      end
    end
    buffer_state.update_modified(buf)
    if host.bo[buf].modified then
      return nil
    end
    return buf
  end

  -- opts.replace of open(): a buffer that only stands for a directory in the
  -- current window (the empty buffer that :edit dir, or a hijack of a
  -- FileType or BufReadCmd, made). The filer is read in it, so that the
  -- window keeps its buffer, # and jumps; when spec is open in another
  -- buffer already, that one is shown and the stand-in is wiped, and the
  -- window gets back the # it had. Returns the stand-in and that #, or nil
  -- when buf is not one: not the current buffer, a filer, edited, or shown in
  -- another window too.
  local function standin(buf)
    if not buf or buf == 0 or buf ~= host.current_buf() or buffer_state.is_filer(buf) or host.bo[buf].modified
      or #host.fn.win_findbuf(buf) ~= 1 then
      return nil
    end
    return buf, host.fn.bufnr('#')
  end

  -- Wipe the stand-in when no window shows it any more, and give the current
  -- window back the # the stand-in had in place of the stand-in itself.
  local function drop_standin(stand, alt)
    if not host.buf_valid(stand) or buffer_state.is_filer(stand) or #host.fn.win_findbuf(stand) > 0 or host.bo[stand].modified then
      return
    end
    local was = host.fn.bufnr('#') == stand
    host.wipe_buf(stand)
    if was and alt > 0 and alt ~= host.current_buf() and host.buf_valid(alt) then
      host.fn.setreg('#', alt)
    end
  end

  -- Read spec in buf (a filer buffer with no edits, or a stand-in) and give
  -- it name, keeping the # of the window (:keepalt file). :file leaves a
  -- buffer of the old name, unread: it is wiped. Returns buf, or nil when
  -- spec cannot be read (buf then shows what it showed).
  -- ready(buf or nil) once it is read (see load).
  local function read_in(buf, spec, name, ready)
    local was = buffer_state.bufs[buf] and buffer_state.bufs[buf].spec
    local via = buffer_state.bufs[buf] and buffer_state.bufs[buf].via
    local old = host.buf_name(buf)
    if was then
      pcall(rpc.req, 'close', buf)
      host.bo[buf].modifiable = true
    end
    local function rename(to, from)
      if from == to then
        return
      end
      lsp_attach.detach_lsp(buf)
      host.buf_call(buf, function () host.cmd('silent keepalt file ' .. host.fn.fnameescape(to)) end)
      if buffer_state.bufs[buf] then
        buffer_state.bufs[buf].name = host.buf_name(buf)
        lsp_attach.attach_lsp(buf)
      end
      for _, b in ipairs(host.list_bufs()) do
        if b ~= buf and host.buf_name(b) == from and not host.buf_loaded(b) then
          host.wipe_buf(b)
        end
      end
    end
    local renamed = false
    local got = listing.load(buf, spec, nil, function (b)
      if not b then
        if was and host.buf_valid(buf) then
          -- Back to what it showed (it was named for spec while read).
          if renamed then
            rename(old, name)
          end
          listing.load(buf, was, 'reload', nil, via)
        end
      end
      if ready then
        ready(b)
      end
    end)
    if not got then
      return nil
    end
    if buffer_state.bufs[buf] and buffer_state.bufs[buf].spec ~= spec then
      -- Read already, as the root of another backend that spec holds: named
      -- by that root (show_opened).
      return buf
    end
    renamed = true
    rename(name, old)
    return buf
  end

  -- Open the directory spec ("local:/home/me", "rclone:drive:photos": the
  -- backends are the ones the configuration module registers) in the current
  -- window. opts: new (a new buffer even when spec is open); buf (load into
  -- this buffer and leave the windows alone, for a BufReadCmd of your own: a
  -- filer buffer of the same spec is left as it is, as it reads itself; one
  -- of another spec, with no edits, reads spec in place of its own);
  -- replace (the buffer of the current window that stands for spec, such as
  -- the buffer of a directory that :edit made: see standin). moving: a move
  -- inside the filer, which may read spec in the current buffer.
  -- Returns the filer buffer shown, or nil. ready(buf), once it shows spec
  -- read (it may be pending: see load).
  local function open_dir(spec, opts, moving, ready)
    local function done(b)
      if b and ready then
        ready(b)
      end
    end
    opts = opts or {}
    local r = rpc.resolve_or_notify(spec)
    if not r then
      return nil
    end
    spec = r.spec
    if not r.dir then
      rpc.notify(spec .. (r.exists and ' is not a directory' or ': no such directory'), host.levels.ERROR)
      return nil
    end
    if opts.buf then
      local buf = opts.buf
      if buffer_state.is_filer(buf) then
        if buffer_state.bufs[buf].spec == spec or not buffer_state.live(buf) then
          return buf
        end
        buffer_state.update_modified(buf)
        if host.bo[buf].modified then
          rpc.notify('save or undo the changes before reading another directory in this buffer', host.levels.WARN)
          return nil
        end
        pcall(rpc.req, 'close', buf)
        host.bo[buf].modifiable = true
        local was, via = buffer_state.bufs[buf].spec, buffer_state.bufs[buf].via
        return listing.load(buf, spec, nil, function (b)
          if not b and host.buf_valid(buf) then
            listing.load(buf, was, 'reload', nil, via)
          end
          done(b)
        end)
      end
      return listing.load(buf, spec, nil, done)
    end
    -- Shown already: show it again, read again unless it has edits. (An
    -- entry that holds the root of another backend: that root, also while
    -- it is being opened by its entry, named by the root already.)
    if not opts.new then
      local named = bufname({ spec = r.nest or spec, dir = true, n = 1 })
      for b, st in pairs(buffer_state.bufs) do
        if (st.spec == spec or st.spec == r.nest or host.buf_name(b) == named) and buffer_state.is_filer(b) then
          local stand, alt = standin(opts.replace)
          show(b)
          if stand then
            drop_standin(stand, alt)
          end
          -- Shown as it is, and read again in the background. Entered by
          -- the entry, the entry is the root's host (its parent) from now:
          -- in the background, as it may open roots (the parent asks).
          if r.nest and st.spec == r.nest then
            st.via = spec
            pcall(rpc.req, 'adopt', b, spec)
          end
          listing.revalidate(b)
          if not listing.loading[b] then
            done(b)
          end
          return b
        end
      end
    end
    -- (An entry that holds a root: the buffer is named by the root from the
    -- start, and takes the place of a buffer that only holds that name.)
    local name = free_name({ spec = r.nest or spec, dir = true }, opts.new)
    local stand = standin(opts.replace)
    local into = stand or moving and not opts.new and reusable(spec) or nil
    if into and not buf_named(name) then
      if moving then
        host.set_cursor(0, 1, 0)
      end
      return read_in(into, spec, name, done)
    end
    local buf = buf_named(name)
    -- A file buffer of the name makes way for a new one, and so does one
    -- that only holds the name of the root an entry holds, unread (a
    -- session's :badd): read for the entry, it would read its own name.
    if buf and (M._files and M._files[buf] or r.nest and leftover(buf) and not host.buf_loaded(buf))
      and not host.bo[buf].modified and #host.fn.win_findbuf(buf) == 0 then
      host.wipe_buf(buf)
      buf = nil
    end
    if not buf then
      buf = host.new_buf(false)
      host.set_buf_name(buf, name)
    end
    local got = listing.load(buf, spec, nil, function (b)
      if not b and host.buf_valid(buf) and host.buf_name(buf) == name and #host.fn.win_findbuf(buf) == 0 then
        host.wipe_buf(buf)
      end
      done(b)
    end)
    if not got then
      return nil
    end
    local alt = stand and host.fn.bufnr('#')
    show(buf)
    if stand then
      drop_standin(stand, alt)
    end
    return buf
  end

  -- Returns the buffer, or nil and the error (not told: goda_filer#open()
  -- and the maps tell it).
  function out.open(spec, opts)
    return rpc.quietly(open_dir, spec, opts, false)
  end

  -- Go to the directory spec from the filer of the current window (<CR>, the
  -- parent): in the same buffer when it has no edits.
  local function move(spec)
    return open_dir(spec, {}, true)
  end

  local function open_entry(e)
    if e.enter then
      -- An entry that leads to the root of another backend (a commit of a
      -- log, to its tree).
      return move(e.enter)
    end
    if e.dir then
      -- An entry that holds the root of another backend (e.nest) opens as
      -- that root: the buffer is named by the root's own spec once it is
      -- read (show_opened), and its parent is the parent of the entry.
      return move(e.spec)
    end
    if e.identity_pending then return rpc.warn('refresh the filer to identify the moved entry') end
    local expected
    if e.entry_id and e.entry_id ~= '' then
      expected = { key = e.domain .. ':' .. e.key, id = e.entry_id }
    end
    return file_buffers.open_file_buffer(e.spec, e.local_path, expected)
  end

  -- The local path with the symbolic links on its way resolved, also when it
  -- is gone (moved away): its nearest directory there resolved, the rest
  -- after it.
  local function real_path(path)
    path = host.normalize(path)
    local rest = ''
    while path ~= '' and path ~= '/' and host.fn.getftype(path) == '' do
      rest = '/' .. host.fn.fnamemodify(path, ':t') .. rest
      path = host.fn.fnamemodify(path, ':h')
    end
    return host.normalize(host.fn.resolve(path)) .. rest
  end

  out.buf_named = buf_named
  out.bufname = bufname
  out.open_dir = open_dir
  out.open_entry = open_entry
  out.real_path = real_path
  out.rename_moved = rename_moved
  out.scheme_prefix = scheme_prefix
  out.set_name = set_name
  out.show = show
end
