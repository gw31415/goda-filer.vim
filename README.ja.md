# goda-filer.vim

編集可能な Neovim・Vim のファイラ。

[English](README.md) | 日本語

![操作の紹介動画](assets/demo.ja.gif)

[動画（MP4）で見る](assets/demo.ja.mp4)

※ 動画 [0:26] 中の `g.`、[2:06]・[2:54] 中の `gs`、[2:16] 中の `<<` はユーザーによるカスタムマップです。goda-filer 自身が割り当てるのは `<CR>`・`-`・`gx`・`z` のキーだけです。

<details>
<summary>動画中のカスタムマップの設定</summary>

```lua
-- after/ftplugin/goda_filer.lua
local function map(lhs, rhs, desc)
  vim.keymap.set('n', lhs, rhs, { buffer = true, nowait = true, desc = desc })
end

map('g.', '<Plug>(goda-filer-toggle-hidden)', 'goda-filer: hidden files')
-- local: <-> gitstatus:, gittree: <-> gitdiff:
map('gs', function() require('filer_git').toggle() end, 'goda-filer: Git view')

-- gitstatus: < stages, > unstages (operators; << and >> for one line)
if require('filer_git').is_git(vim.api.nvim_get_current_buf()) then
  local git = require('filer_git')
  local function op(lhs, fn, desc)
    vim.keymap.set({ 'n', 'x' }, lhs, fn, { buffer = true, expr = true, desc = desc })
    vim.keymap.set('n', lhs .. lhs, function() return fn() .. '_' end, { buffer = true, expr = true, desc = desc })
  end
  op('<', git.stage, 'goda-filer: stage')
  op('>', git.unstage, 'goda-filer: unstage')
end
```

`filer_git`（`gs` の切り替えと `<`・`>` のオペレータ）は [demo/nvim/lua/filer_git.lua](demo/nvim/lua/filer_git.lua) と [demo/nvim/lua/operator.lua](demo/nvim/lua/operator.lua) にあります。動画の設定の全体は [demo/](demo/README.md) にあります。

</details>

## 特徴

- テキスト編集のようにファイル操作・その他ツリー構造の操作ができる
- Vim / Neovim 両対応
- マルチバッファ・ツリー表示対応
- 拡張性の高いバックエンド
  - ローカルファイルシステム (デフォルト設定)
- 組み込みプラグイン（trash のほかは既定では入っていないので、[設定](#goda-filer-用プラグインの設定方法) で足します）
  - [rclonefs](plugins/rclonefs/README.ja.md): rclone のリモート（Google Drive・S3・SFTP など）
  - [trash](plugins/trash/README.ja.md): 削除したファイルをゴミ箱へ
  - [git](plugins/git/README.ja.md): ファイル名の横に Git の状態を表示
  - [gitstatus](plugins/gitstatus/README.ja.md): ステージング領域の編集
  - [gitlog](plugins/gitlog/README.ja.md): Git log の編集（rebase）と過去のファイルの閲覧
  - [mount](plugins/mount/README.ja.md): FUSE・NFS によるマウント

## 動作要件

- Neovim 0.11 以降、または `+lua` 付きの Vim 9.2 以降
- Go 1.26 以降
- [goda.vim](https://github.com/Shougo/goda.vim)
- Linux・macOS

## インストール

- [lazy.nvim](https://github.com/folke/lazy.nvim):

```lua
{
  'gw31415/goda-filer.vim',
  dependencies = { 'Shougo/goda.vim' },
  build = ':call goda_filer#build()',
}
```

- [goda-pm.vim](https://github.com/Shougo/goda-pm.vim)（TOML ファイル）:

```toml
[[plugins]]
repo = 'Shougo/goda.vim'

[[plugins]]
repo = 'gw31415/goda-filer.vim'
depends = 'goda.vim'
hook_post_update = 'call goda_filer#build()'
```

- [vim-plug](https://github.com/junegunn/vim-plug):

```vim
Plug 'Shougo/goda.vim'
Plug 'gw31415/goda-filer.vim', { 'do': ':call goda_filer#build()' }
```

ほかのプラグインマネージャーでは、インストール後と更新後に `:call goda_filer#build()` を実行してください。

## 使い方

### goda_filer バッファを開く

`goda_filer#open` 関数を呼ぶか、`:edit goda-filer://……` 形式を使います。

1. `goda_filer#open` 関数の場合

```vim
call goda_filer#open('local:~/src')          " ローカルのディレクトリ
call goda_filer#open('rclone:gdrive:docs')   " rclone のリモート（rclonefs）
call goda_filer#open('gitstatus:~/src/proj') " Git の status（gitstatus）
```

2. `:edit goda-filer://……` 形式の場合

```vim
edit goda-filer://local:~/src
edit goda-filer://rclone:gdrive:docs
edit goda-filer://gitstatus:~/src/proj
```

`local:` のほかは、そのプラグインを入れたときに使えます。

バッファを開くためのデフォルトキーマップやコマンドはありません。

```vim
nnoremap <Leader>e <Cmd>call goda_filer#open('local:' .. getcwd())<CR>
```

### 基本操作

| 操作                                | 結果     |
| ----------------------------------- | -------- |
| 名前を書き換える                    | リネーム |
| 行を足す（末尾 `/` でディレクトリ） | 作成     |
| 行を消す                            | 削除     |
| `dd` して別の場所に `p`             | 移動     |
| `yy` して別の場所に `p`             | コピー   |

`:w` で保存します。

## 設定

### 基本設定

```vim
let g:goda_filer_show_hidden = v:true  " 隠しファイルも表示する
let g:goda_filer_confirm = v:false     " 保存前に確認しない
```

### goda-filer 用プラグインの設定方法

既定の [`config/main.go`](config/main.go) には `local` と `trash` だけが入っています。

変更したい場合は `config/` を `stdpath('config')/goda-filer`（Vim では `~/.vim/goda-filer`、または `g:goda_filer#config_dir`）にコピーし、`go.mod` の最後の `replace` の行を消して、そこで次を実行します。

```sh
go get github.com/gw31415/goda-filer.vim@latest
```

`main.go` を書き換えたら `:call goda_filer#build()` を実行します。ビルドの前に `go mod tidy` が走るので、`import` を足せば要るモジュールも取ってきます。組み込みプラグインを全部入れる例です。

```go
func main() {
	opts := godafiler.Options{
		Backends: map[string]backend.Opener{
			"local":     local.Opener(),     // local:~/src
			"gd":        rclonefs.Opener(),  // gd:gdrive:docs（rclone から名前を変えた）
			"gitstatus": gitstatus.Opener(), // gitstatus:~/src/proj
			"mounts":    mount.ListOpener(), // mounts:
		},
		Trashes: []plugins.Trash{trash.New()}, // 削除したファイルをゴミ箱へ
		Markers: []plugins.Marker{git.New()},
	}
	maps.Copy(opts.Backends, gitlog.Domains{Log: "gitlog", Tree: "gittree", Changes: "gitdiff"}.Openers())
	mount.Run(opts.Backends, opts.Trashes...)
	host.Main(godafiler.Plugin(opts))
}
```

使う rclone のバックエンドは `main.go` の `import` で選びます。独自のバックエンドやアイコンの足し方は [docs/plugins.md](docs/plugins.md) を参照してください。

## ドキュメント

`:help goda-filer`（日本語は `:help goda-filer@ja`）を参照してください。

## ライセンス

Apache-2.0
