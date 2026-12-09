# git

A built-in plugin of [goda-filer.vim](../../README.md). It shows marks such as modified, added and untracked next to the names of files in a Git work tree.

English | [日本語](README.ja.md)

## Features

- The `git status` state as a one-letter mark
- Directories show the mark of the changes inside
- Listings never wait for it (the marks follow)

## Setup

Add it to `Markers` in `main.go` of the configuration module. The default [`config/main.go`](../../config/main.go) does not include it.

```go
import "github.com/gw31415/goda-filer.vim/plugins/git"

opts := godafiler.Options{
	Markers: []plugins.Marker{git.New()},
}
```

## Documentation

See `:help goda-filer-git` (Japanese: `:help goda-filer-git@ja`).
