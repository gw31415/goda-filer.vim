# goda-filer.vim

ディレクトリをバッファとして編集する Neovim・Vim のファイラ。

[English](README.md) | 日本語

![行を書き換えて :write すると、ファイルの名前が変わる](assets/demo.gif)

## 特長

- 行を書き換えて `:write` すると、名前の変更・作成・削除・移動・コピーになる
- ローカルのファイルも [rclone](https://rclone.org) のリモート（Google Drive・S3・SFTP など）も同じ操作で扱う
- 1 回の保存で複数のディレクトリやバックエンドをまたげる（ローカルからリモートへ移すなど）
- 保存の前に計画を確認できる。保存は裏で進む
- 保存できない編集は、言語サーバーの診断として編集中に出る
- Git の変更の一覧でステージや変更の取り消しを、コミットの一覧で並べ替えや件名の書き換えをする
- リモートのファイルも、マウントすれば OS のアプリで開ける
- バックエンドは Go で書き、自分で足せる（[goda.vim](https://github.com/Shougo/goda.vim) の上で動く）

## 必要なもの

- Neovim 0.11 以降、または `+lua` 付きの Vim 9.2 以降
- Go 1.26 以降
- [goda.vim](https://github.com/Shougo/goda.vim)
- Linux か macOS（Windows は試していない）

## 入れ方

[lazy.nvim](https://github.com/folke/lazy.nvim) では次のように書く。

```lua
{
  'gw31415/goda-filer.vim',
  dependencies = { 'Shougo/goda.vim' },
  build = ':call goda_filer#build()',
}
```

ほかのプラグインマネージャーでは、入れたあとと更新したあとに `:call goda_filer#build()` を実行する。

## 使ってみる

ユーザーコマンドもグローバルなキーも無い。開くキーを自分で割り当てる。

```vim
nnoremap <Leader>e <Cmd>call goda_filer#open('local:' .. getcwd())<CR>
```

場所は `ドメイン:パス` で書く。

```vim
call goda_filer#open('local:~/src')          " ローカルのディレクトリ
call goda_filer#open('rclone:gdrive:docs')   " rclone のリモート
call goda_filer#open('gitstatus:~/src/proj') " Git の変更の一覧
```

開いたら、行を書き換えて `:write` する。

| こうすると | こうなる |
|---|---|
| 名前を書き換える | 名前の変更 |
| 行を足す（末尾に `/` でディレクトリ） | 作成 |
| 行を消す | 削除（ローカルはゴミ箱へ） |
| `dd` して別の場所に `p` | 移動 |
| `yy` して別の場所に `p` | コピー |

確認のウィンドウで `y` を押すと実行する。`<CR>` でファイルを開き、`-` で親のディレクトリへ移る。

## 設定

設定はグローバル変数で、`setup()` は無い。

```vim
let g:goda_filer_show_hidden = v:true  " 隠しファイルも見せる
let g:goda_filer_confirm = v:false     " 保存の前に聞かない
```

## ドキュメント

関数・キー・設定・イベントなどは `:help goda-filer` にある（日本語は `:help goda-filer@ja`）。

## ライセンス

MIT
