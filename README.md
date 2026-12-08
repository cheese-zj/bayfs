# agentdrive

An agent-native Google Drive CLI, local metadata indexer, workspace sync tool, and MCP server.

Put your bundled 2 TB–30 TB Google Drive storage to work for AI agents (Claude Code, Codex, Antigravity, Gemini CLI) without search storms, kernel extensions, or risking your personal files.

## Highlights

- **Isolated Agent Disk by default (`drive.file`):** Agents only see and edit files inside an app-created `AgentDrive/` folder — your personal Drive stays untouched.
- **Optional Full Drive mode:** Add read-only (`readonly`) or full (`full`) profiles for existing Drives with the exact same OAuth setup.
- **Guided BYO OAuth (no CASA, no 7-day expiry, no shared limits):** Run `agentdrive auth setup` once — opens the exact Google Cloud Console pages, auto-imports `client_secret_*.json` from `~/Downloads`, and works across **all** your Google accounts.
- **Instant local SQLite index:** `ls`, `find`, and `stat` query a local index synced via Google Drive's Changes API (zero network round-trips).
- **Server-side search:** Search across one or all accounts without downloading files.
- **Git-like workspace (`bind`, `pull`, `status`, `diff`, `push`):** Materialise files locally for `python`, `duckdb`, `rg`, or `ffmpeg`, inspect diffs, and push with conflict detection, dry-runs, and trash-only deletes.
- **CLI + MCP server + Agent Skill in one Go binary.**

## Quick Start

```bash
# Build
go build -o bin/agentdrive ./cmd/agentdrive

# 1. One-time guided OAuth client setup (~2 minutes)
./bin/agentdrive auth setup

# 2. Connect one or more Google accounts (isolated AgentDrive/ workspace by default)
./bin/agentdrive auth login personal
./bin/agentdrive auth login gemini-2tb

# Optional: connect a work Drive in read-only mode
./bin/agentdrive auth login work --mode readonly

# 3. Check connected accounts and free storage
./bin/agentdrive accounts

# 4. Explore and search (instant local index + server-side search)
./bin/agentdrive ls personal:/
./bin/agentdrive search --all "quarterly"
./bin/agentdrive read personal:/notes/brief.md --max-bytes 16384

# 5. Git-like local workspace workflow
mkdir -p ./datasets && cd ./datasets
agentdrive workspace bind gemini-2tb:/datasets
agentdrive workspace pull
# ... edit or generate files locally ...
agentdrive workspace status
agentdrive workspace diff
agentdrive workspace push --dry-run
agentdrive workspace push

# 6. Run as an MCP server (stdio)
agentdrive mcp
```

## Documentation

- Architecture & safety invariants: [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md)
- Agent skill for Claude Code / Codex / Antigravity / Gemini CLI: [skills/agentdrive/SKILL.md](skills/agentdrive/SKILL.md)
