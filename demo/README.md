# デモ GIF 収録設定

goda-filer のデモ GIF（46 秒・1280×760）を再収録するための一式。
収録した GIF は Issue #2 の成果物で、このディレクトリはその再現環境を
リポジトリに残すためのもの。

## 構成

| ファイル | 内容 |
| --- | --- |
| `demo.tape` | VHS テープ本体（ストーリーは下記） |
| `nvim/init.lua` | 収録用 Neovim 設定（tokyonight-night、mini.icons、`<leader>` マップ） |
| `rclone.conf` | ドメイン間コピーの宛先リモート `minio` の定義 |
| `setup-project.sh` | デモプロジェクト（Starling Notes）を初期状態で生成する |
| `record.sh` | 環境変数を隔離してプロジェクトを初期化し、VHS を回す |
| `.gitignore` | 実行時生成物（`.runtime/`・`project/`・`plugins/`・GIF） |

## 前提ツール

- [VHS](https://github.com/charmbracelet/vhs)（と、その依存である ttyd と
  Chromium 系ブラウザ）
- Neovim 0.11 以上
- Go 1.26 以上（`goda_filer#build()` に必要）
- git
- JetBrainsMono Nerd Font（テープが `JetBrainsMono Nerd Font Mono` を指定）
- rclone CLI（バケットの事前準備と裏取り用。収録自体は goda-filer 内蔵の
  rclone バックエンドが担う）

バイナリやフォント実体はこのディレクトリには入れていない。各ツールの
公式配布から入手すること。

## セットアップ

### 1. プラグインを `plugins/` に置く

```sh
cd demo
mkdir -p plugins
git clone https://github.com/Shougo/goda.vim plugins/goda.vim
git clone https://github.com/folke/tokyonight.nvim plugins/tokyonight.nvim
git clone https://github.com/echasnovski/mini.icons plugins/mini.icons
ln -s ../.. plugins/goda-filer.vim   # このリポジトリ自身
```

### 2. goda-filer の Go バイナリをビルドする

収録用環境で Neovim を一度起動し、`:call goda_filer#build()` を実行する。

```sh
XDG_CONFIG_HOME=$PWD XDG_DATA_HOME=$PWD/.runtime/data \
XDG_STATE_HOME=$PWD/.runtime/state XDG_CACHE_HOME=$PWD/.runtime/cache \
RCLONE_CONFIG=$PWD/rclone.conf nvim
```

### 3. S3 バケットを用意する

宛先は MinIO の公開プレイグラウンド（play.min.io）上のバケット
`goda-filer-demo`、その中の `shared/` フォルダを filer の root に開く。

```sh
export RCLONE_CONFIG=$PWD/rclone.conf
rclone mkdir minio:goda-filer-demo/shared
echo "placeholder" | rclone rcat minio:goda-filer-demo/shared/notes.txt
```

- `rclone.conf` の認証情報（minioadmin / minioadmin）は MinIO 公式の
  公開デモ認証情報であり、秘密情報ではない。ただしバケットは全世界に
  共有されているので、実データは絶対に置かないこと。
- **既知の問題**: バケット root（`rclone:minio:goda-filer-demo`）は
  filer の root として開けない。root 解決時の Stat で rclone の s3
  バックエンドが Key 空の HeadObject を発行し、AWS SDK に弾かれるため。
  そのため一段下の `shared/` を root にしている。バケット内のパスでは
  Stat / List / Put とも正常に動く。

## 収録

```sh
chmod +x record.sh setup-project.sh  # 初回のみ（clone 直後は実行権限が無い場合がある）
./record.sh
```

`record.sh` は XDG 系環境変数をこのディレクトリ内に隔離し（普段の
Neovim 設定には触れない）、`setup-project.sh` でデモプロジェクトを
初期状態に作り直してから `vhs demo.tape` を実行する。
出力先は `./goda-filer-demo.gif`。

再テイク時は、バケット側に残ったコピー結果も戻しておくこと
（`guide.md` が `shared/` にあるとコピーシーンの絵が変わる）。

```sh
RCLONE_CONFIG=$PWD/rclone.conf rclone deletefile minio:goda-filer-demo/shared/guide.md
```

環境依存の注意: root で VHS を回す環境では、内蔵 Chromium が
`--no-sandbox` なしに起動できないことがある。その場合は Chromium
ラッパーを用意して PATH を通すこと。

## テープのストーリー

最初のフレームからファイラが開いている状態で始まる（起動シーンは
`Hide` で隠してある）。

1. プロジェクトのファイラ（`local:`）をツリー展開する（Git マーク付き）
2. 行追加で `TODO.md` を新規作成し、保存
3. `docs/usage.md` を `guide.md` にリネームし、保存
4. `dd` + `p` で `TODO.md` を `docs/` へ移動し、保存
5. 右ウィンドウに別ドメイン `rclone:minio:goda-filer-demo/shared` を開き、
   `docs/guide.md` を `yy` + `p` でドメイン間コピーし、保存
6. `src/main.go` を開いて中身を見せ、戻る
7. `gitstatus:` で状態文字を編集し、`guide.md` と `README.md` をステージ
8. `gitlog:` で履歴を見せて締め

デモプロジェクトの初期状態（3 コミット + README.md の未ステージ変更 +
CHANGELOG.md 未追跡）は `gitstatus:` のシーンが依存しているので、
`setup-project.sh` がコミット日時と著者まで含めて決定的に再現する。
生成結果はコミット SHA まで元の収録環境と一致する。
