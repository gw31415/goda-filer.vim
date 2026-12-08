# gitlog: Git の履歴を開くバックエンド

組み込みのプラグイン `plugins/gitlog` は、Git の履歴をファイラで扱う3つのバックエンド。ツリーと変更だけの一覧は読むだけで、行を書き換えても保存できない（診断で止まる）。コミットの一覧は、行を入れ替えたり書き換えたりして保存すると、履歴を書き換える（[履歴の書き換え](#履歴の書き換え)）。

| ドメイン（例） | 開くもの | spec |
|---|---|---|
| `gitlog` | HEAD のコミットの一覧（新しい順） | `gitlog:/path/to/repo` |
| `gittree` | あるコミットのツリー全体 | `gittree:/path/to/repo:main` |
| `gitdiff` | あるコミットで変わったファイルだけ | `gitdiff:/path/to/repo:a1b2c3d` |

## 入れ方

設定のモジュールの `main.go` で、`gitlog.Domains` に一覧とツリーのドメインの名前を書いて並べる。コミットの行からツリーへ、ツリーと変更だけの一覧の親から一覧へ移るのに、この名前を使う。印（`gitlog.Marker()`）も並べると、変わったファイルに文字が付き、コミットにブランチやタグの名前が付く。

```go
gl := gitlog.Domains{Log: "gitlog", Tree: "gittree"}
host.Main(godafiler.Plugin(godafiler.Options{
	Backends: map[string]backend.Opener{
		"local":    local.Opener(),
		gl.Log:     gl.LogOpener(),
		gl.Tree:    gl.TreeOpener(),
		"gitdiff":  gl.ChangesOpener(),
	},
	Markers: []plugins.Marker{gitlog.Marker(), git.New()},
}))
```

一覧に出すコミットは新しい方から 1000 個（`gitlog.DefaultMax`）。`Domains.Max` で変えられ、負の数なら全部。

開くのは `goda_filer#open('gitlog:' .. getcwd())` のように、作業ツリーの中のディレクトリを絶対パス（か `~/…`）で渡す。`gittree`・`gitdiff` は `リポジトリ:リビジョン` で、リビジョンはコミットを指すものなら何でもよい（`main`・`v1.0`・`HEAD~2`）。開いたときのコミットに決まり、バッファの名前は短いハッシュになる（`gittree:/path/to/repo:a1b2c3d:`、その下は `gittree:/path/to/repo:a1b2c3d:sub`）。リポジトリのパスに `:` は書けない。

## 見え方

コミットの一覧は、1つのコミットが1行。行の文字は日付と件名で、短いハッシュは後ろに飾りで出る（ブランチやタグがあれば、その後ろに）。並びは `git log` の順のまま。コミットはディレクトリで、最初は閉じている。開く（`zo`、`(goda-filer-select)`）と、その下にそのコミットで変わったファイルが木で出る（`gitdiff` と同じもの）。

```
2026-12-07 Add the log      a1b2c3d/ (HEAD -> main)
  plugins/
    gitlog.go               A
  README.md                 M
2026-12-06 Fix the indent   9f8e7d6/
```

コミットの行をルートにする（`(goda-filer-enter)`）と、そのコミットのツリー全体（`gittree`）を開く。ツリーとそのコミットで変わったファイルだけの一覧は、同じコミットの2つの見え方で、spec はドメインだけが違う（`gittree:/repo:a1b2c3d:sub` と `gitdiff:/repo:a1b2c3d:sub`）。どちらをどう行き来するかはプラグインが決めず、自分の設定でドメインを書き換えて `goda_filer#open()` する。どちらも `(goda-filer-parent)` でルートより上に行くとコミットの一覧に戻り、カーソルはそのコミットに来る。

```
old/
  d.txt     D
sub/
  b.txt     R ← b.txt
  c.txt
a.txt       M
new.txt     A
```

コミットの一覧では、日付（`GodaFilerGitDate`、既定は `Number`）、件名の頭の `nvim:`・`feat(ui):`・`Revert` など（`GodaFilerGitScope`、`Type`）、ハッシュ（`GodaFilerGitHash`、`Identifier`）、ブランチ・タグ（`GodaFilerGitRefs`、`Special`）に色が付き、アイコンはファイルのものではなくコミットの（Nerd Fonts の nf-oct-git_commit、`GodaFilerGitCommit`）になる（`gitlog.Marker()` を並べたとき）。

変わったファイルには、名前の後ろに `git diff --name-status`（最初の親と比べる。最初のコミットは全部 `A`）の文字が出る。名前を変えたものは元の名前も出る。そのコミットで消えたファイルもツリーに出る。

ファイルを開くと、そのコミットの中身を読む（消えたファイルは親の中身）。ローカルのパスは無いので、`open_file()` が読む（書き戻しはできない）。filetype はツリーの中のパスで決まる（`Makefile` なども）ので、Treesitter などの色はふつうのファイルと同じに付く。コミットの一覧のホバー（LSP をつないでいるとき）には、そのコミットの作者・日付・メッセージが出る。

`git log` は 0.5 秒だけ使い回す。コミットの中身は変わらないので覚えておく。

## 履歴の書き換え

コミットの一覧（`gitlog`）は編集できる。行を動かし・書き換え・消して `:w` すると、HEAD の履歴をそのとおりに書き換える（`git rebase -i` で行うこと）。保存の前に必ず確認の窓が出る。

| 編集 | 意味 |
|---|---|
| コミットの行を入れ替える（閉じたコミットで `dd` して `p`） | 並べ替え |
| 日付の後ろの件名を書き換える | reword（件名の段落を置き換え、本文は残る） |
| メッセージ全体を `set_long_label()` で書き換える（下の例） | reword（複数行の件名・本文も） |
| コミットの行を、開いた別のコミットのすぐ下に置く | fixup（そのコミットに入れる。置いた側のメッセージは消える） |
| ファイル（かディレクトリ）の行を、別のコミットの下の同じパスに置く | その変更をそのコミットへ移す |
| コミットの行を消す | そのコミットを落とす |
| ファイル（かディレクトリ）の行を消す | そのコミットからその変更を落とす |

ファイルの行は、パスを変えずに置く。移した先のコミットにそのディレクトリが無ければ、ディレクトリの行ごと移すか、`sub/` のような新しいディレクトリの行を書いてその下に置く。閉じたコミットや閉じたディレクトリの行は、見えていない中身ごと動く。開いたコミットの行だけを `dd` すると、中のファイルの行は上のコミットの下に残る（そのまま保存すると、コミットが空になるので止まる）。

次のものは保存の前に診断で止まり、何も変わらない。

- 日付の書き換え、件名を空にする、fixup するコミットの件名の書き換え
- 行の複製、新しいコミットの行、ファイルの行の書き換え・追加、パスの変わる置き方、一番上にファイルを置く
- 変更が1つも残らないコミット（行を消して落とすか、別のコミットの下に置いて fixup にする）
- 書き換えるコミットの中のマージ
- push 済みのコミット（リモートのブランチ `refs/remotes` にもう入っているもの）の書き換え。ただし `Domains.Pushed` が `gitlog.PushedRefuse` のときだけ（確認の窓は出ない）
- rebase・merge・cherry-pick・revert・bisect の途中
- コンフリクト: 新しいコミットは、変えたうち一番古いものから順に、保存の前にメモリの中で作る（`git merge-tree`。Git 2.40 以降が要る）。どこかで変更が当たらなければ、そのコミットの行に、どのコミットのどのファイルかが出る

push 済みのコミットの書き換えは、`gitlog.PushedRefuse` でなければ、設定によらず確認の窓に `warning: … is pushed already` と force push が要ることを出す。`Domains.Pushed` が切り替えるのは、編集している間の診断（vim.diagnostic と、つないでいれば LSP）。

| `Domains.Pushed` | 編集中の診断 | 保存 |
|---|---|---|
| `gitlog.PushedWarn`（既定） | 警告 | 確認の窓に警告を出す |
| `gitlog.PushedAllow` | 出さない | 確認の窓に警告を出す |
| `gitlog.PushedRefuse` | エラー | 止める（確認の窓は出ない） |

```go
gl := gitlog.Domains{Log: "gitlog", Tree: "gittree", Pushed: gitlog.PushedRefuse}
```

ほかの拒否（コンフリクトなど）は、保存するときに見つかる。

保存すると、HEAD（のブランチ）を新しいコミットに移し、`ORIG_HEAD` に元の HEAD を置く。戻すには `git reset --keep ORIG_HEAD`（reflog にも残る）。新しい HEAD のツリーが元と同じとき（並べ替え・reword・fixup・変更の移動）は、作業ツリーとインデックスに触れないので、コミットしていない変更はそのまま残る。違うとき（何かを落とした）は `git reset --keep` で作業ツリーを変え、変わるファイルに手元の変更があれば止まる。コミットのメッセージは、作り直したコミットでもバイトのまま残る（本文・字下げ・`#` で始まる行・`Signed-off-by:` などの trailer・エンコーディング）。件名は1行目から空行までの段落で（一覧ではつないで1行に出る）、行の件名を書き換えるとその段落全体が書いた1行になる。

一覧は件名の1行だけを出す。メッセージ全体（複数行の件名や本文）を編集する仕組みはプラグインに無く、Lua の2つの関数で自分で作る。

- `require('goda_filer').long_label(buf, lnum)`: その行のコミットのメッセージ全体 `{id, text, filetype}`（`set_long_label` で書いてまだ保存していなければ、その文）
- `require('goda_filer').set_long_label(buf, id, text)`: メッセージ全体を `text` にする。一覧の行がその件名（段落をつないだもの）になり、ファイラのバッファが変更ありになる（本文だけを変えて行が同じでも）。件名の無い `text` は `nil, エラー` を返す

履歴はファイラの `:w` で、ほかの編集と一緒に確認の窓を通して書き換わる。メッセージは書いたとおりに残る（末尾の空行は1つの改行にまとめる）。保存する前に一覧の行を別の件名に書き換えたり `u` で戻したりすると、そのメッセージ全体は使わず、行の件名だけが効く。

たとえば、カーソルの行のメッセージを上に分けたバッファで編集し、`:w` で一覧に戻す。

```lua
vim.keymap.set('n', 'cm', function()
  local filer, buf = require('goda_filer'), vim.api.nvim_get_current_buf()
  local long, err = filer.long_label(buf, vim.fn.line('.'))
  if not long then return vim.notify(err) end
  vim.cmd('split')
  local mb = vim.api.nvim_create_buf(false, true)
  vim.api.nvim_win_set_buf(0, mb)
  vim.bo[mb].buftype, vim.bo[mb].bufhidden = 'acwrite', 'wipe'
  vim.api.nvim_buf_set_name(mb, 'message://' .. long.id)
  vim.api.nvim_buf_set_lines(mb, 0, -1, false, vim.split(vim.trim(long.text), '\n'))
  vim.bo[mb].filetype, vim.bo[mb].modified = long.filetype, false
  vim.api.nvim_create_autocmd('BufWriteCmd', { buffer = mb, callback = function()
    local text = table.concat(vim.api.nvim_buf_get_lines(mb, 0, -1, false), '\n') .. '\n'
    local ok, e = filer.set_long_label(buf, long.id, text)
    if ok then vim.bo[mb].modified = false else vim.notify(e) end
  end })
end, { buffer = true })
```

作者と作者の日付は元のコミットのまま、コミッターは今になる（`git rebase` と同じ）。署名は消える。
