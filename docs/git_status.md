# 組み込みプラグイン git_status（Git の状態をサイン列に）

ファイラのバッファで、各項目の Git の状態をサイン列に出す Lua の組み込みプラグイン。左の列がステージ（index）、右の列が作業ツリー。

```
M   a.txt          ステージ済みの変更
 M  b.txt          ステージしていない変更
MM  c.txt          両方
A   new.txt        追加してステージ済み
??  tmp/           追跡していない
UU  conflict.txt   コンフリクト
!!  node_modules/  無視されている（隠しファイルを出しているとき）
```

ディレクトリには中の変更をまとめて出す。列ごとに、中の文字が 1 種類ならその文字、混ざっていれば `M`、コンフリクトがあれば `U`。中が無視されているだけのディレクトリには付けない。ディレクトリの中にある別の作業ツリー（サブモジュールや入れ子のリポジトリ）では、中の項目はその作業ツリーの状態、ディレクトリ自体は外の作業ツリーでの状態になる。

ローカルのファイル（`local:` のバックエンド）だけが対象。rclone のリモートには出さない。

Go の印 `plugins/git`（名前の後ろに 1 文字）とは別のもので、どちらか片方を使えばよい。印は描くときにしか読まないが、こちらは下の「いつ読み直すか」のとおり、ファイラの外での変更にも付いてくる。

今は Neovim 専用。`git status` の読み取りと集計（`lua/goda_filer/git_status/status.lua`）はエディタの API を使わないので、Vim でもサインの置き方だけを足せば使える。

## 使い方

`g:goda_filer_git_status` を真にすると、ファイラのバッファ全部に出る。`setup()` も呼ぶものも無い。値は使うたびに読むので、あとから変えてもよい（偽にすると次に読み直すときに消える）。

```lua
vim.g.goda_filer_git_status = true
```

サインは 1 項目に 2 つ置くので、ファイラのウィンドウのサイン列を 2 つ分にする（ウィンドウの設定なので、自分の設定で）。

```lua
-- after/ftplugin/goda_filer.lua
vim.opt_local.signcolumn = 'auto:2-3' -- 2 列は常に、問題のサインが重なれば 3 列
```

## 設定

| 変数 | 既定 | |
|---|---|---|
| `g:goda_filer_git_status` | `v:false` | 出すかどうか |
| `g:goda_filer_git_status_ignored` | `v:true` | 無視されている項目に `!!` を出す |
| `g:goda_filer_git_status_priority` | `8` | サインの優先度（ステージの列はこれより 1 高い）。vim.diagnostic のサイン（既定 10）より低くしてあり、列が足りなければ問題のサインが残る |

ハイライトは `GodaFilerGitStatus{Index,WorkingTree}{Added,Modified,Renamed,Copied,TypeChanged,Deleted,Unmerged,Untracked,Ignored}`。既定では `Added`・`Changed`・`Removed`・`DiagnosticError`・`DiagnosticHint`・`Comment` へのリンク。

## いつ読み直すか

`git status --porcelain=v1 -z` を作業ツリーごとに非同期で走らせ、結果を次のときまで使う。

- ファイラのバッファがディスクを読んだとき（開いた・保存した・読み直した・ディレクトリを開閉した）と、ウィンドウに出たとき
- ファイルを書いた・シェルコマンドやターミナルから戻った・Neovim にフォーカスが戻ったとき
- `.git` の `index`・`HEAD` が変わったとき（別の端末での `git add`・コミットなど）

`--no-optional-locks` で読むので、index を書き換えず、ほかの git のコマンドを止めない。

`require('goda_filer.git_status').refresh()` で読み直せる。

## しくみ

core のフックは使わない。`FileType goda_filer` でバッファの行の変化を見張り（`nvim_buf_attach`）、行の字下げから各項目のパスを組み立てる。バッファがどのディレクトリを出しているかだけを、一番上の項目 1 つの `require('goda_filer').entry()` で聞く。

## テスト

`go test ./test` の `TestGitStatus`（`nvim` と `git` があるとき）。集計だけなら `nvim -l test/git_status_status.lua`。
