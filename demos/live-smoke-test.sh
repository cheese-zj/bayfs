#!/usr/bin/env bash
set -euo pipefail

# End-to-end smoke test for bayfs against either your real connected account
# (default: personal) OR an offline seeded sandbox when BAYFS_MOCK_DIR is set.
#
# Creates a self-contained test folder `/bayfs-smoke-test`, exercises:
#   mkdir -> upload (with duplicate) -> audit -> plan validate/apply/rollback ->
#   workspace bind/pull/diff/push -> cleanup (moved to Drive Trash, reversible).

ACCOUNT="${1:-personal}"
BIN="${BAYFS_BIN:-$(cd "$(dirname "$0")/.." && pwd)/bin/bayfs}"
TMP_WORK="$(mktemp -d /tmp/bayfs-smoke.XXXXXX)"
trap 'rm -rf "$TMP_WORK"' EXIT

echo "==> Using binary: $BIN"
echo "==> Target account: $ACCOUNT"

"$BIN" accounts

echo "==> 1. Seeding /bayfs-smoke-test on $ACCOUNT"
"$BIN" mkdir "$ACCOUNT:/bayfs-smoke-test"

cat > "$TMP_WORK/note.md" <<'EOF'
# BayFS Live Smoke Test
Initial content written by demos/live-smoke-test.sh.
EOF

"$BIN" upload "$TMP_WORK/note.md" "$ACCOUNT:/bayfs-smoke-test/Scan_001.md"
"$BIN" upload "$TMP_WORK/note.md" "$ACCOUNT:/bayfs-smoke-test/Copy of Scan_001.md"

echo "==> 2. Auditing /bayfs-smoke-test (instant SQLite)"
"$BIN" audit "$ACCOUNT:/bayfs-smoke-test"

echo "==> 3. Extracting duplicate IDs and building declarative plan"
AUDIT_JSON="$("$BIN" audit "$ACCOUNT:/bayfs-smoke-test" --json)"
KEEP_ID="$(node -e 'const a = JSON.parse(process.argv[1]); console.log(a.duplicate_groups[0].files[0].id)' "$AUDIT_JSON")"
DUP_ID="$(node -e 'const a = JSON.parse(process.argv[1]); console.log(a.duplicate_groups[0].files[1].id)' "$AUDIT_JSON")"

cat > "$TMP_WORK/plan.json" <<EOF
{
  "version": 1,
  "account": "$ACCOUNT",
  "summary": "Smoke test: move Scan_001 into Notes and deduplicate copy",
  "operations": [
    { "op": "mkdir", "path": "/bayfs-smoke-test/Notes", "reason": "Organise smoke-test notes" },
    { "op": "move", "file_id": "$KEEP_ID", "to_folder": "/bayfs-smoke-test/Notes", "rename": "smoke-note.md", "reason": "Normalise filename" },
    { "op": "trash_duplicate", "file_id": "$DUP_ID", "keep_id": "$KEEP_ID", "reason": "Exact MD5 duplicate" }
  ]
}
EOF

"$BIN" plan validate "$TMP_WORK/plan.json"
"$BIN" plan apply "$TMP_WORK/plan.json" --dry-run
APPLY_JSON="$("$BIN" plan apply "$TMP_WORK/plan.json" --json)"
JOURNAL_PATH="$(node -e 'const r = JSON.parse(process.argv[1]); console.log(r.journal_path)' "$APPLY_JSON")"
echo "    Saved rollback journal: $JOURNAL_PATH"

echo "==> 4. Testing Git-like workspace bind -> pull -> edit -> diff -> push"
WS_DIR="$TMP_WORK/ws"
"$BIN" workspace bind "$ACCOUNT:/bayfs-smoke-test/Notes" --dir "$WS_DIR"
"$BIN" workspace pull --dir "$WS_DIR" --no-refresh
echo "Verified workspace push round-trip." >> "$WS_DIR/smoke-note.md"
"$BIN" workspace diff --dir "$WS_DIR"
"$BIN" workspace push --dir "$WS_DIR" --dry-run
"$BIN" workspace push --dir "$WS_DIR"

echo "==> 5. Testing 1-click rollback via journal"
"$BIN" plan rollback "$JOURNAL_PATH" --dry-run
"$BIN" plan rollback "$JOURNAL_PATH"

echo "==> 6. Moving /bayfs-smoke-test to Drive Trash (reversible cleanup)"
"$BIN" rm "$ACCOUNT:/bayfs-smoke-test"

echo "==> PASS: Full live round-trip verified cleanly!"
