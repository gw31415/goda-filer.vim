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
	"github.com/gw31415/goda-filer.vim/godafiler"
	"github.com/gw31415/goda-filer.vim/plugins"
	"github.com/gw31415/goda-filer.vim/plugins/git"
	"github.com/gw31415/goda-filer.vim/plugins/gitstatus"
	"github.com/gw31415/goda-filer.vim/plugins/local"
	"github.com/gw31415/goda-filer.vim/plugins/rclonefs"
	"github.com/gw31415/goda-filer.vim/plugins/trash"

	// rclone backends: the remotes of the types imported here.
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
		// Backends: the specs "domain:path". Every spec names its backend.
		Backends: map[string]backend.Opener{
			"local":     local.Opener(),     // local:/home/me, local:~/src
			"rclone":    rclonefs.Opener(),  // rclone:drive:photos
			"gitstatus": gitstatus.Opener(), // gitstatus:~/src/proj (the changes, as git status)
		},
		// A delete of a local file goes to the trash (leave it out for
		// deletes for good).
		Trashes: []plugins.Trash{trash.New()},
		// The entries in a Git work tree show their status, and the
		// status letters of gitstatus: are coloured (before git.New(), which
		// would mark them again).
		Markers: []plugins.Marker{gitstatus.Marker(), git.New()},
	}))
}
