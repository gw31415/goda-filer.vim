# gitstatus

[goda-filer.vim](../../README.ja.md) の組み込みプラグイン。Git の作業ツリーの変更を一覧で開き、行の文字を書き換えてステージング領域を編集します。

[English](README.md) | 日本語

## 特徴

- `git status --short` と同じ 2 文字の一覧
- 文字の書き換えでステージ・ステージの取り消し
- 行を消して変更を破棄（取り消せないので、いつも確認）

## 使い方

```vim
edit goda-filer:///gitstatus:~/src/proj
```

| 編集            | 結果                   |
| --------------- | ---------------------- |
| `.M` を `M.` に | ステージ               |
| `M.` を `.M` に | ステージの取り消し     |
| `.M` を `..` に | 作業ツリーの変更を破棄 |
| 行を消す        | HEAD に戻す            |

`:w` で保存します。

## 設定

設定のモジュールの `main.go` で `Backends` に入れます。既定の [`config/main.go`](../../config/main.go) には入っていません。

```go
import "github.com/gw31415/goda-filer.vim/plugins/gitstatus"

Backends: map[string]backend.Opener{
	"gitstatus": gitstatus.Opener(),
},
```

## ドキュメント

`:help goda-filer-gitstatus`（日本語は `:help goda-filer-gitstatus@ja`）を参照してください。
