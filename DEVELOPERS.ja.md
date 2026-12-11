# goda-filer のプラグインを作る

[English](DEVELOPERS.md) | 日本語

goda-filer.vim の Go のプラグインを作る人のための文書です。Go の API と、ファイラがプラグインをどう使うかを説明します。

> [!WARNING]
> **API はまだ固まっておらず、予告なく変わります。** goda-filer.vim にはリリースのタグも互換の約束もありません。`main` へのコミット 1 つで、型やメソッドの名前の変更や削除、シグネチャや意味の変更、必須のメソッドの追加が起こります。移行の期間や事前の告知もありません。プラグインのビルドが通らなくなったり動きが変わったりしたら、この文書とコミットの履歴を見てください。

## 目次

- [全体の仕組み](#全体の仕組み)
- [はじめてのバックエンド](#はじめてのバックエンド)
- [配布する](#配布する)
- [リファレンス](#リファレンス)
  - [spec と Root](#spec-と-root)
  - [Backend（必須の 4 つのメソッド）](#backend必須の-4-つのメソッド)
  - [任意の機能と As](#任意の機能と-as)
  - [書き込み](#書き込み)
  - [印](#印)
  - [ラベルと Editor](#ラベルと-editor)
  - [補完とホバー](#補完とホバー)
  - [ほかの root へつなぐ](#ほかの-root-へつなぐ)
  - [一覧を分けて返す](#一覧を分けて返す)
  - [ゴミ箱とマーカー](#ゴミ箱とマーカー)
  - [設定のモジュール](#設定のモジュール)
  - [補助の関数](#補助の関数)
- [テスト](#テスト)
- [実装の例](#実装の例)
- [仕様の変更について](#仕様の変更について)

## 全体の仕組み

goda-filer は Lua の側（表示と編集）と Go の側（読み書き、保存の計画と実行）でできています。Go の側は [goda.vim](https://github.com/Shougo/goda.vim) がビルドするバイナリで、ビルドに使う Go のモジュールを **設定のモジュール** と呼びます（`:help goda-filer-config`）。既定の設定のモジュールはこのリポジトリの [config/main.go](config/main.go) です。

Go のプラグインは自分を登録しません。値を作る関数があるだけで、設定のモジュールの `main.go` がそれを `godafiler.Options` に並べます。役割は 3 つです。

| 役割         | `Options` のフィールド | 型                          | ファイラがどう使うか                                                   | 組み込みの例                              |
| ------------ | ---------------------- | --------------------------- | ---------------------------------------------------------------------- | ----------------------------------------- |
| バックエンド | `Backends`             | `map[string]backend.Opener` | spec の domain で選ぶ                                                  | local、rclonefs、gitstatus、gitlog、mount |
| ゴミ箱       | `Trashes`              | `[]plugins.Trash`           | 並べた順に聞き、最初に受けたものに入れる。どれも受けなければ完全に消す | trash                                     |
| マーカー     | `Markers`              | `[]plugins.Marker`          | 全部に聞く。同じ項目に 2 つが印を付けたら先のものを使う                | git                                       |

ファイラの本体はこのどれも持っていません。ローカルのファイルも組み込みのプラグインの 1 つで、外のプラグインと同じ API で書かれています。

アイコンなどエディタの側の見た目は Lua のプラグインで、仕組みが別です（`:help goda-filer-plugins`）。

## はじめてのバックエンド

zip ファイルの中を読み取り専用で見せるバックエンドを作ってみます。spec は `zip:/path/to/a.zip:dir` とします。

### 1. モジュールを作る

```sh
mkdir zipfiler && cd zipfiler
go mod init example.com/zipfiler
go get github.com/gw31415/goda-filer.vim@latest
```

### 2. バックエンドを書く

バックエンドに要るのは、読むための 4 つのメソッド（`Info`、`Stat`、`List`、`Open`）だけです。`archive/zip` の `zip.Reader` は `io/fs.FS` なので、ほとんどそのまま渡せます。

```go
// Package zipfiler は zip ファイルの中を読み取り専用で見せる goda-filer のバックエンド。
package zipfiler

import (
	"archive/zip"
	"context"
	"fmt"
	"io"
	"io/fs"
	"strings"
	"sync"

	"github.com/gw31415/goda-filer.vim/backend"
)

var (
	mu     sync.Mutex
	opened = map[string]*zipFS{} // zip ファイルのパスごとに 1 つ
)

// Opener は "zip:/path/to/a.zip:dir" を開く。
func Opener() backend.Opener {
	return backend.OpenerFunc(func(ctx context.Context, path string) (backend.Root, error) {
		file, dir, _ := strings.Cut(path, ".zip:")
		file = strings.TrimSuffix(file, ".zip") + ".zip"
		mu.Lock()
		defer mu.Unlock()
		z, ok := opened[file]
		if !ok {
			r, err := zip.OpenReader(file)
			if err != nil {
				return backend.Root{}, err
			}
			z = &zipFS{r: r, name: file}
			opened[file] = z
		}
		return backend.Root{B: z, Key: file + ":", Dir: backend.Clean(dir)}, nil
	})
}

type zipFS struct {
	r    *zip.ReadCloser
	name string
}

var _ backend.Backend = (*zipFS)(nil)

func (z *zipFS) Info() backend.Info {
	return backend.Info{Name: "zip " + z.name}
}

// fsPath は backend のパス（ルートは ""）を io/fs のパス（ルートは "."）にする。
func fsPath(p string) string {
	if p == "" {
		return "."
	}
	return p
}

func entryOf(fi fs.FileInfo) backend.Entry {
	e := backend.Entry{Name: fi.Name(), Type: backend.File, Size: fi.Size(), ModTime: fi.ModTime(), Mode: fi.Mode()}
	if fi.IsDir() {
		e.Type, e.Size = backend.Dir, -1
	}
	return e
}

func (z *zipFS) Stat(ctx context.Context, p string) (backend.Entry, error) {
	fi, err := fs.Stat(z.r, fsPath(p))
	if err != nil {
		return backend.Entry{}, err
	}
	e := entryOf(fi)
	e.Name = backend.Base(p)
	return e, nil
}

func (z *zipFS) List(ctx context.Context, dir string) ([]backend.Entry, error) {
	des, err := fs.ReadDir(z.r, fsPath(dir))
	if err != nil {
		return nil, err
	}
	es := make([]backend.Entry, 0, len(des))
	for _, de := range des {
		fi, err := de.Info()
		if err != nil {
			return nil, fmt.Errorf("%s: %w", de.Name(), err)
		}
		es = append(es, entryOf(fi))
	}
	return es, nil
}

func (z *zipFS) Open(ctx context.Context, p string) (io.ReadCloser, error) {
	return z.r.Open(fsPath(p))
}
```

- `Key` は spec のうち、このバックエンドが root として持つ部分です。ここでは zip ファイルのパスと `:` で、`Key` と `Dir` をつなげたもの（`/tmp/a.zip:docs`）がそのまま `zip:` の後ろに書く文字列に戻ります。
- ファイラは spec を開くたびに `OpenRoot` を呼ぶので、同じ zip ファイルには同じバックエンドを返すようにしています。開いた zip ファイルは例を短くするため閉じていません。
- `Writer` も `Editor` も持たないので、このバックエンドは読み取り専用です。バッファは書き換えられません（`nomodifiable`）。

### 3. 設定のモジュールに入れる

`:help goda-filer-config` のとおりに `config/` を `stdpath('config')/goda-filer` にコピーし、`main.go` の `Backends` に足します。

```go
import "example.com/zipfiler"

opts := godafiler.Options{
	Backends: map[string]backend.Opener{
		"local": local.Opener(),
		"zip":   zipfiler.Opener(), // zip:/path/to/a.zip:dir
	},
	Trashes: []plugins.Trash{trash.New()},
}
```

まだ公開していないモジュールなら、設定のモジュールの `go.mod` に `require` と `replace` を手で書きます。

```text
require example.com/zipfiler v0.0.0
replace example.com/zipfiler => /path/to/zipfiler
```

`:call goda_filer#build()` でビルドし、`:edit goda-filer:///zip:/tmp/a.zip:` で開きます。

## 配布する

Go のプラグインは普通の Go のモジュールです。公開のしかたは 2 つあります。

- **Go のモジュールとして公開する**: 使う人は `main.go` に import と 1 行を足し、`:call goda_filer#build()` します。ビルドの前に `go mod tidy` が走るので、`go.mod` の `require` も足されます。
- **Vim のプラグインとしても入れられるようにする**: リポジトリの一番上に `go.mod` を置き、プラグインマネージャーで入れてもらいます。goda.vim は、設定のモジュールの `go.mod` が `require` しているモジュールのうち、プラグインとして入っているものを `go.work` にまとめてビルドします（`:help g:goda#workspace`）。そのため、プラグインを更新すれば `go.mod` のバージョンを上げなくても新しいコードでビルドされます。遅延読み込みのプラグインは見つからず、gopls や、設定のモジュールの中で手で走らせる `go build` は `go.mod` のバージョンを使います。Vim のヘルプ（`doc/`）や Lua のプラグインを同じリポジトリに入れられます。外部のプラグインの [goda-filer-ghq](https://github.com/gw31415/goda-filer-ghq) はこの形です。

どちらでも、domain の名前は使う人が決めます（`"gd": rclonefs.Opener()` なら spec は `gd:...`）。domain の名前は英小文字で始め、英小文字・数字・`-`・`_` だけを使います。決まりに合わない名前があると、どの spec を開いてもエラーになります。

## リファレンス

API のパッケージは 3 つです。

| パッケージ                                    | 中身                                                  |
| --------------------------------------------- | ----------------------------------------------------- |
| `github.com/gw31415/goda-filer.vim/backend`   | バックエンドの API。必須のメソッドと任意の機能        |
| `github.com/gw31415/goda-filer.vim/plugins`   | ゴミ箱とマーカーの API                                |
| `github.com/gw31415/goda-filer.vim/godafiler` | 設定のモジュールが使う型と関数（`Options`、`Plugin`） |

`internal/` の下は import できません。どれも最新の定義はコードとそのドキュメントのコメントにあります。

### spec と Root

場所は spec `{domain}:{key}{path}` で書きます（`:help goda-filer-spec`）。ファイラは spec を最初の `:` で分け、domain の `backend.Opener` の `OpenRoot(ctx, path)` に残りを渡します。

```go
type Opener interface {
	OpenRoot(ctx context.Context, path string) (Root, error)
}

type Root struct {
	B   Backend
	Key string
	Dir string
}
```

- `B` は開いたバックエンド、`Dir` は spec が指す `B` の中のパスです。バッファが見せるディレクトリのほか、ファイルや、まだ無いパス（新しく書くファイル）のこともあります。
- `Key` は spec のうち `Dir` より前の部分です（local は `/`、rclone は `gdrive:`）。バッファの名前は `domain:` + `Key` + `Dir` になります。
- 項目の spec も `domain:` + `Key` + パスで作られ、開くときにまた `OpenRoot` に渡ります。`Key` とパス `p` をつなげたものを `OpenRoot` に渡したら、同じ `Key` と `p` が返るようにします。
- `OpenRoot` は、バッファを開くときのほか、ファイルを読み書きするときや入れ子を開くときにも呼ばれます。速く返し、同じ `Key` には同じバックエンドを返すようにします（local は 1 つを共有しています）。ファイラは開くたびに、その `Key` のバックエンドを返されたものに置き換えます。
- domain と `Key` が同じ root は 1 つのバックエンドを共有するものとして扱われます。2 つの root から見えた同じファイルは 1 つの項目で、その間で行を移すと移動になります（違う `Key` の間ではコピーと削除）。
- `OpenRoot` がエラーを返すのは root 自体を開けないときだけにします。`Dir` が無いだけならエラーにしません。無いパスは新しいファイルとして扱われ、そこへ書くと `Put` で作られます。バッファとして開くときに `Dir` がディレクトリでなければ、ファイラがエラーにします。
- 関数 1 つで済むなら `backend.OpenerFunc` が使えます。

### Backend（必須の 4 つのメソッド）

```go
type Backend interface {
	Info() Info
	Stat(ctx context.Context, p string) (Entry, error)
	List(ctx context.Context, dir string) ([]Entry, error)
	Open(ctx context.Context, p string) (io.ReadCloser, error)
}
```

| メソッド         | すること                                                                                                                        |
| ---------------- | ------------------------------------------------------------------------------------------------------------------------------- |
| `Info()`         | バックエンドの性質（下の表）                                                                                                    |
| `Stat(ctx, p)`   | `p` の項目。`""`（root）は `Dir`                                                                                                |
| `List(ctx, dir)` | ディレクトリ `dir` の項目。順番は問わない（`Info.Ordered` のときを除く）。名前が UTF-8 でないもの、改行を含むものは表示されない |
| `Open(ctx, p)`   | ファイル `p` を読む                                                                                                             |

**パス** は root からの相対パスで、`/` で区切り、先頭に `/` を付けません。root は `""` です。`backend.Join`、`Clean`、`Parent`、`Base` で組み立てます。

**エラー** は、よくある場合は `io/fs` の `fs.ErrNotExist`、`fs.ErrExist`、`fs.ErrPermission` を包んで返します。ほかに `backend.ErrReadOnly`（変えられない）、`backend.ErrNotSupported`（その操作ができない）、`backend.ErrNotEmpty`（空でないディレクトリの `Remove`）があります。`Move`、`Copy`、`RemoveAll` が `ErrNotSupported` を返すと、ファイラはその機能が無いときと同じ代わりの方法で続けます。

**ctx** は、ユーザーが取りやめたときなどに終わります。時間のかかる処理では ctx が終わったかを確かめ、終わっていたら早めに戻ってください（ただし `plugins.Late` のマーカーは 30 秒の期限つきの別の ctx で、`Guide.Describe` は終わらない ctx で呼ばれます）。一覧の `List` と `ListPages` の ctx が `backend.Fresh` で作られていたら（ユーザーが読み直しを頼んだ）、覚えている一覧ではなく今の中身を返します（`backend.IsFresh(ctx)`）。`Stat` と `Open` にこの印は付きません。

**並行**: ファイラはメソッドを複数の goroutine から同時に呼びます（裏での一覧、ディレクトリのコピーは 4 つずつ）。バックエンドはそれに耐えるように書きます。

`Info` のフィールドは次のとおりです。

| フィールド | 意味                                                                                                                                               |
| ---------- | -------------------------------------------------------------------------------------------------------------------------------------------------- |
| `Name`     | ユーザーに見せる名前（`"local"`、`"rclone drive:"`）                                                                                               |
| `ReadOnly` | `Writer` があっても今は変えられない                                                                                                                |
| `Cheap`    | 変更が速く、このマシンの中で済む（ローカルのファイルなど）。保存の計画の `simple` に効き、ユーザーの `g:goda_filer_confirm` が確認を省く判断に使う |
| `Labeled`  | 行が名前ではなくラベル（`Entry.Label`）を見せる（[ラベルと Editor](#ラベルと-editor)）                                                             |
| `Ordered`  | `List` の順に並べる。偽ならファイラが並べ替える（ディレクトリが先、次に名前順。`backend.Sort`）                                                    |

`Entry` のフィールドは次のとおりです。

| フィールド          | 意味                                                                                           |
| ------------------- | ---------------------------------------------------------------------------------------------- |
| `Name`              | 名前                                                                                           |
| `Type`              | `backend.File`、`Dir`、`Symlink`、`Other`                                                      |
| `Size`              | バイト数。分からなければ `-1`                                                                  |
| `ModTime`、`Mode`   | 更新時刻とモード（無ければ 0）                                                                 |
| `Target`、`LinkDir` | シンボリックリンクの先と、それがディレクトリか（ディレクトリとして見せる）                     |
| `Label`             | `Info.Labeled` のバックエンドで行に出す文字列。複数行でもよい                                  |
| `ReadOnly`          | 書き込めるバックエンドの中の、書き込めないファイル、または中身を変えられないディレクトリ       |
| `Hidden`            | ユーザーが頼むまで見せない項目（`g:goda_filer_show_hidden`）。何を隠すかはバックエンドが決める |

### 任意の機能と As

`Backend` の 4 つのメソッドのほかは、すべて任意の機能（インターフェース）です。ファイラは機能を型アサーションではなく `backend.As[T](b)` で探します（`backend.LocalOpener` と `plugins.LateMarker` だけは、opener とマーカーそのものへの型アサーションで調べます。これらは包むと見つかりません）。

```go
w, ok := backend.As[backend.Mover](b)
```

`As` は、`b` に無い機能を、`b` が包むバックエンド（`backend.Wrapper` の `Unwrap()`）から順に探します。そのため、

- パスも項目も変えない包み（ログを取る、数える）は `Unwrap` だけを書けば、包んだものの機能がそのまま使われます。
- パスや項目を変える包み（サブディレクトリだけを見せる、一覧を絞る）は、残す機能を自分で実装し、ほかを `backend.Hider` の `Hides(c reflect.Type)` で隠します。
- `backend.ReadOnly(b)` は書き込めるバックエンドを読み取り専用にします（変える機能 `backend.Changing` を隠し、ほかは残す）。

自分で機能を取り出すときも `As` を使ってください。ファイラは形式ごとの特別な扱いを持たず、どのバックエンドもこの機能だけで扱います。

| 機能             | メソッド                 | すること                                               |
| ---------------- | ------------------------ | ------------------------------------------------------ |
| `Writer`         | `Put`、`Mkdir`、`Remove` | 書き込む。`Writer` も `Editor` も無ければ読み取り専用  |
| `Mover`          | `Move`                   | バックエンドの中での移動                               |
| `Copier`         | `Copy`                   | バックエンドの中でのコピー                             |
| `Purger`         | `RemoveAll`              | ディレクトリを中身ごと消す                             |
| `Linker`         | `Readlink`               | シンボリックリンクを読む                               |
| `Symlinker`      | `Symlink`                | シンボリックリンクを作る                               |
| `Localizer`      | `LocalPath`              | 項目のローカルのパス                                   |
| `MultiLocalizer` | `LocalPaths`             | 並べた複数のローカルのディレクトリのどれにあるか       |
| `Editor`         | `Check`、`Apply`         | バッファの保存をバックエンドが自分でする               |
| `SelfMarker`     | `Marks`                  | 自分の項目の印                                         |
| `Guide`          | `Choices`、`Describe`    | 付けられるラベルと説明（補完とホバー）                 |
| `Completer`      | `Complete`               | 新しい行の補完                                         |
| `Neighbor`       | `Enter`、`Parent`        | 項目や root からほかの root へ移る                     |
| `Nester`         | `Nest`                   | ディレクトリがほかのバックエンドの root をその場に持つ |
| `LocalNester`    | `NestLocal`              | ディレクトリがローカルのディレクトリをその場に持つ     |
| `Pager`          | `ListPages`              | 一覧を届いた分ずつ返す                                 |

### 書き込み

```go
type Writer interface {
	Put(ctx context.Context, p string, r io.Reader, h PutHint) (Entry, error)
	Mkdir(ctx context.Context, dir string) error
	Remove(ctx context.Context, p string) error
}
```

- `Put` はファイル `p` を `r` から書きます。親のディレクトリはあります。`h.Overwrite` が偽で `p` があれば `fs.ErrExist` を返します。`PutHint` には大きさ（分からなければ `-1`）、更新時刻、モードも入ります。
- `Mkdir` はディレクトリを作ります。親はあり、`dir` はありません。
- `Remove` はファイルか空のディレクトリを消します。空でなければ `backend.ErrNotEmpty` です。
- `backend.Writable(b)` は、行ごとに書き込めるか（`Writer` があり、`Info.ReadOnly` でない）を返します。ファイラは `Writer` か `Editor` があり `Info.ReadOnly` でなければ保存できるものとして扱うので、`Editor` だけのバックエンドでは `Writable` が偽でも保存できます。

`Writer` があれば保存はできます。ほかの機能はファイラがそれで足りない分を補うためのものです。

- `Mover`、`Copier`: `dst` は無く、その親はあります。`Key` が同じ root の間でだけ使われます。無ければファイラは `Writer` で代わりをします（移動はコピーと削除、コピーは `Open` と `Put`）。入れ子を持つディレクトリは `Copy` に渡さず、項目ごとにコピーします。同じ名前の項目が 2 つあるディレクトリ（Google ドライブにはありうる）は、コピーで両方を残せないなら `ErrNotSupported` で断ります。
- `Purger`: 無ければファイラが 1 つずつ消します。
- `Localizer`: ローカルのパスがあれば、ファイラから開いたファイルはそのパスの普通のバッファになります。無ければファイラ自身のバッファに読みます。ゴミ箱やマーカーがローカルのファイルを扱うのにも使います（`plugins.LocalPath`）。
- `MultiLocalizer`: 複数のローカルのディレクトリを重ねたバックエンドで、`p` があるパスをすべて返します。`p` を消すときにそれを全部消すのはバックエンドの仕事で、ファイラはこれを保存がどのディレクトリに触れるかを知るために使います。空なら `LocalPath` を使います。
- `Symlinker` は `Writer` のあるバックエンドでだけ使います。

### 印

印（`backend.Mark`）は、項目の行に足す飾りです。

| フィールド              | 意味                                                                            |
| ----------------------- | ------------------------------------------------------------------------------- |
| `Text`、`Group`         | 行の後ろに出す文字列とハイライトのグループ（Git の状態）                        |
| `Prefix`、`PrefixGroup` | 行の文字列の前に出すもの（コミットの日付）                                      |
| `Spans`                 | 行の文字列のバイトの範囲 `[Col, End)` ごとのハイライト                          |
| `NameGroup`             | `Labeled` のバッファで、行の後ろに出す名前の色                                  |
| `Kind`                  | 項目の種類（`"commit"` など）。Lua のアイコンのプラグインが `e.kind` で受け取る |

バックエンドは自分の項目に `SelfMarker` で印を付けられます。速く返してください。エラーでも一覧は止まりませんが、エラーと一緒に返した印はそのまま使われるので、エラーのときは nil を返します。マーカー（[ゴミ箱とマーカー](#ゴミ箱とマーカー)）の印より先に使われます。

印で使うハイライトのグループは Lua のプラグインの `highlights` で既定のリンクとして定義します（`:help goda-filer-plugins`。組み込みの例は [lua/goda_filer/plugins/git.lua](lua/goda_filer/plugins/git.lua)）。

### ラベルと Editor

普通のバックエンドでは、行の文字列は項目の名前で、書き換えると名前が変わります。保存すると、ファイラが行ごとに `Put`、`Mkdir`、`Move`、`Remove` に直します。

`Info.Labeled` のバックエンドでは、行は名前ではなくラベル（`Entry.Label`。2 文字の状態、コミットのメッセージ）を見せ、名前は行の後ろに出ます。ラベルは複数行でもよく、行には 1 行目が出ます。こういうバッファは、バックエンドが `Editor` でなければ保存できません。

`Editor` は、行ごとの操作ではなく、バッファ全体を受け取って自分で保存します。`Labeled` でないバックエンドでも使えます。

```go
type Editor interface {
	Check(ctx context.Context, e Edit, quick bool) ([]Change, []Problem)
	Apply(ctx context.Context, e Edit) error
}
```

- `Check` は、保存すると何が起こるか（`Change`）と、保存を止める理由や警告（`Problem`）を返します。何も変えません。`quick` が真なら編集中の呼び出しで（変更のたびに呼ばれる）、時間のかかる調べは省いてかまいません。
- `Apply` は保存します。`quick` が偽の `Check` が `Change` を 1 つ以上返し、保存を止める問題を返さなかったときだけ呼ばれます。`Change` が無ければ保存するものは無いとみなされ、警告も出ません。

`Edit` のフィールドは次のとおりです。

| フィールド | 意味                                                |
| ---------- | --------------------------------------------------- |
| `Root`     | バッファが見せるディレクトリ                        |
| `Items`    | 行（`Item`）。バッファの順                          |
| `Gone`     | バッファにあったのに、どの行にも無くなった項目      |
| `Trash`    | ユーザーの設定のゴミ箱（`EditTrash`）。無ければ nil |

`Item` のフィールドは次のとおりです。

| フィールド     | 意味                                                                                                                                 |
| -------------- | ------------------------------------------------------------------------------------------------------------------------------------ |
| `Path`         | 読んだときの項目のパス。新しい行は `""`                                                                                              |
| `At`           | 今の場所。親の行（字下げで入っている行）の `At`（無ければ `Root`）に名前をつなげたもの。名前は項目の名前で、新しい行は入力した文字列 |
| `Parent`       | すぐ上の親の行の `Items` での番号。無ければ `-1`                                                                                     |
| `Dir`          | ディレクトリか                                                                                                                       |
| `Label`、`Old` | ラベル全体と、読んだときのラベル（新しい行は `""`）                                                                                  |

`Change` は `Item`（無ければ `-1`）、説明 `What`、取り消せるか `Undoable` です。取り消せない変更があると、ファイラは必ず確認します。`Problem` は `Item`（バッファ全体なら `-1`）、`Msg`、`Warning` です。警告は保存を止めませんが、警告があるとファイラは必ず確認します。

行を動かす、足す、消すことが何を意味するかはバックエンドが決めます。ファイラはラベルの中身を見ません。例は gitstatus（ステージ、取り消し）と gitlog（並べ替え、reword、fixup）です（[plugins/gitstatus](plugins/gitstatus)、[plugins/gitlog](plugins/gitlog)）。

### 補完とホバー

組み込みの言語サーバーがバックエンドに補完とホバーを聞きます。ファイラ自身は答えの中身を見ません。

- `Guide`: `Choices(ctx, p)` は項目 `p` に付けられるラベルと、それぞれを付けると何が起こるか（`Choice`）、`Describe(ctx, p, text)` は今の文字列が `text` の項目 `p` の説明（Markdown）です。
- `Completer`: `Complete(ctx, dir, text)` は新しい行の補完で、行の文字列全体を置き換える候補を返します。`dir` はその行が入るディレクトリ、`text` はカーソルまでの文字列です。`more` を真にするとエディタはまた聞くので（LSP の `isIncomplete`）、遅い問い合わせは手元の分を先に返せます。エディタが聞くのをやめると ctx が終わります。

`Choice` は `Label`、`Action`（付けると何が起こるか）、`Meaning`（Markdown の説明）、`Filter`（入力と照らす文字列。空なら `Label`）です。

### ほかの root へつなぐ

項目からほかのバックエンドの root へつなぐ方法は 2 つあります。

- **入れ子**（`Nester`、`LocalNester`）: 項目はディレクトリで、その中身がほかの root です。展開すると、その root の項目が同じバッファの中、項目の下に出て、ほかの行と同じに編集して保存できます。ただし入れ子の root が `Labeled` か `Editor` なら、その行は見せるだけで編集できず、`Editor` の `Edit` にも入れ子の行は入りません。マウントとマウントしたもの、ghq のリポジトリとその clone がこれです。
  - `Nester.Nest(p)` は `p` が持つ root の spec を返します。`:help goda_filer.resolve()` が返す 1 通りの書き方で返してください。その spec で、すでにその root を見せているバッファを探すからです。
  - `LocalNester.NestLocal(p)` はローカルのディレクトリの絶対パスだけを返します。ファイラが設定の `Backends` のうち `backend.LocalOpener` であるもの（`local.Opener()`、登録した名前は問わない）で開くので、プラグインはローカルのファイルの domain を知らなくて済みます。そういう opener が無いか 2 つ以上あると、その項目は開けない root を持つことになり、行にそう出ます。
  - バックエンドはどちらか 1 つだけを持ちます（両方あると `Nester` だけが使われます）。入れ子の中身はバックエンドに聞かれません（一覧にも、コピーにも）。
- **移動**（`Neighbor`）: `Enter(p)` は、項目 `p` に入ったときに代わりに開く spec です。`<CR>`（`<Plug>(goda-filer-open)`）で、バッファがその root に変わります。`Parent()` は root の親の spec と、そこでの項目の名前です。`<Plug>(goda-filer-parent)` がそこへ移り、カーソルをその項目に置きます。ファイラが `Parent()` を聞くのはバッファがバックエンドの root（`""`）を見せているときだけで、それ以外はパスの親へ移ります。

その項目が持つ中身なら入れ子、項目の別の見え方なら移動を使います。gitlog のコミットはログでは変更を持ち、`Enter` でツリー全体へ移ります。

### 一覧を分けて返す

`Pager` を持つバックエンドは大きなディレクトリを届いた分ずつ返せます。ファイラは開いたり展開したりした最初のディレクトリの一覧でだけ、各部分をその都度見せます。

```go
type Pager interface {
	ListPages(ctx context.Context, dir string, page func([]Entry) error) error
}
```

- 各部分は 1 回の一覧の一部で、1 つの項目はどれか 1 つの部分に入ります。
- `page` がエラーを返したら一覧をやめて、そのエラーを返します。
- ほかのディレクトリの一覧、コピー、削除、保存の計画、マウントは `List` を使うので、`List` も一覧全体を返すようにします。
- `Info.Ordered` なら、各部分も表示する順に返します。

### ゴミ箱とマーカー

`plugins` パッケージの 2 つのインターフェースです。

```go
type Trash interface {
	Takes(b backend.Backend, p string) bool
	Trash(ctx context.Context, b backend.Backend, p string) error
}

type Marker interface {
	Marks(ctx context.Context, b backend.Backend, dir string, names []string) (map[string]backend.Mark, error)
}
```

- `Trash.Takes` は保存の計画を作るときに聞かれ、`p` をゴミ箱に入れられるかを答えます。何も変えません。`Trash` が実際に入れます。どのゴミ箱も受けなければ、消すのは完全な削除です。
- `Marker.Marks` は、ディレクトリ `dir` の項目 `names` の印を名前で返します。エラーは印が無いのと同じで、一覧は止まりません。
- コマンドを走らせるなど遅いマーカーは `plugins.Late(m)` で包みます（組み込みの git がこれです）。一覧は表示を作り始めてから 50 ミリ秒の締め切りまでだけ待ちます。締め切りは表示を作る処理全体で 1 つで、`List` にかかった時間も含みます。間に合わなければ、そのマーカーがそのディレクトリに前に付けた印を出し、新しい印が届いたら各項目の印をそれで置き換えます。
- 関数で済むなら `plugins.TrashFunc`、`plugins.MarkerFunc` が使えます。
- ローカルのファイルだけを扱うなら、`plugins.LocalPath(b, p)` でローカルのパスを得られます。

```go
// big は 100 MB を超えるファイルに "big" と印を付ける（遅いバックエンドでは plugins.Late で包む）。
var big = plugins.MarkerFunc(func(ctx context.Context, b backend.Backend, dir string, names []string) (map[string]backend.Mark, error) {
	marks := map[string]backend.Mark{}
	for _, name := range names {
		e, err := b.Stat(ctx, backend.Join(dir, name))
		if err == nil && e.Type == backend.File && e.Size > 100<<20 {
			marks[name] = backend.Mark{Text: "big", Group: "WarningMsg"}
		}
	}
	return marks, nil
})
```

### 設定のモジュール

```go
func main() {
	opts := godafiler.Options{
		Backends: map[string]backend.Opener{"local": local.Opener()},
		Trashes:  []plugins.Trash{trash.New()},
		Markers:  []plugins.Marker{big},
	}
	host.Main(godafiler.Plugin(opts))
}
```

- `godafiler.Plugin(opts)` が goda.vim のプラグイン「filer」を作り、goda.vim の `host.Main` がそれを動かします。
- `Markers` の印はバックエンドの `SelfMarker` の印の後に使われます。
- マウント（`plugins/mount`）を使うなら、`host.Main` の前に `mount.Run(opts.Backends, opts.Trashes...)` を呼びます（`:help goda-filer-mount`）。

### 補助の関数

| 関数                                         | すること                                                                                |
| -------------------------------------------- | --------------------------------------------------------------------------------------- |
| `backend.Join(elem...)`                      | パスをつなげる（`""` は飛ばす）                                                         |
| `backend.Clean(p)`                           | 先頭と末尾の `/` と `.` を取り、`..` を解く。root より上へは出ない（`"../a"` は `"a"`） |
| `backend.Parent(p)`、`backend.Base(p)`       | 親と最後の要素                                                                          |
| `backend.Within(p, dir)`                     | `p` が `dir` かその中か                                                                 |
| `backend.Sort(es)`                           | ファイラの並べ方（ディレクトリが先、次に名前順）                                        |
| `backend.FirstLine(label)`                   | ラベルの 1 行目                                                                         |
| `backend.Writable(b)`                        | 行ごとに書き込めるなら `Writer`（`Editor` だけのものは偽）                              |
| `backend.ListPages(ctx, b, dir, page)`       | `Pager` があれば分けて、無ければ `List` で一覧全体を返す                                |
| `backend.Fresh(ctx)`、`backend.IsFresh(ctx)` | 覚えた一覧を使わせない ctx と、その判定                                                 |

## テスト

バックエンドは普通の Go のコードなので、メソッドを直接呼んでテストします。

```go
func TestList(t *testing.T) {
	ctx := context.Background()
	root, err := Opener().OpenRoot(ctx, "/tmp/a.zip:docs")
	if err != nil {
		t.Fatal(err)
	}
	es, err := root.B.List(ctx, root.Dir)
	// ...
}
```

確かめておくとよいことは次のとおりです。

- `Key` + パスを `OpenRoot` に渡すと、同じ `Key` とパスが返る。
- `Stat("")` がディレクトリを返す。
- 読み取り専用のはずのものに `backend.Writable` が偽を返す。
- 機能を `backend.As` で取り出せる（包んだものも）。
- メソッドを同時に呼んでも壊れない（`go test -race`）。

エディタで確かめるには、設定のモジュールに入れてビルドします（[はじめてのバックエンド](#はじめてのバックエンド)）。

## 実装の例

| 例                                                                  | 見どころ                                                                                                                           |
| ------------------------------------------------------------------- | ---------------------------------------------------------------------------------------------------------------------------------- |
| [plugins/local](plugins/local)                                      | ファイルシステム。`Writer`、`Mover`、`Copier`、`Purger`、`Linker`、`Symlinker`、`Localizer`、`LocalOpener`                         |
| [plugins/rclonefs](plugins/rclonefs)                                | リモート。`Pager`、`Fresh`、`Mover`、`Copier`                                                                                      |
| [plugins/gitstatus](plugins/gitstatus)                              | `Labeled` と `Editor`、`Guide`                                                                                                     |
| [plugins/gitlog](plugins/gitlog)                                    | `Labeled`、`Ordered`、`Editor`、`Guide`、`Neighbor`、`SelfMarker`、`Linker`。domain を 3 つ作る（`gitlog.Domains{...}.Openers()`） |
| [plugins/mount](plugins/mount)                                      | マウントの一覧（`mount.ListOpener()`）。`Nester`、`Editor`、`Labeled`、`Ordered`、`SelfMarker`                                     |
| [plugins/trash](plugins/trash)                                      | `TrashFunc` と `plugins.LocalPath`                                                                                                 |
| [plugins/git](plugins/git)                                          | `plugins.Late` のマーカー                                                                                                          |
| [gw31415/goda-filer-ghq](https://github.com/gw31415/goda-filer-ghq) | 外部のプラグイン。`Editor`、`Guide`、`Completer`、`LocalNester`、`MultiLocalizer`、マーカー                                        |

AI エージェント向けのメモ [docs/plugins.md](docs/plugins.md) には、保存の計画や入れ子の内部の扱いなど、さらに細かいことが英語で書いてあります。

## 仕様の変更について

冒頭に書いたとおり、この API は予告なく変わります。

- バージョンもリリースのタグもありません。`go get github.com/gw31415/goda-filer.vim@latest` は `main` の最新のコミットを取ります。
- 必須のメソッドの追加や、意味の変更もありえます。これまでも、入れ子（`Nester`、`LocalNester`）や一覧の分割（`Pager`）などの機能が短い間隔で足され、名前や構造が作り直されてきました。
- `go.mod` でバージョンを固定しても、goda.vim がプラグインマネージャーで入れた goda-filer.vim のコードでビルドする場合（`:help g:goda#workspace`）は、入っているコードが使われます。
- この文書も変更に遅れることがあります。正しさはコード、ヘルプ、この文書の順で、食い違ったらコードが正しいです。
