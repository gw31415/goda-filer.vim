#!/bin/sh
# Record the demo GIF with VHS (see README.md for the full setup).
# Regenerates the demo project in its initial state, then runs the tape.
# Output: ./goda-filer-demo.gif
set -eu

DEMO_DIR="$(cd "$(dirname "$0")" && pwd)"
export DEMO_DIR

for cmd in vhs nvim go git; do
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
if command -v fc-list >/dev/null 2>&1 &&
  ! fc-list | grep -qi "JetBrainsMono"; then
  echo "warning: JetBrainsMono Nerd Font not found; the tape assumes it" >&2
fi

# Isolated XDG dirs: this directory itself is the config home
# (nvim/init.lua lives in ./nvim/), runtime data stays in ./.runtime/.
export XDG_CONFIG_HOME="$DEMO_DIR"
export XDG_DATA_HOME="$DEMO_DIR/.runtime/data"
export XDG_STATE_HOME="$DEMO_DIR/.runtime/state"
export XDG_CACHE_HOME="$DEMO_DIR/.runtime/cache"
export RCLONE_CONFIG="$DEMO_DIR/rclone.conf"
mkdir -p "$XDG_DATA_HOME" "$XDG_STATE_HOME" "$XDG_CACHE_HOME"

# Fresh project in its initial state.
sh "$DEMO_DIR/setup-project.sh" "$DEMO_DIR/project"

cd "$DEMO_DIR"
vhs demo.tape
echo "wrote: $DEMO_DIR/goda-filer-demo.gif"
