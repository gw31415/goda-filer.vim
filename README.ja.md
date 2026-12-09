# goda-filer.vim

ディレクトリをバッファとして編集する Neovim・Vim のファイラです。

[English](README.md) | 日本語

![行を書き換えて :write すると、ファイルの名前が変わる](assets/demo.gif)

## 特徴

- バッファの編集で作成・移動・リネーム・コピー・削除
- ローカルと [rclone](https://rclone.org) のリモート（Google Drive・S3・SFTP など）に対応
- バックエンドをまたいだ移動・コピー
- LSP による診断と補完
- Git の status と log の編集
- Go によるバックエンドの追加

## 動作要件

- Neovim 0.11 以降、または `+lua` 付きの Vim 9.2 以降
- Go 1.26 以降
- [goda.vim](https://github.com/Shougo/goda.vim)
- Linux・macOS

## インストール

[lazy.nvim](https://github.com/folke/lazy.nvim):

```lua
{
  'gw31415/goda-filer.vim',
  dependencies = { 'Shougo/goda.vim' },
  build = ':call goda_filer#build()',
}
```

ほかのプラグインマネージャーでは、インストール後と更新後に `:call goda_filer#build()` を実行してください。

## 使い方

コマンドは無いので、開くキーマップを設定してください。

```vim
nnoremap <Leader>e <Cmd>call goda_filer#open('local:' .. getcwd())<CR>
```

```vim
call goda_filer#open('local:~/src')          " ローカルのディレクトリ
call goda_filer#open('rclone:gdrive:docs')   " rclone のリモート
call goda_filer#open('gitstatus:~/src/proj') " Git の status
```

| 操作 | 結果 |
|---|---|
| 名前を書き換える | リネーム |
| 行を足す（末尾 `/` でディレクトリ） | 作成 |
| 行を消す | 削除 |
| `dd` して別の場所に `p` | 移動 |
| `yy` して別の場所に `p` | コピー |

`:write` で確認ウィンドウが開き、`y` で実行します。

## 設定

```vim
let g:goda_filer_show_hidden = v:true  " 隠しファイルも表示する
let g:goda_filer_confirm = v:false     " 保存前に確認しない
```

## ドキュメント

`:help goda-filer`（日本語は `:help goda-filer@ja`）を参照してください。

## ライセンス

Apache-2.0
