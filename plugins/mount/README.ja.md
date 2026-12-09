# mount

[goda-filer.vim](../../README.ja.md) の組み込みプラグイン。ファイラの項目をローカルにマウントし、リモートやコミットの中のファイルも OS のアプリで開けるようにします。

[English](README.md) | 日本語

## 特徴

- Linux は FUSE、macOS は NFS（root の権限は不要）
- いつ外すかを指定（Neovim の終了時、使われなくなってから一定時間後など）
- マウントの一覧（`mounts:`）で確認・取り外し

## 使い方

`gx` で、ローカルのパスの無い項目もマウントして開く設定例です。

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

## 設定

設定のモジュールの `main.go` で `mount.Run` を呼びます。既定の [`config/main.go`](../../config/main.go) には入っていません。

```go
import "github.com/gw31415/goda-filer.vim/plugins/mount"

Backends: map[string]backend.Opener{
	"mounts": mount.ListOpener(), // マウントの一覧
},

mount.Run(opts.Backends, opts.Trashes...)
```

## ドキュメント

`:help goda-filer-mount`（日本語は `:help goda-filer-mount@ja`）を参照してください。
