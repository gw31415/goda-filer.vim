//go:build unix

package userdir

import (
	"os"
	"syscall"
)

func own(fi os.FileInfo) bool {
	st, ok := fi.Sys().(*syscall.Stat_t)
	return ok && int(st.Uid) == os.Getuid()
}
