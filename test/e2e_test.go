// Package test runs test/run.lua in a headless Neovim with the binary of
// test/goda:
//
//	go test ./test
//
// It is skipped when nvim is not installed.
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
	goda := goOutput(t, "list", "-m", "-f", "{{.Dir}}", "github.com/Shougo/goda.vim")
	bin := filepath.Join(t.TempDir(), "goda-filer-test")
	goOutput(t, "build", "-o", bin, "./goda")
	root, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}
	script, err := filepath.Abs("run.lua")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, nvim, "--headless", "--clean", "-l", script)
	cmd.Env = append(os.Environ(),
		"GODA_FILER_GODA="+goda,
		"GODA_FILER_ROOT="+root,
		"GODA_FILER_BIN="+bin,
		"GODA_FILER_TMP="+t.TempDir(),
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
