// Package test runs test/run.lua in a headless Neovim with the binary of
// test/goda, and in Vim through test/vim_shim.lua:
//
//	go test ./test
//
// TestE2E is skipped when nvim is not installed, TestE2EVim when there is
// no Vim with +lua ($GODA_FILER_VIM, else vim on $PATH). The Vim must be
// one that the plugin takes (9.2 or later); it is tried with LuaJIT and
// with Lua 5.4.
package test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestE2E(t *testing.T) {
	nvim, err := exec.LookPath("nvim")
	if err != nil {
		t.Skip("nvim is not installed")
	}
	script, err := filepath.Abs("run.lua")
	if err != nil {
		t.Fatal(err)
	}
	// As the configuration of :help goda-filer-netrw does: netrw and
	// Neovim 0.13's own directory listing (nvim.dir) would take the buffer
	// of :edit dir before the filer (issue #16).
	runE2E(t, nvim, "--headless", "--clean",
		"--cmd", "let g:loaded_netrwPlugin = 1", "--cmd", "let g:loaded_nvim_dir_plugin = 1",
		"-l", script)
}

func TestE2EVim(t *testing.T) {
	vim := luaVim()
	if vim == "" {
		t.Skip("no vim with +lua")
	}
	shim, err := filepath.Abs("vim_shim.lua")
	if err != nil {
		t.Fatal(err)
	}
	runE2E(t, vim, "-N", "-u", "NONE", "-i", "NONE", "-n", "--not-a-term", "-c", "luafile "+shim)
}

// realDir is a new temporary directory by its real path: Neovim names the
// buffers of files by their real paths, and the temporary directory may be
// reached through a link (on macOS /var is /private/var). run.lua tries
// links itself.
func realDir(t *testing.T) string {
	t.Helper()
	d, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// Run test/run.lua with the editor and its arguments.
func runE2E(t *testing.T, editor string, args ...string) {
	t.Helper()
	goda := goOutput(t, "list", "-m", "-f", "{{.Dir}}", "github.com/Shougo/goda.vim")
	bin := filepath.Join(t.TempDir(), "goda-filer-test")
	goOutput(t, "build", "-o", bin, "./goda")
	root, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, editor, args...)
	cmd.Dir = t.TempDir()
	cmd.Env = append(os.Environ(),
		"GODA_FILER_GODA="+goda,
		"GODA_FILER_ROOT="+root,
		"GODA_FILER_BIN="+bin,
		"GODA_FILER_TMP="+realDir(t),
		"RCLONE_CONFIG="+filepath.Join(t.TempDir(), "rclone.conf"),
		"XDG_DATA_HOME="+t.TempDir(),
	)
	out, err := cmd.CombinedOutput()
	t.Logf("%s", out)
	if ctx.Err() != nil {
		t.Fatal("timed out")
	}
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(out), "ALL OK") {
		t.Fatal("run.lua did not finish")
	}
}

func goOutput(t *testing.T, args ...string) string {
	t.Helper()
	out, err := exec.Command("go", args...).CombinedOutput()
	if err != nil {
		t.Fatalf("go %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return strings.TrimSpace(string(out))
}
