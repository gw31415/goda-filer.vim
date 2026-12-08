//go:build !unix

package mount

import (
	"context"
	"fmt"
	"os"
	"runtime"

	"github.com/gw31415/goda-filer.vim/backend"
	"github.com/gw31415/goda-filer.vim/plugins"
)

// Command is the first argument of the binary when it is started for a
// mount.
const Command = "goda-filer-mount"

// Run: mounting is not supported here.
func Run(backends map[string]backend.Opener, trashes ...plugins.Trash) bool {
	if len(os.Args) < 2 || os.Args[1] != Command {
		return false
	}
	fmt.Fprintf(os.Stderr, "mounting is not supported on %s\n", runtime.GOOS)
	os.Exit(1)
	return true
}

// Base: there are no mounts here.
func Base() string { return "" }

// ListOpener: mounting is not supported here.
func ListOpener(local string) backend.Opener {
	return backend.OpenerFunc(func(context.Context, string) (backend.Root, error) {
		return backend.Root{}, fmt.Errorf("mounting is not supported on %s", runtime.GOOS)
	})
}
