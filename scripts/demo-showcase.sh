#!/usr/bin/env sh
set -eu

REPO_DIR="$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)"
SHOWCASE_DIR="${BAYFS_SHOWCASE_DIR:-/tmp/bayfs-showcase}"

if [ ! -x "$REPO_DIR/bin/bayfs" ]; then
  echo "Building bayfs..."
  (cd "$REPO_DIR" && make build)
fi

"$REPO_DIR/bin/bayfs" demo seed "$SHOWCASE_DIR" --scenario showcase >/dev/null

export BAYFS_CONFIG_DIR="$SHOWCASE_DIR/config"
export BAYFS_DATA_DIR="$SHOWCASE_DIR/data"
export BAYFS_MOCK_DIR="$SHOWCASE_DIR/mock"

echo "Launching bayfs TUI with built-in 9 TB multi-account showcase ($SHOWCASE_DIR)..."
exec "$REPO_DIR/bin/bayfs" tui "$@"
