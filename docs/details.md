# goda-filer.vim の詳しい説明

README に書いていない細かい動きと、設定の仕方。UI は [fyler.nvim](https://github.com/A7Lavinraj/fyler.nvim) を参考にしている。

## 編集と保存

- 開いているファイラのバッファは全部一緒に保存される。あるバッファで切り取った行を別のバッファに貼れば、ローカルと rclone のリモートの間でも移動になる。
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
- Vim は履歴を残したまま行を変えられないので、開閉でも undo の履歴は消える。開閉より前の編集は残るが、`u` では戻せない。編集をまとめて捨てるのは `:edit!`。
- 消すのは、バッファが読んだ時点で見えていて、今の行に無いものだけ。読んだ後に外で作られたファイルは消さない。
- 消した行を打ち直しただけ（同じ場所・同じ名前・同じ種類）なら、元のものとして扱い、何もしない。
- 編集を含むディレクトリは閉じられない。`zM` は編集のないディレクトリだけを閉じ、残したものを知らせる。
- 編集のあるバッファからも `-` や別のディレクトリへ移れる。各バッファが自分の履歴を持ち、`:write` は変更のあるバッファをまとめて保存する。読み直し（`<C-l>`）と隠しファイルの切り替えは、編集を保存するか取り消してから行う。
- 履歴はファイルに残さない（`undofile` は使わない）。

## 開き方とキー

ユーザーコマンドは用意しない。開くのは次のどれか。

| 開き方 | 開くもの |
|---|---|
| `<Plug>(goda-filer-open)` | 今のディレクトリ |
| `goda_filer#open([spec [, opts]])` | spec（ローカルのパスか `remote:path`）。省くと今のディレクトリ |
| `require('goda_filer').open(spec, opts)` | 同じ（Lua） |

`opts` の `new` を真にすると、開いていても新しいバッファで開く（`call goda_filer#open('~/src', #{new: v:true})`）。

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

ファイラは今のウィンドウに開き、ファイルも同じウィンドウで開く（netrw と同じ）。分割・タブ・浮動窓などのウィンドウの扱いはこのプラグインでは持たない。`:vsplit | call goda_filer#open()` のように Vim の操作や自分の設定で組む。戻るには `<C-^>` や `:b#` を使う。

ファイラのバッファの filetype は `goda_filer`。ID を隠すための `conceallevel` と `concealcursor` だけをウィンドウに設定する。`cursorline` や `wrap` などの見た目は `ftplugin/goda_filer.lua` などで自分で決める。

## 同梱しないもの

次の2つは goda-filer に入っていない。要るなら自分の設定に書く。

- **既定のファイラ:** `:edit .` などでディレクトリを開いたときに goda-filer で開く。ディレクトリのバッファの `BufEnter` から `goda_filer#open(path)` を呼ぶ。
- **URL 風の open:** `:edit goda-filer://~/src` のように名前で開く。セッションや `:restart` でファイラのバッファを戻すのにも要る。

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

遅延読み込みにしてよい（`<Plug>(goda-filer-open)` か `goda_filer#open()` で読む）。ただし、まだ読んでいないプラグインの Go のコードを goda.vim が見つけられないプラグインマネージャー（プラグインを別々の場所に置くもの、古いバージョンを残すもの）では、goda.vim の `g:goda#workspace` に入っているプラグインの場所を設定する。設定しないと、このプラグインは go.mod に書いたバージョンでビルドされる。

`require('goda_filer')` から読み込むと、プラグインマネージャーによっては goda.vim が読まれない（rsplug など）。そのときは `goda_filer#open()` から開く（rsplug なら `on_func`）。

バイナリは `stdpath('cache')/goda-filer/` にできる。既定ではこのプラグインの `config/` をそのまま設定として使う。`config/` が取り込む rclone のバックエンドは alias・crypt・drive・local・s3・sftp・webdav。

## rclone のバックエンドを選ぶ

使う rclone のバックエンドを変えたいときは、`config/` を
`stdpath('config')/goda-filer`（または `g:goda_filer#config_dir`）にコピーして
`main.go` の import を書き換える。バックエンドのプラグインを足すのも同じ（[プラグイン](plugins.md)）。
コピーした `go.mod` の `replace` は、このプラグインのディレクトリを指すように直す
（プラグインはまだリリースしていないので、モジュールを取りに行けない）。
