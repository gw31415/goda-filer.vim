# goda-filer.vim

ディレクトリをバッファとして編集する Neovim のファイラ。
[goda.vim](https://github.com/Shougo/goda.vim) の Go プラグインとして動き、
ローカルのファイルと [rclone](https://rclone.org) のリモートを同じ操作で扱う。
UI は [fyler.nvim](https://github.com/A7Lavinraj/fyler.nvim) を参考にしている。

- 行が 1 つのファイル。名前を書き換えれば名前変更、行を足せば作成、消せば削除、
  切り取って別の場所に貼れば移動、複製して貼ればコピー。
- `:write` で変更をまとめて計画し、確かめてから実行する。
- 開いているファイラのバッファは全部一緒に保存される。あるバッファで切り取った行を
  別のバッファに貼れば、ローカルと rclone のリモートの間でも移動になる。
- 既にあるファイルを上書きすることはない。削除は既定でゴミ箱へ（ローカルのみ）。

## 必要なもの

- Neovim 0.11 以降
- Go 1.26 以降
- goda.vim

## 入れ方

goda.vim と一緒に入れる。Go のコードを含むので、遅延読み込みにはしない
（goda.vim の `g:goda#workspace` が見つけられなくなる）。

初めて使うとき、または更新したあとにバイナリを作る。

```vim
:call goda_filer#build()
```

バイナリは `stdpath('cache')/goda-filer/` にできる。
既定では、このプラグインの `config/` をそのまま設定として使う。
`config/` が取り込む rclone のバックエンドは alias・crypt・drive・local・s3・sftp・webdav。

### 設定を自分で持つ

使う rclone のバックエンドを変えたいときは、`config/` を
`stdpath('config')/goda-filer`（または `g:goda_filer#config_dir`）にコピーして
`main.go` の import を書き換える。
コピーした `go.mod` の `replace` は、このプラグインのディレクトリを指すように直す
（プラグインはまだリリースしていないので、モジュールを取りに行けない）。

## 使い方

```vim
:GodaFiler            " カレントディレクトリ
:GodaFiler ~/src      " ローカルのディレクトリ
:GodaFiler gdrive:docs " rclone のリモート（rclone.conf の名前）
:GodaFiler! ~/src     " 開いていても新しいバッファで
```

キーは Vim に元からある意味のものだけを割り当てる（netrw・折りたたみ・`gx`）。

| キー | 動作 | 元の意味 |
|---|---|---|
| `<CR>` | ディレクトリなら開閉、ファイルなら開く | netrw |
| `-` | 親ディレクトリへ | netrw |
| `za` / `zc` / `zM` | 開閉 / 閉じる / 全部閉じる | 折りたたみ |
| `gx` | OS の既定のアプリで開く（ローカルのみ） | `gx` |
| `<C-l>` | 読み直す | netrw |

ほかの動作（`enter`: カーソルのディレクトリをルートにする、`toggle_hidden`: 隠しファイルの表示、`close`: 閉じる）にはキーが無い。
使うなら `setup()` の `mappings` で割り当てる。

- 末尾に `/` を付けた名前はディレクトリになる。`a/b/c.txt` のように書くと途中のディレクトリも作る。
- 小さなローカルの変更（作成 5 件・移動 1 件・コピー 1 件まで、削除なし）は確認なしで実行する。
  それ以外は確認の窓が出て、`y` か `<CR>` で実行、`n`・`q`・`<Esc>` でやめる。
- 失敗したら、そこで止まる。何が済んで何が残ったかを知らせる。
- rclone のリモートのファイルを開くと `goda-filer-file://` のバッファになり、`:write` でリモートに書き戻す。

## 設定

```lua
require('goda_filer').setup({
  kind = 'replace',          -- 'float'、'split'、'replace'
  float = { width = 0.6, height = 0.7, border = 'rounded' },
  split = { width = 32 },
  hidden = false,            -- 隠しファイルを最初から見せる
  trash = true,              -- 削除はゴミ箱へ（ローカル）
  auto_confirm_simple = true,
  default_explorer = false,  -- :edit . などのディレクトリをファイラで開く
  icons = true,              -- mini.icons か nvim-web-devicons があれば使う
  mappings = { ['g.'] = 'toggle_hidden', q = 'close' }, -- false で外す
})
```

## しくみ

- Go 側（`backend`）: ローカル・rclone などに共通の最小の API と、移動・コピー・ゴミ箱などの任意の機能。
- Go 側（`filer`）: バッファの行と前回の表示の差から操作を計画し、上書きしない順で実行する。
- Lua 側: 表示と編集、保存の流れ。

## テスト

```sh
go test ./...
```

`nvim` が PATH にあれば、`test/` で実際に Neovim を立ち上げて動かすテストも走る。

## ライセンス

MIT
