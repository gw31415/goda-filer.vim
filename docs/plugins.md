# goda-filer.vim のプラグイン

core はファイラの編集・計画・実行と描画だけを持ち、ローカルのファイル・rclone・ゴミ箱・Git の状態・アイコンは、どれもプラグインが受け持つ。組み込みのものも外のものも同じ API を使う。

プラグインは能力でできている。能力は、core がプラグインに任せる仕事の種類。

| 側 | 能力 | 聞き方 | 既定で入るもの |
|---|---|---|---|
| Go | バックエンド（root を開く） | spec のドメインで選ぶ | local・rclone・gitstatus・gitlog |
| Go | ゴミ箱（削除をゴミ箱へ） | 並べた順に聞き、最初に引き受けたもの。どれも引き受けなければ完全に削除 | trash |
| Go | 印（項目の印） | 並べた全部。同じ項目は先に並べたもの | git・gitstatus・gitlog |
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
- `Reporters`: 保存できない編集の一覧（`plugins.Problem`）を、確かめるたびにバッファごとに受け取るものを並べる。言語サーバーに渡すのに使う（[詳しい説明](details.md#lsp-で出す)）。`Report` はエディタの要求の中で呼ばれるので、待たせない。ラベルの補完とホバーのように行のラベルについて知りたいプラグインは `plugins.LabelsUser` を実装すると、起動のときに `plugins.Labels`（行の文字を渡すと候補・意味とラベルの位置を返す）を受け取る（`lsp.Reporter` がそう）。

| 関数 | 場所 | 何をするか |
|---|---|---|
| `local.Opener()` | `plugins/local` | ローカルのファイル（絶対パス・`~`・`~/…`） |
| `rclonefs.Opener()` | `plugins/rclonefs` | rclone のリモート（`remote:path`・`:backend,opt=val:path`）。開けるリモートの種類は `main.go` が import する rclone のバックエンド |
| `trash.New()` | `plugins/trash` | ローカルのファイルの削除をゴミ箱へ（macOS は `~/.Trash`、ほかは freedesktop.org のゴミ箱） |
| `git.New()` | `plugins/git` | ローカルの Git の作業ツリーで、名前の後ろに状態（M・A・?・! など）を出す。git を待たない印（`plugins.Late`） |
| `gitstatus.Opener()`・`gitstatus.Marker()` | `plugins/gitstatus` | Git の変更の一覧を開く。行の文字は状態の2文字（`M.`・`.M`・`??` など）で、書き換えるとステージする・外す・変更を捨てる（[詳しい説明](gitstatus.md)） |
| `gitlog.Domains{…}` の `LogOpener()`・`TreeOpener()`・`ChangesOpener()`、`gitlog.Marker()` | `plugins/gitlog` | Git の履歴を読むだけで開く。コミットの一覧、コミットのツリー全体、コミットで変わったファイルだけの3つのドメイン（[詳しい説明](gitlog.md)） |
| `lsp.Reporter(addr)` | `plugins/lsp` | 保存できない編集を、診断だけの言語サーバーで出す（`unix:PATH`・`tcp:HOST:PORT`。[詳しい説明](details.md#lsp-で出す)） |

バックエンドを書くときは `backend.Opener` を実装する。`OpenRoot(ctx, path)` はドメインより後ろのパスを受け取り、`backend.Root{B, Key, Dir}` を返す。`Key` は spec のうち `Dir` より前の部分（local なら `/`、rclone なら `gdrive:`）で、バッファの名前は `ドメイン:` + `Key` + `Dir` になる。開けないパスにはエラーを返す。

行の文字は項目のラベルで、ふつうはラベルが名前になる（書き換えると名前の変更）。バックエンドが `backend.Labeler` を実装すると、項目は名前とは別のラベル（`Entry.Label`）を持ち、行の文字はそのラベルになって、書き換えの保存は `Relabel` になる。名前は行の後ろに飾りの文字で出る。そのバッファでは行を足す・移す・複製することはできず、行を消すと `Remove` になる。`gitstatus` がその例。さらに `backend.LabelGuide` を実装すると、項目ごとに書けるラベルとその意味を言えるようになり、LSP の補完とホバーに出る（[詳しい説明](details.md#lsp-で出す)）。core はラベルの中身を見ない。ラベルの一部に色を付けるには、印（`plugins.Mark`）の `Spans`（ラベルのバイトの範囲とハイライト）を使い、後ろに出る名前の色は `NameGroup` で、アイコンは `Icon`・`IconGroup` で変える（アイコンのプラグインより先）。

ほかに、形式によらない任意の能力がある。

- `backend.Arranger`: `Labeler` のうち、行を動かせるもの。行の入れ替え（`Ordered` のディレクトリでの順）、別の行の下への移動、それを入れる新しいディレクトリの行を書いてよい（複製はできない）。保存では、バッファの行全部の新しい並び（`backend.Arrangement`: 各行の元のパス・今の位置 `At`・親の行・ラベル、行の無くなった項目）を一度に渡し、バックエンドが `CheckArrange` で手順（確認の窓に出る）か、行ごとの拒否の理由（診断に出る）を返し、`Arrange` で行う。`Relabel`・`Remove` は使わない。さらに `backend.ArrangeDiagnoser` を実装すると、編集している間にも `DiagnoseArrange` で行ごとのエラーや警告（`Warning`。保存は止めない）を返せ、診断に出る（変更のたびに呼ばれるので速く済ませる）。さらに `backend.LongLabeler` を実装すると、ラベルが1行より長い項目（コミットのメッセージ全体）を、Lua の `long_label(buf, lnum)` で読み、`set_long_label(buf, id, text)` で書ける。行は `LineLabel` の返すラベルになり、全体はファイラの `:w` でほかの行と一緒に `Placed.Long` として渡る（行がそのラベルを出している間だけ）。ファイラは1行だけを出し、全体をどこでどう編集するか（別のバッファ、浮動ウィンドウなど）は利用者が作る（[Git の履歴](gitlog.md#履歴の書き換え)に例）。動かした行が何を意味するかはバックエンドが決める。`gitlog` がその例（コミットの並べ替え・reword・fixup）。また、`Labeler` の開くファイルは読むだけで、書き戻せない。
- `backend.Ordered`: `InOrder(dir)` が真のディレクトリは、`List` の返した順のまま出す（コミットを新しい順に、など）。ほかはディレクトリを先に名前順に並べる。
- `backend.Folded`: `Labeler` のうち、`Folded(p)` が真のディレクトリは最初に閉じて出す（ほかは `Labeler` のとおり開いて出る）。
- `backend.Neighbor`: 項目や root が、ほかのバックエンドの root（spec）につながる。`Link(p)` はその項目に入ったとき代わりに開く spec（ディレクトリなら `(goda-filer-enter)`、ファイルなら `<CR>` で移る）、`Up()` は root の親の spec とそこでの項目の名前（`(goda-filer-parent)` で移り、カーソルをその項目に置く）。無いものは `""` を返す。`gitlog` がその例。同じ場所の別の見え方（コミットのツリー全体と変わったファイルだけ、など）はバックエンドが決めず、ユーザーの設定が spec を書き換えて行き来する。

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

- `require('goda_filer').open(spec, opts)`: spec（`local:/home/me` や `rclone:gdrive:docs`）をファイラで開く（今のウィンドウに。バッファは設定が `User GodaFilerOpen` で決める）。`opts.new` で新しいバッファを頼み、`opts.buf` でそのバッファに読む（別のディレクトリを読んでいる編集の無いファイラのバッファなら、それに代えて読む）
- `require('goda_filer').open_file(spec, opts)`: ローカルのパスの無いファイル（`rclone:gdrive:docs/a.txt` などのリモートのファイル）を `opts.buf` のバッファに読む。`:edit` で読み直し、`:write` で書き戻す。`opts.buf` が無ければ `User GodaFilerOpen` で設定に頼む
- `require('goda_filer').entry([buf, lnum])`: その行の項目（`{spec, name, dir, local_path}`）。保存前の新しい行なら nil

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
