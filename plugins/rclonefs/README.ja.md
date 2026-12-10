# rclonefs

[goda-filer.vim](../../README.ja.md) の組み込みプラグイン。[rclone](https://rclone.org) のリモートをファイラで開いて編集し、アーカイブ（zip・squashfs）を開いて読みます。

[English](README.md) | 日本語

## 特徴

- Google Drive・S3・SFTP・WebDAV など、rclone が対応するストレージ
- `rclone config` で作ったリモートをそのまま使用
- ローカルとリモートの間の移動・コピー
- アーカイブファイル（zip・squashfs の中の読み取り。rclone の `archive` バックエンドを import したとき）

## 使い方

```vim
edit goda-filer:///rclone:gdrive:docs
" アーカイブの中（rclone の archive バックエンドを import したとき）
edit goda-filer:///rclone::archive:/home/me/dl/x.zip
```

## 設定

設定のモジュールの `main.go` に入れ、使う種類の rclone のバックエンドを `import` します。既定の [`config/main.go`](../../config/main.go) には入っていません。

```go
import (
	"github.com/gw31415/goda-filer.vim/plugins/rclonefs"

	_ "github.com/rclone/rclone/backend/drive"
	_ "github.com/rclone/rclone/backend/sftp"
	_ "github.com/rclone/rclone/backend/archive" // zip・squashfs
)

Backends: map[string]backend.Opener{
	"rclone": rclonefs.Opener(),
},
```

## ドキュメント

`:help goda-filer-rclonefs`（日本語は `:help goda-filer-rclonefs@ja`）を参照してください。
