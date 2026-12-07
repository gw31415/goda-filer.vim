//go:build !darwin

package local

// cloneTree: no whole-tree clone here, so the caller copies.
func cloneTree(src, dst string) (ok bool, err error) { return false, nil }
