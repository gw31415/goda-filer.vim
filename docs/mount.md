# マウントして OS のアプリで開く

ローカルのパスの無い項目（rclone のリモート・アーカイブ・ssh・コミットのファイル）は、そのままでは OS のアプリで開けない（`gx` は `local_path` のあるものだけを開く）。
`mount` のプラグインは spec をローカルのディレクトリにマウントして、そのパスを返す。コアの一部ではなく、使うかどうかは設定の `main.go` で選ぶ。

どこを root にマウントするか、いつ外すかはプラグインが決めない。関数を呼ぶたびに、呼ぶ側（自分の設定）が決める。キーも割り当てない。

## 入れ方

設定の `main.go` で、`host.Main` の前に `mount.Run` を呼ぶ（同梱の `config/main.go` はそうしてある）。同じバイナリが、マウントのときはマウント役のプロセスになる。ゴミ箱を渡すと、マウントの中で消したものもファイラと同じゴミ箱へ行く。

```go
opts := godafiler.Options{ /* … */ }
mount.Run(opts.Backends, opts.Trashes...) // マウント役として起動されたときは、ここで戻らない
host.Main(godafiler.Plugin(opts))
```

マウントには rclone の VFS を使う。VFS と OS の間には自前の層を挟み、項目ごとの権限（読み取り専用）を出す。Linux は FUSE（`fusermount3` か `fusermount` と `/dev/fuse` が要る）、macOS は localhost の NFS サーバーを OS の NFS クライアントでマウントする（sudo も macFUSE も要らない）。

## 関数

```lua
local m = require('goda_filer.mount')
m.open(target, { root = spec, keep = keep })        -- マウントして vim.ui.open で開く
m.path(target, { root = spec, keep = keep }, function(path, err) end)  -- 開かずにパスだけ
m.unmount(spec)                                      -- spec のマウントを外す
m.unmount_all()                                      -- 全部のマウントを外す
m.list()                                             -- {root, dir, pid, busy, last_used, holds} の一覧
```

- `target`: `require('goda_filer').entry()` の項目か spec。`local_path` のある項目は、マウントせずにそのパス。
- `root`（省けない）: マウントする spec。`target` そのものか、その上の spec（ファイラの root は `require('goda_filer').info().spec`）。ファイルを root にすると、そのファイルだけが見えるディレクトリになる（マウントの中で作ったファイルは見える。アプリが一時ファイルを作って置き換える保存のため）。
- `keep`（省けない）: いつ外すか。
  - `'nvim'`: この Neovim が終わったら外す。
  - `'10m'`・`'30s'`・`'2h'`（数なら秒）: 使われなくなってその時間で外す。「使われている」は、マウントの中で読み書きしているファイルが開いているか、書いたものがまだ送られていないこと。stat や一覧は数えない。開いただけでまだ読んでいないファイルも数えない。
    macOS（NFS）には開く・閉じるが無いので、最後にファイルを読み書きした時からその時間で外す。OS が読んだものを手元に持っているあいだはマウントまで読みに来ないので、開いたままのファイルがあっても外れることがある。
  - `'unmount'`: `unmount()` まで外さない（Neovim を閉じても残る）。

同じ root をもう一度マウントすると、同じマウントを使い、`keep` を足す。マウントは全部の `keep` が終わるまで残る（いちばん長いもの）。

マウントは Neovim から切り離したプロセスで、`$TMPDIR/goda-filer-<uid>/mnt/` の下に root ごとのディレクトリを持つ（`goda-filer-<uid>` が自分のもので 0700 でなければマウントも一覧もしない）。外したらマウント先のディレクトリも消す（後からアプリが保存しても、ローカルのディレクトリに黙って書かれずにエラーになる）。前に落ちたプロセスが残したマウントは、次に同じ root をマウントするときに外す。

## ファイラの決まりとの違い

マウントの中の編集も、ファイラで止まるものは止める。

| 何か | マウントでは |
|---|---|
| 書けないバックエンド（`Info.ReadOnly`。`gittree:`・`gitdiff:`・アーカイブ） | 読み取り専用でマウントする。書く・作る・消す・名前を変えるはその場でエラー |
| ラベルのバックエンド（`Info.Labeled`。`gitstatus:`・`gitlog:`）と `backend.Editor` | ファイラは Editor の Check を通してしか保存しないので、読み取り専用でマウントする |
| 書けないファイル（`Entry.ReadOnly`） | 権限 0444 で見せ、書き込みはその場でエラー（Linux は書き込みで開くところで、macOS は書くところで）。消す・名前を変えるは、親が書けるならファイラと同じくできる |
| 書けないディレクトリ（`Entry.ReadOnly`） | 権限 0555 で見せ、中に作る・消す・名前を変える・外へ動かすはその場でエラー。中のファイルの書き換えはそのファイルが書けるかによる |
| それでも保存できなかったもの | 状態のディレクトリの `failed` に書き、マウントの一覧に赤く出る |
| 削除 | ファイラと同じゴミ箱へ（`mount.Run` に渡したもの）。引き受けるものが無ければ完全に削除 |

ファイラと違うところ:

- 確認の窓は出ない（OS のアプリの操作なので）。
- ファイラは既にあるファイルを上書きしないが、マウントでは上書きする（アプリの保存のため）。

## マウントの一覧

`mount.ListOpener()` は、マウントの一覧（どの Neovim がマウントしたものも）をファイラのバッファとして開くバックエンド。`main.go` でドメインの名前を付けて足す（同梱の `config/main.go` は `mounts`）。

```go
Backends: map[string]backend.Opener{
	"local":  local.Opener(),
	"mounts": mount.ListOpener(), // mounts: でマウントの一覧
},
```

- 行の文字はマウントの root の spec。後ろにいつ外すか（`nvim <pid>`・`10m0s`・`unmount`）と、使われていれば `in use` が出る。
- 行を開く（`<CR>`、`(goda-filer-open)`）と、マウントした元の spec を開く（マウント先のディレクトリではない）。
- 行を消して `:w` すると、そのマウントを外す（開いているファイルがあっても）。確認の窓が出る。
- 行を足す・書き換える・動かすことはできない（マウントは Lua の関数でする）。
- 一覧はひとりでには読み直さない。`<Plug>(goda-filer-refresh)` か `:edit` で読み直す。

## イベント

- `User GodaFilerMount`（`data`: `{root, dir}`）: マウントを使えるようになったとき（使い回したときも）。
- `User GodaFilerUnmount`（`data`: `{root}`）: この Neovim が使ったマウントが外れたとき（どのタイミングで外れたものでも）。

## 例

`gx` を、HTML は root ごと（相対パスの画像なども見えるように）、ほかは項目だけをマウントして開くものにする。Neovim と一緒に外す。

```lua
vim.keymap.set('n', 'gx', function()
  local e = require('goda_filer').entry()
  if not e then return end
  local root = e.name:match('%.html?$') and require('goda_filer').info().spec or e.spec
  require('goda_filer.mount').open(e, { root = root, keep = 'nvim' })
end, { buffer = true })
```
