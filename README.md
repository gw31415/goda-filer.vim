# goda-filer.vim

A Neovim file manager that edits directories as buffers: rename, create,
delete, move and copy by editing lines and `:write`, for local files and any
[rclone](https://rclone.org) remote alike, through backends written in Go
(on [goda.vim](https://github.com/Shougo/goda.vim)). Neovim 0.11+ or Vim
9.1+ with `+lua`, Go 1.26+, Linux and macOS. See `:help goda-filer`.

ディレクトリをテキストのように編集する Neovim のファイラ。
行を書き換えて `:w` すると、そのとおりにファイルが変わる。
ローカルのファイルも [rclone](https://rclone.org) のリモート（Google Drive・S3・SFTP など）も同じ操作で扱える。

## 入れ方

Neovim 0.11 以降（または `+lua` 付きの Vim 9.1.0071 以降。違いは `:help goda-filer-vim`）と Go 1.26 以降が要る。Linux と macOS で動かしている（Windows は試していない）。[goda.vim](https://github.com/Shougo/goda.vim) と一緒に入れる。

[lazy.nvim](https://github.com/folke/lazy.nvim) では次のように書く。

```lua
{
  'gw31415/goda-filer.vim',
  dependencies = { 'Shougo/goda.vim' },
  build = ':call goda_filer#build()',
}
```

ほかのプラグインマネージャーでは、入れたあとと更新したあとに `:call goda_filer#build()` を 1 回実行する。

## 使い方

ユーザーコマンドもグローバルなキーも無い。関数か `:edit` で開く。場所は `ドメイン:パス`（spec）で書く。

```vim
call goda_filer#open('local:~/src')         " ローカルのディレクトリ
call goda_filer#open('rclone:gdrive:docs')  " rclone のリモート
edit goda-filer://local:~/src               " :edit でも（セッションにも残る）
```

開くキーは自分で割り当てる。たとえば `<Leader>e` で今のディレクトリを開く。

```vim
nnoremap <Leader>e <Cmd>call goda_filer#open('local:' .. getcwd())<CR>
```

| こうすると | こうなる |
|---|---|
| 名前を書き換えて `:w` | 名前の変更 |
| 行を足して `:w` | ファイルを作る（末尾に `/` でディレクトリ） |
| 開いたディレクトリの行で `o` | その中に行を足す（空のディレクトリでも） |
| 行を消して `:w` | 削除（ローカルはゴミ箱へ） |
| `dd` して別の場所に `p`、`:w` | 移動 |
| `yy` して別の場所に `p`、`:w` | コピー |

保存する前なら `u` で戻せる。保存の前に確認が出る（`y` で実行、`n` でやめる）。保存は裏で進み、その間ファイラのバッファは変えられない。
バッファに出ていない既にあるファイルを上書きすることはない（行を別の行の位置に置いてその名前にすると、元の方を先に消して置き換える）。

## キー

| キー | 動作 |
|---|---|
| `<CR>` | ファイルを開く・ディレクトリに入る |
| `-` | 親のディレクトリへ |
| `za` / `zo` / `zc` / `zM` | その場で開閉 / 開く / 閉じる / 全部閉じる |
| `zO` / `zC` / `zR` | 下も全部開く / 下も全部閉じる / 全部開く |
| `gx` | OS のアプリで開く（ローカルのファイルだけ。ほかは[マウントして開く](docs/mount.md)） |

Vim に元から意味のあるキー（netrw の `<CR>`・`-`、折りたたみの `z`、`gx`）だけを、ファイラのバッファにだけ割り当てる。
ほかの動作（読み直す・隠しファイルの切り替え など）は `<Plug>(goda-filer-…)` を自分で割り当てる。
既定のキーが要らなければ `let g:no_goda_filer_maps = 1`（`:help goda-filer-maps`）。

## 設定

オプションはグローバル変数で、`setup()` は無い（`:help goda-filer-options`）。

```vim
let g:goda_filer_show_hidden = v:true  " 隠しファイルも見せる
let g:goda_filer_confirm = v:false     " 保存の前に聞かない（取り消せない変更は聞く）
```

`g:goda_filer_confirm` には、確認するかどうかを保存の計画から決める Lua の関数も渡せる。
バッファの名前（既定は `goda-filer://spec`）は `g:goda_filer_bufname` で変えられる。

## もっと知りたいとき

- `:help goda-filer`: 関数・`<Plug>`・オプション・イベント・ハイライトの一覧（英語）
- [詳しい説明](docs/details.md): undo の細かい動き、キーの変え方、ドメインとバックエンドの選び方
- [プラグイン](docs/plugins.md): アイコンやバックエンドを足す API、しくみ、テスト
- [マウントして開く](docs/mount.md): リモートやアーカイブの項目を OS のアプリで開く
- [Git の変更の一覧](docs/gitstatus.md)・[Git の履歴](docs/gitlog.md): 組み込みの Git のバックエンド

## ライセンス

MIT
