#!/usr/bin/env sh
set -eu

REPO_DIR="$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)"
SHOWCASE_DIR="${AGENTDRIVE_SHOWCASE_DIR:-/tmp/agentdrive-showcase}"

if [ ! -x "$REPO_DIR/bin/agentdrive" ]; then
  echo "Building agentdrive..."
  (cd "$REPO_DIR" && make build)
fi

AGENTDRIVE_BIN="$REPO_DIR/bin/agentdrive" node "$REPO_DIR/scripts/seed-showcase.mjs" "$SHOWCASE_DIR" >/dev/null

export AGENTDRIVE_CONFIG_DIR="$SHOWCASE_DIR/config"
export AGENTDRIVE_DATA_DIR="$SHOWCASE_DIR/data"
export AGENTDRIVE_MOCK_DIR="$SHOWCASE_DIR/mock"

echo "Launching agentdrive TUI with realistic 9 TB multi-account showcase data ($SHOWCASE_DIR)..."
exec "$REPO_DIR/bin/agentdrive" tui "$@"
