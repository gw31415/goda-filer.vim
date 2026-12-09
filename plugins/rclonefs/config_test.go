package rclonefs_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/gw31415/goda-filer.vim/plugins/rclonefs"
)

// The config file is read once per process, so RCLONE_CONFIG is set for
// every test of the package.
func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "rclonefs")
	if err != nil {
		panic(err)
	}
	conf := filepath.Join(dir, "rclone.conf")
	if err := os.WriteFile(conf, []byte("[fromenv]\ntype = memory\n"), 0o600); err != nil {
		panic(err)
	}
	os.Setenv("RCLONE_CONFIG", conf)
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

// A remote of the config file that RCLONE_CONFIG names opens, as with the
// rclone command.
func TestConfigFromEnv(t *testing.T) {
	r, err := rclonefs.Opener().OpenRoot(ctx, "fromenv:bucket/dir")
	if err != nil {
		t.Fatal(err)
	}
	if r.Key != "fromenv:" {
		t.Fatalf("key %q", r.Key)
	}
}
