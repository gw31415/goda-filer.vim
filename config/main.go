// The configuration module of goda-filer.vim: the Go plugins that the
// binary of the filer is built with. To change it, copy this directory to
// g:goda_filer#config_dir ("goda-filer" in stdpath('config')) as :help
// goda-filer-config says, and edit it; goda_filer#build() builds it.
//
// This one, which the plugin builds when you have none, has only the local
// files and the trash. The other built-in plugins (rclonefs, git,
// gitstatus, gitlog, mount) are added in a copy of it, each as the SETUP
// section of its help says (:help goda-filer-backends).
package main

import (
	"github.com/Shougo/goda.vim/host"

	"github.com/gw31415/goda-filer.vim/backend"
	"github.com/gw31415/goda-filer.vim/godafiler"
	"github.com/gw31415/goda-filer.vim/plugins"
	"github.com/gw31415/goda-filer.vim/plugins/local"
	"github.com/gw31415/goda-filer.vim/plugins/trash"
)

func main() {
	opts := godafiler.Options{
		// Backends: the specs "domain:path". Every spec names its backend.
		Backends: map[string]backend.Opener{
			"local": local.Opener(), // local:/home/me, local:~/src
		},
		// A delete of a local file goes to the trash (leave it out for
		// deletes for good).
		Trashes: []plugins.Trash{trash.New()},
	}
	host.Main(godafiler.Plugin(opts))
}
