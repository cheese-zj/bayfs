#!/usr/bin/env sh
set -eu

REPO_DIR="$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)"
OUT_DIR="${1:-$REPO_DIR/dist-site}"

rm -rf "$OUT_DIR"
mkdir -p "$OUT_DIR/assets"

# Copy static site files (HTML, CSS, JS, 404, robots, sitemap, Cloudflare _headers & _redirects)
for f in index.html 404.html styles.css app.js robots.txt sitemap.xml _headers _redirects; do
  if [ -f "$REPO_DIR/site/$f" ]; then
    cp "$REPO_DIR/site/$f" "$OUT_DIR/$f"
  fi
done

# Copy shared showcase media and installer script
cp "$REPO_DIR"/assets/* "$OUT_DIR/assets/"
cp "$REPO_DIR/scripts/install.sh" "$OUT_DIR/install.sh"

# Mirror into site/assets for local development preview
mkdir -p "$REPO_DIR/site/assets"
rm -f "$REPO_DIR"/site/assets/*
cp "$REPO_DIR"/assets/* "$REPO_DIR/site/assets/"

echo "Built bayfs.app static site -> $OUT_DIR"
