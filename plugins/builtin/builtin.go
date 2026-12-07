// Package builtin turns on the built-in backend plugins of goda-filer.vim
// when it is imported: local files (plugins/local) and rclone remotes
// (plugins/rclonefs). Import the ones you want one by one instead to leave
// one out.
package builtin

import (
	_ "github.com/gw31415/goda-filer.vim/plugins/local"
	_ "github.com/gw31415/goda-filer.vim/plugins/rclonefs"
	_ "github.com/gw31415/goda-filer.vim/plugins/trash"
)
