package git

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// The marks of a work tree reached through a symbolic link, as /tmp is on
// macOS (#14).
func TestMarksThroughLink(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	base := t.TempDir()
	target := filepath.Join(base, "real")
	for _, d := range []string{"real/sub"} {
		if err := os.MkdirAll(filepath.Join(base, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	git := func(args ...string) {
		cmd := exec.Command("git", append([]string{"-C", target}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %s", args, out)
		}
	}
	write := func(name, text string) {
		if err := os.WriteFile(filepath.Join(target, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	git("init", "-q")
	write("a.txt", "a\n")
	write("sub/b.txt", "b\n")
	git("add", ".")
	git("-c", "user.name=t", "-c", "user.email=t@t", "commit", "-qm", "one")
	write("a.txt", "a2\n")
	write("sub/b.txt", "b2\n")
	write("new.txt", "n\n")
	link := filepath.Join(base, "link")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	m := &marker{}
	for _, dir := range []string{target, link} {
		root, ok := m.top(context.Background(), dir)
		if !ok {
			t.Fatalf("%s: no work tree", dir)
		}
		got, _ := gitDecorate(context.Background(), root, dir, []string{"a.txt", "new.txt", "sub"})
		if got["a.txt"].Text != "M" || got["new.txt"].Text != "?" || got["sub"].Text != "M" {
			t.Fatalf("%s: %+v", dir, got)
		}
		got, _ = gitDecorate(context.Background(), root, filepath.Join(dir, "sub"), []string{"b.txt"})
		if got["b.txt"].Text != "M" {
			t.Fatalf("%s/sub: %+v", dir, got)
		}
	}
}
