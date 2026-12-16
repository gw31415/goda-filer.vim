-- Duplicate-entry badges, independent of the identity used for a write.
local host = require('goda_filer.host')

return function (out, M, file_buffers)
  -- A session line ID is useful only for entries without a backend ID.
  -- Keep it separate from the identity used for writes.
  local badge_nodes, badges, renamed_badges = {}, {}, {}
  local function set_badge(buf, item)
    badges[buf] = item and item.badge and item or nil
    if host.file_badge then host.file_badge(buf, item and item.name, item and item.badge) end
  end
  local function clear_badge(buf)
    badge_nodes[buf] = nil
    set_badge(buf)
  end

  -- Only match entries actually present in a completed listing. A Ref can
  -- appear or disappear with a sibling, changing the line ID of a survivor.
  local function update_badges(page)
    if not host.file_badge or page.kept then
      return
    end
    local by_key, by_node = {}, {}
    local function add(index, id, buf)
      index[id] = index[id] or {}
      table.insert(index[id], buf)
    end
    for buf in pairs(M._files) do
      local fid = M._file_ids[buf]
      if (not file_buffers.unreadable_selection[buf] or badges[buf]) and fid and fid.key then
        local ids = by_key[fid.key] or {}
        by_key[fid.key] = ids
        add(ids, fid.id, buf)
      elseif not file_buffers.unreadable_selection[buf] and badge_nodes[buf] then
        add(by_node, badge_nodes[buf], buf)
      end
    end
    -- Only fresh, fully accounted parents can prove absence.
    for _, parent in ipairs(page.complete or {}) do
      for _, saved in pairs(renamed_badges) do
        local item = saved.item
        if item and item.key == parent.key and (item.parent or '') == parent.path then
          saved.absent = true
        end
      end
      for buf, item in pairs(badges) do
        if item.key == parent.key and (item.parent or '') == parent.path then
          item.absent = true
        end
      end
    end
    local function update(line)
      for buf, saved in pairs(renamed_badges) do
        local fid = file_buffers.renamed_ids[buf]
        if fid and fid.key == line.key and fid.id == line.entry_id
          or not line.entry_id and saved.node == line.id then
          saved.item = { name = line.name, badge = line.badge, key = line.key, parent = line.parent }
          saved.absent = nil
        end
      end
      local ids = by_key[line.key]
      local matches = ids and ids[line.entry_id] or not line.entry_id and by_node[line.id]
      if matches then
        for _, buf in ipairs(matches) do
          set_badge(buf, { name = line.name, badge = line.badge, key = line.key, parent = line.parent })
        end
      end
    end
    for _, line in ipairs(page.lines) do update(line) end
    for _, line in ipairs(page.hidden_badges or {}) do update(line) end
    for _, saved in pairs(renamed_badges) do
      if saved.absent then saved.item, saved.absent = nil, nil end
    end
    for buf, item in pairs(badges) do
      if item.absent then set_badge(buf) end
    end
  end

  out.badge_nodes = badge_nodes
  out.badges = badges
  out.clear_badge = clear_badge
  out.renamed_badges = renamed_badges
  out.set_badge = set_badge
  out.update_badges = update_badges
end
