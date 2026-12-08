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
