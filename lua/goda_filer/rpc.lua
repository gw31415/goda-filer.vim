-- Requests to the Go host and the errors reported for those requests.
local host = require('goda_filer.host')
local util = require('goda_filer.util')

return function (out, M, host_session)
  -- The requests that name a buffer or an entry of the Go side that was
  -- stopped (the others do not need what it knew).
  local of_old = {
    adopt = true,
    apply = true,
    check = true,
    close = true,
    discard = true,
    entries = true,
    entry = true,
    expand = true,
    list = true,
    plan = true,
    render = true,
    root = true
  }

  -- A backend read or write can wait without g:goda#request_timeout.
  local function call(wait, method, args)
    if host_session.host_gone() and of_old[method] then
      error(host_session.restarted, 0)
    end
    if host_session.state.saving and method ~= 'cancel' then
      error('goda-filer: saving, wait for it or cancel it (require("goda_filer").cancel())', 0)
    end
    local ok, res = pcall(host.fn['goda_filer#internal#goda#request'], method, args, wait)
    if ok then
      host_session.state.hosted = true
      return res
    end
    error(res, 0)
  end
  local function req(method, ...)
    return call(false, method, { ... })
  end

  local function req_wait(method, ...)
    return call(true, method, { ... })
  end

  -- The errors of a public function that returns them (quietly()) in place
  -- of telling them.
  local collected

  local function notify(msg, level)
    -- An error thrown by a public function names the plugin already.
    msg = tostring(msg):gsub('^goda%-filer: ', '')
    if collected and (level or 0) >= host.levels.WARN then
      table.insert(collected, msg)
      return
    end
    host.notify('goda-filer: ' .. msg, level or host.levels.INFO)
  end

  -- f(...), with the errors and warnings it would tell returned: its result,
  -- or nil and the first of them.
  local function quietly(f, ...)
    local outer = collected
    collected = {}
    local ok, res = pcall(f, ...)
    local msgs = collected
    collected = outer
    if not ok then
      return nil, (tostring(res):gsub('^goda%-filer: ', ''))
    end
    if res == nil and msgs[1] then
      return nil, msgs[1]
    end
    -- Done, with warnings on the way: those are told.
    for _, m in ipairs(msgs) do
      notify(m, host.levels.WARN)
    end
    return res
  end

  -- The message of an error of a request: what the Go side said, without the
  -- chain of the calls that carried it ("...Error invoking 'filer.read' on
  -- channel 4:", from Neovim 0.12 "...Invoking 'filer.read' on channel 4:").
  local function errmsg(e)
    e = tostring(e)
    e = e:match(".*[Ii]nvoking '[^']*' on channel %d+:%s*(.*)$") or e
    e = e:gsub('^Vim:', ''):gsub('^vim/_editor%.lua:%d+: ', ''):gsub('^Vim%(%a+%):', '')
    -- Where in Vim script it was thrown.
    e = e:gsub('^command line%.%..-, line %d+: ', ''):gsub('^function .-, line %d+: ', '')
    e = util.trim(e):gsub('^goda%-filer: ', '')
    return e
  end

  -- The spec written the one way ("local:~/src" -> "local:/home/me/src"),
  -- and what it names: {spec, dir, local_path, nest} (nest: the spec of the
  -- root an entry holds itself, not opened here; opening spec shows it, or
  -- the root that one holds in turn). nil and
  -- an error when it cannot be opened. A spec always names its backend
  -- ("domain:path").
  function out.resolve(spec)
    local ok, out = pcall(req_wait, 'resolve', spec or '')
    if not ok then
      return nil, errmsg(out)
    end
    return out
  end

  local function resolve(spec)
    local r, err = M.resolve(spec)
    if not r then
      notify(err, host.levels.ERROR)
    end
    return r
  end

  local function warn(msg)
    notify(msg, host.levels.WARN)
  end

  out.errmsg = errmsg
  out.notify = notify
  out.quietly = quietly
  out.req = req
  out.req_wait = req_wait
  out.resolve_or_notify = resolve
  out.warn = warn
end
