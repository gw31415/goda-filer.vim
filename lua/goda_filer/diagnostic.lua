-- How the problems that keep the edits from being saved (two lines of one
-- path, a line under a file, ...) are shown while you edit. The Go side
-- finds them (check, and plan for what only the backend knows) as a list in
-- the shape of LSP diagnostics; this side only draws it, in the mode of
-- g:goda_filer_diagnostics (config.lua):
--
--   'diagnostic'  vim.diagnostic, in the namespace "goda_filer": ]d [d,
--                 signs, virtual text, the float, setloclist, Trouble,
--                 as vim.diagnostic.config() sets them.
--   'lsp'         a language server of the plugin's own, in this process
--                 (vim.lsp.start with a function as cmd), named
--                 "goda-filer": the same, through the LSP client, and what
--                 is attached to an LSP client (LspAttach) is attached to the
--                 filer buffers too.
--   'none'        nothing: :write still refuses, with the message.
local config = require('goda_filer.config')

local M = {}

M.ns = vim.api.nvim_create_namespace('goda_filer')

local severity = { 'ERROR', 'WARN', 'INFO', 'HINT' }

local function diag_items(buf, probs)
  local out = {}
  for _, p in ipairs(probs) do
    table.insert(out, {
      bufnr = buf,
      lnum = p.line,
      col = p.col,
      end_lnum = p.line,
      end_col = p.end_col,
      severity = vim.diagnostic.severity[severity[p.severity] or 'ERROR'],
      source = 'goda-filer',
      code = p.code,
      message = p.message,
      user_data = { related = p.related },
    })
  end
  return out
end

local function range(line, col, end_col)
  return { start = { line = line, character = col }, ['end'] = { line = line, character = end_col } }
end

local function lsp_items(probs)
  local out = {}
  for _, p in ipairs(probs) do
    local related
    for _, r in ipairs(p.related or {}) do
      if vim.api.nvim_buf_is_valid(r.buf) then
        related = related or {}
        table.insert(related, {
          location = { uri = vim.uri_from_bufnr(r.buf), range = range(r.line, r.col, r.end_col) },
          message = r.message,
        })
      end
    end
    table.insert(out, {
      range = range(p.line, p.col, p.end_col),
      severity = p.severity,
      source = 'goda-filer',
      code = p.code,
      message = p.message,
      relatedInformation = related,
    })
  end
  return out
end

-- The language server, in this process. It answers initialize and
-- shutdown, asks for no text (the Go side has it already), and sends
-- textDocument/publishDiagnostics when told to.
local server = {}

local function cmd(dispatchers)
  server.dispatchers = dispatchers
  local closing = false
  local id = 0
  return {
    request = function(method, _, callback)
      id = id + 1
      if method == 'initialize' then
        callback(nil, {
          capabilities = { positionEncoding = 'utf-8', textDocumentSync = 0 },
          serverInfo = { name = 'goda-filer' },
        })
      elseif method == 'shutdown' then
        callback(nil, vim.NIL)
      else
        callback({ code = -32601, message = 'goda-filer: no ' .. method })
      end
      return true, id
    end,
    notify = function(method)
      if method == 'exit' then
        closing = true
        server.dispatchers = nil
        dispatchers.on_exit(0, 0)
      end
      return true
    end,
    is_closing = function()
      return closing
    end,
    terminate = function()
      closing = true
    end,
  }
end

-- The client of the server, attached to buf (started when there is none).
local function attach(buf)
  return vim.lsp.start({
    name = 'goda-filer',
    cmd = cmd,
    offset_encoding = 'utf-8',
  }, {
    bufnr = buf,
    reuse_client = function(client, conf)
      return client.name == conf.name
    end,
  })
end

local function publish(buf, probs)
  if server.dispatchers then
    server.dispatchers.notification('textDocument/publishDiagnostics', {
      uri = vim.uri_from_bufnr(buf),
      diagnostics = lsp_items(probs),
    })
  end
end

local by_lsp = {} -- buf -> true: shown through the server

-- Show the problems of the filer buffers: buf -> list (empty: none), for
-- every filer buffer, in the mode of g:goda_filer_diagnostics.
function M.show(by_buf)
  local mode = config.get('diagnostics')
  for buf, probs in pairs(by_buf) do
    if mode == 'diagnostic' then
      vim.diagnostic.set(M.ns, buf, diag_items(buf, probs))
    else
      vim.diagnostic.reset(M.ns, buf)
    end
    if mode == 'lsp' then
      if attach(buf) then
        by_lsp[buf] = true
        publish(buf, probs)
      end
    elseif by_lsp[buf] then
      by_lsp[buf] = nil
      publish(buf, {})
    end
  end
end

-- The namespace the diagnostics are in, for vim.diagnostic.config() and
-- the like: "goda_filer" ('diagnostic'), the server's ('lsp', once it has
-- started), or nil ('none').
function M.namespace()
  local mode = config.get('diagnostics')
  if mode == 'diagnostic' then
    return M.ns
  elseif mode == 'lsp' then
    local c = vim.lsp.get_clients({ name = 'goda-filer' })[1]
    return c and vim.lsp.diagnostic.get_namespace(c.id)
  end
end

return M
