package local

import (
	"errors"
	"os"

	"golang.org/x/sys/unix"
)

// cloneTree clones src to dst with clonefile (APFS: a copy that shares the
// blocks until either side changes; a directory is cloned with its
// contents). ok is false when the file system cannot, so the caller copies.
func cloneTree(src, dst string) (ok bool, err error) {
	err = unix.Clonefile(src, dst, unix.CLONE_NOFOLLOW)
	switch {
	case err == nil:
		return true, nil
	case errors.Is(err, unix.ENOTSUP), errors.Is(err, unix.EXDEV), errors.Is(err, unix.EINVAL):
		return false, nil
	default:
		return true, &os.LinkError{Op: "clonefile", Old: src, New: dst, Err: err}
	}
}
