# mount

A built-in plugin of [goda-filer.vim](../../README.md). It mounts filer entries locally, so files on remotes or in commits open in the system's applications too.

English | [日本語](README.ja.md)

## Features

- FUSE on Linux, NFS on macOS (no root needed)
- You choose when to unmount (when Neovim exits, after a time unused, and so on)
- Check and unmount from the list of mounts (`mounts:`)

## Usage

An example that makes `gx` mount and open entries with no local path too:

```lua
vim.api.nvim_create_autocmd('FileType', {
  pattern = 'goda_filer',
  callback = function(a)
    vim.keymap.set('n', 'gx', function()
      local e = require('goda_filer').entry()
      if e then
        require('goda_filer.mount').open(e, { root = e.spec, keep = 'nvim' })
      end
    end, { buffer = a.buf })
  end,
})
```

## Setup

Call `mount.Run` in `main.go` of the configuration module. The default [`config/main.go`](../../config/main.go) does not include it.

```go
import "github.com/gw31415/goda-filer.vim/plugins/mount"

Backends: map[string]backend.Opener{
	"mounts": mount.ListOpener(), // the list of mounts
},

mount.Run(opts.Backends, opts.Trashes...)
```

## Documentation

See `:help goda-filer-mount` (Japanese: `:help goda-filer-mount@ja`).
