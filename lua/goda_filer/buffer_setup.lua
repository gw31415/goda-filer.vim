-- The editor options and autocommands of a filer buffer.
local host = require('goda_filer.host')
local view = require('goda_filer.view')

return function (out, buffer_state, host_session, listing, lsp_attach, rpc, save_plan, tree)
  -- Set the filetype of buf in a window that shows it, as :edit does: a
  -- buffer read while hidden (open() reads before it shows) gets it when it
  -- is first shown, so that the setlocal of an ftplugin is of that window
  -- and not of the window that Neovim makes for an autocommand.
  local function set_filetype(buf, ft, again)
    if host.bo[buf].filetype == ft then
      -- (:edit keeps 'filetype' and clears the syntax items, which hide the
      -- IDs in Vim)
      local syn = host.bo[buf].syntax
      if again and syn ~= '' then
        host.bo[buf].syntax = syn
      end
      return
    end
    if #host.fn.win_findbuf(buf) > 0 then
      host.bo[buf].filetype = ft
      return
    end
    host.autocmd('BufWinEnter', {
      group = host.augroup('goda_filer_filetype_' .. buf),
      buffer = buf,
      once = true,
      callback = function ()
        if host.bo[buf].filetype ~= ft then
          host.bo[buf].filetype = ft
        end
      end
    })
  end

  -- The options of a filer buffer. :bdelete clears those that are not
  -- set when it is read again (filetype, so the syntax that hides the IDs).
  local function buffer_options(buf, again)
    host.bo[buf].buftype = 'acwrite'
    host.bo[buf].bufhidden = 'hide'
    host.bo[buf].swapfile = false
    -- The IDs mean nothing in another session.
    host.bo[buf].undofile = false
    set_filetype(buf, 'goda_filer', again)
  end

  -- The name the buffer was written to (:write name), when it is not the
  -- buffer's own: a write of the text elsewhere, which the filer does not
  -- save. nil for the buffer's own name.
  -- An error of a write command, told as Vim tells one (no Lua traceback):
  -- the buffer stays modified, so :wq does not quit.
  local function write_error(e)
    local msg = tostring(e):gsub('^goda%-filer: ', '')
    host.echo('goda-filer: ' .. msg, { history = true, error = true })
  end

  local function written_elsewhere(buf)
    local afile = host.fn.expand('<afile>')
    if afile == '' then
      return nil
    end
    local name = host.buf_name(buf)
    if afile == name or host.fn.fnamemodify(afile, ':p') == host.fn.fnamemodify(name, ':p') then
      return nil
    end
    return afile
  end

  -- Filer buffers with on_bytes attached: buf -> true.
  -- again: read in a buffer that was not a filer buffer (a file of the same
  -- name): its syntax is set again (buffer_options).
  local function setup_buffer(buf, again)
    buffer_options(buf, again)
    buffer_state.watch(buf)
    local group = host.augroup('goda_filer_buf_' .. buf)
    -- :edit reads the disk again, unless there are edits; :edit! drops them.
    host.autocmd('BufReadCmd', {
      group = group,
      buffer = buf,
      callback = function ()
        if not buffer_state.bufs[buf] then
          return
        end
        -- Not read yet (it was being opened): read it from the start.
        if not buffer_state.bufs[buf].opened then
          local st = buffer_state.bufs[buf]
          st.unloaded = nil
          -- (The entry it was entered by kept: load keeps one that a session
          -- gave and that waits for the listing.)
          listing.load(buf, st.spec, 'reload', nil, not st.adopt and st.via or nil)
          return
        end
        -- Read again after :bdelete: the text and its edits are gone.
        if buffer_state.bufs[buf].unloaded then
          buffer_state.bufs[buf].unloaded = nil
          buffer_options(buf, true)
          listing.reload(buf, 'reload')
          lsp_attach.attach_lsp(buf)
          return buffer_state.recolor_later()
        end
        buffer_state.update_modified(buf)
        if host.v.cmdbang == 1 or not host.bo[buf].modified then
          listing.reload(buf, 'reload')
          buffer_state.recolor_later()
        end
      end
    })
    host.autocmd({ 'FileWriteCmd', 'FileAppendCmd' }, {
      group = group,
      buffer = buf,
      callback = function (ev)
        write_error(('a filer buffer is saved with :write, not written to %s'):format(ev.match))
      end
    })
    host.autocmd('BufWriteCmd', {
      group = group,
      buffer = buf,
      callback = function ()
        local other = written_elsewhere(buf)
        if other then
          return write_error(('a filer buffer is saved with :write, not written to %s'):format(other))
        end
        local st = buffer_state.bufs[buf]
        local now = host.buf_name(buf)
        if st and st.name and st.name ~= now then
          -- :saveas, or :file then :write: the name is not what the filer
          -- read. The buffer gets its name back (:saveas left the old name
          -- to an unread buffer: wiped).
          host.buf_call(buf, function ()
            host.cmd('keepalt file ' .. host.fn.fnameescape(st.name))
          end)
          for _, b in ipairs(host.list_bufs()) do
            if b ~= buf and host.buf_name(b) == st.name and not host.buf_loaded(b) then
              host.wipe_buf(b)
            end
          end
          return write_error(('a filer buffer is saved under its own name, not as %s (named back)'):format(now))
        end
        if st and listing.loading[buf] then
          -- Saved once it is read (what is not read yet is not in it).
          buffer_state.update_modified(buf)
          if host.bo[buf].modified then
            return save_plan.wait_save(buf)
          end
        end
        local ok, e = pcall(save_plan.save)
        if not ok then
          write_error(e)
        end
      end
    })
    host.autocmd({ 'TextChanged', 'TextChangedI', 'TextChangedP' }, {
      group = group,
      buffer = buf,
      callback = function () view.decorate_later(buf, buffer_state.bufs[buf]) end
    })
    host.autocmd({ 'TextChanged', 'InsertLeave' }, {
      group = group,
      buffer = buf,
      callback = function (ev)
        if ev.event == 'TextChanged' then
          buffer_state.reindent_put(buf)
        end
        buffer_state.keep_ids(buf, ev.event == 'InsertLeave')
        tree.reopen(buf)
        buffer_state.settle(buf)
        buffer_state.update_modified(buf)
        buffer_state.recolor_later()
      end
    })
    -- Keep the cursor off the hidden ID, so that an edit starts at the name.
    host.autocmd({ 'CursorMoved', 'CursorMovedI', 'InsertEnter' }, {
      group = group,
      buffer = buf,
      callback = function (ev)
        local lnum, col = host.cursor(0)
        -- The cursor line before a change (as long as no line came or went).
        local st = buffer_state.bufs[buf]
        if st and st.prev and #st.prev == host.line_count(buf) then
          st.cur = lnum
        end
        local line = host.current_line()
        local p = view.parse(line)
        if p.id and col < p.col then
          host.set_cursor(0, lnum, p.col)
          if ev.event == 'InsertEnter' then
            -- I, gI, 0i: insert at the name (and not back where it was).
            host.v.char = 'k'
          end
        end
      end
    })
    host.autocmd('BufHidden', {
      group = group,
      buffer = buf,
      callback = function ()
        buffer_state.update_modified(buf)
      end
    })
    host.autocmd('BufUnload', {
      group = group,
      buffer = buf,
      callback = function ()
        if buffer_state.bufs[buf] then
          buffer_state.bufs[buf].unloaded = true
        end
        host.schedule(buffer_state.recolor)
      end
    })
    host.autocmd('BufWipeout', {
      group = group,
      buffer = buf,
      callback = function ()
        buffer_state.bufs[buf] = nil
        listing.drop_lists(buf)
        listing.loading[buf] = nil
        save_plan.waiting[buf] = nil
        -- (A client stopped later would touch it: vim.lsp of Neovim 0.11
        -- resets the options of every buffer it had, gone or not.)
        lsp_attach.detach_lsp(buf)
        if not host_session.state.saving then
          pcall(rpc.req, 'close', buf)
        end
        host.schedule(buffer_state.recolor)
      end
    })
    host.autocmd('BufWinEnter', {
      group = group,
      buffer = buf,
      callback = function () view.window_options(host.current_win()) end
    })
  end

  -- A filer buffer that cannot be read (any more) is not one: nothing in it
  -- is written anywhere, and :edit (the BufReadCmd of goda-filer://) tries
  -- again.
  local function unreadable(buf)
    buffer_state.bufs[buf] = nil
    pcall(host.del_augroup, 'goda_filer_buf_' .. buf)
    host.bo[buf].buftype = 'nofile'
    host.bo[buf].modifiable = false
  end

  out.setup_buffer = setup_buffer
  out.unreadable = unreadable
  out.write_error = write_error
end
