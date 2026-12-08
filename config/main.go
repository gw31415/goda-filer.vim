// The configuration module of goda-filer.vim: the Go plugins that the
// binary of the filer is built with. To change it, copy the example of
// :help goda-filer-config to g:goda_filer#config_dir ("goda-filer" in
// stdpath('config')) and edit it; goda_filer#build() builds it (the first
// start builds it too).
//
// This one, which the plugin builds when you have none, has every plugin
// of goda-filer.vim, so that it works with no Go of your own: local files
// (with the trash and the Git status), the rclone remotes of the backends
// imported below, the Git changes and history, and the mounts.
package main

import (
	"maps"

	"github.com/Shougo/goda.vim/host"

	"github.com/gw31415/goda-filer.vim/backend"
	"github.com/gw31415/goda-filer.vim/godafiler"
	"github.com/gw31415/goda-filer.vim/plugins"
	"github.com/gw31415/goda-filer.vim/plugins/git"
	"github.com/gw31415/goda-filer.vim/plugins/gitlog"
	"github.com/gw31415/goda-filer.vim/plugins/gitstatus"
	"github.com/gw31415/goda-filer.vim/plugins/local"
	"github.com/gw31415/goda-filer.vim/plugins/mount"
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
	opts := godafiler.Options{
		// Backends: the specs "domain:path". Every spec names its backend.
		Backends: map[string]backend.Opener{
			"local":     local.Opener(),     // local:/home/me, local:~/src
			"rclone":    rclonefs.Opener(),  // rclone:drive:photos
			"gitstatus": gitstatus.Opener(), // gitstatus:~/src/proj (the changes, as git status)
			"mounts":    mount.ListOpener(), // mounts: (the mounts of lua/goda_filer/mount.lua)
		},
		// A delete of a local file goes to the trash (leave it out for
		// deletes for good).
		Trashes: []plugins.Trash{trash.New()},
		// The entries in a Git work tree show their status (gitstatus: and
		// the log mark their own entries themselves).
		Markers: []plugins.Marker{git.New()},
	}
	// The history of a repository: gitlog:~/src/proj (the commits of
	// HEAD), gittree:~/src/proj:main (the tree of a commit) and
	// gitdiff:~/src/proj:main (the files it changed).
	maps.Copy(opts.Backends, gitlog.Domains{Log: "gitlog", Tree: "gittree", Changes: "gitdiff"}.Openers())
	// The binary serves the mounts of lua/goda_filer/mount.lua too (leave
	// it out if you do not mount).
	mount.Run(opts.Backends, opts.Trashes...)
	host.Main(godafiler.Plugin(opts))
}
