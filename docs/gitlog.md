# gitlog: Git の履歴を開くバックエンド

組み込みのプラグイン `plugins/gitlog` は、Git の履歴をファイラで読むための3つのバックエンド。どれも読むだけで、行を書き換えても保存できない（診断で止まる）。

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
