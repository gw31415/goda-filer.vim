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

値はどれも既定のもの。netrw の代わりにディレクトリのバッファ（`:edit .`）をファイラで開く機能は入っていない（別のプラグインにする予定）。開くには `require('goda_filer').open(path)` を呼ぶ。

ファイラのバッファの filetype は `goda_filer`。ID を隠すための `conceallevel` と `concealcursor` だけをウィンドウに設定する。`cursorline` や `wrap` などの見た目は `ftplugin/goda_filer.lua` などで自分で決める。

## プラグイン

ローカルのファイル・rclone・ゴミ箱は goda-filer の組み込みプラグインで、core には入っていない。
アイコンも core には無く、プラグインが付ける。外のプラグインも同じ口を使う。

| 名前 | 場所 | 何をするか | 使うには |
|---|---|---|---|
| local | `plugins/local` | ローカルのファイル（絶対パス・`~`・`file://`） | `plugins/builtin` を import（既定の `config/` がしている） |
| rclone | `plugins/rclonefs` | rclone のリモート（`remote:path`・`:backend,opt=val:path`） | 同上。開けるリモートの種類は `config/main.go` が import する rclone のバックエンド |
| trash | `plugins/trash` | ローカルのファイルの削除をゴミ箱へ（macOS は `~/.Trash`、ほかは freedesktop.org のゴミ箱） | 同上。入れなければ削除は完全な削除 |

バックエンドのプラグインは Go のパッケージで、`init()` で `backend.Register` を呼ぶ。
設定のモジュールの `main.go` で import すると使えるようになる（rclone のバックエンドと同じ形）。
`Order` の小さいものから順に試し、最初にその root を引き受けたものが開く（local は 0、rclone は 100）。

```go
func init() {
	backend.Register(backend.Plugin{Name: "mine", Order: 50, Opener: Opener()})
}
```

組み込みのうち一部だけを使うなら、`plugins/builtin` の代わりに `plugins/local` などを 1 つずつ import する。

ゴミ箱のプラグインも Go のパッケージで、`init()` で `backend.RegisterTrash` を呼ぶ。
保存の計画を作るとき、削除する項目ごとに `Order` の小さいものから `Takes` を聞き、
最初に引き受けたものの `Trash` で消す（確認の画面には Trash と出る）。どれも引き受けなければ完全に削除する。

```go
func init() {
	backend.RegisterTrash(backend.TrashPlugin{Name: "mytrash", Order: 10, Takes: takes, Trash: trash})
}
```

### アイコン

アイコンは `g:goda_filer_icon` に入れた関数（Lua の関数か、Vim の関数の名前）が決める。
項目を描くたびに `{name, dir, open}` の辞書で呼ばれ、アイコンの文字列か `[文字列, ハイライト]` を返す。
空文字列か何も返さなければ既定のもの（ディレクトリは ▸・▾、ファイルは空白）。
描くたびに読むので、いつ設定してもよく、goda-filer を読む前でもよい。

```lua
vim.g.goda_filer_icon = function(e)
  local icon, hl = require('mini.icons').get(e.dir and 'directory' or 'file', e.name)
  return { icon, hl }
end
```

## しくみ

- Go 側（`backend`）: バックエンドに共通の最小の API と、移動・コピーなどの任意の機能、プラグイン（バックエンド・ゴミ箱）の登録。
- Go 側（`filer`）: バッファの行と前回の表示の差から操作を計画し、上書きしない順で実行する。
- Lua 側: 表示と編集、保存の流れ、バッファごとの基準（読んだディスクを今の開き方で見たもの）。

## テスト

```sh
go test ./...
```

`nvim` が PATH にあれば、`test/` で実際に Neovim を立ち上げて動かすテストも走る。

## ライセンス

MIT
