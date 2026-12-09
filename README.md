# goda-filer.vim

An editable filer for Neovim and Vim.

English | [日本語](README.ja.md)

![Demo](assets/demo.gif)

## Features

- Work on files, and on other trees, by editing text
- Works in both Vim and Neovim
- Several buffers at once, and a tree view
- Extensible backends
  - The local file system (the default, with the trash; everything below is a built-in plugin to add in the configuration)
  - [rclone](https://rclone.org) remotes
    - Google Drive, S3, SFTP, WebDAV and the other storage rclone supports
    - Reading archive files (zip, squashfs; with rclone's `archive` backend imported)
    - Moving and copying between local and remote
  - Git
    - Editing the Git log (rebase)
    - Editing the staging area
    - Browsing files as of a given rev
- Mounting any backend with FUSE or NFS (for an example `gx` that opens through a mount, see `:help goda-filer-mount`)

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

| Edit | Result |
|---|---|
| Rewrite a name | Rename |
| Add a line (a trailing `/` makes a directory) | Create |
| Delete a line | Delete |
| `dd`, then `p` elsewhere | Move |
| `yy`, then `p` elsewhere | Copy |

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
