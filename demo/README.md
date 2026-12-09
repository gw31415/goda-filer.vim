# デモの収録設定

README の冒頭のデモ（英語版 `assets/demo.gif`・`assets/demo.mp4`、日本語版
`assets/demo.ja.gif`・`assets/demo.ja.mp4`）を撮り直すための一式。Issue #2
の成果物。

## 作り

- セクションごとに、全画面のカード（番号・見出し・一行の説明）を黒から
  フェードインで出し、続けて撮影した場面をフェードインで出す。最初に題名、
  最後に締めのカード。
- 飾りは置かない。画面の下の帯に映画のような字幕（英語版と日本語版を別に
  書き出す）、右上に打ったキー（NVChad の
  [showkeys](https://github.com/nvzone/showkeys)）だけ。Insert モードと
  コマンドラインで打った文字は画面に出るので、showkeys には出さない。
- 打つ速さは場面の要所で変える。カーソルを運ぶだけの検索（`/docs`）は一瞬で
  打って一息つき、見せたいキー（`zo`・`dd`・`p`）は一息おいてからゆっくり、
  結果を見る間をとる（`director.py` の `quick`・`jump`・`press`・`write`・`ex`）。
- キーは goda-filer の既定（`<CR>`・`-`・`z` の開閉）と、作者の dotfiles の
  割り当て（`g.`・`gs`・`<`・`>`。`nvim/after/ftplugin/goda_filer.lua` と
  `nvim/lua/filer_*.lua`、`operator.lua` に写した）。goda-filer 本体は
  `<Plug>` しか出さない。
- リモートは rclone のエイリアス `cloud:`（`rclone.conf`）。中身はローカルの
  `/tmp/goda-demo/cloud` で、ファイラからは S3 などと同じく rclone を通して
  見える。字幕でもエイリアスだと断っている。

| # | 見出し | やること |
| --- | --- | --- |
| 01 | A directory is a buffer | `nvim .`、`zo`・`zO`・`zc`・`zR`・`zM`、`<CR>` で中へ・`-` で親へ、`g.` で隠しファイル、ファイルを開いて `Ctrl-O` で戻る |
| 02 | Edit the listing | `:s/txt/md/` でまとめて名前の変更、`ciw` で1つ、`o` で `cli/flags.go`（途中のディレクトリも）、`dd`/`p` で移動、`yyp` でコピー、`dd` で削除。行の色が操作を表す |
| 03 | Check, then save | 02 の編集の続き。名前をぶつけると言語サーバーの診断がすぐ出る、`u`、`:w` の確認窓に計画（ゴミ箱へ、も）、`y` |
| 04 | Any storage, the same edits | `:vsplit goda-filer://rclone:cloud:`、ローカルの zip をリモートへコピー、リモートのメモを手元へ移動、1回の `:w`。zip を `<CR>` でフォルダとして開く（rclone の archive、読むだけ） |
| 05 | Stage by editing letters | `gs` で `gitstatus:`、`:%s/??/A./`、`<<` で1行ステージ、補完（意味つき）で `..`（変更を捨てる）、取り消せないので確認窓、`y` |
| 06 | History is a tree too | `gitlog:`、`zo` で変えたファイル、`K` で git show、`<CR>` でツリー全体（`gittree:`）、`gs` で変更だけ（`gitdiff:`）、昔の中身を開く、`-` で一覧へ |
| 07 | Rewrite history like a list | 件名の誤字を `ciw`、`dd`/`p` で開いたコミットの下へ置いて fixup、`dd` で drop、`:w` の確認窓、`y` |
| 08 | Vim too | `vim .`（+lua の Vim 9.2）で同じファイラ、名前の変更と `:w` |

## 構成

| ファイル | 内容 |
| --- | --- |
| `director.py` | セクションの台本と撮影・編集。テープを作って VHS で撮り、カード・字幕・フェードを ffmpeg で付けて英語版と日本語版を書き出す |
| `setup-project.sh` | デモのプロジェクト（`/tmp/starling`）と、`cloud:` の中身（`/tmp/goda-demo/cloud`）を作る。コミットの日時と作者を固定しているのでハッシュも毎回同じ。各セクションの撮影の前に毎回呼ぶ |
| `nvim/init.lua` | 収録用の Neovim 設定（tokyonight、showkeys、`nvim .` と `.zip` でファイラ） |
| `nvim/after/ftplugin/goda_filer.lua`、`nvim/lua/` | 作者の dotfiles から写したキーと Lua（`filer_git.lua`・`filer_message.lua`・`operator.lua`）、アイコンの Lua プラグイン |
| `vim/vimrc` | 収録用の Vim 設定（08） |
| `goda-filer/` | 収録用の設定モジュール（local・rclone（alias・archive・local）・gitstatus・gitlog・Git の印・ゴミ箱）。`g:goda_filer#config_dir` で指す |
| `rclone.conf` | リモート `cloud`（ローカルのフォルダのエイリアス） |

## 前提ツール

- [VHS](https://github.com/charmbracelet/vhs)（と ttyd）、ffmpeg（libass つき）、Python 3
- Neovim 0.11 以上、Go 1.26 以上、git、zip
- +lua の Vim 9.2 以上（08 のため。`DEMO_VIM` にパスを渡す。macOS の
  `/usr/bin/vim` は +lua でないので、例えば `nix build nixpkgs#vim-full`）
- フォント: HackGen Console NF（端末）、Avenir Next と Hiragino Sans（カードと
  字幕。macOS にある）

## セットアップ

```sh
cd demo
mkdir -p plugins
git clone https://github.com/Shougo/goda.vim plugins/goda.vim
git clone https://github.com/folke/tokyonight.nvim plugins/tokyonight.nvim
git clone https://github.com/echasnovski/mini.icons plugins/mini.icons
git clone https://github.com/nvzone/showkeys plugins/showkeys
ln -s ../.. plugins/goda-filer.vim   # このリポジトリ自身
```

## 収録

```sh
DEMO_VIM=/path/to/vim ./director.py          # 全部撮って、英語版と日本語版を書き出す
DEMO_VIM=/path/to/vim ./director.py rec 3 5  # 03 と 05 だけ撮り直す
./director.py cut                            # 撮ったものから書き出し直す（cut ja で日本語版だけ）
```

出力は `out/goda-filer-demo.{en,ja}.{mp4,gif}`。見直して良ければ
`../assets/demo.gif`・`demo.mp4`（英語）と `demo.ja.gif`・`demo.ja.mp4`
（日本語）にコピーする。GIF の幅とフレームレートは `DEMO_GIF_WIDTH`・
`DEMO_GIF_FPS`（既定 1000・12）。

- `director.py` は XDG の 4 つをこのディレクトリの中に向ける（普段の Neovim
  設定には触れない）。mise で入れたツールが見つかるよう、`MISE_DATA_DIR`・
  `MISE_STATE_DIR` は元の場所のままにする。
- 字幕の時刻はテープから計算する（Type と Sleep の長さを足し、VHS が書いた
  長さに合わせて伸び縮みさせる）。台本を変えても時刻を手で直す必要は無い。
- 02〜07 は、隠れているうちに `nvim +'e goda-filer://{spec}'` で開いてから
  撮り始める。
- `setup-project.sh` はプロジェクトを消して作り直すので、流したあとは必ず
  `cd` し直す（`director.py` はそうしている）。消えたディレクトリを cwd に
  して nvim を起動すると、`vim.fs.abspath` が落ちるなど振る舞いがおかしくなる。
