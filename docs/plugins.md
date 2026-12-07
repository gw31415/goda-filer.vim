# goda-filer.vim のプラグイン

core はファイラの編集・計画・実行と描画だけを持ち、ローカルのファイル・rclone・ゴミ箱・Git の状態・アイコンは、どれもプラグインが受け持つ。組み込みのものも外のものも同じ API を使う。

プラグインは能力でできている。能力は、core がプラグインに任せる仕事の種類。

| 側 | 能力 | 聞き方 | 既定で入るもの |
|---|---|---|---|
| Go | バックエンド（root を開く） | spec のドメインで選ぶ | local・rclone |
| Go | ゴミ箱（削除をゴミ箱へ） | 登録した順に聞き、最初に引き受けたもの。どれも引き受けなければ完全に削除 | trash |
| Go | 印（項目の印） | 登録した全部。同じ項目は先に登録したもの | git |
| Lua | `icon`（項目のアイコン） | `order` の小さい順に聞き、最初に返したもの。どれも返さなければ ▸・▾ と空白 | （無し。下の例） |

## Go のプラグイン

Go のプラグインは登録する関数を持つだけで、自分では登録しない。設定のモジュールの `main.go` が、役割ごとの関数で登録する。

```go
func main() {
	plugins.RegisterBackend("local", local.Opener())     // spec の local:/home/me
	plugins.RegisterBackend("rclone", rclonefs.Opener()) // spec の rclone:drive:photos
	plugins.RegisterTrash(trash.New())
	plugins.RegisterMarker(git.New())
	host.Main(godafiler.Plugin(godafiler.Options{}))
}
```

- `RegisterBackend(domain, opener)`: バックエンドをドメインの名前で登録する。spec の `ドメイン:` より後ろが `opener` に渡る。名前は英小文字で始まり、英小文字・数字・`-`・`_` だけを使う。同じ名前を 2 回登録すると panic する。
- `RegisterTrash(t)`: ゴミ箱を登録する。名前は要らない。
- `RegisterMarker(m)`: 印を登録する。名前は要らない。

| 関数 | 場所 | 何をするか |
|---|---|---|
| `local.Opener()` | `plugins/local` | ローカルのファイル（絶対パス・`~`・`~/…`） |
| `rclonefs.Opener()` | `plugins/rclonefs` | rclone のリモート（`remote:path`・`:backend,opt=val:path`）。開けるリモートの種類は `main.go` が import する rclone のバックエンド |
| `trash.New()` | `plugins/trash` | ローカルのファイルの削除をゴミ箱へ（macOS は `~/.Trash`、ほかは freedesktop.org のゴミ箱） |
| `git.New()` | `plugins/git` | ローカルの Git の作業ツリーで、名前の後ろに状態（M・A・?・! など）を出す |

バックエンドを書くときは `backend.Opener` を実装する。`OpenRoot(ctx, path)` はドメインより後ろのパスを受け取り、`backend.Root{B, Key, Dir}` を返す。`Key` は spec のうち `Dir` より前の部分（local なら `/`、rclone なら `gdrive:`）で、バッファの名前は `ドメイン:` + `Key` + `Dir` になる。開けないパスにはエラーを返す。

## Lua のプラグイン

`'runtimepath'` のどこかにある `lua/goda_filer/plugins/{名前}.lua` がプラグインで、能力の表を返す。プラグインのリポジトリに置いても、自分の設定（`~/.config/nvim/lua/goda_filer/plugins/`）に置いてもよい。core は使うときに探し、`'runtimepath'` が変わればもう一度探す。`setup()` も、起動時に呼ぶものも無い。

```lua
-- lua/goda_filer/plugins/mini_icons.lua
return {
  order = 0,
  -- e: {name, dir, open, type}。アイコンの文字列とハイライトを返す（nil なら次のプラグインへ）
  icon = function(e)
    return require('mini.icons').get(e.dir and 'directory' or 'file', e.name)
  end,
}
```

バッファごとにすること（キー、プレビューなど）は能力にしない。`FileType goda_filer` の autocmd か ftplugin で、公開の関数を使う。

- `require('goda_filer').open(spec, opts)`: spec（`local:/home/me` や `rclone:gdrive:docs`）をファイラで開く（今のウィンドウに）。`opts.new` で新しいバッファに、`opts.buf` でそのバッファに読む
- `require('goda_filer').open_file(spec, opts)`: ローカルのパスの無いファイル（`rclone:gdrive:docs/a.txt` などのリモートのファイル）を開く。`:edit` で読み直し、`:write` で書き戻す。`opts.buf` でそのバッファに読む
- `require('goda_filer').entry([buf, lnum])`: その行の項目（`{spec, name, dir, local_path}`）。保存前の新しい行なら nil

Vim からは `goda_filer#open()` と `goda_filer#open_file()` で同じものを呼べる。

goda-filer はユーザーコマンドを持たず、次の2つも同梱しない。どちらも `open()` と `open_file()` を使う普通の設定やプラグインとして作る。

- ディレクトリのバッファ（`:edit .`）を netrw の代わりに開く「既定のファイラ」
- `:edit goda-filer://local:~/src` や `:edit goda-filer-file://spec` のような URL 風の名前で開くこと（自分の `BufReadCmd` から `opts.buf` を付けて呼ぶ）

ファイラが自分で作ったバッファは、その名前でなくても `:edit` で読み直せる（バッファごとの `BufReadCmd` を持つ）。

## しくみ

- Go 側（`backend`）: バックエンドに共通の最小の API と、移動・コピーなどの任意の機能。
- Go 側（`plugins`）・Lua 側（`lua/goda_filer/plugin.lua`）: プラグインの API。
- Go 側（`filer`）: バッファの行と前回の表示の差から操作を計画し、上書きしない順で実行する。
- Lua 側: 表示と編集、保存の流れ、バッファごとの基準（読んだディスクを今の開き方で見たもの）。

## テスト

```sh
go test ./...
```

`nvim` が PATH にあれば、`test/` で実際に Neovim を立ち上げて動かすテストも走る。
