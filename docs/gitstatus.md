# gitstatus: Git の変更の一覧を開くバックエンド

組み込みのプラグイン `plugins/gitstatus` は、Git の作業ツリーの変更を `git status` のように一覧にするバックエンド。ファイラで普通のディレクトリと同じように開き、行を動かす・消す編集を保存すると、ステージする・外す・変更を捨てるといった Git の操作になる（gin.vim の `:GinStatus` に近い）。

## 入れ方

設定のモジュールの `main.go` で、ドメインとして並べる。印（`Marker()`）も並べると、各行に状態の文字が出る。

```go
Backends: map[string]backend.Opener{
	"local": local.Opener(),
	"git":   gitstatus.Opener(), // git:/path/to/repo
},
Trashes: []plugins.Trash{trash.New()},
Markers: []plugins.Marker{git.New(), gitstatus.Marker()},
```

開くのは `goda_filer#open('git:' .. getcwd())` のように、作業ツリーの中のディレクトリを絶対パス（か `~/…`）で渡す。どのディレクトリから開いても、作業ツリー全体の一覧になる。バッファの名前は `git:/path/to/repo:` と、その下の `git:/path/to/repo:staged/sub` など。

## 見え方

ルートにはグループが並び、それぞれの下は変更のあるパスだけの木になる。

| グループ | 中身 | 印 |
|---|---|---|
| `staged/` | インデックスの変更（`git diff --cached`） | `M`・`A`・`D`・`R` など |
| `unstaged/` | 作業ツリーの変更（`git diff`） | `M`・`D` など |
| `untracked/` | Git が知らないファイル（無視されたものは出ない） | `?` |
| `unmerged/` | 衝突（あるときだけ出る） | `UU`・`AA` など2文字 |

`staged/` と `unstaged/` の両方に変更があるファイルは両方に出る。ディレクトリの印は、中のファイルの数。

ファイルを開くと（`entry()` の `local_path`）、作業ツリーのファイルそのものが開く。消えたファイルはローカルのパスが無いので、`unstaged/` ならインデックスの、`staged/` なら HEAD の中身を読む（書き戻しはできない）。差分を見るのは、`entry()` を使う自分のマップで作る。

## 保存で何が起きるか

移動はパスを変えずにグループだけを変えるもの。名前を変える・コピーする・新しく作る編集は、保存するとエラーになり、何も変わらない。

| 編集 | Git の操作 |
|---|---|
| `unstaged/x`・`untracked/x`・`unmerged/x` を `staged/x` へ移す | `git add -A`（ステージする。衝突なら解決済みにする） |
| `staged/x` を `unstaged/x` か `untracked/x` へ移す | `git restore --staged`（ステージを外す。最初のコミットの前は `git rm --cached`） |
| `staged/x` を消す | ステージを外す |
| `unstaged/x` を消す | `git restore --worktree`（作業ツリーの変更を捨てる。取り消せない） |
| `untracked/x` を消す | ファイルを消す（ファイルはゴミ箱が引き受ければゴミ箱へ。ディレクトリは中の未追跡のファイルだけを完全に消す） |
| `unmerged/x` を消す | できない（`staged/` へ移して解決する） |

ディレクトリは中のものごと動く・消える。移した先に新しいディレクトリが要るとき（`staged/` に `sub/d.txt` と書く）は、保存のあいだだけ空のディレクトリとして作られる。

削除（ステージを外す・変更を捨てる）は、いつも確認の窓を通る。移動が1つだけのときは、`g:goda_filer_auto_confirm_simple`（既定で真）が真なら確認なしで保存する（バックエンドは `Local`）。ステージを外す・変更を捨てる削除はファイルの削除ではないので、ゴミ箱（`plugins/trash`）は引き受けない（バックエンドの `NoTrash`）。

両方のグループにあるファイル（ステージしたあと、さらに変えたもの）は、移した先に同じ名前があるので、そのままでは移せない。先の行を消してから移す（`staged/` の行を消し、`unstaged/` の行を `staged/` へ移すと、作業ツリーの中身がステージされる）。

`git status` の結果は 0.5 秒だけ使い回し、変更のたびに読み直す。
