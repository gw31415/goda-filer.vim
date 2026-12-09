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
local function map(lhs, rhs, desc)
  vim.keymap.set('n', lhs, rhs, { buffer = true, nowait = true, desc = desc })
end

map('g.', '<Plug>(goda-filer-toggle-hidden)', 'goda-filer: hidden files')
-- local: <-> gitstatus:, gittree: <-> gitdiff:
map('gs', function() require('filer_git').toggle() end, 'goda-filer: Git view')

-- gitstatus: < stages, > unstages (operators; << and >> for one line)
if require('filer_git').is_git(vim.api.nvim_get_current_buf()) then
  local git = require('filer_git')
  local function op(lhs, fn, desc)
    vim.keymap.set({ 'n', 'x' }, lhs, fn, { buffer = true, expr = true, desc = desc })
    vim.keymap.set('n', lhs .. lhs, function() return fn() .. '_' end, { buffer = true, expr = true, desc = desc })
  end
  op('<', git.stage, 'goda-filer: stage')
  op('>', git.unstage, 'goda-filer: unstage')
end
```

`filer_git` (the `gs` toggle and the `<` / `>` operators) is in [demo/nvim/lua/filer_git.lua](demo/nvim/lua/filer_git.lua), with [demo/nvim/lua/operator.lua](demo/nvim/lua/operator.lua). The whole configuration of the video is in [demo/](demo/README.md).

</details>

## Features

- Work on files, and on other trees, by editing text
- Works in both Vim and Neovim
- Several buffers at once, and a tree view
- Extensible backends
  - The local file system (the default configuration)
- Built-in plugins (only trash is in the default; add the others in the [configuration](#configuring-the-goda-filer-plugins))
  - [rclonefs](plugins/rclonefs/README.md): rclone remotes (Google Drive, S3, SFTP and more)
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

Call `goda_filer#open`, or use `:edit goda-filer://...`.

1. With `goda_filer#open`

```vim
call goda_filer#open('local:~/src')          " A local directory
call goda_filer#open('rclone:gdrive:docs')   " An rclone remote (rclonefs)
call goda_filer#open('gitstatus:~/src/proj') " Git status (gitstatus)
```

2. With `:edit goda-filer://...`

```vim
edit goda-filer://local:~/src
edit goda-filer://rclone:gdrive:docs
edit goda-filer://gitstatus:~/src/proj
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
			"gd":        rclonefs.Opener(),  // gd:gdrive:docs (renamed from rclone)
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

## Documentation

See `:help goda-filer` (in Japanese, `:help goda-filer@ja`).

## License

Apache-2.0
