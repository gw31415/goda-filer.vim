-- The icons of the Vim scene: vim-nerdfont's glyphs in vim-glyph-palette's
-- colors (mini.icons is for Neovim only). The work is in Vim script,
-- DemoIcon() in ../../../vimrc.
return {
  icon = function(e)
    local r = vim.call('DemoIcon', e.name, e.dir and 1 or 0, e.open and 1 or 0, e.kind or '')
    local glyph, group = r:match('^(.-)\t(.*)$')
    return glyph, group
  end,
}
