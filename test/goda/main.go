// The binary of the e2e tests: local files and the rclone memory remote.
package main

import (
	"github.com/Shougo/goda.vim/host"
	_ "github.com/rclone/rclone/backend/memory"

	"github.com/gw31415/goda-filer.vim/backend"
	"github.com/gw31415/goda-filer.vim/backend/local"
	"github.com/gw31415/goda-filer.vim/backend/rclonefs"
	"github.com/gw31415/goda-filer.vim/godafiler"
)

func main() {
	host.Main(godafiler.Plugin(godafiler.Options{
		Openers: []backend.Opener{local.Opener(), rclonefs.Opener()},
	}))
}
