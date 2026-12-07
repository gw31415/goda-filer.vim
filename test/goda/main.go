// The binary of the e2e tests: local files and the rclone memory remote,
// and no trash (deletes are for good).
package main

import (
	"github.com/Shougo/goda.vim/host"
	_ "github.com/rclone/rclone/backend/memory"

	"github.com/gw31415/goda-filer.vim/godafiler"
	_ "github.com/gw31415/goda-filer.vim/plugins/local"
	_ "github.com/gw31415/goda-filer.vim/plugins/rclonefs"
)

func main() {
	host.Main(godafiler.Plugin(godafiler.Options{}))
}
