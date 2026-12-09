# agentdrive

An agent-native Google Drive CLI, local SQLite metadata indexer, Git-like workspace sync tool, declarative Drive organiser with 1-click rollback, kext-free macOS WebDAV mounter, Vercel Labs terminal UI, and 18-tool MCP server.

Put your bundled 2 TB–30 TB Google Drive storage (Google AI / Gemini plans) to work for AI agents (Claude Code, Codex, Antigravity, Gemini CLI) without search storms, kernel extensions, or risking your personal files.

## Highlights

- **Isolated Agent Disk by default (`drive.file`):** Agents only access an app-created `AgentDrive/` folder — your personal Drive stays untouched. Opt-in `readonly` and `full` modes support existing Drives with the exact same OAuth client.
- **Guided BYO OAuth (`auth setup`):** One private Google Cloud Desktop App OAuth client works across **all** of your Google accounts — no CASA audit, no shared rate limits, auto-detects `client_secret_*.json` in `~/Downloads`.
- **Instant local SQLite index:** `tree`, `ls`, `stat`, and `audit` query a local SQLite index synced incrementally via Google Drive's Changes API (zero API calls, zero CGo).
- **Safe AI Drive Organizer (`audit` + `plan validate / apply / rollback`):** Agents inspect health metrics, compile a strict declarative `plan.json` (`mkdir`, `move`, `trash_duplicate`, `trash_empty_folder`), validate offline, dry-run, apply with an **atomic rollback journal**, and undo cleanly in one command.
- **Interactive Terminal UI (`agentdrive tui`):** Powered by **Vercel Labs `tui`** — 4 tabs (Multi-Account Explorer with live Google Doc Markdown preview, Drive Health & Dedupe Audit with category meters, AI Plan Review & 1-Click Rollback, and Multi-Account Search) + `tui/agent` MCP support.
- **Git-like Local Workspace (`workspace bind / pull / status / diff / push`):** Materialise files locally for `python`, `duckdb`, `rg`, or `ffmpeg`, inspect offline unified diffs, and push with live conflict checks, dry-runs, and trash-only deletes.
- **Kext-free macOS Mount (`agentdrive mount`):** Local WebDAV loopback server backed by SQLite metadata, LRU caching, auto-exported Google Docs (`.md`/`.csv`), macOS `.DS_Store`/`._*` junk suppression, read-only default, and download-storm guard (`429`).
- **Offline Demo Sandbox (`demo seed`):** Test everything in 5 seconds with zero OAuth or network needed.

## Install

```bash
# Install the Go binary directly
go install github.com/cheese-zj/agentdrive/cmd/agentdrive@latest

# Or clone and build with the interactive Vercel Labs TUI
git clone https://github.com/cheese-zj/agentdrive.git
cd agentdrive
make build
npm --prefix tui install
```

## Try the Offline Demo in 10 Seconds

```bash
make build
./bin/agentdrive demo seed /tmp/agentdrive-demo --scenario hard

export AGENTDRIVE_CONFIG_DIR="/tmp/agentdrive-demo/config"
export AGENTDRIVE_DATA_DIR="/tmp/agentdrive-demo/data"
export AGENTDRIVE_MOCK_DIR="/tmp/agentdrive-demo/mock"

./bin/agentdrive accounts
./bin/agentdrive audit personal:/
./bin/agentdrive tree personal:/
./bin/agentdrive tui
```

## Connect Your Real Google Drive(s)

```bash
# 1. One-time guided BYO OAuth setup (~2 minutes)
./bin/agentdrive auth setup

# 2. Connect one or more Google accounts (isolated AgentDrive/ disk by default)
./bin/agentdrive auth login personal
./bin/agentdrive auth login gemini-2tb

# Optional: connect a work Drive in read-only mode
./bin/agentdrive auth login work --mode readonly

# 3. Explore, audit, organise, mount, or launch the TUI
./bin/agentdrive accounts
./bin/agentdrive audit personal:/
./bin/agentdrive tui
./bin/agentdrive mount --all --mount-point ~/Drives/agentdrive --open
# Add --read-write to enable writes through Finder/POSIX (trash-only deletes)

# 4. Run as an 18-tool MCP server over stdio
./bin/agentdrive mcp
```

## Documentation & Skills

- Architecture & safety invariants: [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md)
- Core agent skill: [skills/agentdrive/SKILL.md](skills/agentdrive/SKILL.md)
- Meta-prompting Drive organizer playbook: [skills/agentdrive-organizer/SKILL.md](skills/agentdrive-organizer/SKILL.md)
- Meta-organizer demo walkthrough: [demos/meta-organizer/README.md](demos/meta-organizer/README.md)
