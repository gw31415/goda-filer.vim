# goda-filer.vim の詳しい説明

README に書いていない細かい動きと、設定の仕方。UI は [fyler.nvim](https://github.com/A7Lavinraj/fyler.nvim) を参考にしている。

## 編集と保存

- oil.nvim と同じく、編集はバッファごとに持つ。`'modified'`（`[+]`）は編集したバッファにだけ付く。
- どのファイラのバッファで `:write`・`:update`・`ZZ` しても、編集のあるファイラのバッファを全部まとめて1つの保存にし、確認の窓に並べる。あるバッファで切り取った行を別のバッファに貼れば、ローカルと rclone のリモートの間でも移動になる。
- `:wq`・`:x`・`ZZ`（`:wqa`・`:xa`）は、保存が済んでからウィンドウを閉じる（Neovim を終える）。確認の窓でやめれば閉じない。
- 行の色は保存で起きること: 新しく作るもの、コピー、移動か名前の変更（`GodaFilerNew`・`GodaFilerCopy`・`GodaFilerMoved`）。他のバッファの編集も見て決める。
- 編集のあるバッファを消すには `!` が要る（`:bdelete!`）。`!` で消すと、そのバッファの編集は捨てる。そこから切り取って別のバッファに貼った行はコピーになり、元のファイルは残る。
- 行の文字は項目のラベルで、ふつうはラベルが名前。書き換えると名前の変更になる。バックエンドが名前とは別のラベルを持つとき（`gitstatus:` の状態の2文字。[gitstatus](gitstatus.md)）は、名前は行の後ろに飾りの文字で出て、行の文字を書き換えるとそのバックエンドの操作になる。そのバッファでは行を足す・移す・複製することはできず（保存の前に診断で止める）、行を消すとそのバックエンドの削除になる。ディレクトリは最初から開いて出る。
- 末尾に `/` を付けた名前はディレクトリになる。`a/b/c.txt` のように書くと途中のディレクトリも作る。
- 小さなローカルの変更（作成 5 件・移動 1 件・コピー 1 件まで、削除なし）は確認なしで実行する。
  それ以外は確認の窓が出て、`y` か `<CR>` で実行、`n`・`q`・`<Esc>` でやめる。
- 失敗したら、そこで止まる。何が済んで何が残ったかを知らせる。
- rclone のリモートのファイルは、`open_file(spec, {buf = …})` で読んだバッファで開き、`:write` でリモートに書き戻す（どのバッファで開くかは設定が決める。下の「開くバッファと名前」）。

### 貼り付け

`p`・`P`・`:put` などで入れた行は、入った場所の深さに揃える。行の字下げがどのディレクトリにあるかを表すので、別の深さや別のバッファから取った行も、そこに合うよう字下げを直す。直した字下げは貼り付けと同じ 1 つの undo の段になる。

- `p`（行の後ろ）: その行の横に入る。その行が開いたディレクトリなら、その中の先頭に入る。
- `P`（行の前）: その行の横に入る。
- 開いたディレクトリの終わり: 最後の行で `p` すれば中に、その次の行で `P` すれば外（ディレクトリの横）に入る。
- `p` と `P` は、貼り付ける前のカーソル行で見分ける。
- 貼った行どうしの形は保つ。前の行より深い行は 1 段下（前の行がディレクトリのとき）、前のどれかの行と同じかそれより浅い行はその横になる。空白とタブが混ざっていても（タブは空白 2 つ）、1 段を空白 2 つに直す。ファイルの下には入れず、横に置く。
- 直すのは、行を足すだけの新しい変更のときだけ。undo・redo で戻ってきた行や、挿入モードで打った行はそのまま。

### 開いたディレクトリと新しい行

- 開いた空のディレクトリの下には、行の代わりに `(empty)` と出す（ハイライトは `GodaFilerEmpty`）。隠しファイルだけがあって見せていないときは、その数を `(2 hidden)` のように出す。開いたルートが空のときも、その 1 行に同じものを出す。中に行を書き始めると消える。空のディレクトリも `za`・`zc`・`zM` で普通に閉じる。
- ファイラのバッファの indent（`indent/goda_filer.vim`）は、`o` で開いたディレクトリの行の下に足す行をその中（先頭）の深さにする。`p` と同じ決まりで、空のディレクトリの中に作るときもこれで足せる。`O` やほかの行での `o` は `'autoindent'` のまま（上の行・その行と同じ深さ）。
- 1 段は空白 2 つ。indent は `expandtab`・`shiftwidth=2` にする（タブは 1 段と読むため）。使わないなら `filetype indent off` か、`after/indent/goda_filer.vim` で `indentexpr` を変える。

### 保存できない編集

同じ場所に 2 行（同じディレクトリの同じ名前）、ファイルの下の行、使えない名前（`/` を含む、`.`・`..`）、ディレクトリをその中へ移す、などがあると保存しない。どれも一度に全部見つけ、編集している間からその行に出す。`:write` はどの出し方でも断り、最初の 1 つと残りの数を知らせる。見えていない場所にもう同じ名前がある（`exists`）、書き込めない（`read-only`）は保存のときにだけ分かり、そのバッファを変えるまで出たままになる。

見つけるのは Go の側で、goda-filer に組み込みの言語サーバーが LSP の診断（`textDocument/publishDiagnostics`）として出す。エディタの側に診断のコードは無い。

### 組み込みの言語サーバー

ファイラのバッファを開くと、goda-filer は自分の言語サーバー（`goda_filer`）を host のプロセスの中で立て、Neovim の LSP クライアント（`vim.lsp.start`）でそのバッファにつなぐ。設定は要らない。サーバーは最初のファイラのバッファで立ち、Unix のソケット（`$TMPDIR/goda-filer-<uid>/lsp-<pid>.sock`。Windows では `127.0.0.1` の TCP）で待つ。

- 診断: 保存できない編集（`duplicate`・`exists`・`read-only`・`bad-edit` など。同じ場所のもう一方の行は `relatedInformation`）と、保存はできるが知っておくこと（`edit-warning`。Warning）。`]d`・`[d`、サイン、virtual text、float、`setloclist`、Trouble は `vim.diagnostic.config()` のとおり。保存のときにだけ分かる `exists`・`read-only` は、そのバッファが変わるまで出たまま。
- 補完（`textDocument/completion`）: バックエンドが `backend.Guide`（[プラグイン](plugins.md)）のバッファ（`gitstatus:` など）で、項目の行に書けるラベルと、それぞれで何が起きるか（`detail`）、意味（`documentation`）。候補はラベル全体を置き換える（`textEdit`）。
- ホバー（`textDocument/hover`）: カーソルの行の項目の説明（`backend.Guide` の `Describe`。コミットなら `git show`）。

キーは割り当てないので、組み込みの補完（`vim.lsp.completion`、`<C-x><C-o>`）や ddc・nvim-cmp の LSP のソース、`K` など、クライアントのもので使う。goda-filer の分だけ見た目を変えるときは、`vim.lsp.get_clients({ name = 'goda_filer' })` のクライアントの namespace（`vim.lsp.diagnostic.get_namespace(client.id)`）に `vim.diagnostic.config(opts, ns)` する。位置は `positionEncoding` に utf-8 を挙げたクライアント（Neovim）にはバイトで、ほかには UTF-16 に直して送る。

Vim で使えるようにするときは、同じサーバーに vim-lsp や yegappan/lsp から標準入出力（`nc -U`）でつなぐ形にする予定（まだ無い）。Vim 9 には組み込みの LSP クライアントが無い。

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
- ファイラの中での移動（`<CR>` でディレクトリに入る、親へ移る）は、今のバッファに編集が無ければ、設定が対応していれば（下の `reuse`）同じバッファに行き先を読み直し、バッファを増やさない。編集がある、ほかのウィンドウにも出ている、行き先が既に別のバッファで開いているときは新しいバッファに開く。`open()` で外から開くときはいつも別のバッファ（開いていればそれ）なので、そうして開いたディレクトリ同士は `<C-^>` で行き来できる。隠れたバッファを時間で消すことはしない。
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
spec は正規化される（`~` を展開し、`.` や末尾の `/` を取る）。どのバッファに開くか、その名前は設定が決める（下の「開くバッファと名前」）。

`opts` の `new` を真にすると、開いていても新しいバッファで開くよう設定に頼む（`call goda_filer#open('local:~/src', #{new: v:true})`）。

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
| `(goda-filer-toggle)` / `(goda-filer-expand)` / `(goda-filer-collapse)` / `(goda-filer-collapse-all)` | 開閉 / 開く / 閉じる / 全部閉じる |
| `(goda-filer-expand-recursive)` / `(goda-filer-expand-all)` | カーソルのディレクトリを下まで全部開く / 全部開く（既定は `zO` / `zR`） |
| `(goda-filer-system-open)` | OS の既定のアプリで開く |
| `(goda-filer-refresh)` | 読み直す |
| `(goda-filer-enter)` | カーソルのディレクトリをルートにする（既定のキーなし） |
| `(goda-filer-toggle-hidden)` | 隠しファイルの表示を切り替える（既定のキーなし） |

ディレクトリは最初はどれも閉じて出る。バッファがディスクを読むたび（開いた・読み直した・保存した）に `User GodaFilerRead`（`data` は `{buf, spec}`）が出るので、最初から開いておきたいもの（Git の変更の一覧など）は設定がそこで開く。

```lua
vim.api.nvim_create_autocmd('User', {
  pattern = 'GodaFilerRead',
  callback = function(a)
    if a.data.spec:match('^gitstatus:') then
      vim.api.nvim_buf_call(a.data.buf, function() require('goda_filer').run('expand_all') end)
    end
  end,
})
```

## ウィンドウと見た目

ファイラは今のウィンドウに開き、ファイルも同じウィンドウで開く（netrw と同じ）。分割・タブ・浮動窓などのウィンドウの扱いはこのプラグインでは持たない。`:vsplit | call goda_filer#open('local:' .. getcwd())` のように Vim の操作や自分の設定で組む。戻るには `<C-^>` や `:b#` を使う。

ファイラのバッファの filetype は `goda_filer`。ID を隠すための `conceallevel` と `concealcursor` だけをウィンドウに設定する。`cursorline` や `wrap` などの見た目は `ftplugin/goda_filer.lua` などで自分で決める。

## 開くバッファと名前

goda-filer はバッファの名前を決めない。ファイラで選んだファイルやディレクトリ、`open(spec)`・`open_file(spec)`（`opts.buf` 無し）を開くとき、`User GodaFilerOpen` を出して設定に頼むだけで、何で開くかは設定が決める。設定が無ければ何も開かず、そう知らせる。

`data` は次のもの。

| キー | 中身 |
|---|---|
| `spec` | 正規化した spec |
| `dir` | ディレクトリなら真 |
| `new` | `open(spec, {new = true})` で、開いていても新しいバッファが欲しいとき真 |
| `reuse` | 行き先を読み直してよい今のバッファ。ファイラの中での移動（`<CR>`、親へ）では編集の無い今のファイラのバッファ、`open(spec, {replace = buf})` ではその `buf`。無視すれば新しいバッファに開く |
| `local_path` | ファイルにローカルのパスがあればそれ（選んだファイルのときだけ） |
| `name` | 項目の名前（選んだファイルのときだけ） |

`reuse` に応えるには、`open(spec, {buf = reuse})` でそのバッファに読み（読めなければ元のまま `nil` が返る）、`:keepalt file` で名前を変える。`:file` は古い名前の読まれていないバッファを残すので、それは消す。

### ディレクトリのバッファから開く（`opts.replace`）

`:edit dir` は、まず空のバッファ（ここでは「代わりのバッファ」）を作る。netrw の代わりにこれをファイラで開くとき（`BufEnter`・`FileType`・`BufReadCmd` などで横取りするとき）は、`open(spec, {replace = そのバッファ})` で開く。代わりのバッファを `:edit` で別のファイラに替えてから消すと、ウィンドウの `#` が消えたバッファを指し、`:edit dir` の前にいたバッファへ `<C-^>` で戻れなくなるため。

- `replace` のバッファは `reuse` として設定に渡り、設定が応えればそのバッファにファイラを読む。ウィンドウのバッファは替わらないので、`#` もジャンプリストもそのまま残る。
- 設定が別のバッファを出したとき（そのディレクトリが既に開いている、設定が `reuse` に応えない）は、goda-filer が代わりのバッファを消し、ウィンドウの `#` を代わりのバッファの前のもの（`:edit dir` の前にいたバッファ）に戻す。
- 今のウィンドウのバッファでないもの、編集のあるもの、ほかのウィンドウにも出ているもの、ファイラのバッファは代わりにしない（`replace` が無いのと同じに開き、残す）。

```lua
vim.api.nvim_create_autocmd('BufEnter', {
  callback = function(a)
    if vim.bo[a.buf].buftype ~= '' or vim.fn.isdirectory(a.file) == 0 then return end
    vim.schedule(function()
      if vim.api.nvim_get_current_buf() == a.buf then
        require('goda_filer').open('local:' .. vim.fn.fnamemodify(a.file, ':p'), { replace = a.buf })
      end
    end)
  end,
})
```

設定は今のウィンドウに開く。ディレクトリは `open(spec, {buf = …})`、ローカルのパスの無いファイルは `open_file(spec, {buf = …})` でバッファに読む。たとえば `goda-filer://spec` と `goda-filer-file://spec` の名前で開き、その名前の `BufReadCmd` で読む形にすれば、`:edit goda-filer://local:~/src` で開けて、セッションや `:restart` でも戻る。autocmd の中で `:edit` するので `nested = true` が要る。

```lua
local group = vim.api.nvim_create_augroup('my_goda_filer', {})
vim.api.nvim_create_autocmd('User', {
  group = group, pattern = 'GodaFilerOpen', nested = true,
  callback = function(a)
    local d = a.data
    local name
    if d.dir then
      name = 'goda-filer://' .. d.spec
      local n = 1
      while d.new and vim.fn.bufexists(name) == 1 do
        n = n + 1
        name = ('goda-filer://%s (%d)'):format(d.spec, n)
      end
      if d.reuse and vim.fn.bufexists(name) == 0 then
        local old = vim.api.nvim_buf_get_name(d.reuse)
        if require('goda_filer').open(d.spec, { buf = d.reuse }) == d.reuse then
          vim.api.nvim_buf_call(d.reuse, function() vim.cmd('keepalt file ' .. vim.fn.fnameescape(name)) end)
          for _, b in ipairs(vim.api.nvim_list_bufs()) do
            if b ~= d.reuse and vim.api.nvim_buf_get_name(b) == old and not vim.api.nvim_buf_is_loaded(b) then
              vim.api.nvim_buf_delete(b, { force = true })
            end
          end
          vim.cmd('buffer ' .. d.reuse)
        end
        return
      end
    elseif d.local_path then
      name = vim.fn.fnamemodify(d.local_path, ':~:.') -- 作業ディレクトリからの相対パス
    else
      name = 'goda-filer-file://' .. d.spec
    end
    vim.cmd.edit(vim.fn.fnameescape(name))
  end,
})
vim.api.nvim_create_autocmd('BufReadCmd', {
  group = group, pattern = 'goda-filer://*',
  callback = function(a)
    local spec = a.match:gsub('^goda%-filer://', ''):gsub(' %(%d+%)$', '')
    vim.fn['goda_filer#open'](spec, { buf = a.buf })
  end,
})
vim.api.nvim_create_autocmd('BufReadCmd', {
  group = group, pattern = 'goda-filer-file://*',
  callback = function(a)
    vim.fn['goda_filer#open_file'](a.match:gsub('^goda%-filer%-file://', ''), { buf = a.buf })
  end,
})
```

ファイラが読んだバッファは、名前によらず `:edit` で読み直せ、`:write` で保存できる（バッファごとの `BufReadCmd`・`BufWriteCmd` を持つ）。編集のないファイラのバッファは、`open()` でまた見せたときにディスクを読み直す。

## 同梱しないもの

次のものは goda-filer に入っていない。要るなら自分の設定に書く。

- **開くバッファと名前:** 上の `User GodaFilerOpen`。
- **既定のファイラ:** `:edit .` などでディレクトリを開いたときに goda-filer で開く。`open()` に `replace` を渡す（上の「ディレクトリのバッファから開く」）。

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
