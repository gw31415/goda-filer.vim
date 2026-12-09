-- The plugin API of goda-filer.vim, the Lua side. It has the shape of the
-- Go side (package plugins): a plugin has a name, an order and the
-- capabilities it has, and the filer asks the plugins that have one.
--
-- A plugin is a Lua file lua/goda_filer/plugins/{name}.lua anywhere on
-- 'runtimepath' (in a plugin's repository, or in the user's config), which
-- returns a table:
--
--   order       a number, the lower asked first (0 when left out; then by
--               name)
--   icon        function(entry) -> text, highlight group: the icon of an
--               entry ({name, dir, open, type, kind, link, exec, label,
--               root}); nil or '' to leave it to the next. An error is
--               told once.
--   highlights  {group = group to link to}: highlight groups the plugin
--               uses (those its Go side names in its marks), defined as
--               defaults (:highlight default link)
--
-- The filer finds them when it needs them, and again when 'runtimepath'
-- changes (a plugin loaded lazily): no setup(), nothing to call at
-- startup. Of two files with one name, the first on 'runtimepath' is used,
-- as Vim does for its runtime files.
--
-- What a plugin does for each buffer (maps, a preview) needs no
-- capability: a FileType goda_filer autocmd or an ftplugin, with the
-- public functions of require('goda_filer') (:help goda-filer-functions).
local host = require('goda_filer.host')

local M = {}

local cache = { rtp = nil, list = {} }
local failed = {}

-- The plugins, in order: {name, order, ...capabilities}.
function M.list()
  local rtp = host.o.runtimepath
  if cache.rtp == rtp then
    return cache.list
  end
  local list, seen = {}, {}
  for _, file in ipairs(host.get_runtime_file('lua/goda_filer/plugins/*.lua', true)) do
    local name = host.fn.fnamemodify(file, ':t:r')
    if not seen[name] then
      seen[name] = true
      local ok, p = pcall(require, 'goda_filer.plugins.' .. name)
      if ok and type(p) == 'table' then
        local q = {}
        for k, v in pairs(p) do
          q[k] = v
        end
        q.name, q.order = name, tonumber(p.order) or 0
        list[#list + 1] = q
      elseif not failed[name] then
        failed[name] = true
        host.notify('goda-filer: the plugin ' .. name .. ' did not load: ' .. tostring(p), host.levels.WARN)
      end
    end
  end
  table.sort(list, function(a, b)
    if a.order ~= b.order then
      return a.order < b.order
    end
    return a.name < b.name
  end)
  cache.rtp, cache.list = rtp, list
  return list
end

-- The plugins that have the capability cap, in order.
function M.with(cap)
  local out = {}
  for _, p in ipairs(M.list()) do
    if type(p[cap]) == 'function' then
      out[#out + 1] = p
    end
  end
  return out
end

return M
