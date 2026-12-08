// Package userdir makes the directory of the sockets and the mount states
// of one user, in a place others can write to (os.TempDir()), and refuses
// one that someone else made there first.
package userdir

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
)

// Path is the directory of the user: goda-filer-<uid> in os.TempDir().
func Path() string {
	return filepath.Join(os.TempDir(), "goda-filer-"+strconv.Itoa(os.Getuid()))
}

// Make makes Path (only for the user) if it is not there, and checks that
// it is a directory of the user that no one else can use. It returns Path.
func Make() (string, error) {
	dir := Path()
	if err := os.Mkdir(dir, 0o700); err != nil && !os.IsExist(err) {
		return "", err
	}
	fi, err := os.Lstat(dir)
	if err != nil {
		return "", err
	}
	if !fi.IsDir() {
		return "", fmt.Errorf("%s is not a directory", dir)
	}
	if fi.Mode().Perm()&0o077 != 0 || !own(fi) {
		return "", fmt.Errorf("%s is not only yours (it must be yours, with mode 0700)", dir)
	}
	return dir, nil
}
