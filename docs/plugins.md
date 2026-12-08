# goda-filer.vim のプラグイン

core はファイラの編集・計画・実行と描画だけを持ち、ローカルのファイル・rclone・ゴミ箱・Git の状態・アイコンは、どれもプラグインが受け持つ。組み込みのものも外のものも同じ API を使う。

プラグインは能力でできている。能力は、core がプラグインに任せる仕事の種類。

| 側 | 能力 | 聞き方 | 既定で入るもの |
|---|---|---|---|
| Go | バックエンド（root を開く） | spec のドメインで選ぶ | local・rclone・gitstatus・gitlog |
| Go | ゴミ箱（削除をゴミ箱へ） | 並べた順に聞き、最初に引き受けたもの。どれも引き受けなければ完全に削除 | trash |
| Go | 印（項目の印） | 並べた全部。同じ項目は先に並べたもの。バックエンド自身の印（`backend.Marker`）が先 | git |
| Lua | `icon`（項目のアイコン） | `order` の小さい順に聞き、最初に返したもの。どれも返さなければ ▸・▾ と空白 | （無し。下の例） |

## Go のプラグイン

Go のプラグインは値を作る関数を持つだけで、自分では入らない。設定のモジュールの `main.go` が、`godafiler.Options` に役割ごとに並べる。

```go
func main() {
	host.Main(godafiler.Plugin(godafiler.Options{
		Backends: map[string]backend.Opener{
			"local":  local.Opener(),    // spec の local:/home/me
			"rclone": rclonefs.Opener(), // spec の rclone:drive:photos
		},
		Trashes: []plugins.Trash{trash.New()},
		Markers: []plugins.Marker{git.New()},
	}))
}
```

- `Backends`: バックエンドをドメインの名前ごとに書く。spec の `ドメイン:` より後ろがそのバックエンドに渡る。名前は英小文字で始まり、英小文字・数字・`-`・`_` だけを使う。名前が正しくなければ、どの spec を開いてもそのことがエラーで出る。
- `Trashes`: ゴミ箱を並べる。名前は要らない。
- `Markers`: 印を並べる。名前は要らない。コマンドを走らせるなど時間のかかる印は `plugins.Late` を実装する（`Late()` が true を返す）。一覧はその印を少し（50ms）しか待たず、間に合わなければ前に付けた印のまま出して、印は答えが来てから付け足す（`git.New()` がそう。忙しいマシンで git を待って開くのが遅くならないように）。

| 関数 | 場所 | 何をするか |
|---|---|---|
| `local.Opener()` | `plugins/local` | ローカルのファイル（絶対パス・`~`・`~/…`） |
| `rclonefs.Opener()` | `plugins/rclonefs` | rclone のリモート（`remote:path`・`:backend,opt=val:path`）。開けるリモートの種類は `main.go` が import する rclone のバックエンド |
| `trash.New()` | `plugins/trash` | ローカルのファイルの削除をゴミ箱へ（macOS は `~/.Trash`、ほかは freedesktop.org のゴミ箱） |
| `git.New()` | `plugins/git` | ローカルの Git の作業ツリーで、名前の後ろに状態（M・A・?・! など）を出す。git を待たない印（`plugins.Late`） |
| `gitstatus.Opener()` | `plugins/gitstatus` | Git の変更の一覧を開く。行の文字は状態の2文字（`M.`・`.M`・`??` など）で、書き換えるとステージする・外す・変更を捨てる（[詳しい説明](gitstatus.md)） |
| `gitlog.Domains{…}` の `LogOpener()`・`TreeOpener()`・`ChangesOpener()` | `plugins/gitlog` | Git の履歴を開く。コミットの一覧（編集すると履歴の書き換え）、コミットのツリー全体、コミットで変わったファイルだけの3つのドメイン（[詳しい説明](gitlog.md)） |
| `mount.Run(backends, trashes...)` | `plugins/mount` | バックエンドではなく、`main.go` の最初で呼ぶ。バイナリをマウント役にもし、ローカルのパスの無い項目を OS のアプリで開けるようにする（[詳しい説明](mount.md)） |
| `mount.ListOpener(local)` | `plugins/mount` | マウントの一覧を開く。行を消して保存するとそのマウントを外し、行に入るとマウント先をドメイン `local` で開く（[詳しい説明](mount.md#マウントの一覧)） |

バックエンドを書くときは `backend.Opener` を実装する。`OpenRoot(ctx, path)` はドメインより後ろのパスを受け取り、`backend.Root{B, Key, Dir}` を返す。`Key` は spec のうち `Dir` より前の部分（local なら `/`、rclone なら `gdrive:`）で、バッファの名前は `ドメイン:` + `Key` + `Dir` になる。開けないパスにはエラーを返す。

`backend.Backend` の7つのメソッド（`Info`・`Stat`・`List`・`Open`・`Put`・`Mkdir`・`Remove`）が要るもので、ほかは型アサーションで見つける任意の能力。core は形式ごとの特別扱いを持たず、どのバックエンドもこの能力だけで扱う。

| 能力 | 何をするか |
|---|---|
| `Mover`・`Copier`・`Purger`・`Linker`・`Localizer` | 移動・コピー・中身ごとの削除・シンボリックリンク・ローカルのパス。無ければ必須のメソッドで代える（コピーは `Open` と `Put`） |
| `Editor` | バッファの保存を自分で行う（下） |
| `Marker` | 自分の項目の印（`backend.Mark`）。プラグインの印より先 |
| `Guide` | 項目に書けるラベルと説明。組み込みの言語サーバーの補完とホバーになる（[詳しい説明](details.md#組み込みの言語サーバー)） |
| `Neighbor` | 項目や root が、ほかのバックエンドの root（spec）につながる。`Enter(p)` はその項目に入ったとき代わりに開く spec（`(goda-filer-enter)`。ファイルなら `<CR>`）、`Parent()` は root の親の spec とそこでの項目の名前（`(goda-filer-parent)` で移り、カーソルをその項目に置く）。無いものは `""` |

`Info` はバックエンドの性質を言う。`ReadOnly`（書けない）、`Local`（ローカルのファイル。小さな変更を確認なしで保存してよい）、`Labeled`、`Ordered`（`List` の順のまま出す。ほかはディレクトリを先に名前順に並べる。`backend.Sort`）。`Entry.ReadOnly` は、書けるバックエンドの中の書けないファイル。

### ラベルと Editor

行の文字は項目のラベルで、ふつうはラベルが名前になる（書き換えると名前の変更）。`Info.Labeled` のバックエンドでは、項目は名前とは別のラベル（`Entry.Label`。状態の2文字、コミットのメッセージ）を持ち、行の文字はそのラベルになる。名前は行の後ろに飾りの文字で出る。ラベルは複数行でもよく、行には1行目が出て、行を書き換えると1行目が変わる。全体は Lua の `label(buf, lnum)` で読み、`set_label(buf, id, text)` で書く（編集の UI は利用者が作る。[Git の履歴](gitlog.md#履歴の書き換え)に例）。

`Labeled` のバッファを保存できるのは、バックエンドが `backend.Editor` のときだけ（無ければ読むだけ）。`Editor` は、core が行ごとに `Put`・`Move`・`Remove` にする代わりに、バッファの行全体（`backend.Edit`: 各行の元のパス・今の位置 `At`・親の行・ラベル全体と元のラベル、行の無くなった項目、ゴミ箱）を一度に受け取る。

- `Check(ctx, e, quick)`: 保存で何が起きるか（`Change`: 行・説明・取り消せるか。確認の窓に出る）と、止める理由・警告（`Problem`: 行・説明・`Warning`。診断に出る。警告は保存を止めず、確認の窓にも出る）。`quick` は編集している間（変更のたびに呼ばれる）で、時間のかかることは省いてよい。何も変えない。
- `Apply(ctx, e)`: 保存する。

行を動かす・足す・消すことが何を意味するかはバックエンドが決める。`gitstatus`（ステージ・変更を捨てる）と `gitlog`（並べ替え・reword・fixup・変更の移動）がその例。core はラベルの中身を見ない。

### 印

印（`backend.Mark`）は項目の飾り。`Text`・`Group`（行の後ろの文字）、`Prefix`・`PrefixGroup`（行の文字の前。コミットの日付）、`Spans`（行の文字のバイトの範囲とハイライト）、`NameGroup`（`Labeled` のバッファで後ろに出る名前の色）、`Icon`・`IconGroup`（アイコンのプラグインより先）。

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

- `require('goda_filer').open(spec, opts)`: spec（`local:/home/me` や `rclone:gdrive:docs`）をファイラで開く（今のウィンドウに。バッファは設定が `User GodaFilerOpen` で決める）。`opts.new` で新しいバッファを頼み、`opts.buf` でそのバッファに読む（別のディレクトリを読んでいる編集の無いファイラのバッファなら、それに代えて読む）。`opts.replace` は、`:edit dir` が作ったバッファのように今のウィンドウでディレクトリの代わりになっているバッファ: それにファイラを読むか消すかして、ウィンドウの `#` を残す（[details.md](details.md) の「ディレクトリのバッファから開く」）
- `require('goda_filer').open_file(spec, opts)`: ローカルのパスの無いファイル（`rclone:gdrive:docs/a.txt` などのリモートのファイル）を `opts.buf` のバッファに読む。`:edit` で読み直し、`:write` で書き戻す。`opts.buf` が無ければ `User GodaFilerOpen` で設定に頼む
- `require('goda_filer').entry([buf, lnum])`: その行の項目（`{spec, name, dir, local_path}`）。保存前の新しい行なら nil
- `require('goda_filer').root([buf])`: そのファイラのバッファの root の spec。ファイラのバッファでなければ nil

Vim からは `goda_filer#open()` と `goda_filer#open_file()` で同じものを呼べる。

goda-filer はユーザーコマンドを持たず、次のものも同梱しない。どれも `open()` と `open_file()` を使う普通の設定やプラグインとして作る（[details.md](details.md) の「開くバッファと名前」）。

- ディレクトリのバッファ（`:edit .`）を netrw の代わりに開く「既定のファイラ」
- どのバッファに、どんな名前で開くか（`User GodaFilerOpen`）。`:edit goda-filer://local:~/src` のような URL 風の名前やローカルのパスで開くのも、これと自分の `BufReadCmd` で作る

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
