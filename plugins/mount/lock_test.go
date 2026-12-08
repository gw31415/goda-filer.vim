//go:build unix

package mount

import (
	"os"
	"path/filepath"
	"testing"
)

func TestServing(t *testing.T) {
	state := t.TempDir()
	if serving(state) {
		t.Fatal("no lock file, yet serving")
	}
	// A pid of a live process (this one) with no lock held: not serving.
	if err := os.WriteFile(filepath.Join(state, pidFile), []byte("1"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(state, lockFile), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if serving(state) {
		t.Fatal("a lock nobody holds")
	}
	f, err := takeLock(state)
	if err != nil {
		t.Fatal(err)
	}
	if !serving(state) {
		t.Fatal("held, yet not serving")
	}
	f.Close()
	if serving(state) {
		t.Fatal("released, yet serving")
	}
}

// A state cleaned after its mount ends is gone, so the root mounts again.
func TestCleanRemovesLock(t *testing.T) {
	state := filepath.Join(t.TempDir(), "s")
	for i := 0; i < 2; i++ {
		if err := os.Mkdir(state, 0o700); err != nil {
			t.Fatalf("mount %d: %v", i+1, err)
		}
		f, err := takeLock(state)
		if err != nil {
			t.Fatal(err)
		}
		f.Close()
		if err := Clean(state); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(state); !os.IsNotExist(err) {
			t.Fatalf("state left after Clean: %v", err)
		}
	}
}
