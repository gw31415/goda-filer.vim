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
local filer = require('goda_filer')
local buf = vim.api.nvim_get_current_buf()
local function map(lhs, rhs)
  vim.keymap.set('n', lhs, rhs, { buffer = true, nowait = true })
end

-- g. shows or hides hidden files.
map('g.', '<Plug>(goda-filer-toggle-hidden)')

-- gs switches local: <-> gitstatus: and gittree: <-> gitdiff: by
-- rewriting the domain of the spec.
map('gs', function()
  local info = filer.info()
  local domain, rest = (info and info.spec or ''):match('^(%w+):(.*)$')
  local other = { gittree = 'gitdiff', gitdiff = 'gittree', ['local'] = 'gitstatus' }
  if other[domain] then
    filer.open(other[domain] .. ':' .. rest)
  elseif domain == 'gitstatus' then -- gitstatus:/top:sub/dir
    local top, sub = rest:match('^([^:]*):?(.*)$')
    filer.open('local:' .. (sub == '' and top or top .. '/' .. sub))
  end
end)

-- In gitstatus:, < stages and > unstages: operators (<<, >>, <ip, Visual
-- <) that only rewrite the two status letters (XY). :w runs git.
if (filer.info(buf) or {}).domain == 'gitstatus' then
  local function stage(x, y)
    if x == '?' and y == '?' then return 'A.' end
    if x == 'U' or y == 'U' then return 'M.' end
    if y ~= '.' then return (x ~= '.' and x or y) .. '.' end
  end
  local function unstage(x, y)
    if x == '.' or x == '?' or x == 'U' or y == 'U' then return end
    if x == 'A' and y ~= 'D' then return '??' end
    if y == '.' and (x == 'M' or x == 'D' or x == 'T') then y = x end
    return '.' .. y
  end
  local function operator(fn)
    return function()
      _G.GodaFilerLetters = function()
        for lnum = vim.fn.line("'["), vim.fn.line("']") do
          local e, label = filer.entry(buf, lnum), filer.label(buf, lnum)
          local new = e and not e.dir and #label == 2 and fn(label:sub(1, 1), label:sub(2, 2))
          if new then
            filer.set_label(buf, lnum, new)
          end
        end
      end
      vim.o.operatorfunc = 'v:lua.GodaFilerLetters'
      return 'g@'
    end
  end
  for lhs, fn in pairs({ ['<'] = stage, ['>'] = unstage }) do
    vim.keymap.set({ 'n', 'x' }, lhs, operator(fn), { buffer = true, expr = true })
    vim.keymap.set('n', lhs .. lhs, function() return operator(fn)() .. '_' end, { buffer = true, expr = true })
  end
end
```

Neovim の設定の `after/ftplugin/goda_filer.lua` にそのまま貼れば動きます。動画では、Git の変更の一覧を開いたときにディレクトリを全部開いています（`User GodaFilerRead` で `expand_all`。`docs/behavior.md`）。動画の設定の全体は [demo/](demo/README.md) にあります。

</details>

※ `nvim .` やディレクトリを netrw の代わりにファイラで開くこと、`.zip` をフォルダとして開くことも、ユーザーの設定です。goda-filer 自身は `:edit ディレクトリ` を横取りしません。

<details>
<summary>動画中の、ディレクトリと zip をファイラで開く設定</summary>

```lua
-- init.lua
-- Directories (nvim ., :edit dir) open in goda-filer, not netrw.
vim.g.loaded_netrwPlugin = 1
-- Neovim 0.13+: its own directory listing (nvim.dir) too.
vim.g.loaded_nvim_dir_plugin = 1
-- .zip and .sqfs open as folders, through rclone's archive backend
-- (needs the rclonefs plugin and rclone's archive backend).
vim.g.loaded_zipPlugin = 1

local function filer_spec(file)
  local path = vim.fn.fnamemodify(file, ':p')
  if vim.fn.isdirectory(path) == 1 then
    return 'local:' .. path
  end
  local ext = (path:match('%.(%w+)$') or ''):lower()
  local archive = ext == 'zip' or ext == 'sqfs'
  if archive and vim.fn.filereadable(path) == 1 then
    return "rclone::archive,remote='" .. path:gsub("'", "''") .. "':"
  end
end

local group = vim.api.nvim_create_augroup('goda_filer_hijack', {})
-- Leave the archive's bytes unread; BufEnter opens it in the filer.
vim.api.nvim_create_autocmd('BufReadCmd', {
  group = group,
  pattern = { '*.zip', '*.ZIP', '*.sqfs', '*.SQFS' },
  callback = function() end,
})
-- Read the filer into the buffer :edit made (replace), so <C-^>
-- and the jump list still work.
vim.api.nvim_create_autocmd('BufEnter', {
  group = group,
  callback = function(a)
    if vim.bo[a.buf].buftype ~= '' or a.file == '' then
      return
    end
    local spec = filer_spec(a.file)
    if not spec then
      return
    end
    vim.schedule(function()
      if vim.api.nvim_get_current_buf() == a.buf then
        require('goda_filer').open(spec, { replace = a.buf })
      end
    end)
  end,
})
```

Neovim の設定の `init.lua` にそのまま貼れば動きます。ディレクトリは既定のビルドのままで開けます。`.zip`・`.sqfs` の部分には [rclonefs](plugins/rclonefs/README.ja.md) と rclone の `archive` バックエンドの import が要ります。足していなければアーカイブの行を外してください。`replace` で `<C-^>` とジャンプリストが残る仕組みは `:help goda-filer-netrw@ja`、Vim での同じ設定は [demo/vim/vimrc](demo/vim/vimrc) にあります。

</details>

## 特徴

- テキスト編集のようにファイル操作・その他ツリー構造の操作ができる
- Vim / Neovim 両対応
- マルチバッファ・ツリー表示対応
- 遅いディレクトリの読み込みと保存をバックグラウンドで実行（エディタが固まらない）
- 拡張性の高いバックエンド
  - ローカルファイルシステム (デフォルト設定)
- 組み込みプラグイン（trash のほかは既定では入っていないので、[設定](#goda-filer-用プラグインの設定方法) で足します）
  - [rclonefs](plugins/rclonefs/README.ja.md): rclone のリモート（Google Drive・S3・SFTP など）とアーカイブ（zip・squashfs）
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

`goda_filer#open` 関数を呼ぶか、`:edit goda-filer:///……` 形式を使います。

1. `goda_filer#open` 関数の場合

```vim
call goda_filer#open('local:~/src')          " ローカルのディレクトリ
call goda_filer#open('rclone:gdrive:docs')   " rclone のリモート（rclonefs）
call goda_filer#open('gitstatus:~/src/proj') " Git の status（gitstatus）
```

2. `:edit goda-filer:///……` 形式の場合

```vim
edit goda-filer:///local:~/src
edit goda-filer:///rclone:gdrive:docs
edit goda-filer:///gitstatus:~/src/proj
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
			"rclone":    rclonefs.Opener(),  // rclone:gdrive:docs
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

### Vim で診断・補完・ホバーを使う（coc.nvim）

保存できない編集の診断、補完、ホバーは、goda-filer の言語サーバー（LSP）が出します。Neovim では goda-filer が組み込みの LSP クライアントでつなぐので、設定は要りません。Vim には LSP クライアントが組み込まれていないので、[coc.nvim](https://github.com/neoclide/coc.nvim) でつなぎます。

coc.nvim が要るのは、ファイラのバッファの名前（`goda-filer:///local:/home/me`）を、そのまま文書の URI として送れる Vim のクライアントが coc.nvim だけだからです。ほかのクライアントは、名前に scheme が付いたバッファを「リモートのファイル」とみなします。そのため、URI を `file://` に変えてしまう（yegappan/lsp、ALE）か、サーバーを起動しません（vim-lsp）。

```vim
" ファイラのバッファを初めて開いたときに、goda-filer の言語サーバーを coc.nvim に登録する
autocmd FileType goda_filer ++once call s:goda_filer_coc()
function! s:goda_filer_coc() abort
  let info = goda_filer#lsp_info()
  if info is v:null
    return
  endif
  call coc#config('languageserver.goda-filer', #{
        \ command: info.cmd[0], args: info.cmd[1:],
        \ filetypes: info.filetypes,
        \ additionalSchemes: [info.scheme]})
endfunction
```

`additionalSchemes` は、coc.nvim が `file` 以外の scheme の文書もサーバーに渡すために要ります。coc.nvim がないと、Vim では問題が表示されません。問題だけでも見たいときは `let g:goda_filer_lsp = v:false` にすると、行の後ろに出ます（補完とホバーは使えません）。詳しくは `:help goda-filer-lsp-clients` を参照してください。

## ドキュメント

`:help goda-filer`（日本語は `:help goda-filer@ja`）を参照してください。

Go のプラグインを作る人向けの文書は [DEVELOPERS.ja.md](DEVELOPERS.ja.md) です。API は予告なく変わります。

## ライセンス

Apache-2.0
