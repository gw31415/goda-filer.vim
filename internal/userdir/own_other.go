//go:build !unix

package userdir

import "os"

func own(os.FileInfo) bool { return true }
