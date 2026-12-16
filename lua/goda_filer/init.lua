-- goda-filer.vim: edit directories as buffers, on goda.vim.
-- See :help goda-filer. Names beginning with '_' are internal; some
-- are called by the plugin's Vim script or come from the Go host.

local host = require('goda_filer.host')

local M = {}

-- The tables are allocated before binding any module. The callbacks for
-- an open, a save or a host restart can then call back into another role
-- without a cyclic require or relying on the loading order of modules.
local parts = {
  host_session = {},
  rpc = {},
  listing = {},
  lsp_attach = {},
  file_badges = {},
  buffer_setup = {},
  session = {},
  buffer_state = {},
  directory = {},
  tree = {},
  save_plan = {},
  file_buffers = {},
}

M._scheme = 'goda-filer:///'

-- The result of M[name](...) and its error, as a list for Vim script
-- (autoload/goda_filer.vim): {buf or v:null, error or ''}.
function M._both(name, ...)
  local b, err = M[name](...)
  return { b == nil and host.NIL or b, err or '' }
end

require('goda_filer.host_session')(
  parts.host_session,
  M,
  parts.file_badges,
  parts.buffer_state,
  parts.listing,
  parts.lsp_attach,
  parts.rpc,
  parts.save_plan
)
require('goda_filer.rpc')(parts.rpc, M, parts.host_session)
require('goda_filer.listing')(
  parts.listing,
  M,
  parts.file_badges,
  parts.buffer_setup,
  parts.buffer_state,
  parts.directory,
  parts.host_session,
  parts.lsp_attach,
  parts.rpc,
  parts.save_plan,
  parts.session,
  parts.tree
)
require('goda_filer.lsp_attach')(parts.lsp_attach, M, parts.rpc)
require('goda_filer.badges')(parts.file_badges, M, parts.file_buffers)
require('goda_filer.buffer_setup')(
  parts.buffer_setup,
  parts.buffer_state,
  parts.host_session,
  parts.listing,
  parts.lsp_attach,
  parts.rpc,
  parts.save_plan,
  parts.tree
)
require('goda_filer.session')(
  parts.session,
  M,
  parts.buffer_state,
  parts.directory,
  parts.file_buffers,
  parts.host_session,
  parts.rpc
)
require('goda_filer.buffer_state')(parts.buffer_state, parts.host_session, parts.listing, parts.rpc)
require('goda_filer.directory')(
  parts.directory,
  M,
  parts.buffer_state,
  parts.file_buffers,
  parts.listing,
  parts.lsp_attach,
  parts.rpc
)
require('goda_filer.tree')(
  parts.tree,
  M,
  parts.file_badges,
  parts.buffer_state,
  parts.directory,
  parts.host_session,
  parts.listing,
  parts.rpc
)
require('goda_filer.save_plan')(
  parts.save_plan,
  M,
  parts.buffer_setup,
  parts.buffer_state,
  parts.directory,
  parts.host_session,
  parts.listing,
  parts.rpc
)
require('goda_filer.file_buffers')(
  parts.file_buffers,
  M,
  parts.file_badges,
  parts.buffer_setup,
  parts.buffer_state,
  parts.directory,
  parts.rpc
)

M._action_names = parts.tree.action_names
M._bufs = parts.buffer_state.bufs
M._file_ids = parts.file_buffers.file_ids
M._files = parts.file_buffers.files
M._host_gone = parts.host_session.host_gone
M._quietly = parts.rpc.quietly

function M._adopted(buf, root)
  return parts.listing.adopted(buf, root)
end

function M._applied(id, res, err)
  return parts.save_plan.applied(id, res, err)
end

function M._file_read(name, cmdarg)
  return parts.file_buffers.file_read(name, cmdarg)
end

function M._indent(lnum)
  return parts.tree.indent(lnum)
end

function M._listed(seq, res, err)
  return parts.listing.listed(seq, res, err)
end

function M._listed_part(seq, p)
  return parts.listing.listed_part(seq, p)
end

function M._local_to_backend(ops)
  return parts.file_buffers.local_to_backend(ops)
end

function M._marks(updates)
  return parts.listing.marks(updates)
end

function M._problems(buf)
  return parts.buffer_state.problems(buf)
end

function M._progress(id, done, total, op)
  return parts.save_plan.progress(id, done, total, op)
end

function M._read(buf)
  return parts.file_buffers.read(buf)
end

function M._rehost()
  return parts.host_session.rehost()
end

function M._rename_buffers(ops)
  return parts.save_plan.rename_buffers(ops)
end

function M._rename_files(ops)
  return parts.file_buffers.rename_files(ops)
end

function M._require_origin_binding(buf, spec)
  return parts.file_buffers.require_origin_binding(buf, spec)
end

function M._restore(state)
  return parts.session.restore(state)
end

function M._selected_origin(buf, spec)
  return parts.file_buffers.selected_origin(buf, spec)
end

function M._session_state()
  return parts.session.session_state()
end

function M._spec_of_name(name)
  return parts.directory.spec_of_name(name)
end

function M._states(buf)
  return parts.buffer_state.states(buf)
end

function M._vias(vias)
  return parts.session.vias(vias)
end

function M._write(buf, name, l1, l2, append)
  return parts.file_buffers.write(buf, name, l1, l2, append)
end

function M.cancel()
  return parts.save_plan.cancel()
end

function M.entries(buf)
  return parts.buffer_state.entries(buf)
end

function M.entry(buf, lnum)
  return parts.buffer_state.entry(buf, lnum)
end

function M.info(buf)
  return parts.buffer_state.info(buf)
end

function M.label(buf, lnum)
  return parts.buffer_state.label(buf, lnum)
end

function M.lsp_info()
  return parts.lsp_attach.lsp_info()
end

function M.open(spec, opts)
  return parts.directory.open(spec, opts)
end

function M.open_file(spec, opts)
  return parts.file_buffers.open_file(spec, opts)
end

function M.resolve(spec)
  return parts.rpc.resolve(spec)
end

function M.run(name, buf)
  return parts.tree.run(name, buf)
end

function M.saving()
  return parts.save_plan.saving()
end

function M.set_label(buf, lnum, text)
  return parts.buffer_state.set_label(buf, lnum, text)
end

function M.status()
  return parts.save_plan.status()
end

return M
