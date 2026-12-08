//go:build !unix

package mount

import (
	"fmt"
	"os"
	"runtime"

	"github.com/gw31415/goda-filer.vim/backend"
)

// Command is the first argument of the binary when it is started for a
// mount.
const Command = "goda-filer-mount"

// Run: mounting is not supported here.
func Run(backends map[string]backend.Opener) bool {
	if len(os.Args) < 2 || os.Args[1] != Command {
		return false
	}
	fmt.Fprintf(os.Stderr, "mounting is not supported on %s\n", runtime.GOOS)
	os.Exit(1)
	return true
}
