//go:build !linux && !darwin

package local

func rename(oldpath, newpath string) error { return renameChecked(oldpath, newpath) }
