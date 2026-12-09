# agentdrive

[![Go](https://img.shields.io/badge/Go-1.26+-00ADD8?style=flat-square&logo=go&logoColor=white)](go.mod)
[![License: MIT](https://img.shields.io/badge/License-MIT-111111?style=flat-square)](LICENSE)
[![MCP: 18 tools](https://img.shields.io/badge/MCP-18%20tools-2563EB?style=flat-square)](docs/MCP_COMPARISON.md#complete-agentdrive-mcp-tool-surface-18-tools-over-stdio)
[![Website](https://img.shields.io/badge/Website-agentdrive-111111?style=flat-square)](https://cheese-zj.github.io/agentdrive/)

A local-first replacement for the archived official `@modelcontextprotocol/server-gdrive`, shipping an 18-tool Google Drive MCP server, JSON CLI, 6-tab terminal UI, and zero-kext macOS and Linux mounts in one repository. Put bundled 2 TB–30 TB Google Drive storage (Google AI / Gemini / Google One plans) to work with Claude Code, Codex, Cursor, Antigravity, and Gemini CLI without search storms, kernel extensions, or risking personal files.

<p align="center">
  <img src="assets/tui-showcase.gif" alt="agentdrive interactive terminal UI: guided Google Drive onboarding with live OAuth Downloads radar, Explorer, storage treemap, 1-click dedupe with rollback, and fuzzy Ctrl+K palette" width="900">
</p>

<p align="center">

[Interactive showcase site](https://cheese-zj.github.io/agentdrive/) · [Full comparison vs Official MCP](docs/MCP_COMPARISON.md) · [Promo video (MP4)](assets/showcase.mp4)

</p>

## Why Not the Official Google Drive MCP (or `rclone`)?

| Dimension | `agentdrive` | `@modelcontextprotocol/server-gdrive` | Google Preview Remote MCP (`drivemcp.googleapis.com`) | `rclone` / Drive for desktop |
|---|---|---|---|---|
| **Status** | Active (MIT licence) | Archived and deprecated on npm | Google Workspace Developer Preview | Active (MIT / proprietary) |
| **MCP tools** | 18 stdio tools + 2 Agent Skills | Read-only (1 search tool + resource read) | 8 core file tools + preview collaboration tools | 0 (POSIX syscalls only) |
| **Local SQLite index** | Yes (Changes API incremental sync, zero CGo) | No (live API call per request) | No (live API call per request) | No (recursive `find`/`rg` triggers download storms) |
| **Default isolation (`drive.file`)** | Isolated `AgentDrive/` folder + local `ro`/`rw` gate | Read-only (`drive.readonly`) | Granted OAuth scope + host elicitation | Live Drive access; `rm -rf` hits cloud directly |
| **Rollback safety** | Strict `plan.json` dry-run, atomic rollback journal, trash-only deletes | None | None | Manual `mv`/`rm` loops, no atomic undo |
| **Multi-account 2–30 TB pooling** | Named profiles (`personal`, `gemini-2tb`, `work`) under one OAuth client | Single account | Single account per config | Separate mount per account or remote |
| **Git-like workspace (`pull`/`diff`/`push`)** | Yes (`--max-size` guard, offline diff, MD5 conflict check) | No | Single-file download / create | Direct POSIX I/O, no diff or conflict guard |
| **Desktop mounts** | macOS File Provider (`--native`) + macOS/Linux WebDAV (read-only default) | None | None | FUSE / VFS / CloudStorage mount |
| **Terminal UI & onboarding** | 6-tab terminal UI, storage treemap, live `~/Downloads` OAuth scan | None | None | None |

See [docs/MCP_COMPARISON.md](docs/MCP_COMPARISON.md) for the full technical comparison, migration notes, and all 18 MCP tool definitions.

## Quick Start: Wire Into Your AI Agent

### 1. Install

```bash
# Install prebuilt static binary (macOS & Linux, arm64 & amd64)
curl -fsSL https://cheese-zj.github.io/agentdrive/install.sh | sh

# Or build from source with Go 1.26+
go install github.com/cheese-zj/agentdrive/cmd/agentdrive@latest

# Or clone to include the optional interactive terminal UI (requires Node 24+)
git clone https://github.com/cheese-zj/agentdrive.git
cd agentdrive
make build
npm --prefix tui install
```

### 2. Connect Google Drive (~2-Minute One-Time Private OAuth)

Use one private Google Cloud Desktop App OAuth client across all of your Google accounts (no third-party token broker, no CASA audit, no shared rate limits):

```bash
# Option A: Guided in-TUI setup wizard with live ~/Downloads JSON radar
agentdrive tui --setup

# Option B: Guided CLI setup + account logins
agentdrive auth setup
agentdrive auth login personal                   # isolated AgentDrive/ folder (drive.file)
agentdrive auth login gemini-2tb                 # connect additional 2–30 TB accounts
agentdrive auth login work --mode readonly       # optional read-only access to an existing Drive
```

### 3. Add `agentdrive` to Your Coding Agent

**Claude Code:**

```bash
claude mcp add agentdrive -- agentdrive mcp
```

**Cursor / Claude Desktop (MCP JSON config):**

```json
{
  "mcpServers": {
    "agentdrive": {
      "command": "agentdrive",
      "args": ["mcp"]
    }
  }
}
```

**Codex CLI (`~/.codex/config.toml`):**

```toml
[mcp_servers.agentdrive]
command = "agentdrive"
args = ["mcp"]
```

**Companion Agent Skills (`skills/`):**

```bash
npx skills add cheese-zj/agentdrive
```

This installs both [skills/agentdrive/SKILL.md](skills/agentdrive/SKILL.md) (index-first search, bounded reads, Git-like workspaces) and [skills/agentdrive-organizer/SKILL.md](skills/agentdrive-organizer/SKILL.md) (4-stage `Scout -> Taxonomist -> Verifier -> Executor` Drive reorganisation protocol).

## Try the Offline Demo in 10 Seconds (Zero OAuth)

Test the SQLite index, audit report, declarative organiser, and TUI locally before connecting a real Google account:

```bash
agentdrive demo seed /tmp/agentdrive-demo --scenario hard

export AGENTDRIVE_CONFIG_DIR="/tmp/agentdrive-demo/config"
export AGENTDRIVE_DATA_DIR="/tmp/agentdrive-demo/data"
export AGENTDRIVE_MOCK_DIR="/tmp/agentdrive-demo/mock"

agentdrive accounts
agentdrive audit personal:/
agentdrive tree personal:/
agentdrive tui
```

You can also run `agentdrive tui` directly and press `d` on the Welcome screen to seed and open the offline `hard` sandbox with zero shell setup.

## What Ships in One Binary + Terminal UI

- **18-Tool Stdio MCP Server (`agentdrive mcp`):** JSON-RPC 2.0 (`protocolVersion: "2024-11-05"`) with per-account `ro`/`rw` write guards and structured JSON output:
  - *Account & Index:* `drive_accounts`, `drive_sync`, `drive_ls`, `drive_tree`, `drive_stat`
  - *Search & Read:* `drive_search` (server-side full-text or offline SQLite `--local`), `drive_read` (bounded byte reads + automatic Docs/Sheets/Slides export)
  - *Direct Writes (`rw` gate, trash-only):* `drive_mkdir`, `drive_upload`, `drive_trash`
  - *Git-Like Workspace:* `drive_workspace_pull`, `drive_workspace_status`, `drive_workspace_diff`, `drive_workspace_push`
  - *Audit & Reorganise:* `drive_audit`, `drive_plan_validate`, `drive_plan_apply`, `drive_plan_rollback`
- **Isolated by Default (`drive.file`):** Default `agent-disk` mode confines agents to an app-created `AgentDrive/` folder so personal files remain invisible. Opt-in `readonly` (`drive.readonly`) and `full` (`drive`) modes reuse the exact same OAuth client.
- **Local SQLite Metadata Index (Zero CGo):** Uses pure-Go `modernc.org/sqlite` (WAL mode) kept current via Google Drive's incremental Changes API. `tree`, `ls`, `stat`, `audit`, and offline filename search run locally in milliseconds with zero blob downloads.
- **Interactive 6-Tab Terminal UI (`agentdrive tui`):** Built-in terminal workspace with a fuzzy `Ctrl+K` command palette across six tabs:
  1. `Explorer`: multi-account browser with live Google Doc Markdown preview, upload, download, mkdir, rename, move, and trash.
  2. `Treemap`: visual storage treemap computed directly from SQLite metadata.
  3. `Dedupe & Plan`: 1-click duplicate and empty-folder cleanup compiler, dry-run preview, apply, and rollback studio.
  4. `Mount & Sync`: mount and workspace control centre to start and stop macOS File Provider or macOS/Linux WebDAV mounts and inspect workspace diffs and pushes.
  5. `Search`: instant multi-account SQLite filename search and server-side full-text search with direct jump.
  6. `Setup`: guided onboarding studio with a live `~/Downloads` OAuth JSON scanner (`auth scan`), browser login, and copyable MCP configs.

| Guided Setup Studio & OAuth Radar | Explorer & Live Google Doc Preview |
|---|---|
| ![Guided Setup Studio with live Downloads OAuth radar](assets/screenshot-onboarding.png) | ![Multi-account Explorer with live Google Doc Markdown preview](assets/screenshot-explorer.png) |
| **DaisyDisk Storage Treemap** | **Dedupe, Plan Review & 1-Click Rollback** |
| ![DaisyDisk storage treemap over local SQLite metadata](assets/screenshot-treemap.png) | ![1-click dedupe plan review and rollback studio](assets/screenshot-dedupe.png) |

- **Declarative Drive Organiser + Atomic Rollback (`audit` + `plan`):** Compiles `mkdir`, `move`, `trash_duplicate`, and `trash_empty_folder` actions into `plan.json`. Enforces strict JSON decoding (`DisallowUnknownFields`), offline validation (`plan validate`), `--dry-run` simulation, and atomic rollback journals (`plan rollback`).
- **Git-Like Local Workspaces (`workspace bind / pull / status / diff / push`):** Materialise selected remote folders locally so agents and developers can run `python`, `duckdb`, `rg`, or `ffmpeg` on real files. Enforces `--max-size` caps (250 MB default), offline unified diffs, MD5/modified-time conflict checks before push, default `.agentdriveignore` exclusions, and trash-only deletes.
- **Zero-Kext macOS & Linux Mounts (`agentdrive mount`):** Read-only by default (pass `--read-write` explicitly; deletes stay trash-only):
  - *Native macOS File Provider (`--native`):* Compiles and ad-hoc signs an embedded Swift extension (`~/Applications/AgentDrive.app`) that registers each account under Finder Locations (`~/Library/CloudStorage`) backed by an authenticated localhost HTTP bridge.
  - *Loopback WebDAV on macOS & Linux (`--mount-point`):* Serves all accounts over `127.0.0.1` with SQLite-backed `PROPFIND`/`HEAD`, a RAM and persistent disk cache (default 2 GB), 4 MB aligned byte-range streaming with read-ahead prefetching, automatic Docs/Sheets/Slides export (`.md`/`.csv`/`.txt`), Spotlight/AppleDouble junk filtering, and a download-storm guard (`--storm-limit` / `--block-storms`). On macOS it mounts via `mount_webdav`; on Linux it detects `gio mount dav://...` (user-space GVfs) or `mount.davfs` and cleans up on `Ctrl+C`.

## Architecture Overview

```mermaid
flowchart LR
  subgraph Callers["AI Agents & Humans"]
    Agents["AI Agents (Claude Code / Cursor / Codex / Antigravity / Gemini CLI)"]
    Humans["Humans (CLI / 6-Tab TUI / Finder & Linux)"]
  end

  subgraph Interfaces["agentdrive Interfaces"]
    MCP["18-Tool Stdio MCP Server (agentdrive mcp)"]
    CLI["JSON CLI + 6-Tab TUI (agentdrive / agentdrive tui)"]
    Mount["macOS File Provider (--native) + WebDAV Mount"]
  end

  subgraph Core["Local SQLite Index & Safety Gates"]
    SQLite["Local SQLite Index (Zero CGo, WAL Mode)"]
    Scope["drive.file Isolation + Local ro/rw Gate"]
    Planner["Strict plan.json (DisallowUnknownFields) + Rollback Journal"]
    Workspace["Git-Like Workspace Diff + MD5 Conflict Check"]
    Cache["3-Tier RAM/Disk Cache + 429 Storm Guard"]
  end

  subgraph Google["Google Drive v3 (Multi-Account)"]
    API["Changes API & Media API (personal / gemini-2tb / work)"]
  end

  Agents --> MCP
  Agents --> CLI
  Humans --> CLI
  Humans --> Mount

  MCP --> SQLite
  MCP --> Scope
  MCP --> Planner
  MCP --> Workspace

  CLI --> SQLite
  CLI --> Scope
  CLI --> Planner
  CLI --> Workspace

  Mount --> SQLite
  Mount --> Scope
  Mount --> Cache

  SQLite <--> API
  Scope --> API
  Planner --> API
  Workspace <--> API
  Cache <--> API
```

## Clean-Room Evaluation Numbers

Two rounds of clean-room evaluation ran fresh isolated subagents (zero prior conversation context, zero Go source inspection) against seeded Drive sandboxes. Round 2 targeted the `hard` sandbox (`23` items including a `420 MB` duplicate `.mov`, nested duplicate receipts, colliding `budget.csv` files, untitled Docs/Sheets, and `4` empty or legacy folders):

| Metric | Round 1 (Baseline, `messy`) | Round 2 (Upgraded, `hard`) |
|---|---|---|
| Metadata discovery calls (Stage 1) | 12+ `ls` calls + 4 schema probes | **4 local calls** (`accounts`, `tree`, `audit`) |
| Oversized video downloaded | 0 B | **0 B** (of 420 MB `.mov`) |
| Duplicate storage reclaimed | 232 B | **440,402,228 B (420 MB)** |
| `plan rollback --dry-run` parity | 0/13 created folders predicted | **34/34 exact 1-for-1 fidelity** |
| Unknown JSON key handling | Silently passed and moved to `/` | **Rejected cleanly (`DisallowUnknownFields`, exit 1)** |

Read the full methodology and all 12 metrics in [demos/meta-organizer/EVALUATION.md](demos/meta-organizer/EVALUATION.md).

## Honest Trade-Offs

- **One-time BYO OAuth setup (~2 minutes):** You create one private Google Cloud Desktop App OAuth client (guided by `agentdrive tui --setup` or `agentdrive auth setup` with live `~/Downloads` detection). Once imported, that single client authenticates every Google account you connect, with no third-party token broker, CASA audit, or shared API quota.
- **Optional TUI requires Node 24+:** `agentdrive tui` runs on the `tui` (`0.4.1`) package and requires Node 24+. The Go CLI and 18-tool stdio MCP server are standalone with no Node or CGo dependency.
- **Native File Provider is macOS-only:** `agentdrive mount --native` compiles an embedded Swift extension locally using Xcode Command Line Tools (`swiftc`) into `~/Applications/AgentDrive.app`. On Linux, use `agentdrive mount` (GVfs `gio mount`, `mount.davfs`, or loopback WebDAV), CLI, or MCP server.
- **Headless Linux OAuth:** When `DISPLAY` and `WAYLAND_DISPLAY` are unset (SSH/containers), `agentdrive auth login` prints the Google sign-in URL plus an `ssh -L` port-forwarding command instead of attempting to open a local browser.
- **Metadata-only SQLite index and read-only Workspace exports:** SQLite stores paths, sizes, MD5 hashes, MIME types, and timestamps rather than full file bodies; full-text search delegates to Google Drive's server-side search API. Native Google Docs, Sheets, and Slides export read-only to Markdown, CSV, and plain text.

## Documentation & Skills

- Architecture, SQLite schema, and safety invariants: [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md)
- Comparison vs Official MCP, Google Preview MCP, and `rclone`: [docs/MCP_COMPARISON.md](docs/MCP_COMPARISON.md)
- Launch kit and copy guidelines: [docs/LAUNCH_KIT.md](docs/LAUNCH_KIT.md)
- Core agent skill: [skills/agentdrive/SKILL.md](skills/agentdrive/SKILL.md)
- Meta-prompting Drive organiser playbook: [skills/agentdrive-organizer/SKILL.md](skills/agentdrive-organizer/SKILL.md)
- Meta-organiser demo walkthrough: [demos/meta-organizer/README.md](demos/meta-organizer/README.md)
- Clean-room multi-agent evaluation report: [demos/meta-organizer/EVALUATION.md](demos/meta-organizer/EVALUATION.md)
