//go:build unix

package mount

import (
	"bufio"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/gw31415/goda-filer.vim/backend"
)

// The test binary is the mount binary too.
func TestMain(m *testing.M) {
	Run(testBackends(), testTrash{})
	os.Exit(m.Run())
}

// canMount: the mount can be made (FUSE on Linux, NFS on macOS), else the
// test is skipped.
func canMount(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "darwin" {
		return // NFS, with the client of the OS
	}
	if runtime.GOOS != "linux" {
		t.Skip("the test mounts with FUSE (Linux) or NFS (macOS)")
	}
	if _, err := exec.LookPath("fusermount3"); err != nil {
		if _, err := exec.LookPath("fusermount"); err != nil {
			t.Skip("no fusermount")
		}
	}
	if f, err := os.OpenFile("/dev/fuse", os.O_RDWR, 0); err != nil {
		t.Skip("no /dev/fuse")
	} else {
		f.Close()
	}
}

// start mounts spec with hold, as the Lua side does, and waits for it.
func start(t *testing.T, state, spec, hold string) {
	t.Helper()
	cmd := exec.Command(os.Args[0], Command, state, spec, hold)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	var stderr strings.Builder
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	go cmd.Wait()
	line, _ := bufio.NewReader(out).ReadString('\n')
	if line != "ready\n" {
		t.Fatalf("not ready: %q %s", line, stderr.String())
	}
	t.Cleanup(func() { stop(t, state) })
}

// stop unmounts (SIGTERM) and waits for the state to go.
func stop(t *testing.T, state string) {
	if pid, ok := readPid(state); ok {
		_ = syscall.Kill(pid, syscall.SIGTERM)
	}
	gone(t, state, 20*time.Second)
}

func gone(t *testing.T, state string, d time.Duration) {
	t.Helper()
	end := time.Now().Add(d)
	for time.Now().Before(end) {
		if _, err := os.Stat(state); os.IsNotExist(err) {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("%s is still there", state)
}

func names(t *testing.T, dir string) []string {
	t.Helper()
	es, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var ns []string
	for _, e := range es {
		ns = append(ns, e.Name())
	}
	return ns
}

func write(t *testing.T, p, s string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestMountDir(t *testing.T) {
	canMount(t)
	src := t.TempDir()
	write(t, filepath.Join(src, "a.txt"), "A")
	write(t, filepath.Join(src, "sub", "b.txt"), "B")
	state := filepath.Join(t.TempDir(), "s")
	start(t, state, "local:"+src, "unmount")
	mp := filepath.Join(state, mountDir)

	if b, err := os.ReadFile(filepath.Join(mp, "sub", "b.txt")); err != nil || string(b) != "B" {
		t.Fatalf("read: %q %v", b, err)
	}
	// Written through the mount, and renamed over (a save of an application).
	write(t, filepath.Join(mp, ".a.txt.tmp"), "A2")
	if err := os.Rename(filepath.Join(mp, ".a.txt.tmp"), filepath.Join(mp, "a.txt")); err != nil {
		t.Fatal(err)
	}
	stop(t, state)
	if b, _ := os.ReadFile(filepath.Join(src, "a.txt")); string(b) != "A2" {
		t.Fatalf("saved: %q", b)
	}
	if ns := names(t, src); !slices.Equal(ns, []string{"a.txt", "sub"}) {
		t.Fatalf("left: %v", ns)
	}
}

func TestMountFile(t *testing.T) {
	canMount(t)
	src := t.TempDir()
	write(t, filepath.Join(src, "a.txt"), "A")
	write(t, filepath.Join(src, "secret.txt"), "S")
	state := filepath.Join(t.TempDir(), "s")
	start(t, state, "local:"+filepath.Join(src, "a.txt"), "unmount")
	mp := filepath.Join(state, mountDir)

	if b, _ := os.ReadFile(filepath.Join(state, topFile)); string(b) != "a.txt" {
		t.Fatalf("top: %q", b)
	}
	if ns := names(t, mp); !slices.Equal(ns, []string{"a.txt"}) {
		t.Fatalf("seen: %v", ns)
	}
	if _, err := os.ReadFile(filepath.Join(mp, "secret.txt")); err == nil {
		t.Fatal("a hidden file is read")
	}
	// A file made beside it is seen.
	write(t, filepath.Join(mp, "new.txt"), "N")
	if ns := names(t, mp); !slices.Equal(ns, []string{"a.txt", "new.txt"}) {
		t.Fatalf("seen: %v", ns)
	}
	// A hidden file is not written over (the write may be taken by the
	// cache, but not saved).
	_ = os.WriteFile(filepath.Join(mp, "secret.txt"), []byte("X"), 0o644)
	stop(t, state)
	if b, _ := os.ReadFile(filepath.Join(src, "secret.txt")); string(b) != "S" {
		t.Fatalf("a hidden file is written over: %q", b)
	}
	if b, _ := os.ReadFile(filepath.Join(src, "new.txt")); string(b) != "N" {
		t.Fatalf("not saved: %q", b)
	}
}

func TestIdle(t *testing.T) {
	canMount(t)
	src := t.TempDir()
	write(t, filepath.Join(src, "a.txt"), "A")
	for i := range 4 {
		write(t, filepath.Join(src, "b"+strconv.Itoa(i)+".txt"), "B")
	}
	state := filepath.Join(t.TempDir(), "s")
	start(t, state, "local:"+src, "idle-2")
	mp := filepath.Join(state, mountDir)
	f, err := os.Open(filepath.Join(mp, "a.txt"))
	if err != nil {
		t.Fatal(err)
	}
	// Open (and read: the VFS opens a file it reads at the first read):
	// held. NFS (macOS) has no open: the mount is in use while files are
	// read from the server, and the client keeps what it read in its own
	// cache, so a fresh file is read each second.
	if _, err := f.ReadAt(make([]byte, 1), 0); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS == "linux" {
		time.Sleep(4 * time.Second)
	} else {
		for i := range 4 {
			if _, err := os.ReadFile(filepath.Join(mp, "b"+strconv.Itoa(i)+".txt")); err != nil {
				t.Fatal(err)
			}
			time.Sleep(time.Second)
		}
	}
	if _, err := os.Stat(state); err != nil {
		t.Fatal("unmounted while a file is open")
	}
	f.Close()
	gone(t, state, 10*time.Second)
}

func TestNvimHold(t *testing.T) {
	canMount(t)
	src := t.TempDir()
	state := filepath.Join(t.TempDir(), "s")
	nvim := exec.Command("sleep", "60")
	if err := nvim.Start(); err != nil {
		t.Fatal(err)
	}
	start(t, state, "local:"+src, "nvim-"+strconv.Itoa(nvim.Process.Pid))
	time.Sleep(2 * time.Second)
	if _, err := os.Stat(state); err != nil {
		t.Fatal("unmounted while the Neovim lives")
	}
	nvim.Process.Kill()
	nvim.Wait()
	gone(t, state, 10*time.Second)
}

// A second start of the same root joins the mount, with its own hold.
func TestJoin(t *testing.T) {
	canMount(t)
	src := t.TempDir()
	state := filepath.Join(t.TempDir(), "s")
	start(t, state, "local:"+src, "idle-1")
	start(t, state, "local:"+src, "unmount")
	time.Sleep(3 * time.Second)
	if _, err := os.Stat(state); err != nil {
		t.Fatal("unmounted with a hold left")
	}
	if ns := names(t, filepath.Join(state, holdsDir)); !slices.Equal(ns, []string{"unmount"}) {
		t.Fatalf("holds: %v", ns)
	}
}

func TestList(t *testing.T) {
	canMount(t)
	t.Setenv("TMPDIR", t.TempDir())
	src := t.TempDir()
	write(t, filepath.Join(src, "a.txt"), "A")
	state := filepath.Join(Base(), "abc")
	start(t, state, "local:"+src, "unmount")
	ctx := context.Background()
	r, err := ListOpener().OpenRoot(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	es, err := r.B.List(ctx, "")
	if err != nil || len(es) != 1 || es[0].Name != "abc" || es[0].Label != "local:"+src {
		t.Fatalf("list: %v %v", es, err)
	}
	if got, ok := r.B.(backend.Nester).Nest("abc"); !ok || got != "local:"+src {
		t.Fatalf("nest: %q", got)
	}
	if _, ok := r.B.(backend.Nester).Nest("gone"); ok {
		t.Fatal("nest of a mount that is not there")
	}
	// The spec of a line: the mount, which the filer opens as what it holds.
	if m, err := ListOpener().OpenRoot(ctx, "abc"); err != nil || m.Dir != "abc" {
		t.Fatalf("open abc: %+v, %v", m, err)
	}
	if _, err := ListOpener().OpenRoot(ctx, "gone"); err == nil {
		t.Fatal("opened a mount that is not there")
	}
	if ms, _ := r.B.(backend.SelfMarker).Marks(ctx, "", []string{"abc"}); ms["abc"].Text != "unmount" {
		t.Fatalf("marks: %v", ms)
	}
	ed := r.B.(backend.Editor)
	// A changed label is refused.
	_, ps := ed.Check(ctx, backend.Edit{Items: []backend.Item{{Path: "abc", At: "abc", Parent: -1, Dir: true, Label: "x", Old: "local:" + src}}}, false)
	if len(ps) != 1 {
		t.Fatalf("problems: %v", ps)
	}
	del := backend.Edit{Gone: []string{"abc"}}
	cs, ps := ed.Check(ctx, del, false)
	if len(ps) != 0 || len(cs) != 1 || cs[0].What != "unmount local:"+src {
		t.Fatalf("check: %v %v", cs, ps)
	}
	if err := ed.Apply(ctx, del); err != nil {
		t.Fatal(err)
	}
	gone(t, state, 10*time.Second)
}

func TestStatusRetry(t *testing.T) {
	state := filepath.Join(t.TempDir(), "state")
	last := time.Unix(123, 0)
	cached := writeStatus(state, "busy 1 123\n", false, last)
	if cached != "" {
		t.Fatalf("cached after failed write: %q", cached)
	}
	if err := os.Mkdir(state, 0o700); err != nil {
		t.Fatal(err)
	}
	cached = writeStatus(state, cached, false, last)
	data, err := os.ReadFile(filepath.Join(state, statusFile))
	if err != nil || string(data) != "busy 0 123\n" || cached != string(data) {
		t.Fatalf("retry: cache %q, file %q, error %v", cached, data, err)
	}
}
