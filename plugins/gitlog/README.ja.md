# gitlog

[goda-filer.vim](../../README.ja.md) の組み込みプラグイン。Git の履歴をコミットの一覧として開き、編集して履歴を書き換えます。

[English](README.md) | 日本語

## 特徴

- コミットの一覧（`gitlog:`）、コミットのツリー（`gittree:`）、変わったファイル（`gitdiff:`）
- 並べ替え・件名の書き換え・fixup・コミットの削除（`git rebase -i` と同じこと）
- 変更を別のコミットへ移動
- 特定の rev 時点のファイルの閲覧

## 使い方

```vim
edit goda-filer://gitlog:~/src/proj
edit goda-filer://gittree:~/src/proj:main
```

保存の前にはいつも確認が出ます。書き換える前の HEAD は `ORIG_HEAD` に残るので、`git reset --keep ORIG_HEAD` で戻せます。

## 設定

設定のモジュールの `main.go` で `Backends` に入れます。既定の [`config/main.go`](../../config/main.go) には次の名前で入っています。

```go
import "github.com/gw31415/goda-filer.vim/plugins/gitlog"

maps.Copy(opts.Backends, gitlog.Domains{Log: "gitlog", Tree: "gittree", Changes: "gitdiff"}.Openers())
```

## ドキュメント

`:help goda-filer-gitlog`（日本語は `:help goda-filer-gitlog@ja`）を参照してください。
