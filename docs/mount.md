# マウントして OS のアプリで開く

ローカルのパスの無い項目（rclone のリモート・アーカイブ・ssh・コミットのファイル）は、そのままでは OS のアプリで開けない（`gx` は `local_path` のあるものだけを開く）。
`mount` のプラグインは spec をローカルのディレクトリにマウントして、そのパスを返す。コアの一部ではなく、使うかどうかは設定の `main.go` で選ぶ。

どこを root にマウントするか、いつ外すかはプラグインが決めない。関数を呼ぶたびに、呼ぶ側（自分の設定）が決める。キーも割り当てない。

## 入れ方

設定の `main.go` で、`host.Main` の前に `mount.Run` を呼ぶ（同梱の `config/main.go` はそうしてある）。同じバイナリが、マウントのときはマウント役のプロセスになる。ゴミ箱を渡すと、マウントの中で消したものもファイラと同じゴミ箱へ行く。

```go
opts := godafiler.Options{ /* … */ }
if mount.Run(opts.Backends, opts.Trashes...) {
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

## ファイラの決まりとの違い

マウントの中の編集も、ファイラで止まるものは止める。

| 何か | マウントでは |
|---|---|
| 書けないバックエンド（`Info.ReadOnly`。`gittree:`・`gitdiff:`・アーカイブ） | 読み取り専用でマウントする。書く・作る・消す・名前を変えるはその場でエラー |
| ラベルのバックエンド（`Info.Labeled`。`gitstatus:`・`gitlog:`）と `backend.Editor` | ファイラは Editor の Check を通してしか保存しないので、読み取り専用でマウントする |
| 書けないファイル（`Entry.ReadOnly`） | 書き込みは保存しない。ただしマウントのキャッシュが書き込みを受け取るので、アプリには保存できたように見える。保存できなかったものは状態のディレクトリの `failed` に書き、マウントの一覧に赤く出る。消す・名前を変えるはファイラと同じくできる |
| 削除 | ファイラと同じゴミ箱へ（`mount.Run` に渡したもの）。引き受けるものが無ければ完全に削除 |

ファイラと違うところ:

- 確認の窓は出ない（OS のアプリの操作なので）。
- ファイラは既にあるファイルを上書きしないが、マウントでは上書きする（アプリの保存のため）。

## マウントの一覧

`mount.ListOpener(local)` は、マウントの一覧（どの Neovim がマウントしたものも）をファイラのバッファとして開くバックエンド。`main.go` でドメインの名前を付けて足す（同梱の `config/main.go` は `mounts`）。`local` はローカルのファイルのドメインの名前。

```go
Backends: map[string]backend.Opener{
	"local":  local.Opener(),
	"mounts": mount.ListOpener("local"), // mounts: でマウントの一覧
},
```

- 行の文字はマウントの root の spec。後ろにいつ外すか（`nvim <pid>`・`10m0s`・`unmount`）と、使われていれば `in use` が出る。
- 行に入る（`(goda-filer-enter)`。`<CR>` も）と、マウント先のディレクトリを `local` のドメインで開く。中のファイルにはローカルのパスがあるので、そのまま `gx` で開ける。
- 行を消して `:w` すると、そのマウントを外す（開いているファイルがあっても）。確認の窓が出る。
- 行を足す・書き換える・動かすことはできない（マウントは Lua の関数でする）。
- 一覧はひとりでには読み直さない。`<C-l>` で読み直す。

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
