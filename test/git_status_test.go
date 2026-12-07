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

// TestGitStatus runs the tests of the built-in plugin git_status: the parser
// (git_status_status.lua) and the signs in a filer buffer (git_status.lua).
// It is skipped when nvim or git is not installed.
func TestGitStatus(t *testing.T) {
	nvim, err := exec.LookPath("nvim")
	if err != nil {
		t.Skip("nvim is not installed")
	}
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	root, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}
	runLua := func(t *testing.T, script string, env ...string) {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, nvim, "--headless", "--clean", "-l", filepath.Join(root, "test", script))
		cmd.Dir = root
		cmd.Env = append(os.Environ(), env...)
		out, err := cmd.CombinedOutput()
		t.Logf("%s", out)
		if ctx.Err() != nil {
			t.Fatal("timed out")
		}
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(out), "ALL OK") {
			t.Fatalf("%s did not finish", script)
		}
	}
	t.Run("parse", func(t *testing.T) {
		runLua(t, "git_status_status.lua")
	})
	t.Run("signs", func(t *testing.T) {
		goda := gitStatusGo(t, "list", "-m", "-f", "{{.Dir}}", "github.com/Shougo/goda.vim")
		bin := filepath.Join(t.TempDir(), "goda-filer-test")
		gitStatusGo(t, "build", "-o", bin, "./goda")
		runLua(t, "git_status.lua",
			"GODA_FILER_GODA="+goda,
			"GODA_FILER_ROOT="+root,
			"GODA_FILER_BIN="+bin,
			"GODA_FILER_TMP="+t.TempDir(),
			"XDG_DATA_HOME="+t.TempDir(),
			"GIT_CONFIG_GLOBAL=/dev/null",
			"GIT_CONFIG_NOSYSTEM=1",
		)
	})
}

func gitStatusGo(t *testing.T, args ...string) string {
	t.Helper()
	out, err := exec.Command("go", args...).CombinedOutput()
	if err != nil {
		t.Fatalf("go %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return strings.TrimSpace(string(out))
}
