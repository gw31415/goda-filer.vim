//go:build unix

package mount

// The NFS server of a mount (macOS: the NFS client of the OS mounts it, with
// no FUSE): the VFS of rclone as a billy file system, as rclone's
// cmd/serve/nfs serves it (this is that code, MIT, Nick Craig-Wood), with
// the read-only entries of the backend (backend.Entry.ReadOnly) shown
// without write permission and refused then and there.

import (
	"bytes"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path"
	"runtime"
	"strings"
	"syscall"
	"time"

	billy "github.com/go-git/go-billy/v5"
	"github.com/rclone/rclone/cmd/mountlib"
	"github.com/rclone/rclone/fs"
	"github.com/rclone/rclone/vfs"
	"github.com/rclone/rclone/vfs/vfscommon"
	nfs "github.com/willscott/go-nfs"
	nfsfile "github.com/willscott/go-nfs/file"
	"github.com/willscott/go-nfs/helpers"
)

// mountNFS is the mountlib.MountFn of the NFS server of f, mounted with
// the mount command of the OS.
func mountNFS(f *bfs) mountlib.MountFn {
	return func(VFS *vfs.VFS, mountpoint string, opt *mountlib.Options) (<-chan error, func() error, string, error) {
		nfs.SetLogger(quietLogger{})
		l, err := net.Listen("tcp", "localhost:0")
		if err != nil {
			return nil, nil, "", err
		}
		handler := helpers.NewCachingHandler(helpers.NewNullAuthHandler(&nfsFS{vfs: VFS, f: f}), 1_000_000)
		errChan := make(chan error, 1)
		go func() { errChan <- nfs.Serve(l, handler) }()
		_, port, _ := net.SplitHostPort(l.Addr().String())
		args := []string{"-o", "port=" + port, "-o", "mountport=" + port, "-o", "tcp", "localhost:/", mountpoint}
		if out, err := exec.Command("mount", args...).CombinedOutput(); err != nil {
			l.Close()
			return nil, nil, "", fmt.Errorf("%s: failed to mount NFS volume: %v", bytes.TrimSpace(out), err)
		}
		unmount := func() error {
			var out []byte
			var err error
			if runtime.GOOS == "darwin" {
				out, err = exec.Command("diskutil", "umount", "force", mountpoint).CombinedOutput()
			} else {
				out, err = exec.Command("umount", "-f", mountpoint).CombinedOutput()
			}
			l.Close()
			if err != nil {
				return fmt.Errorf("%s: failed to unmount the NFS volume: %v", bytes.TrimSpace(out), err)
			}
			return nil
		}
		return errChan, unmount, mountpoint, nil
	}
}

// quietLogger keeps the errors of go-nfs, in the log of the mount.
type quietLogger struct{}

func (quietLogger) Debug(...any)                            {}
func (quietLogger) Debugf(string, ...any)                   {}
func (quietLogger) Info(...any)                             {}
func (quietLogger) Infof(string, ...any)                    {}
func (quietLogger) Print(...any)                            {}
func (quietLogger) Printf(string, ...any)                   {}
func (quietLogger) Trace(...any)                            {}
func (quietLogger) Tracef(string, ...any)                   {}
func (quietLogger) Warn(...any)                             {}
func (quietLogger) Warnf(string, ...any)                    {}
func (quietLogger) Error(args ...any)                       { fs.Errorf("nfs", "%s", fmt.Sprint(args...)) }
func (quietLogger) Errorf(format string, args ...any)       { fs.Errorf("nfs", format, args...) }
func (quietLogger) Panic(args ...any)                       { fs.Errorf("nfs", "%s", fmt.Sprint(args...)) }
func (quietLogger) Panicf(format string, args ...any)       { fs.Errorf("nfs", format, args...) }
func (quietLogger) Fatal(args ...any)                       { fs.Errorf("nfs", "%s", fmt.Sprint(args...)) }
func (quietLogger) Fatalf(format string, args ...any)       { fs.Errorf("nfs", format, args...) }
func (quietLogger) GetLevel() nfs.LogLevel                  { return nfs.ErrorLevel }
func (quietLogger) SetLevel(nfs.LogLevel)                   {}
func (quietLogger) ParseLevel(string) (nfs.LogLevel, error) { return nfs.ErrorLevel, nil }

// nfsFS is the VFS as a billy file system.
type nfsFS struct {
	vfs *vfs.VFS
	f   *bfs
}

func clean(p string) string {
	p = path.Clean("/" + p)
	return strings.TrimPrefix(p, "/")
}

func denied(op, p string) error {
	return &os.PathError{Op: op, Path: p, Err: syscall.EACCES}
}

// roInfo shows a read-only entry without write permission.
type roInfo struct{ os.FileInfo }

func (i roInfo) Mode() os.FileMode { return i.FileInfo.Mode() &^ 0o222 }

// info sets up fi for go-nfs (its owner and file ID) and its permission.
func (n *nfsFS) info(p string, fi os.FileInfo) os.FileInfo {
	if node, ok := fi.(vfs.Node); ok {
		v := node.VFS()
		node.SetSys(&nfsfile.FileInfo{Nlink: 1, UID: v.Opt.UID, GID: v.Opt.GID, Fileid: node.Inode()})
	}
	if n.f.readOnly(p) {
		return roInfo{fi}
	}
	return fi
}

func (n *nfsFS) ReadDir(p string) ([]os.FileInfo, error) {
	p = clean(p)
	dir, err := n.vfs.ReadDir(p)
	if err != nil {
		return nil, err
	}
	for i, fi := range dir {
		dir[i] = n.info(path.Join(p, fi.Name()), fi)
	}
	return dir, nil
}

// canWrite: the file p can be opened for writing (made, if it is not there).
func (n *nfsFS) canWrite(p string) bool {
	if _, err := n.vfs.Stat(p); err == nil {
		return !n.f.readOnly(p)
	}
	return !n.f.readOnly(parentOf(p))
}

func (n *nfsFS) Create(filename string) (billy.File, error) {
	p := clean(filename)
	if !n.canWrite(p) {
		return nil, denied("create", filename)
	}
	n.f.use()
	return n.vfs.Create(p)
}

func (n *nfsFS) Open(filename string) (billy.File, error) {
	n.f.use()
	return n.vfs.Open(clean(filename))
}

func (n *nfsFS) OpenFile(filename string, flag int, perm os.FileMode) (billy.File, error) {
	p := clean(filename)
	if flag&(os.O_WRONLY|os.O_RDWR|os.O_TRUNC|os.O_APPEND|os.O_CREATE) != 0 && !n.canWrite(p) {
		return nil, denied("open", filename)
	}
	n.f.use()
	return n.vfs.OpenFile(p, flag, perm)
}

func (n *nfsFS) Stat(filename string) (os.FileInfo, error) {
	p := clean(filename)
	fi, err := n.vfs.Stat(p)
	if err != nil {
		return nil, err
	}
	return n.info(p, fi), nil
}

func (n *nfsFS) Lstat(filename string) (os.FileInfo, error) { return n.Stat(filename) }

func (n *nfsFS) Rename(oldpath, newpath string) error {
	o, p := clean(oldpath), clean(newpath)
	if n.f.readOnly(parentOf(o)) || n.f.readOnly(parentOf(p)) {
		return denied("rename", oldpath)
	}
	return n.vfs.Rename(o, p)
}

func (n *nfsFS) Remove(filename string) error {
	p := clean(filename)
	if n.f.readOnly(parentOf(p)) {
		return denied("remove", filename)
	}
	return n.vfs.Remove(p)
}

func (n *nfsFS) Join(elem ...string) string { return path.Join(elem...) }

func (n *nfsFS) TempFile(dir, prefix string) (billy.File, error) { return nil, os.ErrInvalid }

// MkdirAll makes the directories that are not there, one by one (the
// permission of each is honoured).
func (n *nfsFS) MkdirAll(filename string, perm os.FileMode) error {
	parts := strings.Split(clean(filename), "/")
	for i := range parts {
		current := strings.Join(parts[:i+1], "/")
		if _, err := n.vfs.Stat(current); err == vfs.ENOENT {
			if n.f.readOnly(parentOf(current)) {
				return denied("mkdir", current)
			}
			if err := n.vfs.Mkdir(current, perm); err != nil {
				return err
			}
		}
	}
	return nil
}

func (n *nfsFS) Symlink(target, link string) error {
	p := clean(link)
	if n.f.readOnly(parentOf(p)) {
		return denied("symlink", link)
	}
	return n.vfs.Symlink(target, p)
}

func (n *nfsFS) Readlink(link string) (string, error) { return n.vfs.Readlink(clean(link)) }

func (n *nfsFS) Chmod(name string, mode os.FileMode) error {
	if err := n.vfs.Chmod(clean(name), mode); err != vfs.ENOSYS {
		return err
	}
	return nil
}

func (n *nfsFS) Lchown(name string, uid, gid int) error { return n.Chown(name, uid, gid) }

func (n *nfsFS) Chown(name string, uid, gid int) error {
	if err := n.vfs.Chown(clean(name), uid, gid); err != vfs.ENOSYS {
		return err
	}
	return nil
}

func (n *nfsFS) Chtimes(name string, atime, mtime time.Time) error {
	return n.vfs.Chtimes(clean(name), atime, mtime)
}

func (n *nfsFS) Chroot(string) (billy.Filesystem, error) { return nil, os.ErrInvalid }

func (n *nfsFS) Root() string { return n.vfs.Fs().Root() }

func (n *nfsFS) Capabilities() billy.Capability {
	if n.vfs.Opt.CacheMode == vfscommon.CacheModeOff {
		return billy.ReadCapability | billy.SeekCapability
	}
	return billy.WriteCapability | billy.ReadCapability |
		billy.ReadAndWriteCapability | billy.SeekCapability | billy.TruncateCapability
}

var (
	_ billy.Filesystem = (*nfsFS)(nil)
	_ billy.Change     = (*nfsFS)(nil)
	_ nfs.Logger       = quietLogger{}
)
