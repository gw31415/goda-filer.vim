# goda-filer.vim の詳しい説明

README に書いていない細かい動きと、設定の仕方。UI は [fyler.nvim](https://github.com/A7Lavinraj/fyler.nvim) を参考にしている。

## 編集と保存

- oil.nvim と同じく、編集はバッファごとに持つ。`'modified'`（`[+]`）は編集したバッファにだけ付く。
- どのファイラのバッファで `:write`・`:update`・`ZZ` しても、編集のあるファイラのバッファを全部まとめて1つの保存にし、確認の窓に並べる。あるバッファで切り取った行を別のバッファに貼れば、ローカルと rclone のリモートの間でも移動になる。
- `:wq`・`:x`・`ZZ`（`:wqa`・`:xa`）は、保存が済んでからウィンドウを閉じる（Neovim を終える）。確認の窓でやめれば閉じない。
- 行の色は保存で起きること: 新しく作るもの、コピー、移動か名前の変更（`GodaFilerNew`・`GodaFilerCopy`・`GodaFilerMoved`）。他のバッファの編集も見て決める。
- 編集のあるバッファを消すには `!` が要る（`:bdelete!`）。`!` で消すと、そのバッファの編集は捨てる。そこから切り取って別のバッファに貼った行はコピーになり、元のファイルは残る。
- 末尾に `/` を付けた名前はディレクトリになる。`a/b/c.txt` のように書くと途中のディレクトリも作る。
- 小さなローカルの変更（作成 5 件・移動 1 件・コピー 1 件まで、削除なし）は確認なしで実行する。
  それ以外は確認の窓が出て、`y` か `<CR>` で実行、`n`・`q`・`<Esc>` でやめる。
- 失敗したら、そこで止まる。何が済んで何が残ったかを知らせる。
- rclone のリモートのファイルを開くと `goda-filer-file://` のバッファになり、`:write` でリモートに書き戻す。

## undo

undo は編集だけのもの。oil.nvim と同じく、undo は保存をまたがない。バッファがディスクを読むたび（開いたとき、`<C-l>` や `:edit` で読み直したとき、隠しファイルを切り替えたとき、保存のあと）に undo の履歴を消す。

- 保存前の編集は `u` で戻せる。保存は `u` で取り消せない。消したものは、trash のプラグインを入れていれば（既定で入っている）ゴミ箱から手で戻す。
- 保存すると、変更のなかったものも含めて全てのファイラのバッファがディスクを読み直す。
- ディレクトリの開閉はファイルの操作ではないので undo に入らず、`u` で開閉は戻らない。開閉だけでは変更扱いにならない（`'modified'` は「読んだディスクを今の開き方で見たもの」との差で決まる）。
- 開閉しても、それより前の編集を `u` で戻せる。Vim は履歴の中の行を変えられないので、今の枝の各段階に同じ開閉を当てて履歴を積み直す（今の位置より先の redo も残す）。脇の枝、undo の番号と時刻（`:earlier 10m` など）は残らない。`u` や `<C-r>` のカーソルは、その段で変わった最初の行に行く。履歴が長いときは今の位置の前後 500 段まで残す。
- 閉じたディレクトリの中の行を変えた段（undo した編集や redo する編集）は、その中身を履歴の外に取っておく。undo・redo でその段に来ると、ディレクトリが自動で開いて編集が見え、カーソルはその編集の行に行く。閉じても履歴の編集は消えない。
- 消すのは、バッファが読んだ時点で見えていて、今の行に無いものだけ。読んだ後に外で作られたファイルは消さない。
- 消した行を打ち直しただけ（同じ場所・同じ名前・同じ種類）なら、元のものとして扱い、何もしない。
- 編集を含むディレクトリは閉じられない。`zM` は編集のないディレクトリだけを閉じ、残したものを知らせる。
- 編集のあるバッファからも `-` や別のディレクトリへ移れる。バッファはディレクトリ（開いた根）ごとに1つで、移っても元のバッファは隠れて残る。各バッファが自分の履歴を持ち、戻れば編集も履歴もそのまま。編集のないバッファは、戻ったときにディスクを読み直す（履歴は消える）。
- oil.nvim と同じく、ファイラのバッファがどれも見えておらず、どれにも編集が無いとき、隠れたファイラのバッファは隠れてから 2 秒後に消える（2 秒以内にまた見せれば残る）。編集のあるバッファが1つでもあれば、どれも消さない（切り取った行が別のバッファにあるかもしれないため）。
- 読み直し（`<C-l>`）と隠しファイルの切り替えは、編集を保存するか取り消してから行う。
- 履歴はファイルに残さない（`undofile` は使わない）。

## 開き方とキー

ユーザーコマンドも開くキーも用意しない。`goda_filer#open(spec [, opts])`（Lua では `require('goda_filer').open(spec, opts)`）で開く。

spec は `ドメイン:パス` で、ドメインは省けない。

| spec | 開くもの |
|---|---|
| `local:/home/me`・`local:~/src` | ローカルのディレクトリ（絶対パスか `~` から） |
| `rclone:gdrive:docs`・`rclone::sftp,host=example.com:/srv` | rclone のリモート（`rclone:` の後ろは rclone のパスの書き方） |

ドメインの名前は、設定の `main.go` がバックエンドを並べるときに付ける（下の「ドメインとバックエンドを選ぶ」）。
設定に無いドメインやドメインの無い spec はエラーになり、何も開かない。
バッファの名前は `goda-filer://` に spec を正規化したもの（`~` を展開し、`.` や末尾の `/` を取ったもの）を付けたものになる。

`opts` の `new` を真にすると、開いていても新しいバッファで開く（`call goda_filer#open('local:~/src', #{new: v:true})`）。

ファイラの中のキーは Vim の普通の仕組みで決める。どの動作にも `<Plug>(goda-filer-…)` の割り当てがあり、README の既定のキーは `ftplugin/goda_filer.vim` の buffer-local な `nmap` にすぎない。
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

## ウィンドウと見た目

ファイラは今のウィンドウに開き、ファイルも同じウィンドウで開く（netrw と同じ）。分割・タブ・浮動窓などのウィンドウの扱いはこのプラグインでは持たない。`:vsplit | call goda_filer#open('local:' .. getcwd())` のように Vim の操作や自分の設定で組む。戻るには `<C-^>` や `:b#` を使う。

ファイラのバッファの filetype は `goda_filer`。ID を隠すための `conceallevel` と `concealcursor` だけをウィンドウに設定する。`cursorline` や `wrap` などの見た目は `ftplugin/goda_filer.lua` などで自分で決める。

## 同梱しないもの

次の2つは goda-filer に入っていない。要るなら自分の設定に書く。

- **既定のファイラ:** `:edit .` などでディレクトリを開いたときに goda-filer で開く。
- **URL 風の open:** `:edit goda-filer://local:~/src` のように名前で開く。セッションや `:restart` でファイラのバッファを戻すのにも要る。

URL 風の open は、自分の `BufReadCmd` から `opts.buf` を付けて呼べば作れる。

```lua
vim.api.nvim_create_autocmd('BufReadCmd', {
  pattern = 'goda-filer://*',
  callback = function(a)
    local spec = a.match:gsub('^goda%-filer://', ''):gsub(' %(%d+%)$', '')
    vim.fn['goda_filer#open'](spec, { buf = a.buf })
  end,
})
-- rclone のリモートのファイルは goda-filer-file://spec を goda_filer#open_file() で同じように読む
```

ファイラが自分で作ったバッファは、これが無くても `:edit` で読み直せる。

## 遅延読み込み

遅延読み込みにしてよい（`goda_filer#open()` で読む）。ただし、まだ読んでいないプラグインの Go のコードを goda.vim が見つけられないプラグインマネージャー（プラグインを別々の場所に置くもの、古いバージョンを残すもの）では、goda.vim の `g:goda#workspace` に入っているプラグインの場所を設定する。設定しないと、このプラグインは go.mod に書いたバージョンでビルドされる。

`require('goda_filer')` から読み込むと、プラグインマネージャーによっては goda.vim が読まれない（rsplug など）。そのときは `goda_filer#open()` から開く（rsplug なら `on_func`）。

バイナリは `stdpath('cache')/goda-filer/` にできる。既定ではこのプラグインの `config/` をそのまま設定として使う。

## ドメインとバックエンドを選ぶ

既定の `config/main.go` は、ドメイン `local` と `rclone` を並べ、ゴミ箱と Git の印を入れる。`config/` が取り込む rclone のバックエンドは alias・crypt・drive・local・s3・sftp・webdav。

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

ドメインの名前、使う rclone のバックエンド、ゴミ箱や Git の印の有無を変えたいときは、`config/` を
`stdpath('config')/goda-filer`（または `g:goda_filer#config_dir`）にコピーして `main.go` を書き換える。
たとえば `"gd": rclonefs.Opener()` にすれば spec は `gd:gdrive:docs` になり、`Trashes` を消せば削除は完全な削除になる。
自分で書いたバックエンドを足すのも同じ（[プラグイン](plugins.md)）。
コピーした `go.mod` の `replace` は、このプラグインのディレクトリを指すように直す
（プラグインはまだリリースしていないので、モジュールを取りに行けない）。
