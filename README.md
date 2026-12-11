# goda-filer.vim

An editable filer for Neovim and Vim.

English | [日本語](README.ja.md)

![Demo](assets/demo.gif)

[Watch it as a video (MP4)](assets/demo.mp4)

\* In the video, `g.` [0:26], `gs` [2:06, 2:54] and `<<` [2:16] are the user's own custom maps. goda-filer itself maps only `<CR>`, `-`, `gx` and the `z` keys.

<details>
<summary>The custom maps in the video</summary>

```lua
-- after/ftplugin/goda_filer.lua
local filer = require('goda_filer')
local buf = vim.api.nvim_get_current_buf()
local function map(lhs, rhs)
  vim.keymap.set('n', lhs, rhs, { buffer = true, nowait = true })
end

-- g. shows or hides hidden files.
map('g.', '<Plug>(goda-filer-toggle-hidden)')

-- gs switches local: <-> gitstatus: and gittree: <-> gitdiff: by
-- rewriting the domain of the spec.
map('gs', function()
  local info = filer.info()
  local domain, rest = (info and info.spec or ''):match('^(%w+):(.*)$')
  local other = { gittree = 'gitdiff', gitdiff = 'gittree', ['local'] = 'gitstatus' }
  if other[domain] then
    filer.open(other[domain] .. ':' .. rest)
  elseif domain == 'gitstatus' then -- gitstatus:/top:sub/dir
    local top, sub = rest:match('^([^:]*):?(.*)$')
    filer.open('local:' .. (sub == '' and top or top .. '/' .. sub))
  end
end)

-- In gitstatus:, < stages and > unstages: operators (<<, >>, <ip, Visual
-- <) that only rewrite the two status letters (XY). :w runs git.
if (filer.info(buf) or {}).domain == 'gitstatus' then
  local function stage(x, y)
    if x == '?' and y == '?' then return 'A.' end
    if x == 'U' or y == 'U' then return 'M.' end
    if y ~= '.' then return (x ~= '.' and x or y) .. '.' end
  end
  local function unstage(x, y)
    if x == '.' or x == '?' or x == 'U' or y == 'U' then return end
    if x == 'A' and y ~= 'D' then return '??' end
    if y == '.' and (x == 'M' or x == 'D' or x == 'T') then y = x end
    return '.' .. y
  end
  local function operator(fn)
    return function()
      _G.GodaFilerLetters = function()
        for lnum = vim.fn.line("'["), vim.fn.line("']") do
          local e, label = filer.entry(buf, lnum), filer.label(buf, lnum)
          local new = e and not e.dir and #label == 2 and fn(label:sub(1, 1), label:sub(2, 2))
          if new then
            filer.set_label(buf, lnum, new)
          end
        end
      end
      vim.o.operatorfunc = 'v:lua.GodaFilerLetters'
      return 'g@'
    end
  end
  for lhs, fn in pairs({ ['<'] = stage, ['>'] = unstage }) do
    vim.keymap.set({ 'n', 'x' }, lhs, operator(fn), { buffer = true, expr = true })
    vim.keymap.set('n', lhs .. lhs, function() return operator(fn)() .. '_' end, { buffer = true, expr = true })
  end
end
```

Paste it as is into `after/ftplugin/goda_filer.lua` of your Neovim config. In the video the Git change list opens with every directory open (`expand_all` on `User GodaFilerRead`, see `docs/behavior.md`). The whole configuration of the video is in [demo/](demo/README.md).

</details>

\* Opening `nvim .` and directories in the filer instead of netrw, and `.zip` files as folders, is also the user's own configuration. goda-filer does not take over `:edit dir` by itself.

<details>
<summary>Opening directories and zip files in the filer, as in the video</summary>

```lua
-- init.lua
-- Directories (nvim ., :edit dir) open in goda-filer, not netrw.
vim.g.loaded_netrwPlugin = 1
-- Neovim 0.13+: its own directory listing (nvim.dir) too.
vim.g.loaded_nvim_dir_plugin = 1
-- .zip and .sqfs open as folders, through rclone's archive backend
-- (needs the rclonefs plugin and rclone's archive backend).
vim.g.loaded_zipPlugin = 1

local function filer_spec(file)
  local path = vim.fn.fnamemodify(file, ':p')
  if vim.fn.isdirectory(path) == 1 then
    return 'local:' .. path
  end
  local ext = (path:match('%.(%w+)$') or ''):lower()
  local archive = ext == 'zip' or ext == 'sqfs'
  if archive and vim.fn.filereadable(path) == 1 then
    return "rclone::archive,remote='" .. path:gsub("'", "''") .. "':"
  end
end

local group = vim.api.nvim_create_augroup('goda_filer_hijack', {})
-- Leave the archive's bytes unread; BufEnter opens it in the filer.
vim.api.nvim_create_autocmd('BufReadCmd', {
  group = group,
  pattern = { '*.zip', '*.ZIP', '*.sqfs', '*.SQFS' },
  callback = function() end,
})
-- Read the filer into the buffer :edit made (replace), so <C-^>
-- and the jump list still work.
vim.api.nvim_create_autocmd('BufEnter', {
  group = group,
  callback = function(a)
    if vim.bo[a.buf].buftype ~= '' or a.file == '' then
      return
    end
    local spec = filer_spec(a.file)
    if not spec then
      return
    end
    vim.schedule(function()
      if vim.api.nvim_get_current_buf() == a.buf then
        require('goda_filer').open(spec, { replace = a.buf })
      end
    end)
  end,
})
```

Paste it as is into `init.lua` of your Neovim config. Directories work with the default build. The `.zip` and `.sqfs` part needs [rclonefs](plugins/rclonefs/README.md) with rclone's `archive` backend imported; without it, leave out the archive lines. See `:help goda-filer-netrw` for how `replace` keeps `<C-^>` and the jump list, and [demo/vim/vimrc](demo/vim/vimrc) for the same in Vim.

</details>

## Features

- Work on files, and on other trees, by editing text
- Works in both Vim and Neovim
- Several buffers at once, and a tree view
- Slow directories read and saves done in the background, without freezing the editor
- Extensible backends
  - The local file system (the default configuration)
- Built-in plugins (only trash is in the default; add the others in the [configuration](#configuring-the-goda-filer-plugins))
  - [rclonefs](plugins/rclonefs/README.md): rclone remotes (Google Drive, S3, SFTP and more) and archives (zip, squashfs)
  - [trash](plugins/trash/README.md): deleted files go to the trash
  - [git](plugins/git/README.md): Git state next to file names
  - [gitstatus](plugins/gitstatus/README.md): edit the staging area
  - [gitlog](plugins/gitlog/README.md): edit the Git log (rebase) and browse past files
  - [mount](plugins/mount/README.md): mount with FUSE or NFS

## Requirements

- Neovim 0.11 or later, or Vim 9.2 or later with `+lua`
- Go 1.26 or later
- [goda.vim](https://github.com/Shougo/goda.vim)
- Linux or macOS

## Installation

- [lazy.nvim](https://github.com/folke/lazy.nvim):

```lua
{
  'gw31415/goda-filer.vim',
  dependencies = { 'Shougo/goda.vim' },
  build = ':call goda_filer#build()',
}
```

- [goda-pm.vim](https://github.com/Shougo/goda-pm.vim) (TOML file):

```toml
[[plugins]]
repo = 'Shougo/goda.vim'

[[plugins]]
repo = 'gw31415/goda-filer.vim'
depends = 'goda.vim'
hook_post_update = 'call goda_filer#build()'
```

- [vim-plug](https://github.com/junegunn/vim-plug):

```vim
Plug 'Shougo/goda.vim'
Plug 'gw31415/goda-filer.vim', { 'do': ':call goda_filer#build()' }
```

With other plugin managers, run `:call goda_filer#build()` after installing and after each update.

## Usage

### Opening a goda_filer buffer

Call `goda_filer#open`, or use `:edit goda-filer:///...`.

1. With `goda_filer#open`

```vim
call goda_filer#open('local:~/src')          " A local directory
call goda_filer#open('rclone:gdrive:docs')   " An rclone remote (rclonefs)
call goda_filer#open('gitstatus:~/src/proj') " Git status (gitstatus)
```

2. With `:edit goda-filer:///...`

```vim
edit goda-filer:///local:~/src
edit goda-filer:///rclone:gdrive:docs
edit goda-filer:///gitstatus:~/src/proj
```

Domains other than `local:` work once their plugins are added.

There is no default mapping or command to open a buffer.

```vim
nnoremap <Leader>e <Cmd>call goda_filer#open('local:' .. getcwd())<CR>
```

### Basic operations

| Edit                                          | Result |
| --------------------------------------------- | ------ |
| Rewrite a name                                | Rename |
| Add a line (a trailing `/` makes a directory) | Create |
| Delete a line                                 | Delete |
| `dd`, then `p` elsewhere                      | Move   |
| `yy`, then `p` elsewhere                      | Copy   |

Save with `:w`.

## Configuration

### Basic settings

```vim
let g:goda_filer_show_hidden = v:true  " Show hidden files too
let g:goda_filer_confirm = v:false     " Do not confirm before saving
```

### Configuring the goda-filer plugins

The default [`config/main.go`](config/main.go) has only `local` and `trash`.

To change them, copy `config/` to `stdpath('config')/goda-filer` (in Vim, `~/.vim/goda-filer`, or `g:goda_filer#config_dir`), remove the last `replace` line from `go.mod`, and run this there:

```sh
go get github.com/gw31415/goda-filer.vim@latest
```

After editing `main.go`, run `:call goda_filer#build()`. The build runs `go mod tidy` first, so the modules of new imports are fetched. An example with every built-in plugin:

```go
func main() {
	opts := godafiler.Options{
		Backends: map[string]backend.Opener{
			"local":     local.Opener(),     // local:~/src
			"rclone":    rclonefs.Opener(),  // rclone:gdrive:docs
			"gitstatus": gitstatus.Opener(), // gitstatus:~/src/proj
			"mounts":    mount.ListOpener(), // mounts:
		},
		Trashes: []plugins.Trash{trash.New()}, // deleted files go to the trash
		Markers: []plugins.Marker{git.New()},
	}
	maps.Copy(opts.Backends, gitlog.Domains{Log: "gitlog", Tree: "gittree", Changes: "gitdiff"}.Openers())
	mount.Run(opts.Backends, opts.Trashes...)
	host.Main(godafiler.Plugin(opts))
}
```

Choose the rclone backends with the `import`s of `main.go`. To add your own backends or icons, see [docs/plugins.md](docs/plugins.md).

### Diagnostics, completion and hover in Vim (coc.nvim)

The diagnostics of edits that cannot be saved, completion and hover come from goda-filer's language server (LSP). In Neovim, goda-filer connects it with the built-in LSP client, with nothing to set up. Vim has no built-in LSP client, so connect it with [coc.nvim](https://github.com/neoclide/coc.nvim).

coc.nvim is needed because it is the only client of Vim that sends the name of a filer buffer (`goda-filer:///local:/home/me`) as the URI of its document as it is. The other clients take a buffer whose name has a scheme for a remote file: they change its URI to `file://` (yegappan/lsp, ALE), or start no server for it (vim-lsp).

```vim
" Register goda-filer's language server with coc.nvim when a filer buffer is first opened
autocmd FileType goda_filer ++once call s:goda_filer_coc()
function! s:goda_filer_coc() abort
  let info = goda_filer#lsp_info()
  if info is v:null
    return
  endif
  call coc#config('languageserver.goda-filer', #{
        \ command: info.cmd[0], args: info.cmd[1:],
        \ filetypes: info.filetypes,
        \ additionalSchemes: [info.scheme]})
endfunction
```

`additionalSchemes` lets coc.nvim give the server documents of a scheme other than `file`. Without coc.nvim, Vim shows no problems. To see the problems alone, `let g:goda_filer_lsp = v:false` shows them after their lines (with no completion or hover). See `:help goda-filer-lsp-clients`.

## Documentation

See `:help goda-filer` (in Japanese, `:help goda-filer@ja`).

For writing Go plugins, see [DEVELOPERS.md](DEVELOPERS.md). The API changes without notice.

## License

Apache-2.0
