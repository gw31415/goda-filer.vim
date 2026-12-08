package userdir

import (
	"os"
	"testing"
)

func TestMake(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	dir, err := Make()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Make(); err != nil {
		t.Fatalf("again: %v", err)
	}
	if err := os.Chmod(dir, 0o777); err != nil {
		t.Fatal(err)
	}
	if _, err := Make(); err == nil {
		t.Fatal("a directory others can write to was taken")
	}
	os.Remove(dir)
	if err := os.WriteFile(dir, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Make(); err == nil {
		t.Fatal("a file was taken")
	}
}
