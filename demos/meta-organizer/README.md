# Meta-Prompting Drive Organizer Demo

This demo shows how `agentdrive` combines **meta-prompting cognitive separation**, **strict declarative plans**, **atomic rollback journals**, and the **Vercel Labs `tui`** so AI agents can safely sort a messy multi-terabyte Google Drive without ever risking user data.

## Quick Run (Zero OAuth Needed — 10 Seconds)

```bash
# 1. Build agentdrive and seed a realistic messy multi-account Drive sandbox
go build -o bin/agentdrive ./cmd/agentdrive
./bin/agentdrive demo seed /tmp/agentdrive-demo --scenario hard

# 2. Point your shell at the offline sandbox
export AGENTDRIVE_CONFIG_DIR="/tmp/agentdrive-demo/config"
export AGENTDRIVE_DATA_DIR="/tmp/agentdrive-demo/data"
export AGENTDRIVE_MOCK_DIR="/tmp/agentdrive-demo/mock"

# 3. Inspect accounts, instant SQLite tree, and Drive messiness audit
./bin/agentdrive accounts
./bin/agentdrive tree personal:/
./bin/agentdrive audit personal:/

# 4. Launch the interactive Vercel Labs TUI dashboard!
./bin/agentdrive tui
```

## Meta-Prompting Architecture (`Scout -> Taxonomist -> Verifier -> Executor`)

Instead of letting one unconstrained LLM loop call `mv` and `rm` directly on live cloud storage, `skills/agentdrive-organizer/SKILL.md` enforces four distinct cognitive stages:

1. **Scout (Read-Only):** Runs `audit` + `tree` (instant SQLite) and checks reference accounts (`work`) for naming handbooks. Peeks only at ambiguous text/Docs with `--max-bytes 4096` and never downloads large binaries.
2. **Taxonomist (Compiler):** Compiles findings into a strict declarative `plan.json` (`mkdir`, `move`, `trash_duplicate`, `trash_empty_folder`). Unknown JSON keys fail fast (`DisallowUnknownFields`).
3. **Adversarial Verifier (Gate):** Runs `plan validate` + `plan apply --dry-run` and verifies 5 safety invariants (zero binary downloads, zero RO writes, MD5-verified dedupe with preserved `keep_id`, zero orphaned empty folders, human-readable reasons).
4. **Reversible Executor (Undo-First):** Executes `plan apply`, writes an atomic rollback journal (`~/.local/share/agentdrive/journals/*.json`), and supports instant 1-click undo via `agentdrive plan rollback <journal.json>` or pressing `u` inside `agentdrive tui --plan <plan.json>`.

## Running Against Your Real Google Drive

Unset the three `AGENTDRIVE_*` sandbox variables to target your live authenticated Google account(s):

```bash
unset AGENTDRIVE_CONFIG_DIR AGENTDRIVE_DATA_DIR AGENTDRIVE_MOCK_DIR
./bin/agentdrive accounts
./bin/agentdrive tui
```
