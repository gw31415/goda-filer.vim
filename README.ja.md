# goda-filer.vim

ディレクトリをバッファとして編集する Neovim・Vim のファイラ。

[English](README.md) | 日本語

![行を書き換えて :write すると、ファイルの名前が変わる](assets/demo.gif)

## 特徴

- バッファを編集して保存すると、作成・移動・リネーム・コピー・削除
- ローカルと [rclone](https://rclone.org) のリモート（Google Drive・S3・SFTP など）に対応
- バックエンドをまたいだ移動・コピー
- 保存前の確認
- LSP による診断と補完
- Git の status と log の編集
- マウントして OS のアプリで開く
- Go によるバックエンドの追加

## 動作要件

- Neovim 0.11 以降、または `+lua` 付きの Vim 9.2 以降
- Go 1.26 以降
- [goda.vim](https://github.com/Shougo/goda.vim)
- Linux か macOS（Windows は試していない）

## インストール

[lazy.nvim](https://github.com/folke/lazy.nvim) では次のように書く。

```lua
{
  'gw31415/goda-filer.vim',
  dependencies = { 'Shougo/goda.vim' },
  build = ':call goda_filer#build()',
}
```

ほかのプラグインマネージャーでは、インストールと更新のあとに `:call goda_filer#build()` を実行する。

## 使い方

コマンドもグローバルなキーマップも無い。開くキーマップを自分で設定する。

```vim
nnoremap <Leader>e <Cmd>call goda_filer#open('local:' .. getcwd())<CR>
```

場所は `ドメイン:パス` で書く。

```vim
call goda_filer#open('local:~/src')          " ローカルのディレクトリ
call goda_filer#open('rclone:gdrive:docs')   " rclone のリモート
call goda_filer#open('gitstatus:~/src/proj') " Git の status
```

行を編集して `:write` する。

| 操作 | 結果 |
|---|---|
| 名前を書き換える | リネーム |
| 行を足す（末尾 `/` でディレクトリ） | 作成 |
| 行を消す | 削除（ローカルはゴミ箱へ） |
| `dd` して別の場所に `p` | 移動 |
| `yy` して別の場所に `p` | コピー |

確認ウィンドウで `y` を押すと実行する。`<CR>` でファイルを開き、`-` で親ディレクトリへ移る。

## 設定

設定はグローバル変数で、`setup()` は無い。

```vim
let g:goda_filer_show_hidden = v:true  " 隠しファイルも表示する
let g:goda_filer_confirm = v:false     " 保存前に確認しない
```

## ドキュメント

関数・キーマップ・設定・イベントなどは `:help goda-filer` にある（日本語は `:help goda-filer@ja`）。

## ライセンス

MIT
