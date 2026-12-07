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
- 既にあるファイルを上書きすることはない。削除は、組み込みのプラグイン trash があればゴミ箱へ（ローカルのみ）。
- ローカルのファイル・rclone・ゴミ箱・Git の状態・アイコンは、どれもプラグイン。

## 必要なもの

- Neovim 0.11 以降
- Go 1.26 以降
- goda.vim

## 入れ方

goda.vim と一緒に入れる。遅延読み込みにしてよい（`:GodaFiler` で読む）。
ただし、まだ読んでいないプラグインの Go のコードを goda.vim が見つけられない
プラグインマネージャー（プラグインを別々の場所に置くもの、古い版を残すもの）では、
goda.vim の `g:goda#workspace` に入っているプラグインの場所を設定する。
設定しないと、このプラグインは go.mod の版でビルドされる。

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
`main.go` の import を書き換える。バックエンドのプラグインを足すのも同じ（下の「プラグイン」）。
コピーした `go.mod` の `replace` は、このプラグインのディレクトリを指すように直す
（プラグインはまだリリースしていないので、モジュールを取りに行けない）。

## 使い方

```vim
:GodaFiler            " カレントディレクトリ
:GodaFiler ~/src      " ローカルのディレクトリ
:GodaFiler gdrive:docs " rclone のリモート（rclone.conf の名前）
:GodaFiler! ~/src     " 開いていても新しいバッファで
```

ファイラは今のウィンドウに開き、ファイルも同じウィンドウで開く（netrw と同じ）。
分割・タブ・浮動窓などのウィンドウの扱いはこのプラグインでは持たない。`:vsplit | GodaFiler` のように Vim の操作や自分の設定で組む。
戻るには `<C-^>` や `:b#` を使う。

キーは Vim に元からある意味のものだけを割り当てる（netrw・折りたたみ・`gx`）。

| キー | 動作 | 元の意味 |
|---|---|---|
| `<CR>` | ディレクトリなら開閉、ファイルなら開く | netrw |
| `-` | 親ディレクトリへ | netrw |
| `za` / `zc` / `zM` | 開閉 / 閉じる / 全部閉じる | 折りたたみ |
| `gx` | OS の既定のアプリで開く（ローカルのみ） | `gx` |
| `<C-l>` | 読み直す | netrw |

キーは Vim の普通の仕組みで決める。どの動作にも `<Plug>(goda-filer-…)` の割り当てがあり、上の既定は `ftplugin/goda_filer.vim` の buffer-local な `nmap` にすぎない。
既定のキーを使わないなら `let g:no_goda_filer_maps = 1`（`g:no_plugin_maps` でもよい）。
足すときや変えるときは `after/ftplugin/goda_filer.vim` か `FileType goda_filer` の autocmd で `nmap <buffer>` する。

```vim
" ~/.config/nvim/after/ftplugin/goda_filer.vim
nmap <buffer> g. <Plug>(goda-filer-toggle-hidden)
nmap <buffer> <C-]> <Plug>(goda-filer-enter)
```

| `<Plug>` | 動作 |
|---|---|
| `(goda-filer-select)` | ディレクトリなら開閉、ファイルなら開く |
| `(goda-filer-parent)` | 親ディレクトリへ |
| `(goda-filer-toggle)` / `(goda-filer-collapse)` / `(goda-filer-collapse-all)` | 開閉 / 閉じる / 全部閉じる |
| `(goda-filer-system-open)` | OS の既定のアプリで開く |
| `(goda-filer-refresh)` | 読み直す |
| `(goda-filer-enter)` | カーソルのディレクトリをルートにする（既定のキーなし） |
| `(goda-filer-toggle-hidden)` | 隠しファイルの表示を切り替える（既定のキーなし） |

- 末尾に `/` を付けた名前はディレクトリになる。`a/b/c.txt` のように書くと途中のディレクトリも作る。
- 小さなローカルの変更（作成 5 件・移動 1 件・コピー 1 件まで、削除なし）は確認なしで実行する。
  それ以外は確認の窓が出て、`y` か `<CR>` で実行、`n`・`q`・`<Esc>` でやめる。
- 失敗したら、そこで止まる。何が済んで何が残ったかを知らせる。
- rclone のリモートのファイルを開くと `goda-filer-file://` のバッファになり、`:write` でリモートに書き戻す。

### undo

undo は編集だけのもの。oil.nvim と同じく、undo は保存をまたがない。バッファがディスクを読むたび（開いたとき、`<C-l>` や `:edit` で読み直したとき、隠しファイルを切り替えたとき、保存のあと）に undo の履歴を消す。

- 保存前の編集は `u` で戻せる。保存は `u` で取り消せない。消したものは、trash のプラグインを入れていれば（既定）ゴミ箱から手で戻す。
- 保存すると、変更のなかったものも含めて全てのファイラのバッファがディスクを読み直す。
- ディレクトリの開閉はファイルの操作ではないので undo に入らず、`u` で開閉は戻らない。開閉だけでは変更扱いにならない（`'modified'` は「読んだディスクを今の開き方で見たもの」との差で決まる）。
- Vim は履歴を残したまま行を変えられないので、開閉でも undo の履歴は消える。開閉より前の編集は残るが、`u` では戻せない。編集をまとめて捨てるのは `:edit!`。
- 消すのは、バッファが読んだ時点で見えていて、今の行に無いものだけ。読んだ後に外で作られたファイルは消さない。
- 消した行を打ち直しただけ（同じ場所・同じ名前・同じ種類）なら、元のものとして扱い、何もしない。
- 編集を含むディレクトリは閉じられない。`zM` は編集のないディレクトリだけを閉じ、残したものを知らせる。
- 編集のあるバッファからも `-` や別のディレクトリへ移れる。各バッファが自分の履歴を持ち、`:write` は変更のあるバッファをまとめて保存する。読み直し（`<C-l>`）と隠しファイルの切り替えは、編集を保存か取り消ししてから。
- 履歴はファイルに残さない（`undofile` は使わない）。

## 設定

`setup()` は無い。何もしなくても既定の設定で動き、起動時に呼ぶものは無い。
変えたいものだけ `g:` 変数で決める。どれも使うときに読むので、いつ変えてもよい。

```vim
let g:goda_filer_hidden = 0               " 隠しファイルを最初から見せる
let g:goda_filer_auto_confirm_simple = 1  " 小さなローカルの変更は確認しない
```

値はどれも既定のもの。アイコン・ゴミ箱・Git の状態・既定のエクスプローラは設定ではなくプラグイン（下の「プラグイン」）。

ファイラのバッファの filetype は `goda_filer`。ID を隠すための `conceallevel` と `concealcursor` だけをウィンドウに設定する。`cursorline` や `wrap` などの見た目は `ftplugin/goda_filer.lua` などで自分で決める。

## プラグイン

core はファイラの編集・計画・実行と描画だけを持ち、ローカルのファイル・rclone・ゴミ箱・Git の状態・アイコンは、どれもプラグインが受け持つ。組み込みのものも外のものも同じ口を使う。

プラグインは「名前・順番・能力」でできている。能力は、core がプラグインに任せる仕事の種類で、プラグインは 1 つ以上を持つ。core は、その能力を持つプラグインに順番（`order` の小さい順、同じなら名前順）に聞く。

| 側 | 能力 | 聞き方 | 使う組み込みのプラグイン |
|---|---|---|---|
| Go | `Opener`（root を開く = バックエンド） | 最初に引き受けたもの | local・rclone |
| Go | `Trash`（削除をゴミ箱へ） | 最初に引き受けたもの。どれも引き受けなければ完全に削除 | trash |
| Go | `Marker`（項目の印） | 全部。同じ項目は順番の早いもの | git |
| Lua | `icon`（項目のアイコン） | 最初に返したもの。どれも返さなければ ▸・▾ と空白 | （無し。下の例） |

### Go のプラグイン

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

### Lua のプラグイン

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

- `require('goda_filer').open(path)`: path をファイラで開く（今のウィンドウに）
- `require('goda_filer').entry([buf, lnum])`: その行の項目（`{spec, name, dir, local_path}`）。保存前の新しい行なら nil

netrw の代わりにディレクトリのバッファ（`:edit .`）を開く「既定のエクスプローラ」も、`open()` を使うだけの普通の Vim プラグインとして作る（goda-filer には入れない）。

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

## ライセンス

MIT
