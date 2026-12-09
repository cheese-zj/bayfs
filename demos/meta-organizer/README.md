# Meta-Prompting Drive Organizer Demo

This demo shows how `bayfs` combines **meta-prompting cognitive separation**, **strict declarative plans**, **atomic rollback journals**, and the **Vercel Labs `tui`** so AI agents can safely sort a messy multi-terabyte Google Drive without ever risking user data.

## Quick Run (Zero OAuth Needed — 10 Seconds)

```bash
# 1. Build bayfs and seed a realistic messy multi-account Drive sandbox
go build -o bin/bayfs ./cmd/bayfs
./bin/bayfs demo seed /tmp/bayfs-demo --scenario hard

# 2. Point your shell at the offline sandbox
export BAYFS_CONFIG_DIR="/tmp/bayfs-demo/config"
export BAYFS_DATA_DIR="/tmp/bayfs-demo/data"
export BAYFS_MOCK_DIR="/tmp/bayfs-demo/mock"

# 3. Inspect accounts, instant SQLite tree, and Drive messiness audit
./bin/bayfs accounts
./bin/bayfs tree personal:/
./bin/bayfs audit personal:/

# 4. Launch the interactive Vercel Labs TUI dashboard!
./bin/bayfs tui
```

## Meta-Prompting Architecture (`Scout -> Taxonomist -> Verifier -> Executor`)

Instead of letting one unconstrained LLM loop call `mv` and `rm` directly on live cloud storage, `skills/bayfs-organizer/SKILL.md` enforces four distinct cognitive stages:

1. **Scout (Read-Only):** Runs `audit` + `tree` (instant SQLite) and checks reference accounts (`work`) for naming handbooks. Peeks only at ambiguous text/Docs with `--max-bytes 4096` and never downloads large binaries.
2. **Taxonomist (Compiler):** Compiles findings into a strict declarative `plan.json` (`mkdir`, `move`, `trash_duplicate`, `trash_empty_folder`). Unknown JSON keys fail fast (`DisallowUnknownFields`).
3. **Adversarial Verifier (Gate):** Runs `plan validate` + `plan apply --dry-run` and verifies 5 safety invariants (zero binary downloads, zero RO writes, MD5-verified dedupe with preserved `keep_id`, zero orphaned empty folders, human-readable reasons).
4. **Reversible Executor (Undo-First):** Executes `plan apply`, writes an atomic rollback journal (`~/.local/share/bayfs/journals/*.json`), and supports instant 1-click undo via `bayfs plan rollback <journal.json>` or pressing `u` inside `bayfs tui --plan <plan.json>`.

## Running Against Your Real Google Drive

Unset the three `BAYFS_*` sandbox variables to target your live authenticated Google account(s):

```bash
unset BAYFS_CONFIG_DIR BAYFS_DATA_DIR BAYFS_MOCK_DIR
./bin/bayfs accounts
./bin/bayfs tui
```
