# gitlog

A built-in plugin of [goda-filer.vim](../../README.md). It opens Git history as a list of commits, and editing the list rewrites history.

English | [日本語](README.ja.md)

## Features

- The list of commits (`gitlog:`), the tree of a commit (`gittree:`) and the files it changed (`gitdiff:`)
- Reorder, reword, fixup and drop commits (what `git rebase -i` does)
- Move a change into another commit
- Browse files as of a given rev

## Usage

```vim
edit goda-filer:///gitlog:~/src/proj
edit goda-filer:///gittree:~/src/proj:main
```

A save always asks first. The HEAD before the rewrite stays in `ORIG_HEAD`, so `git reset --keep ORIG_HEAD` takes you back.

## Setup

Add it to `Backends` in `main.go` of the configuration module. The default [`config/main.go`](../../config/main.go) does not include it.

```go
import "github.com/gw31415/goda-filer.vim/plugins/gitlog"

maps.Copy(opts.Backends, gitlog.Domains{Log: "gitlog", Tree: "gittree", Changes: "gitdiff"}.Openers())
```

## Documentation

See `:help goda-filer-gitlog` (Japanese: `:help goda-filer-gitlog@ja`).
