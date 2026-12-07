// The binary of the e2e tests: local files and the rclone memory remote,
// and no trash (deletes are for good).
package main

import (
	"github.com/Shougo/goda.vim/host"
	_ "github.com/rclone/rclone/backend/memory"

	"github.com/gw31415/goda-filer.vim/godafiler"
	"github.com/gw31415/goda-filer.vim/plugins"
	"github.com/gw31415/goda-filer.vim/plugins/local"
	"github.com/gw31415/goda-filer.vim/plugins/rclonefs"
)

func main() {
	plugins.RegisterBackend("local", local.Opener())
	plugins.RegisterBackend("rclone", rclonefs.Opener())
	host.Main(godafiler.Plugin(godafiler.Options{}))
}
