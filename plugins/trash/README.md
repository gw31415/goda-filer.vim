# trash

A built-in plugin of [goda-filer.vim](../../README.md). Local files that a save deletes go to the trash instead of being deleted.

English | [日本語](README.ja.md)

## Features

- `~/.Trash` on macOS, the freedesktop.org trash (`$XDG_DATA_HOME/Trash`) elsewhere
- Files deleted inside a mount go to the same trash

## Setup

Add it to `Trashes` in `main.go` of the configuration module. The default [`config/main.go`](../../config/main.go) includes it. Without it, deleted files are deleted for good.

```go
import "github.com/gw31415/goda-filer.vim/plugins/trash"

opts := godafiler.Options{
	Trashes: []plugins.Trash{trash.New()},
}
mount.Run(opts.Backends, opts.Trashes...) // for mounts too
```

## Documentation

See `:help goda-filer-trash` (Japanese: `:help goda-filer-trash@ja`).
