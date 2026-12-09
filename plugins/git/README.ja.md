# git

[goda-filer.vim](../../README.ja.md) の組み込みプラグイン。Git の作業ツリーにあるファイルの名前の横に、変更・追加・未追跡などの印を出します。

[English](README.md) | 日本語

## 特徴

- `git status` の状態を 1 文字の印で表示
- ディレクトリには中の変更の印を表示
- 一覧の表示を待たせない（印は後から付く）

## 設定

設定のモジュールの `main.go` で `Markers` に入れます。既定の [`config/main.go`](../../config/main.go) には入っていません。

```go
import "github.com/gw31415/goda-filer.vim/plugins/git"

opts := godafiler.Options{
	Markers: []plugins.Marker{git.New()},
}
```

## ドキュメント

`:help goda-filer-git`（日本語は `:help goda-filer-git@ja`）を参照してください。
