-- The language server's address and attachments to filer buffers.
local config = require('goda_filer.config')
local host = require('goda_filer.host')
local util = require('goda_filer.util')

return function (out, M, rpc)
  -- Where the language server listens ({pipe} or {host, port}, and cmd, the
  -- command that relays a client's stdio to it), false when it cannot be
  -- started.
  local lsp_addr

  -- The URIs the filer buffers are attached by (attach_lsp), by buffer.
  local lsp_uris = {}

  -- The server started, and where it listens (lsp_addr), or nil after a
  -- warning. buf and uri, when given: the server learns the document of buf
  -- (its name now), by which it completes the new lines. The socket is
  -- named by the process of the editor, so it stays where it is when the
  -- Go side is started again.
  local function lsp_server(buf, uri)
    if lsp_addr == false then
      return nil
    end
    local ok, addr = pcall(rpc.req, 'lsp', buf or 0, uri or '', host.fn.getpid())
    if not ok then
      rpc.notify('no language server: ' .. rpc.errmsg(addr), host.levels.WARN)
      lsp_addr = false
      return nil
    end
    lsp_addr = addr
    return addr
  end

  -- Attach buf to the language server of the filer: the problems that keep
  -- the edits from being saved are its diagnostics, and it completes and
  -- describes the labels and the new lines. In Neovim the filer connects
  -- the client "goda-filer" (host.lsp_attach); set it up as any client
  -- (vim.diagnostic.config, LspAttach, where client.name tells it). Any
  -- editor: User GodaFilerLspAttach, data {buf, uri, cmd, pipe or host and
  -- port}, for a client of the user's own (the document is uri, the name of
  -- buf, as it is). Not with g:goda_filer_lsp false.
  local function attach_lsp(buf)
    if not config.get('lsp') then
      return
    end
    local name = host.buf_name(buf)
    if not util.startswith(name, M._scheme) and M._spec_of_name(name) then
      -- An old name (goda-filer://{spec}), named the new way right after
      -- (read_in): its spec may make no URI, which a client cannot take.
      return
    end
    local uri = host.buf_uri(buf)
    local addr = lsp_server(buf, uri)
    if not addr then
      return
    end
    host.lsp_attach(buf, addr)
    lsp_uris[buf] = uri
    host.fire_user('GodaFilerLspAttach', {
      buf = buf, uri = uri, cmd = addr.cmd, pipe = addr.pipe, host = addr.host, port = addr.port
    })
  end

  -- Detach buf from the language server (before its name changes, or as it
  -- goes): User GodaFilerLspDetach, data {buf, uri}, the URI it was attached
  -- by.
  local function detach_lsp(buf)
    host.lsp_detach(buf)
    local uri = lsp_uris[buf]
    if uri then
      lsp_uris[buf] = nil
      host.fire_user('GodaFilerLspDetach', { buf = buf, uri = uri })
    end
  end

  -- The language server of the filer for a client of the user's own (any
  -- editor): {cmd, pipe or host and port, scheme, filetypes}, the server
  -- started; nil after a warning when it cannot be (or g:goda_filer_lsp is
  -- false). cmd relays the client's stdio to the server; the documents are
  -- the filer buffers, by their names as they are (scheme "goda-filer").
  -- goda_filer#lsp_info() in Vim script.
  function out.lsp_info()
    if not config.get('lsp') then
      return nil
    end
    local addr = lsp_server()
    if not addr then
      return nil
    end
    return {
      cmd = addr.cmd, pipe = addr.pipe, host = addr.host, port = addr.port,
      scheme = 'goda-filer', filetypes = { 'goda_filer' },
    }
  end

  out.attach_lsp = attach_lsp
  out.detach_lsp = detach_lsp
  out.has_uri = function (buf) return lsp_uris[buf] ~= nil end
  out.reset = function () lsp_addr = nil end
end
