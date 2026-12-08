//go:build linux

package mount

// The FUSE file system of a mount (Linux): the VFS of rclone, as rclone's
// cmd/mount serves it (bazil.org/fuse; this is that code, MIT, Nick
// Craig-Wood), with the read-only entries of the backend
// (backend.Entry.ReadOnly) shown without write permission and refused then
// and there: a file is not opened for writing, nor truncated; nothing is
// made, removed or renamed in a directory.

import (
	"context"
	"fmt"
	"io"
	"os"
	"path"
	"syscall"
	"time"

	"bazil.org/fuse"
	fusefs "bazil.org/fuse/fs"
	"github.com/rclone/rclone/cmd/mountlib"
	"github.com/rclone/rclone/fs"
	"github.com/rclone/rclone/fs/fserrors"
	"github.com/rclone/rclone/vfs"
)

const writeBits = 0o222

var errAccess = fuse.Errno(syscall.EACCES)

type fuseFS struct {
	*vfs.VFS
	f      *bfs
	opt    *mountlib.Options
	server *fusefs.Server
}

// mountFUSE is the mountlib.MountFn of the FUSE file system of f.
func mountFUSE(f *bfs) mountlib.MountFn {
	return func(VFS *vfs.VFS, mountpoint string, opt *mountlib.Options) (<-chan error, func() error, string, error) {
		options := []fuse.MountOption{
			fuse.MaxReadahead(uint32(opt.MaxReadAhead)),
			fuse.Subtype("goda-filer"),
			fuse.FSName(f.spec),
		}
		if VFS.Opt.ReadOnly {
			options = append(options, fuse.ReadOnly())
		}
		c, err := fuse.Mount(mountpoint, options...)
		if err != nil {
			return nil, nil, "", err
		}
		filesys := &fuseFS{VFS: VFS, f: f, opt: opt}
		filesys.server = fusefs.New(c, nil)
		errChan := make(chan error, 1)
		go func() {
			err := filesys.server.Serve(filesys)
			closeErr := c.Close()
			if err == nil {
				err = closeErr
			}
			errChan <- err
		}()
		return errChan, func() error { return fuse.Unmount(mountpoint) }, mountpoint, nil
	}
}

func (f *fuseFS) Root() (fusefs.Node, error) {
	root, err := f.VFS.Root()
	if err != nil {
		return nil, translateError(err)
	}
	return &fuseDir{root, f}, nil
}

func (f *fuseFS) Statfs(ctx context.Context, req *fuse.StatfsRequest, resp *fuse.StatfsResponse) error {
	const blockSize = 4096
	total, _, free := f.VFS.Statfs()
	resp.Blocks = uint64(total) / blockSize
	resp.Bfree = uint64(free) / blockSize
	resp.Bavail = resp.Bfree
	resp.Files = 1e9
	resp.Ffree = 1e9
	resp.Bsize = blockSize
	resp.Namelen = 255
	resp.Frsize = blockSize
	mountlib.ClipBlocks(&resp.Blocks)
	mountlib.ClipBlocks(&resp.Bfree)
	mountlib.ClipBlocks(&resp.Bavail)
	return nil
}

func translateError(err error) error {
	if err == nil {
		return nil
	}
	_, uErr := fserrors.Cause(err)
	switch uErr {
	case vfs.OK:
		return nil
	case vfs.ENOENT, fs.ErrorDirNotFound, fs.ErrorObjectNotFound:
		return fuse.Errno(syscall.ENOENT)
	case vfs.EEXIST, fs.ErrorDirExists:
		return fuse.Errno(syscall.EEXIST)
	case vfs.EPERM, fs.ErrorPermissionDenied:
		return fuse.Errno(syscall.EPERM)
	case vfs.ECLOSED:
		return fuse.Errno(syscall.EBADF)
	case vfs.ENOTEMPTY:
		return fuse.Errno(syscall.ENOTEMPTY)
	case vfs.ESPIPE:
		return fuse.Errno(syscall.ESPIPE)
	case vfs.EBADF:
		return fuse.Errno(syscall.EBADF)
	case vfs.EROFS:
		return fuse.Errno(syscall.EROFS)
	case vfs.ENOSYS, fs.ErrorNotImplemented:
		return syscall.ENOSYS
	case vfs.EINVAL:
		return fuse.Errno(syscall.EINVAL)
	case vfs.ELOOP:
		return fuse.Errno(syscall.ELOOP)
	}
	fs.Errorf(nil, "IO error: %v", err)
	return err
}

type fuseDir struct {
	*vfs.Dir
	fsys *fuseFS
}

// changeable: entries can be made, removed and renamed in d.
func (d *fuseDir) changeable() bool { return !d.fsys.f.readOnly(d.Path()) }

func (d *fuseDir) Attr(ctx context.Context, a *fuse.Attr) error {
	a.Valid = time.Duration(d.fsys.opt.AttrTimeout)
	a.Gid = d.VFS().Opt.GID
	a.Uid = d.VFS().Opt.UID
	a.Mode = d.Mode()
	if !d.changeable() {
		a.Mode &^= writeBits
	}
	modTime := d.ModTime()
	a.Atime, a.Mtime, a.Ctime = modTime, modTime, modTime
	return nil
}

func (d *fuseDir) Setattr(ctx context.Context, req *fuse.SetattrRequest, resp *fuse.SetattrResponse) (err error) {
	if d.VFS().Opt.NoModTime {
		return nil
	}
	if req.Valid.MtimeNow() {
		err = d.SetModTime(time.Now())
	} else if req.Valid.Mtime() {
		err = d.SetModTime(req.Mtime)
	}
	return translateError(err)
}

func (d *fuseDir) node(mnode vfs.Node) fusefs.Node {
	if node, ok := mnode.Aux(d.fsys).(fusefs.Node); ok {
		return node
	}
	var node fusefs.Node
	switch x := mnode.(type) {
	case *vfs.File:
		node = &fuseFile{x, d.fsys}
	case *vfs.Dir:
		node = &fuseDir{x, d.fsys}
	default:
		panic("bad type")
	}
	mnode.SetAux(d.fsys, node)
	return node
}

func (d *fuseDir) Lookup(ctx context.Context, req *fuse.LookupRequest, resp *fuse.LookupResponse) (fusefs.Node, error) {
	mnode, err := d.Dir.Stat(req.Name)
	if err != nil {
		return nil, translateError(err)
	}
	resp.EntryValid = time.Duration(d.fsys.opt.AttrTimeout)
	return d.node(mnode), nil
}

func (d *fuseDir) ReadDirAll(ctx context.Context) ([]fuse.Dirent, error) {
	items, err := d.Dir.ReadDirAll()
	if err != nil {
		return nil, translateError(err)
	}
	dirents := []fuse.Dirent{{Type: fuse.DT_Dir, Name: "."}, {Type: fuse.DT_Dir, Name: ".."}}
	for _, node := range items {
		name := node.Name()
		if len(name) > mountlib.MaxLeafSize {
			fs.Errorf(d, "Name too long (%d bytes) for FUSE, skipping: %s", len(name), name)
			continue
		}
		dirent := fuse.Dirent{Type: fuse.DT_File, Name: name}
		if node.IsDir() {
			dirent.Type = fuse.DT_Dir
		}
		if f, ok := node.(*vfs.File); ok && f.IsSymlink() {
			dirent.Type = fuse.DT_Link
		}
		dirents = append(dirents, dirent)
	}
	return dirents, nil
}

func (d *fuseDir) Create(ctx context.Context, req *fuse.CreateRequest, resp *fuse.CreateResponse) (fusefs.Node, fusefs.Handle, error) {
	if !d.changeable() {
		return nil, nil, errAccess
	}
	osFlags := int(req.Flags) | os.O_CREATE
	file, err := d.Dir.Create(req.Name, osFlags)
	if err != nil {
		return nil, nil, translateError(err)
	}
	fh, err := file.Open(osFlags)
	if err != nil {
		return nil, nil, translateError(err)
	}
	node := &fuseFile{file, d.fsys}
	file.SetAux(d.fsys, node)
	return node, &fuseHandle{fh}, nil
}

func (d *fuseDir) Mkdir(ctx context.Context, req *fuse.MkdirRequest) (fusefs.Node, error) {
	if !d.changeable() {
		return nil, errAccess
	}
	dir, err := d.Dir.Mkdir(req.Name)
	if err != nil {
		return nil, translateError(err)
	}
	node := &fuseDir{dir, d.fsys}
	dir.SetAux(d.fsys, node)
	return node, nil
}

func (d *fuseDir) Remove(ctx context.Context, req *fuse.RemoveRequest) error {
	if !d.changeable() {
		return errAccess
	}
	return translateError(d.Dir.RemoveName(req.Name))
}

func (d *fuseDir) Rename(ctx context.Context, req *fuse.RenameRequest, newDir fusefs.Node) error {
	destDir, ok := newDir.(*fuseDir)
	if !ok {
		return fmt.Errorf("unknown Dir type %T", newDir)
	}
	if !d.changeable() || !destDir.changeable() {
		return errAccess
	}
	if err := d.Dir.Rename(req.OldName, req.NewName, destDir.Dir); err != nil {
		return translateError(err)
	}
	go func() { _ = d.fsys.server.InvalidateEntry(newDir, req.NewName) }()
	return nil
}

func (d *fuseDir) Fsync(ctx context.Context, req *fuse.FsyncRequest) error {
	return translateError(d.Dir.Sync())
}

func (d *fuseDir) Link(ctx context.Context, req *fuse.LinkRequest, old fusefs.Node) (fusefs.Node, error) {
	return nil, syscall.ENOSYS
}

func (d *fuseDir) Symlink(ctx context.Context, req *fuse.SymlinkRequest) (fusefs.Node, error) {
	if !d.changeable() {
		return nil, errAccess
	}
	n, err := d.VFS().CreateSymlink(req.Target, path.Join(d.Path(), req.NewName))
	if err != nil {
		return nil, err
	}
	return &fuseFile{n.(*vfs.File), d.fsys}, nil
}

func (d *fuseDir) Mknod(ctx context.Context, req *fuse.MknodRequest) (fusefs.Node, error) {
	if req.Rdev != 0 {
		return nil, fuse.Errno(syscall.EIO)
	}
	cReq := fuse.CreateRequest{Name: req.Name, Flags: fuse.OpenFlags(os.O_CREATE | os.O_WRONLY), Mode: req.Mode, Umask: req.Umask}
	var cResp fuse.CreateResponse
	node, handle, err := d.Create(ctx, &cReq, &cResp)
	if err != nil {
		return nil, err
	}
	if err := handle.(io.Closer).Close(); err != nil {
		return nil, err
	}
	return node, nil
}

type fuseFile struct {
	*vfs.File
	fsys *fuseFS
}

// writable: the content of f can be written.
func (f *fuseFile) writable() bool { return !f.fsys.f.readOnly(f.Path()) }

func (f *fuseFile) Attr(ctx context.Context, a *fuse.Attr) error {
	a.Valid = time.Duration(f.fsys.opt.AttrTimeout)
	modTime := f.File.ModTime()
	size := uint64(f.File.Size())
	a.Gid = f.VFS().Opt.GID
	a.Uid = f.VFS().Opt.UID
	a.Mode = f.File.Mode() &^ os.ModeAppend
	if !f.writable() {
		a.Mode &^= writeBits
	}
	a.Size = size
	a.Atime, a.Mtime, a.Ctime = modTime, modTime, modTime
	a.Blocks = (size + 511) / 512
	return nil
}

func (f *fuseFile) Setattr(ctx context.Context, req *fuse.SetattrRequest, resp *fuse.SetattrResponse) (err error) {
	if req.Valid.Size() && !f.writable() {
		return errAccess
	}
	if !f.VFS().Opt.NoModTime {
		if req.Valid.Mtime() {
			err = f.File.SetModTime(req.Mtime)
		} else if req.Valid.MtimeNow() {
			err = f.File.SetModTime(time.Now())
		}
	}
	if req.Valid.Size() {
		err = f.File.Truncate(int64(req.Size))
	}
	return translateError(err)
}

func (f *fuseFile) Open(ctx context.Context, req *fuse.OpenRequest, resp *fuse.OpenResponse) (fusefs.Handle, error) {
	if (req.Flags.IsWriteOnly() || req.Flags.IsReadWrite() || req.Flags&fuse.OpenTruncate != 0) && !f.writable() {
		return nil, errAccess
	}
	f.fsys.f.use()
	handle, err := f.File.Open(int(req.Flags))
	if err != nil {
		return nil, translateError(err)
	}
	if entry := handle.Node().DirEntry(); entry != nil && entry.Size() < 0 {
		resp.Flags |= fuse.OpenDirectIO
	}
	if f.fsys.opt.DirectIO {
		resp.Flags |= fuse.OpenDirectIO
	}
	return &fuseHandle{handle}, nil
}

func (f *fuseFile) Fsync(ctx context.Context, req *fuse.FsyncRequest) error { return nil }

func (f *fuseFile) Getxattr(ctx context.Context, req *fuse.GetxattrRequest, resp *fuse.GetxattrResponse) error {
	return syscall.ENOSYS
}

func (f *fuseFile) Listxattr(ctx context.Context, req *fuse.ListxattrRequest, resp *fuse.ListxattrResponse) error {
	return syscall.ENOSYS
}

func (f *fuseFile) Setxattr(ctx context.Context, req *fuse.SetxattrRequest) error {
	return syscall.ENOSYS
}

func (f *fuseFile) Removexattr(ctx context.Context, req *fuse.RemovexattrRequest) error {
	return syscall.ENOSYS
}

func (f *fuseFile) Readlink(ctx context.Context, req *fuse.ReadlinkRequest) (string, error) {
	return f.VFS().Readlink(f.Path())
}

type fuseHandle struct{ vfs.Handle }

func (fh *fuseHandle) Read(ctx context.Context, req *fuse.ReadRequest, resp *fuse.ReadResponse) error {
	data := resp.Data[:req.Size]
	n, err := fh.Handle.ReadAt(data, req.Offset)
	resp.Data = data[:n]
	if err == io.EOF {
		err = nil
	}
	return translateError(err)
}

func (fh *fuseHandle) Write(ctx context.Context, req *fuse.WriteRequest, resp *fuse.WriteResponse) error {
	n, err := fh.Handle.WriteAt(req.Data, req.Offset)
	if err != nil {
		return translateError(err)
	}
	resp.Size = n
	return nil
}

func (fh *fuseHandle) Flush(ctx context.Context, req *fuse.FlushRequest) error {
	return translateError(fh.Handle.Flush())
}

func (fh *fuseHandle) Release(ctx context.Context, req *fuse.ReleaseRequest) error {
	return translateError(fh.Handle.Release())
}

var (
	_ fusefs.FS                  = (*fuseFS)(nil)
	_ fusefs.FSStatfser          = (*fuseFS)(nil)
	_ fusefs.Node                = (*fuseDir)(nil)
	_ fusefs.NodeSetattrer       = (*fuseDir)(nil)
	_ fusefs.NodeRequestLookuper = (*fuseDir)(nil)
	_ fusefs.HandleReadDirAller  = (*fuseDir)(nil)
	_ fusefs.NodeCreater         = (*fuseDir)(nil)
	_ fusefs.NodeMkdirer         = (*fuseDir)(nil)
	_ fusefs.NodeRemover         = (*fuseDir)(nil)
	_ fusefs.NodeRenamer         = (*fuseDir)(nil)
	_ fusefs.NodeFsyncer         = (*fuseDir)(nil)
	_ fusefs.NodeLinker          = (*fuseDir)(nil)
	_ fusefs.NodeSymlinker       = (*fuseDir)(nil)
	_ fusefs.NodeMknoder         = (*fuseDir)(nil)
	_ fusefs.Node                = (*fuseFile)(nil)
	_ fusefs.NodeSetattrer       = (*fuseFile)(nil)
	_ fusefs.NodeOpener          = (*fuseFile)(nil)
	_ fusefs.NodeFsyncer         = (*fuseFile)(nil)
	_ fusefs.NodeGetxattrer      = (*fuseFile)(nil)
	_ fusefs.NodeListxattrer     = (*fuseFile)(nil)
	_ fusefs.NodeSetxattrer      = (*fuseFile)(nil)
	_ fusefs.NodeRemovexattrer   = (*fuseFile)(nil)
	_ fusefs.NodeReadlinker      = (*fuseFile)(nil)
	_ fusefs.HandleReader        = (*fuseHandle)(nil)
	_ fusefs.HandleWriter        = (*fuseHandle)(nil)
	_ fusefs.HandleFlusher       = (*fuseHandle)(nil)
	_ fusefs.HandleReleaser      = (*fuseHandle)(nil)
)
