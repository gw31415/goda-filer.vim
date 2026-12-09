#!/bin/sh
# Regenerate the demo project ("starling", a small notes app) in the state
# the recording starts from:
#   - 6 commits for the history scenes: "Fix tpyo in README" to reword,
#     "Fix S3 sync build" to fix up into "Add S3 sync", and the newest,
#     "WIP: debug logging", to drop
#   - README.md and internal/sync/s3.go modified, not staged
#   - docs/*.txt and CHANGELOG.md untracked (the rename and stage scenes)
#   - dist/ ignored, holding the release archive (a .zip)
# and the folder behind the rclone remote "cloud" (demo/rclone.conf, an
# alias standing in for a cloud storage).
# Commit dates and authors are fixed, so the hashes are the same each time.
#
# Usage: ./setup-project.sh [target-dir [cloud-dir]]
#        (default: /tmp/starling /tmp/goda-demo/cloud)
set -eu

TARGET="${1:-/tmp/starling}"
CLOUD="${2:-/tmp/goda-demo/cloud}"

rm -rf "$TARGET"
mkdir -p "$TARGET"
cd "$TARGET"

git init -q -b main
git config user.name "Starling Dev"
git config user.email "dev@starling.example"
git config commit.gpgsign false

commit() { # $1 = date, $2 = message
  git add -A
  GIT_AUTHOR_DATE="$1" GIT_COMMITTER_DATE="$1" git commit -q -m "$2"
}

# --- 1: skeleton ------------------------------------------------------
cat > README.md <<'EOF'
# Starling

A tiny, local-first notes app.

- Fast capture from the terminal
- Plain Markdown storage
EOF

cat > go.mod <<'EOF'
module example.com/starling

go 1.26
EOF

cat > LICENSE <<'EOF'
Apache License, Version 2.0
EOF

printf 'dist/\n' > .gitignore

mkdir -p cmd/starling
cat > cmd/starling/main.go <<'EOF'
package main

import "fmt"

func main() {
	fmt.Println("starling: capture a note")
}
EOF
commit "2026-12-05T10:02:11+09:00" "Initial commit"

# --- 2: storage -------------------------------------------------------
mkdir -p internal/notes
cat > internal/notes/notes.go <<'EOF'
package notes

// Note is one Markdown file.
type Note struct {
	Title string
	Body  string
}
EOF
commit "2026-12-06T14:30:45+09:00" "Add note storage"

# --- 3: sync ----------------------------------------------------------
mkdir -p internal/sync
cat > internal/sync/s3.go <<'EOF'
package sync

// Push uploads the notes to an S3 bucket.
func Push(bucket string) error {
	return nil
}
EOF
commit "2026-12-07T09:12:03+09:00" "Add S3 sync"

# --- 4: the typo ------------------------------------------------------
cat >> README.md <<'EOF'
- Sync to any S3 bucket
EOF
commit "2026-12-08T18:44:20+09:00" "Fix tpyo in README"

# --- 5: a fix that belongs in "Add S3 sync" ---------------------------
cat > internal/sync/s3.go <<'EOF2'
package sync

// Push uploads the notes to an S3 bucket.
func Push(bucket string) error {
	_ = bucket
	return nil
}
EOF2
commit "2026-12-09T11:20:31+09:00" "Fix S3 sync build"

# --- 6: the commit to drop --------------------------------------------
cat > internal/notes/debug.go <<'EOF'
package notes

import "log"

func debugf(format string, args ...any) { log.Printf("DEBUG "+format, args...) }
EOF
commit "2026-12-09T23:58:07+09:00" "WIP: debug logging"

# --- the working tree the recording starts from -----------------------
cat >> README.md <<'EOF'
- Works offline
EOF

cat > internal/sync/s3.go <<'EOF'
package sync

// Push uploads the notes to an S3 bucket, skipping unchanged ones.
func Push(bucket string) error {
	_ = bucket
	return nil
}
EOF

mkdir -p docs dist
printf '# Design\n\nNotes are plain files.\n' > docs/design.txt
printf '# Roadmap\n\n- Encryption\n- Mobile app\n' > docs/roadmap.txt
printf '# Usage\n\n    starling add "title"\n' > docs/usage.txt
printf '# Changelog\n\n## v0.1.0\n\n- First preview\n' > CHANGELOG.md
zip -qrX dist/starling-v0.1.0.zip cmd internal go.mod README.md LICENSE

echo "demo project ready at: $TARGET"
git status --short

# --- the cloud ----------------------------------------------------------
rm -rf "$CLOUD"
mkdir -p "$CLOUD/releases/v0.0.9" "$CLOUD/inbox"
printf '# v0.0.9\n\n- Preview build\n' > "$CLOUD/releases/v0.0.9/NOTES.md"
printf 'starling v0.0.9\n' > "$CLOUD/releases/v0.0.9/starling-v0.0.9.zip"
printf '# Meeting notes\n\n- Ship v0.1.0 this week\n' > "$CLOUD/inbox/meeting-notes.md"
echo "cloud folder ready at: $CLOUD"
