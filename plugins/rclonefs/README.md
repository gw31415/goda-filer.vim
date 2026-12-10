# rclonefs

A built-in plugin of [goda-filer.vim](../../README.md). It opens [rclone](https://rclone.org) remotes in the filer so you can edit them, and archives (zip, squashfs) so you can read them.

English | [日本語](README.ja.md)

## Features

- Any storage rclone supports: Google Drive, S3, SFTP, WebDAV and more
- Uses the remotes you made with `rclone config` as they are
- Moves and copies between local and remote directories
- Few calls of the remote (listings kept a few seconds), directories copied several files at once on the server, slow directories read in the background (shown page by page as a remote that pages sends them)
- Archive files (reading inside zip and squashfs, when rclone's `archive` backend is imported)

## Usage

```vim
edit goda-filer:///rclone:gdrive:docs
" Inside an archive (with rclone's archive backend imported)
edit goda-filer:///rclone::archive:/home/me/dl/x.zip
```

## Setup

Add it to `main.go` of the configuration module and `import` the rclone backends for the types you use. The default [`config/main.go`](../../config/main.go) does not include it.

```go
import (
	"github.com/gw31415/goda-filer.vim/plugins/rclonefs"

	_ "github.com/rclone/rclone/backend/drive"
	_ "github.com/rclone/rclone/backend/sftp"
	_ "github.com/rclone/rclone/backend/archive" // zip, squashfs
)

Backends: map[string]backend.Opener{
	"rclone": rclonefs.Opener(),
},
```

## Documentation

See `:help goda-filer-rclonefs` (Japanese: `:help goda-filer-rclonefs@ja`).
