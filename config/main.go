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

	"github.com/gw31415/goda-filer.vim/godafiler"

	// The backend plugins: the built-in ones (local files and rclone). A
	// plugin of another module is turned on the same way, by importing it.
	_ "github.com/gw31415/goda-filer.vim/plugins/builtin"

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
	host.Main(godafiler.Plugin(godafiler.Options{}))
}
