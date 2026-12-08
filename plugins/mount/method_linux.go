//go:build linux

package mount

import "github.com/rclone/rclone/cmd/mountlib"

// mountFn: FUSE on Linux (the NFS client of Linux mounts as root only).
func mountFn(f *bfs) mountlib.MountFn { return mountFUSE(f) }
