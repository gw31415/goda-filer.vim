# マウントして OS のアプリで開く

ローカルのパスの無い項目（rclone のリモート・アーカイブ・ssh・コミットのファイル）は、そのままでは OS のアプリで開けない（`gx` は `local_path` のあるものだけを開く）。
`mount` のプラグインは spec をローカルのディレクトリにマウントして、そのパスを返す。コアの一部ではなく、使うかどうかは設定の `main.go` で選ぶ。

どこを root にマウントするか、いつ外すかはプラグインが決めない。関数を呼ぶたびに、呼ぶ側（自分の設定）が決める。キーも割り当てない。

## 入れ方

設定の `main.go` で、`host.Main` の前に `mount.Run` を呼ぶ（同梱の `config/main.go` はそうしてある）。同じバイナリが、マウントのときはマウント役のプロセスになる。

```go
opts := godafiler.Options{ /* … */ }
if mount.Run(opts.Backends) {
	return
}
host.Main(godafiler.Plugin(opts))
```

マウントには rclone の VFS を使う。Linux は FUSE（`fusermount3` か `fusermount` と `/dev/fuse` が要る）、macOS は OS の NFS クライアント（macFUSE は要らない）。

## 関数

```lua
local m = require('goda_filer_mount')
m.open(target, { root = spec, keep = keep })        -- マウントして vim.ui.open で開く
m.path(target, { root = spec, keep = keep }, function(path, err) end)  -- 開かずにパスだけ
m.unmount(spec)                                      -- spec のマウントを外す（省くと全部）
m.list()                                             -- {root, dir, pid, busy, last_used, holds} の一覧
```

- `target`: `require('goda_filer').entry()` の項目か spec。`local_path` のある項目は、マウントせずにそのパス。
- `root`（省けない）: マウントする spec。`target` そのものか、その上の spec（ファイラの root は `require('goda_filer').root()`）。ファイルを root にすると、そのファイルだけが見えるディレクトリになる（マウントの中で作ったファイルは見える。アプリが一時ファイルを作って置き換える保存のため）。
- `keep`（省けない）: いつ外すか。
  - `'nvim'`: この Neovim が終わったら外す。
  - `'10m'`・`'30s'`・`'2h'`: 使われなくなってその時間で外す。「使われている」は、マウントの中で読み書きしているファイルが開いているか、書いたものがまだ送られていないこと。stat や一覧は数えない。開いただけでまだ読んでいないファイルも数えない。
  - `'unmount'`: `unmount()` まで外さない（Neovim を閉じても残る）。

同じ root をもう一度マウントすると、同じマウントを使い、`keep` を足す。マウントは全部の `keep` が終わるまで残る（いちばん長いもの）。

マウントは Neovim から切り離したプロセスで、`$TMPDIR/goda-filer-<uid>/mnt/` の下に root ごとのディレクトリを持つ。外したらマウント先のディレクトリも消す（後からアプリが保存しても、ローカルのディレクトリに黙って書かれずにエラーになる）。前に落ちたプロセスが残したマウントは、次に同じ root をマウントするときに外す。

ファイラで書けないバックエンドと、ラベルのバックエンド（`gitstatus:`・`gitlog:` など。保存は Editor だけがする）は読み取り専用でマウントする。

## イベント

- `User GodaFilerMount`（`data`: `{root, dir}`）: マウントを使えるようになったとき（使い回したときも）。
- `User GodaFilerUnmount`（`data`: `{root}`）: この Neovim が使ったマウントが外れたとき（どのタイミングで外れたものでも）。

## 例

`gx` を、HTML は root ごと（相対パスの画像なども見えるように）、ほかは項目だけをマウントして開くものにする。Neovim と一緒に外す。

```lua
vim.keymap.set('n', 'gx', function()
  local e = require('goda_filer').entry()
  if not e then return end
  local root = e.name:match('%.html?$') and require('goda_filer').root() or e.spec
  require('goda_filer_mount').open(e, { root = root, keep = 'nvim' })
end, { buffer = true })
```
