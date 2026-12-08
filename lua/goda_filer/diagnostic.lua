-- How the problems that keep the edits from being saved (two lines of one
-- path, a line under a file, ...), and the warnings of a backend (which do
-- not), are shown while you edit. The Go side
-- finds them (check, and plan for what only the backend knows) as a list in
-- the shape of LSP diagnostics; this side only draws it, in the mode of
-- g:goda_filer_diagnostics (config.lua):
--
--   'diagnostic'  vim.diagnostic, in the namespace "goda_filer": ]d [d,
--                 signs, virtual text, the float, setloclist, Trouble,
--                 as vim.diagnostic.config() sets them.
--   'none'        nothing: :write still refuses, with the message. Show
--                 them yourself (goda_filer#problems(), User
--                 GodaFilerProblems), or with a Reporter of the Go side (an
--                 LSP server, which any LSP client reaches).
local config = require('goda_filer.config')

local M = {}

M.ns = vim.api.nvim_create_namespace('goda_filer')

local severity = { 'ERROR', 'WARN', 'INFO', 'HINT' }

local function items(buf, probs)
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

-- Show the problems of the filer buffers: buf -> list (empty: none), for
-- every filer buffer, in the mode of g:goda_filer_diagnostics.
function M.show(by_buf)
  local on = config.get('diagnostics') == 'diagnostic'
  for buf, probs in pairs(by_buf) do
    if on then
      vim.diagnostic.set(M.ns, buf, items(buf, probs))
    else
      vim.diagnostic.reset(M.ns, buf)
    end
  end
end

-- The namespace the diagnostics are in, for vim.diagnostic.config() and
-- the like: "goda_filer", or nil in the mode 'none'.
function M.namespace()
  if config.get('diagnostics') == 'diagnostic' then
    return M.ns
  end
end

return M
