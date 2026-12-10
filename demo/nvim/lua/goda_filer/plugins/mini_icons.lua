-- The icons of the Neovim scenes: mini.icons (:help goda-filer-plugins).
-- A commit of gitlog: gets the Git commit glyph.
return {
  icon = function(e)
    if e.kind == 'commit' then
      return '', 'MiniIconsOrange'
    end
    return require('mini.icons').get(e.dir and 'directory' or 'file', e.name)
  end,
}
