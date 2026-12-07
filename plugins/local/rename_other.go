//go:build !linux && !darwin

package local

// RenameNoReplace renames without replacing newpath.
func RenameNoReplace(oldpath, newpath string) error { return renameChecked(oldpath, newpath) }
