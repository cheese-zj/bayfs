#!/usr/bin/env sh
set -eu

REPO_DIR="$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)"
OUT_DIR="${1:-$REPO_DIR/dist-site}"

rm -rf "$OUT_DIR"
mkdir -p "$OUT_DIR/assets"

# Copy static site files (HTML, CSS, JS, 404, robots, Cloudflare _headers & _redirects)
for f in index.html 404.html styles.css app.js robots.txt _headers _redirects; do
  if [ -f "$REPO_DIR/site/$f" ]; then
    cp "$REPO_DIR/site/$f" "$OUT_DIR/$f"
  fi
done

# Generate multi-page SEO playbooks, comparisons, sitemap.xml, and llms.txt
node "$REPO_DIR/scripts/generate-seo-pages.mjs" "$OUT_DIR"

# Copy shared showcase media and installer script
cp "$REPO_DIR"/assets/* "$OUT_DIR/assets/"
cp "$REPO_DIR/scripts/install.sh" "$OUT_DIR/install.sh"

# Mirror into site/assets for local development preview
mkdir -p "$REPO_DIR/site/assets"
rm -f "$REPO_DIR"/site/assets/*
cp "$REPO_DIR"/assets/* "$REPO_DIR/site/assets/"

echo "Built bayfs.app static site -> $OUT_DIR"
