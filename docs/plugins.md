# goda-filer.vim のプラグイン

core はファイラの編集・計画・実行と描画だけを持ち、ローカルのファイル・rclone・ゴミ箱・Git の状態・アイコンは、どれもプラグインが受け持つ。組み込みのものも外のものも同じ API を使う。

プラグインは能力でできている。能力は、core がプラグインに任せる仕事の種類。

| 側 | 能力 | 聞き方 | 既定で入るもの |
|---|---|---|---|
| Go | バックエンド（root を開く） | spec のドメインで選ぶ | local・rclone・gitstatus・gitlog・gittree・gitdiff・mounts（`:help goda-filer-spec`） |
| Go | ゴミ箱（削除をゴミ箱へ） | 並べた順に聞き、最初に引き受けたもの。どれも引き受けなければ完全に削除 | trash |
| Go | 印（項目の印） | 並べた全部。同じ項目は先に並べたもの。バックエンド自身の印（`backend.SelfMarker`）が先 | git |
| Lua | `icon`（項目のアイコン） | `order` の小さい順に聞き、最初に返したもの。どれも返さなければ ▸・▾ と空白 | （無し。下の例） |

## Go のプラグイン

Go のプラグインは値を作る関数を持つだけで、自分では入らない。設定のモジュールの `main.go` が、`godafiler.Options` に役割ごとに並べる。

```go
func main() {
	opts := godafiler.Options{
		Backends: map[string]backend.Opener{
			"local":     local.Opener(),     // spec の local:/home/me
			"rclone":    rclonefs.Opener(),  // spec の rclone:drive:photos
			"gitstatus": gitstatus.Opener(), // spec の gitstatus:~/src/proj
		},
		Trashes: []plugins.Trash{trash.New()},
		Markers: []plugins.Marker{git.New()},
	}
	// gitlog:・gittree:・gitdiff: の3つのドメイン
	maps.Copy(opts.Backends, gitlog.Domains{Log: "gitlog", Tree: "gittree", Changes: "gitdiff"}.Openers())
	mount.Run(opts.Backends, opts.Trashes...) // マウント役として起動されたときは、ここで戻らない
	host.Main(godafiler.Plugin(opts))
}
```

- `Backends`: バックエンドをドメインの名前ごとに書く。spec の `ドメイン:` より後ろがそのバックエンドに渡る。名前は英小文字で始まり、英小文字・数字・`-`・`_` だけを使う。名前が正しくなければ、どの spec を開いてもそのことがエラーで出る。
- `Trashes`: ゴミ箱を並べる。名前は要らない。
- `Markers`: 印を並べる。名前は要らない。コマンドを走らせるなど時間のかかる印は `plugins.Late(m)` で包む。一覧はその印を少し（50ms）しか待たず、間に合わなければ前に付けた印のまま出して、印は答えが来てから付け足す（`git.New()` がそう。忙しいマシンで git を待って開くのが遅くならないように）。

| 関数 | 場所 | 何をするか |
|---|---|---|
| `local.Opener()` | `plugins/local` | ローカルのファイル（絶対パス・`~`・`~/…`） |
| `rclonefs.Opener()` | `plugins/rclonefs` | rclone のリモート（`remote:path`・`:backend,opt=val:path`）。開けるリモートの種類は `main.go` が import する rclone のバックエンド |
| `trash.New()` | `plugins/trash` | ローカルのファイルの削除をゴミ箱へ（macOS は `~/.Trash`、ほかは freedesktop.org のゴミ箱） |
| `git.New()` | `plugins/git` | ローカルの Git の作業ツリーで、名前の後ろに状態（M・A・?・! など）を出す。git を待たない印（`plugins.Late`） |
| `gitstatus.Opener()` | `plugins/gitstatus` | Git の変更の一覧を開く。行の文字は状態の2文字（`M.`・`.M`・`??` など）で、書き換えるとステージする・外す・変更を捨てる（[詳しい説明](gitstatus.md)） |
| `gitlog.Domains{…}.Openers()` | `plugins/gitlog` | Git の履歴を開く。コミットの一覧（編集すると履歴の書き換え）、コミットのツリー全体、コミットで変わったファイルだけの3つのドメイン（[詳しい説明](gitlog.md)） |
| `mount.Run(backends, trashes...)` | `plugins/mount` | バックエンドではなく、`host.Main` の前で呼ぶ（マウント役として起動されたときは戻らない）。バイナリをマウント役にもし、ローカルのパスの無い項目を OS のアプリで開けるようにする（[詳しい説明](mount.md)） |
| `mount.ListOpener()` | `plugins/mount` | マウントの一覧を開く。行を消して保存するとそのマウントを外し、行に入るとマウントした元の spec を開く（[詳しい説明](mount.md#マウントの一覧)） |

バックエンドを書くときは `backend.Opener` を実装する。`OpenRoot(ctx, path)` はドメインより後ろのパスを受け取り、`backend.Root{B, Key, Dir}` を返す。`Key` は spec のうち `Dir` より前の部分（local なら `/`、rclone なら `gdrive:`）で、バッファの名前は `ドメイン:` + `Key` + `Dir` になる。開けないパスにはエラーを返す。

`backend.Backend` は読むための4つのメソッド（`Info`・`Stat`・`List`・`Open`）だけで、ほかは `backend.As[T](b)` で見つける任意の能力。`As` は b 自身に無ければ、b が包むバックエンド（`backend.Wrapper` の `Unwrap()`）を順に見る。だから項目やパスを変えないラッパー（ログを取る、数える）は、`Unwrap` を書けば能力を一つも転送しなくてよい（自分の能力のインターフェースも同じく見つかる）。パスや項目を変えるラッパー（サブディレクトリの見え方、絞り込んだ一覧）は、残す能力を自分で実装し、ほかは `backend.Hider` の `Hides(c)` で隠す（`ReadOnly` は `backend.Changing` を隠す）。能力を使うときも型アサーションでなく `As` で取る。core は形式ごとの特別扱いを持たず、どのバックエンドもこの能力だけで扱う。読むだけのバックエンドは4つだけを書けばよい。

| 能力 | 何をするか |
|---|---|
| `Writer` | `Put`・`Mkdir`・`Remove`。これ（か `Editor`）が無いバックエンドは読み取り専用。`backend.Writable(b)` で取り出し、`backend.ReadOnly(b)` で書けるバックエンドを読み取り専用にして渡せる（`As` で変更の能力が見えなくなり、ほかの能力は残る） |
| `Mover`・`Copier`・`Purger`・`Localizer` | 移動・コピー・中身ごとの削除・ローカルのパス。無ければ `Writer` で代える（コピーは `Open` と `Put`） |
| `Linker`・`Symlinker` | シンボリックリンクの先を読む・作る |
| `Editor` | バッファの保存を自分で行う（下） |
| `SelfMarker` | 自分の項目の印（`backend.Mark`）。プラグインの印より先 |
| `Guide` | 項目に書けるラベルと説明。組み込みの言語サーバーの補完とホバーになる（[詳しい説明](details.md#組み込みの言語サーバー)） |
| `Neighbor` | 項目や root が、ほかのバックエンドの root（spec）につながる。`Enter(p)` はその項目に入ったとき代わりに開く spec と `ok`（`(goda-filer-open)`。既定は `<CR>`）、`Parent()` は root の親の spec・そこでの項目の名前・`ok`（`(goda-filer-parent)` で移り、カーソルをその項目に置く） |

`Info` はバックエンドの性質を言う。`ReadOnly`（書けない）、`Cheap`（変更を手で戻すのが安い。ローカルのファイル。保存の計画の `simple` に効き、確認するかどうかを利用者の `g:goda_filer_confirm` の関数が決めるのに使う）、`Labeled`、`Ordered`（`List` の順のまま出す。ほかはディレクトリを先に名前順に並べる。`backend.Sort`）。`Entry.ReadOnly` は、書けるバックエンドの中の書けないファイル。

### ラベルと Editor

行の文字は項目のラベルで、ふつうはラベルが名前になる（書き換えると名前の変更）。`Info.Labeled` のバックエンドでは、項目は名前とは別のラベル（`Entry.Label`。状態の2文字、コミットのメッセージ）を持ち、行の文字はそのラベルになる。名前は行の後ろに飾りの文字で出る。ラベルは複数行でもよく、行には1行目が出て、行を書き換えると1行目が変わる。全体は Lua の `label(buf, lnum)` で読み、`set_label(buf, lnum, text)` で書く（編集の UI は利用者が作る。[Git の履歴](gitlog.md#履歴の書き換え)に例）。

`Labeled` のバッファを保存できるのは、バックエンドが `backend.Editor` のときだけ（無ければ読むだけ）。`Editor` は、core が行ごとに `Put`・`Move`・`Remove` にする代わりに、バッファの行全体（`backend.Edit`: 各行の元のパス・今の位置 `At`・親の行・ラベル全体と元のラベル、行の無くなった項目、ゴミ箱）を一度に受け取る。

- `Check(ctx, e, quick)`: 保存で何が起きるか（`Change`: 行・説明・取り消せるか。確認の窓に出る）と、止める理由・警告（`Problem`: 行・説明・`Warning`。診断に出る。警告は保存を止めず、確認の窓にも出る）。`quick` は編集している間（変更のたびに呼ばれる）で、時間のかかることは省いてよい。何も変えない。
- `Apply(ctx, e)`: 保存する。

行を動かす・足す・消すことが何を意味するかはバックエンドが決める。`gitstatus`（ステージ・変更を捨てる）と `gitlog`（並べ替え・reword・fixup・変更の移動）がその例。core はラベルの中身を見ない。

### 印

印（`backend.Mark`）は項目の飾り。`Text`・`Group`（行の後ろの文字）、`Prefix`・`PrefixGroup`（行の文字の前。コミットの日付）、`Spans`（行の文字のバイトの範囲とハイライト）、`NameGroup`（`Labeled` のバッファで後ろに出る名前の色）、`Kind`（項目の種類。`"commit"` など。Lua のアイコンのプラグインが `e.kind` で受け取り、アイコンを選ぶ）。

使うハイライトのグループは、Lua の側のプラグインの `highlights` に既定のリンクとして書く（`lua/goda_filer/plugins/git.lua` が `GodaFilerGit*` をそうしている）。

## Lua のプラグイン

`'runtimepath'` のどこかにある `lua/goda_filer/plugins/{名前}.lua` がプラグインで、能力の表を返す。プラグインのリポジトリに置いても、自分の設定（`~/.config/nvim/lua/goda_filer/plugins/`）に置いてもよい。core は使うときに探し、`'runtimepath'` が変わればもう一度探す。`setup()` も、起動時に呼ぶものも無い。

```lua
-- lua/goda_filer/plugins/mini_icons.lua
return {
  order = 0,
  -- e: {name, dir, open, type, kind, link, exec, label, root}。アイコンの文字列とハイライトを返す（nil なら次のプラグインへ）
  icon = function(e)
    if e.kind == 'commit' then
      return '', 'MiniIconsOrange'
    end
    return require('mini.icons').get(e.dir and 'directory' or 'file', e.name)
  end,
  -- このプラグインが使うハイライト（既定のリンク）
  highlights = {},
}
```

バッファごとにすること（キー、プレビューなど）は能力にしない。`FileType goda_filer` の autocmd か ftplugin で、公開の関数を使う（一覧と引数は `:help goda-filer-functions`）。

- `open(spec, opts)`・`open_file(spec, opts)`: 開く。`opts.buf` で自分の `BufReadCmd` のバッファに読む
- `resolve(spec)`: spec を正規化し、ディレクトリか、ローカルのパスがあるかを返す
- `info([buf])`: バッファが見せているもの（`spec`・`domain`・`key`・`path`・`read_only`・`labeled` など）
- `entry([buf, lnum])`・`entries([buf])`: 行の項目（`spec`・`domain`・`key`・`path`・`name`・`type`・`local_path`・`label` など）。保存前の新しい行は無い
- `label(buf, lnum)`・`set_label(buf, lnum, text)`: 複数行のラベル全体
- `run(action, buf)`: `<Plug>(goda-filer-…)` の動作
- `saving()`・`cancel()`: 裏で進んでいる保存
- イベント: `User GodaFilerRead`・`User GodaFilerSaved`（`:help goda-filer-events`）

Vim からは `goda_filer#open()` と `goda_filer#open_file()` で同じものを呼べる。

## しくみ

- Go 側（`backend`）: バックエンドに共通の最小の API と、移動・コピーなどの任意の機能。
- Go 側（`plugins`）・Lua 側（`lua/goda_filer/plugin.lua`）: プラグインの API。
- Go 側（`internal/filer`。モジュールの外からは使えない）: バッファの行と前回の表示の差から操作を計画し、上書きしない順で実行する。
- Lua 側: 表示と編集、保存の流れ、バッファごとの基準（読んだディスクを今の開き方で見たもの）。

## テスト

```sh
go test ./...
```

`nvim` が PATH にあれば、`test/` で実際に Neovim を立ち上げて動かすテストも走る。
