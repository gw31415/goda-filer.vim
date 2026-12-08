# goda-filer.vim

ディレクトリをテキストのように編集する Neovim のファイラ。
行を書き換えて `:w` すると、そのとおりにファイルが変わる。
ローカルのファイルも [rclone](https://rclone.org) のリモート（Google Drive・S3・SFTP など）も同じ操作で扱える。

## 入れ方

Neovim 0.11 以降と Go 1.26 以降が要る。[goda.vim](https://github.com/Shougo/goda.vim) と一緒に入れる。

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

コマンドもキーも無い。関数で開く。場所は `ドメイン:パス` で書く。
どのバッファに、どんな名前で開くかも決めないので、`User GodaFilerOpen` で開く設定を1つ書いておく（例は [docs/details.md](docs/details.md) の「開くバッファと名前」）。

```vim
call goda_filer#open('local:~/src')         " ローカルのディレクトリ
call goda_filer#open('rclone:gdrive:docs')  " rclone のリモート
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

保存する前なら `u` で戻せる。大きな変更は、実行する前に確認が出る（`y` で実行、`n` でやめる）。
既にあるファイルを上書きすることはない。

## キー

| キー | 動作 |
|---|---|
| `<CR>` | ファイルを開く・フォルダを開閉 |
| `-` | 親のフォルダへ |
| `za` / `zo` / `zc` / `zM` | 開閉 / 開く / 閉じる / 全部閉じる |
| `zO` / `zR` | 下も全部開く / 全部開く |
| `gx` | OS のアプリで開く（ローカルのファイルだけ。ほかは[マウントして開く](docs/mount.md)） |
| `<C-l>` | 読み直す |

## 設定

何もしなくても動く。変えたいときだけ書く。

```vim
let g:goda_filer_hidden = 1               " 隠しファイルも見せる
let g:goda_filer_auto_confirm_simple = 0  " 小さな変更でも確認を出す
```

## もっと知りたいとき

- [詳しい説明](docs/details.md): undo の細かい動き、キーの変え方、ドメインとバックエンドの選び方
- [プラグイン](docs/plugins.md): アイコンやバックエンドを足す API、しくみ、テスト
- [マウントして開く](docs/mount.md): リモートやアーカイブの項目を OS のアプリで開く
- [Git の変更の一覧](docs/gitstatus.md)・[Git の履歴](docs/gitlog.md): 組み込みの Git のバックエンド

## ライセンス

MIT
