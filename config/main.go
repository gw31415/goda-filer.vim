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
	// The history of a repository: the log, the tree of a commit and the
	// files it changed. Each leads to the others by these names.
	gl := gitlog.Domains{Log: "gitlog", Tree: "gittree"}
	opts := godafiler.Options{
		// Backends: the specs "domain:path". Every spec names its backend.
		Backends: map[string]backend.Opener{
			"local":     local.Opener(),            // local:/home/me, local:~/src
			"rclone":    rclonefs.Opener(),         // rclone:drive:photos
			"gitstatus": gitstatus.Opener(),        // gitstatus:~/src/proj (the changes, as git status)
			gl.Log:      gl.LogOpener(),            // gitlog:~/src/proj (the commits of HEAD)
			gl.Tree:     gl.TreeOpener(),           // gittree:~/src/proj:main (the tree of a commit)
			"gitdiff":   gl.ChangesOpener(),        // gitdiff:~/src/proj:main (the files it changed)
			"mounts":    mount.ListOpener("local"), // mounts: (the mounts of goda_filer_mount; local: their directories)
		},
		// A delete of a local file goes to the trash (leave it out for
		// deletes for good).
		Trashes: []plugins.Trash{trash.New()},
		// The entries in a Git work tree show their status (gitstatus: and
		// the log mark their own entries themselves).
		Markers: []plugins.Marker{git.New()},
	}
	// The binary serves the mounts of lua/goda_filer_mount.lua too (leave
	// it out if you do not mount).
	if mount.Run(opts.Backends, opts.Trashes...) {
		return
	}
	host.Main(godafiler.Plugin(opts))
}
