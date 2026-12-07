package local

import (
	"io/fs"
	"os"
)

// renameChecked renames after checking that newpath does not exist (racy,
// for file systems that cannot rename without replacing).
func renameChecked(oldpath, newpath string) error {
	if _, err := os.Lstat(newpath); err == nil {
		return &os.LinkError{Op: "rename", Old: oldpath, New: newpath, Err: fs.ErrExist}
	}
	return os.Rename(oldpath, newpath)
}
