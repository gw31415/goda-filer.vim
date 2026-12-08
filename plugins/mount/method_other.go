//go:build unix && !linux

package mount

import "github.com/rclone/rclone/cmd/mountlib"

// mountFn: NFS (macOS: no FUSE is needed).
func mountFn(f *bfs) mountlib.MountFn { return mountNFS(f) }
