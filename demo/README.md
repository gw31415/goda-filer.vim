# デモの収録設定

README の冒頭のデモ（`assets/demo.gif`、約 80 秒・1280×760）を撮り直す
ための一式。Issue #2 の成果物で、プロット・撮影環境・デモ用リポジトリを
ここで再現できるようにしてある。

## ストーリー

画面下のステータスラインが字幕になっている。左に場面の見出し
（`:Caption` でテープが出す）、右に直前に打ったキー（Vim の書き方）。
各ウィンドウの winbar にはファイラの spec が出る。

| # | 見出し | やること |
| --- | --- | --- |
| – | A directory is a buffer | シェルから `nvim .`、`zR` でツリーを全部開く（Git の印つき） |
| 1 | Rename many files with one :s | `Vjj` で 3 行選び `:s/txt/md/` |
| 2 | Add a line to create · dd p to move · yy p to copy | `o` で `cli/flags.go`（途中のディレクトリも作る）、`dd`/`p` で `CHANGELOG.md` を `docs/` へ、`yyp` で `README.ja.md` を作る |
| 3 | Mistakes show up before you save | 名前をぶつけると保存前に言語サーバーの診断が出る。`u` で戻し、`:w` で 6 件の計画を確認窓で見てから `y` |
| 4 | Same edits on any backend | `:vsplit goda-filer://rclone:s3:…` で S3 を右に開き、`yy`/`p` でローカルのリリースを S3 へコピー |
| 5 | gitlog: rewrite Git history | `zO` でコミットの変更を見て、件名の typo を `ciw` で直し、WIP のコミットを `dd` で落として `:w` |
| 6 | gitstatus: stage by editing the status letters | `:%s/??/A./` で未追跡を全部ステージ、`README.md` は LSP の補完（意味つき）で `M.` にして `:w` |
| – | 締め | `:DemoEnd` の画面 |

キーはどれも Vim のものか、goda-filer の既定（`zR`・`zO`）だけ。
バッファは `:edit goda-filer://{spec}` で開いている（goda-filer にユーザー
コマンドは無い）。

## 構成

| ファイル | 内容 |
| --- | --- |
| `demo.tape` | VHS のテープ |
| `record.sh` | 環境を隔離し、プロジェクトと S3 を初期状態に戻してテープを回す |
| `setup-project.sh` | デモのプロジェクト（`/tmp/starling`）を作る。コミットの日時と作者を固定しているのでハッシュも毎回同じ |
| `nvim/init.lua` | 収録用の Neovim 設定（tokyonight、字幕とキーの表示、winbar、`nvim .` でファイラ、締めの画面） |
| `nvim/lua/goda_filer/plugins/mini_icons.lua` | アイコンの Lua プラグイン（goda-filer 本体はアイコンを持たない） |
| `goda-filer/` | 収録用の設定モジュール（local・rclone の S3・gitstatus・gitlog・Git の印・ゴミ箱）。`g:goda_filer#config_dir` で指す |
| `rclone.conf` | リモート `s3`（MinIO の公開プレイグラウンド） |

## 前提ツール

- [VHS](https://github.com/charmbracelet/vhs)（と ttyd、ffmpeg）
- Neovim 0.11 以上、Go 1.26 以上、git
- rclone CLI（S3 側の初期化に使う。ファイラは内蔵の rclone で動く）
- HackGen Console NF（テープが指定している Nerd Font）

## セットアップ

```sh
cd demo
mkdir -p plugins
git clone https://github.com/Shougo/goda.vim plugins/goda.vim
git clone https://github.com/folke/tokyonight.nvim plugins/tokyonight.nvim
git clone https://github.com/echasnovski/mini.icons plugins/mini.icons
ln -s ../.. plugins/goda-filer.vim   # このリポジトリ自身
```

## 収録

```sh
./record.sh
```

出力は `goda-filer-demo.gif` と `goda-filer-demo.mp4`。見直して良ければ
GIF を `../assets/demo.gif` にコピーする。

- `record.sh` は XDG の 4 つをこのディレクトリの中に向ける（普段の Neovim
  設定には触れない）。mise で入れたツールが見つかるよう、`MISE_DATA_DIR`・
  `MISE_STATE_DIR` は元の場所のままにする。
- S3 は MinIO の公開プレイグラウンド（play.min.io）のバケット
  `goda-filer-demo` の `releases/`。`record.sh` が毎回空にして `v0.0.9/`
  だけを置き直す。`rclone.conf` の認証情報（minioadmin / minioadmin）は
  MinIO 公式の公開デモ用で秘密ではないが、バケットは誰でも触れるので
  実データは置かないこと。プレイグラウンドが落ちていると場面 4 が撮れない。
- プロジェクトのパスは `/tmp/starling`（macOS では `/private/tmp/starling`
  と表示される）。
