//go:build unix

// Package mount mounts the root of a spec in the local file system, so
// that an application of the OS can open an entry that has no local path
// (a file of an rclone remote, of an archive, of a commit). The Lua side is
// lua/goda_filer/mount.lua; see :help goda-filer-mount.
//
// A mount is a process of its own, started from the binary of the
// configuration (Run), apart from Neovim: it outlives the Neovim that
// started it when it is asked to. It mounts with rclone's VFS (FUSE on
// Linux, the NFS client of the OS on macOS), on a directory of its state
// directory, and unmounts itself when every hold on it is released (the
// holds are files the Lua side makes in the state directory):
//
//	nvim-<pid>      until the Neovim of pid ends
//	idle-<seconds>  until nothing is open in the mount for that long
//	                (since it was last in use, or the hold was made)
//	unmount         until it is unmounted (SIGTERM)
package mount

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/gw31415/goda-filer.vim/internal/userdir"
	"github.com/rclone/rclone/cmd/mountlib"
	"github.com/rclone/rclone/fs"
	"github.com/rclone/rclone/fs/config"
	"github.com/rclone/rclone/vfs/vfscommon"
	"golang.org/x/sys/unix"

	"github.com/gw31415/goda-filer.vim/backend"
	"github.com/gw31415/goda-filer.vim/plugins"

	_ "github.com/rclone/rclone/backend/local" // the VFS cache is kept with it
	_ "github.com/rclone/rclone/cmd/mount"     // FUSE (Linux)
	_ "github.com/rclone/rclone/cmd/nfsmount"  // NFS (macOS)
)

// Command is the first argument of the binary when it is started for a
// mount: <binary> goda-filer-mount <state dir> <root spec> <hold>.
const Command = "goda-filer-mount"

// Run serves a mount when the binary is started for one, and exits; it
// returns when the binary is started for something else (by goda.vim).
// Call it first in main, with the backends of godafiler.Options:
//
//	mount.Run(opts.Backends, opts.Trashes...)
//	host.Main(godafiler.Plugin(opts))
//
// trashes are those of godafiler.Options: a file or directory deleted in a
// mount goes to the first that takes it, as a delete in the filer does.
func Run(backends map[string]backend.Opener, trashes ...plugins.Trash) {
	if len(os.Args) < 2 || os.Args[1] != Command {
		return
	}
	if len(os.Args) != 5 {
		fmt.Fprintf(os.Stderr, "usage: %s %s <state dir> <root spec> <hold>\n", os.Args[0], Command)
		os.Exit(2)
	}
	if err := run(backends, trashes, os.Args[2], os.Args[3], os.Args[4]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Exit(0)
}

// The files of a state directory.
const (
	pidFile     = "pid"     // the pid of the mount process
	lockFile    = "lock"    // locked (flock) for the life of the mount process
	rootFile    = "root"    // the root spec
	topFile     = "top"     // the name of the root in the mount ("" for a directory)
	readyFile   = "ready"   // made when mounted
	closingFile = "closing" // made when it unmounts
	statusFile  = "status"  // "busy <0|1> <last used, unix seconds>"
	logFile     = "log"
	failedFile  = "failed" // the writes that could not be saved, one a line
	holdsDir    = "holds"
	mountDir    = "m"
	cacheDir    = "cache"
)

func run(backends map[string]backend.Opener, trashes []plugins.Trash, state, spec, hold string) error {
	if err := validHold(hold); err != nil {
		return err
	}
	// The Lua side stops reading the output once ready.
	signal.Ignore(syscall.SIGPIPE)
	ctx := context.Background()
	if _, err := userdir.Make(); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(state), 0o700); err != nil {
		return err
	}
	var lock *os.File
	for {
		err := os.Mkdir(state, 0o700)
		if err == nil {
			// Held for the life of this process: a lock that can be taken
			// is a mount whose process is gone (its pid may be another's).
			if lock, err = takeLock(state); err != nil {
				return err
			}
			defer lock.Close()
			break
		}
		if !errors.Is(err, os.ErrExist) {
			return err
		}
		// Another process has it: it serves the mount, if it is alive.
		pid, ok := waitPid(state, 5*time.Second)
		if ok && serving(state) {
			if _, err := os.Stat(filepath.Join(state, closingFile)); err != nil {
				if err := touch(filepath.Join(state, holdsDir, hold)); err != nil {
					return err
				}
				if !waitFile(filepath.Join(state, readyFile), pid, 60*time.Second) {
					return fmt.Errorf("%s: the mount is not ready (see %s)", spec, filepath.Join(state, logFile))
				}
				fmt.Println("ready")
				return nil
			}
			if !waitDead(pid, 30*time.Second) {
				return fmt.Errorf("%s: the mount does not end", state)
			}
		}
		if err := Clean(state); err != nil {
			return err
		}
	}
	ok := false
	defer func() {
		if !ok {
			_ = Clean(state)
		}
	}()
	for _, f := range [][2]string{{pidFile, strconv.Itoa(os.Getpid())}, {rootFile, spec}} {
		if err := os.WriteFile(filepath.Join(state, f[0]), []byte(f[1]), 0o600); err != nil {
			return err
		}
	}
	if err := os.Mkdir(filepath.Join(state, holdsDir), 0o700); err != nil {
		return err
	}
	if err := touch(filepath.Join(state, holdsDir, hold)); err != nil {
		return err
	}

	r, err := openRoot(ctx, backends, spec)
	if err != nil {
		return err
	}
	e, err := r.B.Stat(ctx, r.Dir)
	if err != nil {
		return fmt.Errorf("%s: %w", spec, err)
	}
	base, only := r.Dir, ""
	if !isDir(e) {
		base, only = backend.Parent(r.Dir), backend.Base(r.Dir)
	}
	if err := os.WriteFile(filepath.Join(state, topFile), []byte(only), 0o600); err != nil {
		return err
	}
	failed := map[string]bool{}
	var failedMu sync.Mutex
	f := newFs(ctx, r.B, spec, base, only, trashes, func(remote string, err error) {
		// For the list of the mounts (and the log), once a file (the
		// cache tries it again).
		failedMu.Lock()
		defer failedMu.Unlock()
		if failed[remote] {
			return
		}
		failed[remote] = true
		if l, ferr := os.OpenFile(filepath.Join(state, failedFile), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600); ferr == nil {
			fmt.Fprintf(l, "%s %s: %v\n", time.Now().Format(time.RFC3339), remote, err)
			l.Close()
		}
	})

	if err := config.SetCacheDir(filepath.Join(state, cacheDir)); err != nil {
		return err
	}
	vopt := vfscommon.Opt
	// Through the cache: an application reads and writes where it likes,
	// and an open file is "in use" (VFS.Busy), read only or not.
	vopt.CacheMode = vfscommon.CacheModeFull
	// Freshness over silence: a mount is a window on a tree that the filer
	// and other tools also change, so directory listings and attributes
	// are re-read after a second, changes are not polled for, and a closed
	// file is written back soon instead of after the default delay. Not at
	// once: many applications save by writing a temporary file and renaming
	// it over the file, and a rename while the VFS uploads the temporary file
	// is lost (the upload keeps the old name). A rename restarts the delay.
	vopt.DirCacheTime = fs.Duration(time.Second)
	vopt.PollInterval = fs.Duration(0)
	vopt.WriteBack = fs.Duration(500 * time.Millisecond)
	vopt.ReadAhead = fs.SizeSuffix(1024 * 1024)
	vopt.ReadOnly = readOnly(r.B)
	mopt := mountlib.Opt
	mopt.VolumeName = "goda-filer"
	mopt.AttrTimeout = fs.Duration(time.Second)
	mp := filepath.Join(state, mountDir)
	if err := os.Mkdir(mp, 0o700); err != nil {
		return err
	}
	m := mountlib.NewMountPoint(mountFn(f), mp, f, &mopt, &vopt)
	if _, err := m.Mount(); err != nil {
		return fmt.Errorf("%s: %w", spec, err)
	}
	ok = true
	// Caught before anyone is told that it is ready: a signal that comes
	// right after would end the process and leave the mount behind.
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGTERM, syscall.SIGINT, syscall.SIGHUP)
	if err := touch(filepath.Join(state, readyFile)); err != nil {
		_ = m.Unmount()
		ok = false
		return err
	}
	// Ready: from here on the output goes to the log (the Lua side stops
	// reading, and Neovim may end).
	fmt.Println("ready")
	if l, err := os.OpenFile(filepath.Join(state, logFile), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600); err == nil {
		_ = unix.Dup2(int(l.Fd()), 1)
		_ = unix.Dup2(int(l.Fd()), 2)
	}
	serve(state, m, f, sig)
	return nil
}

// readOnly: b is not changed through files: it cannot be changed, or the
// filer saves its buffers only through its Editor (a labeled backend is
// read-only without one).
func readOnly(b backend.Backend) bool {
	_, w := backend.Writable(b)
	_, editor := backend.As[backend.Editor](b)
	return !w || b.Info().Labeled || editor
}

// serve keeps the mount until its holds are released, a signal comes on sig, or
// it is unmounted from outside; then unmounts it and removes the state.
func serve(state string, m *mountlib.MountPoint, f *bfs, sig <-chan os.Signal) {
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	last := time.Now()
	lastStatus := ""
loop:
	for {
		select {
		case <-sig:
			break loop
		case <-m.ErrChan:
			// Unmounted from outside.
			break loop
		case now := <-tick.C:
			busy := m.VFS.Busy() || f.readers.Load() > 0
			if busy {
				last = now
			}
			if u := time.Unix(0, f.used.Load()); u.After(last) {
				last = u
			}
			lastStatus = writeStatus(state, lastStatus, busy, last)
			if !held(state, busy, last, now) {
				break loop
			}
		}
	}
	_ = touch(filepath.Join(state, closingFile))
	// The files written are uploaded first (for a while).
	m.VFS.WaitForWriters(10 * time.Second)
	if err := m.Unmount(); err != nil {
		fmt.Fprintln(os.Stderr, err)
	}
	if err := Clean(state); err != nil {
		fmt.Fprintln(os.Stderr, err)
	}
}

// Cache only a successful write. A failed write may have truncated the file,
// so even a return to the previous status must write it again.
func writeStatus(state, previous string, busy bool, last time.Time) string {
	b := 0
	if busy {
		b = 1
	}
	status := fmt.Sprintf("busy %d %d\n", b, last.Unix())
	if status != previous {
		if err := os.WriteFile(filepath.Join(state, statusFile), []byte(status), 0o600); err != nil {
			return ""
		}
	}
	return status
}

// held releases the holds that are over, and says whether one is left.
func held(state string, busy bool, last, now time.Time) bool {
	dir := filepath.Join(state, holdsDir)
	es, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	left := false
	for _, e := range es {
		name := e.Name()
		over := false
		switch {
		case strings.HasPrefix(name, "nvim-"):
			pid, err := strconv.Atoi(strings.TrimPrefix(name, "nvim-"))
			over = err != nil || !alive(pid)
		case strings.HasPrefix(name, "idle-"):
			secs, err := strconv.Atoi(strings.TrimPrefix(name, "idle-"))
			info, ierr := e.Info()
			if err != nil || ierr != nil {
				over = true
				break
			}
			since := last
			if info.ModTime().After(since) {
				since = info.ModTime()
			}
			over = !busy && now.Sub(since) >= time.Duration(secs)*time.Second
		case name == "unmount":
		default:
			over = true
		}
		if over {
			_ = os.Remove(filepath.Join(dir, name))
		} else {
			left = true
		}
	}
	return left
}

func validHold(h string) error {
	switch {
	case h == "unmount":
		return nil
	case strings.HasPrefix(h, "nvim-"), strings.HasPrefix(h, "idle-"):
		if n, err := strconv.Atoi(h[5:]); err == nil && n > 0 {
			return nil
		}
	}
	return fmt.Errorf("%q: the hold is nvim-<pid>, idle-<seconds> or unmount", h)
}

// Clean unmounts what a mount process left in state (one that ended, or
// died) and removes it. The mount directory is only removed empty (rmdir):
// a mount that is still there is never removed through.
func Clean(state string) error {
	// Not os.Stat first: a mount whose process died answers it with
	// ENOTCONN, and it is the one to unmount.
	mp := filepath.Join(state, mountDir)
	if err := os.Remove(mp); err != nil && !errors.Is(err, os.ErrNotExist) {
		forceUnmount(mp)
		if err := os.Remove(mp); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("%s is still mounted (unmount it by hand): %w", mp, err)
		}
	}
	if err := os.RemoveAll(filepath.Join(state, cacheDir)); err != nil {
		return err
	}
	if err := os.RemoveAll(filepath.Join(state, holdsDir)); err != nil {
		return err
	}
	for _, f := range []string{lockFile, pidFile, rootFile, topFile, readyFile, closingFile, statusFile, logFile, failedFile} {
		_ = os.Remove(filepath.Join(state, f))
	}
	if err := os.Remove(state); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// forceUnmount unmounts mp, busy or not (a mount left behind).
func forceUnmount(mp string) {
	var cmds [][]string
	if runtime.GOOS == "darwin" {
		cmds = [][]string{{"diskutil", "unmount", "force", mp}, {"umount", "-f", mp}}
	} else {
		cmds = [][]string{{"fusermount3", "-uz", mp}, {"fusermount", "-uz", mp}, {"umount", "-l", mp}}
	}
	for _, c := range cmds {
		if exec.Command(c[0], c[1:]...).Run() == nil {
			return
		}
	}
}

// openRoot opens spec "domain:path" as the filer does.
func openRoot(ctx context.Context, backends map[string]backend.Opener, spec string) (backend.Root, error) {
	domain, p, ok := strings.Cut(spec, ":")
	o := backends[domain]
	if !ok || o == nil {
		return backend.Root{}, fmt.Errorf("%q: no backend %q", spec, domain)
	}
	r, err := o.OpenRoot(ctx, p)
	if err != nil {
		return backend.Root{}, fmt.Errorf("%s: %w", spec, err)
	}
	return r, nil
}

func readPid(state string) (int, bool) {
	b, err := os.ReadFile(filepath.Join(state, pidFile))
	if err != nil {
		return 0, false
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(b)))
	return pid, err == nil
}

// waitPid reads the pid of state, waiting a while for a process that has
// just made it to write it.
func waitPid(state string, d time.Duration) (int, bool) {
	end := time.Now().Add(d)
	for {
		if pid, ok := readPid(state); ok {
			return pid, true
		}
		if time.Now().After(end) {
			return 0, false
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// waitFile waits for p, while the process pid lives.
func waitFile(p string, pid int, d time.Duration) bool {
	end := time.Now().Add(d)
	for time.Now().Before(end) && alive(pid) {
		if _, err := os.Stat(p); err == nil {
			return true
		}
		time.Sleep(100 * time.Millisecond)
	}
	return false
}

// takeLock locks the lock file of state for this process.
func takeLock(state string) (*os.File, error) {
	f, err := os.OpenFile(filepath.Join(state, lockFile), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	// serving() of another process takes it for a moment to test it.
	for i := 0; ; i++ {
		err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			return f, nil
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) || i == 20 {
			f.Close()
			return nil, err
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// serving: the mount process of state lives (it holds the lock).
func serving(state string) bool {
	f, err := os.Open(filepath.Join(state, lockFile))
	if err != nil {
		return false
	}
	defer f.Close()
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return errors.Is(err, syscall.EWOULDBLOCK)
	}
	_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
	return false
}

func alive(pid int) bool {
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}

func waitDead(pid int, d time.Duration) bool {
	end := time.Now().Add(d)
	for time.Now().Before(end) {
		if !alive(pid) {
			return true
		}
		time.Sleep(100 * time.Millisecond)
	}
	return false
}

func touch(p string) error {
	now := time.Now()
	if err := os.Chtimes(p, now, now); err == nil {
		return nil
	}
	f, err := os.OpenFile(p, os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	return f.Close()
}
