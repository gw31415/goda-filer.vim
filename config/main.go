// The configuration module of goda-filer.vim: copy this directory to
// g:goda_filer#config_dir ("goda-filer" in stdpath('config')) and edit it.
// goda_filer#build() builds it (the first start builds it too).
//
// The rclone remotes that can be opened are those of the backends imported
// here: add the ones you use (github.com/rclone/rclone/backend/<name>), or
// all of them with github.com/rclone/rclone/backend/all (a big binary).
package main

import (
	"github.com/Shougo/goda.vim/host"

	"github.com/gw31415/goda-filer.vim/backend"
	"github.com/gw31415/goda-filer.vim/backend/local"
	"github.com/gw31415/goda-filer.vim/backend/rclonefs"
	"github.com/gw31415/goda-filer.vim/godafiler"

	// rclone backends: "remote:" of the types imported here.
	_ "github.com/rclone/rclone/backend/alias"
	_ "github.com/rclone/rclone/backend/crypt"
	_ "github.com/rclone/rclone/backend/drive"
	_ "github.com/rclone/rclone/backend/local"
	_ "github.com/rclone/rclone/backend/s3"
	_ "github.com/rclone/rclone/backend/sftp"
	_ "github.com/rclone/rclone/backend/webdav"
)

func main() {
	host.Main(godafiler.Plugin(godafiler.Options{
		// Tried in order: the first that takes a root spec opens it.
		Openers: []backend.Opener{local.Opener(), rclonefs.Opener()},
	}))
}
