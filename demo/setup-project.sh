#!/bin/sh
# Regenerate the demo project ("Starling Notes") in its initial,
# pre-recording state: 3 commits plus a dirty working tree
# (README.md modified, CHANGELOG.md untracked). The gitstatus scene
# of the tape depends on exactly this state.
#
# Usage: ./setup-project.sh [target-dir]   (default: ./project)
set -eu

TARGET="${1:-$(cd "$(dirname "$0")" && pwd)/project}"

rm -rf "$TARGET"
mkdir -p "$TARGET/docs" "$TARGET/src" "$TARGET/tests"
cd "$TARGET"

git init -q
git config user.name "Yuki Okugawa"
git config user.email "demo@example.com"

commit() { # $1 = date, $2 = message
  GIT_AUTHOR_DATE="$1" GIT_COMMITTER_DATE="$1" git commit -q -m "$2"
}

# --- Commit 1: project skeleton -------------------------------------
cat > README.md <<'EOF'
# Starling Notes

A tiny notes app used in the goda-filer demo.

- Fast capture
- Plain Markdown storage
- Local-first sync
EOF

cat > docs/usage.md <<'EOF'
# Usage

Run `starling add "title"` to capture a note.
Notes are stored as Markdown files under `~/notes`.
EOF

cat > src/main.go <<'EOF'
package main

import "fmt"

func main() {
	fmt.Println("starling: capture a note")
}
EOF

cat > src/notes.go <<'EOF'
package main

type Note struct {
	Title string
	Body  string
	Tags  []string
}

func NewNote(title string) *Note {
	return &Note{Title: title}
}
EOF

cat > src/sync.go <<'EOF'
package main

// Sync uploads notes to the configured remote.
func Sync(notes []*Note) error {
	return nil
}
EOF

cat > tests/notes_test.go <<'EOF'
package main

import "testing"

func TestNewNote(t *testing.T) {
	n := NewNote("hello")
	if n.Title != "hello" {
		t.Fatal("title mismatch")
	}
}
EOF

git add -A
commit "2026-12-09T08:14:55+00:00" "Initial commit: project skeleton"

# --- Commit 2: sync status helper -----------------------------------
cat >> src/sync.go <<'EOF'

func SyncStatus() string { return "idle" }
EOF

git add -A
commit "2026-12-09T08:14:56+00:00" "Add sync status helper"

# --- Commit 3: design notes -----------------------------------------
cat > docs/design.md <<'EOF'
# Design

- Notes are plain files
- Sync is a separate module
EOF

git add -A
commit "2026-12-09T08:14:57+00:00" "Write design notes"

# --- Dirty working tree (the state recording starts from) -----------
cat >> README.md <<'EOF'
- Keyboard-first UI
EOF

cat > CHANGELOG.md <<'EOF'
# Changelog

## 0.1.0
- First public preview
EOF

echo "demo project ready at: $TARGET"
git -C "$TARGET" status --short
