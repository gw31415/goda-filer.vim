// Package builtin turns on the built-in plugins of goda-filer.vim when it
// is imported: local files (plugins/local), rclone remotes
// (plugins/rclonefs), the trash (plugins/trash) and the Git status
// (plugins/git). Import the ones you want one by one instead to leave one
// out.
package builtin

import (
	_ "github.com/gw31415/goda-filer.vim/plugins/git"
	_ "github.com/gw31415/goda-filer.vim/plugins/local"
	_ "github.com/gw31415/goda-filer.vim/plugins/rclonefs"
	_ "github.com/gw31415/goda-filer.vim/plugins/trash"
)
