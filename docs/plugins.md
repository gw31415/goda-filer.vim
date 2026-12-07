# goda-filer.vim のプラグイン

core はファイラの編集・計画・実行と描画だけを持ち、ローカルのファイル・rclone・ゴミ箱・Git の状態・アイコンは、どれもプラグインが受け持つ。組み込みのものも外のものも同じ API を使う。

プラグインは「名前・順番・能力」でできている。能力は、core がプラグインに任せる仕事の種類で、プラグインは 1 つ以上を持つ。core はその能力を持つプラグインに順番（`order` の小さい順、同じなら名前順）に聞く。

| 側 | 能力 | 聞き方 | 使う組み込みのプラグイン |
|---|---|---|---|
| Go | `Opener`（root を開く = バックエンド） | 最初に引き受けたもの | local・rclone |
| Go | `Trash`（削除をゴミ箱へ） | 最初に引き受けたもの。どれも引き受けなければ完全に削除 | trash |
| Go | `Marker`（項目の印） | 全部。同じ項目は順番の早いもの | git |
| Lua | `icon`（項目のアイコン） | 最初に返したもの。どれも返さなければ ▸・▾ と空白 | （無し。下の例） |

## Go のプラグイン

Go のパッケージで、`init()` で `plugins.Register` を呼ぶ。設定のモジュールの `main.go` で import すると使えるようになる（rclone のバックエンドと同じ形）。

```go
func init() {
	plugins.Register(plugins.Plugin{Name: "mytrash", Order: 10, Trash: myTrash{}})
}
```

| 名前 | 場所 | 能力 | 何をするか |
|---|---|---|---|
| local | `plugins/local` | Opener | ローカルのファイル（絶対パス・`~`・`file://`） |
| rclone | `plugins/rclonefs` | Opener | rclone のリモート（`remote:path`・`:backend,opt=val:path`）。開けるリモートの種類は `config/main.go` が import する rclone のバックエンド |
| trash | `plugins/trash` | Trash | ローカルのファイルの削除をゴミ箱へ（macOS は `~/.Trash`、ほかは freedesktop.org のゴミ箱） |
| git | `plugins/git` | Marker | ローカルの Git の作業ツリーで、名前の後ろに状態（M・A・?・! など）を出す |

`plugins/builtin` を import すると全部が入る（既定の `config/` がしている）。一部だけを使うなら、代わりに `plugins/local` などを 1 つずつ import する。たとえば trash を入れなければ削除は完全な削除になる。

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

- `require('goda_filer').open(spec, opts)`: spec（ローカルのパスか `remote:path`）をファイラで開く（今のウィンドウに）。`opts.new` で新しいバッファに、`opts.buf` でそのバッファに読む
- `require('goda_filer').open_file(spec, opts)`: ローカルのパスの無いファイル（rclone のリモート）を開く。`:edit` で読み直し、`:write` で書き戻す。`opts.buf` でそのバッファに読む
- `require('goda_filer').entry([buf, lnum])`: その行の項目（`{spec, name, dir, local_path}`）。保存前の新しい行なら nil

Vim からは `goda_filer#open()` と `goda_filer#open_file()` で同じものを呼べる。

goda-filer はユーザーコマンドを持たず、次の2つも同梱しない。どちらも `open()` と `open_file()` を使う普通の設定やプラグインとして作る。

- ディレクトリのバッファ（`:edit .`）を netrw の代わりに開く「既定のファイラ」
- `:edit goda-filer://spec` や `:edit goda-filer-file://spec` のような URL 風の名前で開くこと（自分の `BufReadCmd` から `opts.buf` を付けて呼ぶ）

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
