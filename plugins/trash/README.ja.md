# trash

[goda-filer.vim](../../README.ja.md) の組み込みプラグイン。保存で消すローカルのファイルを、消さずにゴミ箱へ移します。

[English](README.md) | 日本語

## 特徴

- macOS は `~/.Trash`、ほかは freedesktop.org のゴミ箱（`$XDG_DATA_HOME/Trash`）
- マウントの中で消したファイルも同じゴミ箱へ

## 設定

設定のモジュールの `main.go` で `Trashes` に入れます。既定の [`config/main.go`](../../config/main.go) には入っていません。入れないと、消したファイルはゴミ箱に行かずに消えます。

```go
import "github.com/gw31415/goda-filer.vim/plugins/trash"

opts := godafiler.Options{
	Trashes: []plugins.Trash{trash.New()},
}
mount.Run(opts.Backends, opts.Trashes...) // マウントにも使うとき
```

## ドキュメント

`:help goda-filer-trash`（日本語は `:help goda-filer-trash@ja`）を参照してください。
