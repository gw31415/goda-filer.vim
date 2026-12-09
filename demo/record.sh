#!/bin/sh
# Record the demo GIF with VHS (see README.md for the full setup).
# Regenerates the demo project and the S3 folder in their initial state,
# then runs the tape.
# Output: ./goda-filer-demo.gif (and .mp4)
set -eu

DEMO_DIR="$(cd "$(dirname "$0")" && pwd)"
export DEMO_DIR
PROJECT=/tmp/starling
BUCKET=s3:goda-filer-demo

for cmd in vhs nvim go git rclone; do
  command -v "$cmd" >/dev/null 2>&1 || {
    echo "missing prerequisite: $cmd (see README.md)" >&2
    exit 1
  }
done
for p in goda.vim tokyonight.nvim mini.icons goda-filer.vim; do
  [ -e "$DEMO_DIR/plugins/$p" ] || {
    echo "missing plugin: plugins/$p (see README.md)" >&2
    exit 1
  }
done

# Isolated XDG dirs: this directory itself is the config home
# (nvim/init.lua lives in ./nvim/), runtime data stays in ./.runtime/.
export XDG_CONFIG_HOME="$DEMO_DIR"
export XDG_DATA_HOME="$DEMO_DIR/.runtime/data"
export XDG_STATE_HOME="$DEMO_DIR/.runtime/state"
export XDG_CACHE_HOME="$DEMO_DIR/.runtime/cache"
export RCLONE_CONFIG="$DEMO_DIR/rclone.conf"
mkdir -p "$XDG_DATA_HOME" "$XDG_STATE_HOME" "$XDG_CACHE_HOME"
# Tools installed with mise keep finding their installs and trusted configs.
export MISE_DATA_DIR="${MISE_DATA_DIR:-$HOME/.local/share/mise}"
export MISE_STATE_DIR="${MISE_STATE_DIR:-$HOME/.local/state/mise}"
export GIT_TERMINAL_PROMPT=0

# The S3 folder holds only the last release. The folder itself is kept:
# in two takes that purged it right before recording, the filer opened
# releases as a new file (the playground did not list the folder yet, it
# seems).
rclone deletefile "$BUCKET/releases" 2>/dev/null || true # a stray object of that name
rclone deletefile "$BUCKET/releases/starling-v0.1.0.tar.gz" 2>/dev/null || true
printf '# v0.0.9\n\n- Preview build\n' | rclone rcat "$BUCKET/releases/v0.0.9/NOTES.md"
printf 'starling v0.0.9\n' | gzip | rclone rcat "$BUCKET/releases/v0.0.9/starling-v0.0.9.tar.gz"
# The playground is shared: stop before recording if the folder is not in
# its initial state.
if [ "$(rclone lsf -R "$BUCKET/releases" | sort | tr '\n' ' ')" != "v0.0.9/ v0.0.9/NOTES.md v0.0.9/starling-v0.0.9.tar.gz " ]; then
  echo "the S3 folder $BUCKET/releases is not in its initial state" >&2
  rclone lsl "$BUCKET" >&2
  exit 1
fi

# Fresh project in its initial state.
sh "$DEMO_DIR/setup-project.sh" "$PROJECT"

# Build the filer once before the camera rolls.
nvim --headless -c 'call goda_filer#build()' -c qa </dev/null

cd "$DEMO_DIR"
vhs demo.tape
echo "wrote: $DEMO_DIR/goda-filer-demo.gif"
