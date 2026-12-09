# agentdrive

[![Go](https://img.shields.io/badge/Go-1.26+-00ADD8?style=flat-square&logo=go&logoColor=white)](go.mod)
[![License: MIT](https://img.shields.io/badge/License-MIT-111111?style=flat-square)](LICENSE)
[![MCP: 18 tools](https://img.shields.io/badge/MCP-18%20tools-2563EB?style=flat-square)](docs/MCP_COMPARISON.md#complete-agentdrive-mcp-tool-surface-18-tools-over-stdio)
[![Website](https://img.shields.io/badge/Website-agentdrive-111111?style=flat-square)](https://cheese-zj.github.io/agentdrive/)

A local-first replacement for the archived official `@modelcontextprotocol/server-gdrive`, shipping an 18-tool Google Drive MCP server, JSON CLI, standalone native 4-tab analytical & onboarding terminal UI (zero Node.js required), and zero-kext macOS and Linux mounts. Put bundled 2 TB–30 TB Google Drive storage (Google AI / Gemini / Google One plans) to work with Claude Code, Codex, Cursor, Antigravity, and Gemini CLI without search storms, kernel extensions, or risking personal files.

<p align="center">
  <img src="assets/tui-showcase.gif" alt="agentdrive standalone 4-tab terminal UI: pooled Overview health and staleness analytics, uncapped DaisyDisk storage treemap, 6-category Hygiene and Plans studio with 1-click rollback, guided Setup and Health with live OAuth Downloads radar, and Ctrl+F filter / Ctrl+K palette" width="900">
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
| **Multi-account 2–30 TB pooling** | Named profiles (`personal`, `gemini-2tb`, `work`) under one OAuth client + pooled `audit --all` analytics | Single account | Single account per config | Separate mount per account or remote |
| **Git-like workspace (`pull`/`diff`/`push`)** | Yes (`--max-size` guard, offline diff, MD5 conflict check) | No | Single-file download / create | Direct POSIX I/O, no diff or conflict guard |
| **Desktop mounts** | macOS File Provider (`--native`, zero Apple Developer licence) + macOS/Linux WebDAV (`mount status`, read-only default) | None | None | FUSE / VFS / CloudStorage mount |
| **Terminal UI & onboarding** | Standalone native 4-tab analytical & onboarding TUI (zero Node.js): pooled health overview, uncapped treemap, hygiene/rollback studio, live `~/Downloads` OAuth radar | None | None | None |

See [docs/MCP_COMPARISON.md](docs/MCP_COMPARISON.md) for the full technical comparison, migration notes, and all 18 MCP tool definitions.

## Quick Start: Wire Into Your AI Agent

### 1. Install

```bash
# Recommended: install prebuilt native binaries for BOTH agentdrive (CLI, 18-tool MCP, mount)
# and agentdrive-tui (~4.6 MB standalone native TUI, zero Node.js required, ~97 ms startup)
# Supports macOS & Linux (arm64 & amd64) with zero Apple Developer licence needed
curl -fsSL https://cheese-zj.github.io/agentdrive/install.sh | sh

# Or install the standalone Go CLI & MCP server only (use curl | sh above for bundled agentdrive-tui)
go install github.com/cheese-zj/agentdrive/cmd/agentdrive@latest

# Or build & install both binaries from source (Go 1.26+; Node.js 24+ only needed for TUI builds)
git clone https://github.com/cheese-zj/agentdrive.git
cd agentdrive
npm --prefix tui install
make build-all   # or `make install` to install bin/agentdrive and bin/agentdrive-tui onto PATH
```

### 2. Connect Google Drive (~2-Minute One-Time Private OAuth)

Use one private Google Cloud Desktop App OAuth client across all of your Google accounts (no third-party token broker, no CASA audit, no shared rate limits):

```bash
# Option A: Guided in-TUI setup wizard with live ~/Downloads JSON radar
agentdrive tui --setup

# Option B: Guided CLI setup + account logins + live readiness diagnostics
agentdrive auth setup
agentdrive auth login personal                   # isolated AgentDrive/ folder (drive.file)
agentdrive auth login gemini-2tb                 # connect additional 2–30 TB accounts
agentdrive auth login work --mode readonly       # optional read-only access to an existing Drive
agentdrive auth doctor --verify                  # verify tokens, PATH, and mount readiness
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

**Companion Agent Skills (`skills/`) & MCP Readiness:**

```bash
npx skills add cheese-zj/agentdrive
```

This installs both [skills/agentdrive/SKILL.md](skills/agentdrive/SKILL.md) (index-first search, bounded reads, Git-like workspaces) and [skills/agentdrive-organizer/SKILL.md](skills/agentdrive-organizer/SKILL.md) (4-stage `Scout -> Taxonomist -> Verifier -> Executor` Drive reorganisation protocol). Tab 4 (`4 Setup & Health`) in `agentdrive tui` also runs a live stdio MCP probe (verifying all 18 tools), checks `PATH`, and prints copyable snippets for Claude Code, Cursor / Claude Desktop, Codex CLI, Gemini CLI, and Antigravity.

## Try the Offline Demo in 10 Seconds (Zero OAuth)

Test the SQLite index, pooled multi-account audit, declarative organiser, and standalone native TUI locally before connecting a real Google account:

```bash
agentdrive demo seed /tmp/agentdrive-demo --scenario hard

export AGENTDRIVE_CONFIG_DIR="/tmp/agentdrive-demo/config"
export AGENTDRIVE_DATA_DIR="/tmp/agentdrive-demo/data"
export AGENTDRIVE_MOCK_DIR="/tmp/agentdrive-demo/mock"

agentdrive accounts
agentdrive audit --all
agentdrive audit personal:/
agentdrive tree personal:/ --limit 0
agentdrive tui
```

You can also run `agentdrive tui` directly and press `d` on the Welcome screen to seed and open the offline `hard` sandbox with zero shell setup.

## What Ships in Two Native Binaries (`agentdrive` + `agentdrive-tui`)

- **18-Tool Stdio MCP Server (`agentdrive mcp`):** JSON-RPC 2.0 (`protocolVersion: "2024-11-05"`) with per-account `ro`/`rw` write guards and structured JSON output:
  - *Account & Index:* `drive_accounts`, `drive_sync`, `drive_ls`, `drive_tree`, `drive_stat`
  - *Search & Read:* `drive_search` (server-side full-text or offline SQLite `--local`), `drive_read` (bounded byte reads + automatic Docs/Sheets/Slides export)
  - *Direct Writes (`rw` gate, trash-only):* `drive_mkdir`, `drive_upload`, `drive_trash`
  - *Git-Like Workspace:* `drive_workspace_pull`, `drive_workspace_status`, `drive_workspace_diff`, `drive_workspace_push`
  - *Audit & Reorganise:* `drive_audit`, `drive_plan_validate`, `drive_plan_apply`, `drive_plan_rollback`
- **Isolated by Default (`drive.file`):** Default `agent-disk` mode confines agents to an app-created `AgentDrive/` folder so personal files remain invisible. Opt-in `readonly` (`drive.readonly`) and `full` (`drive`) modes reuse the exact same OAuth client.
- **Local SQLite Metadata Index & Pooled Analytics (Zero CGo):** Uses pure-Go `modernc.org/sqlite` (WAL mode) kept current via Google Drive's incremental Changes API. `tree --limit 0` (uncapped `parent_id`-tagged trees), `ls`, `stat`, `audit [target]`, pooled `audit --all`, and offline filename search run locally in milliseconds with zero blob downloads. Audits compute a composite **Drive Health & Agent-Readiness Score (`0–100`, grade `A`–`F`)**, quota/trash breakdown, `age_buckets`, `stale_largest`, `shared_largest`, sharing/ownership counts, and cross-account MD5 duplicates.
- **Refocused 4-Tab Analytical & Onboarding Terminal UI (`agentdrive tui` / `agentdrive-tui`):** Compiled into a standalone ~4.6 MB native executable using Vercel Labs `scriptc` (100% static coverage, ~97 ms startup, zero Node.js required at runtime). Because `agentdrive mount` already mounts Google Drive onto macOS Finder and Linux filesystems, the TUI focuses on onboarding, health diagnostics, and instant cross-account analytics instead of duplicating a file manager. Includes a global **`Ctrl+F` Analytical Filter** modal (debounced async local/remote search plus category, size, shared, and clutter filter pills), a fuzzy **`Ctrl+K` Command Palette**, and an opt-in `--agent` flag (off by default for safety) across four tabs:
  1. **`1 Overview`:** Pooled multi-account storage (`All Accounts` plus per-account switcher `a`), Drive vs Trash vs Gmail/Photos quota breakdown, composite Drive Health & Agent-Readiness Score (`A`–`F`), storage-by-category chart, file age/staleness histogram (`<30d` to `>2y`), sharing/ownership exposure, and top largest/stale/shared highlights.
  2. **`2 Treemap`:** Uncapped (`--limit 0`, `parent_id`-keyed) DaisyDisk-style visual storage map with `Bytes` vs `Item Count` toggle (`m` reveals 0-byte Google Docs/Sheets/Slides), hover inspector, Reveal in Mounted Folder (`f`), Open in Drive Web (`O`), and on-demand preview (`v`).
  3. **`3 Hygiene & Plans`:** Audit triage across 6 categories (**Exact Duplicates** showing both *Victim* and *Keeper* paths plus **Cross-Account Duplicates**, **Clutter**, **Name Collisions**, **Root Loose Files**, **Empty Folders**, **Stale >1y**), 1-click plan compiler (`g`), full validation errors/warnings, dry-run/apply, and an interactive **Rollback Journal Picker**.
  4. **`4 Setup & Health`:** 4-stage guided OAuth onboarding studio (live `~/Downloads` candidate radar & selector, `--no-browser` / `--root-folder` options, Testing vs Published clarity), live `auth doctor` diagnostics (`--verify` live token refresh check), **Account Manager** (`set-default`, `ro`/`rw` toggle, remove with SQLite index purge), **OS Mount Setup & External Status** (`mount status` detecting external WebDAV & macOS File Provider domains without killing mounts on exit), and **Agents & MCP Readiness** (live stdio MCP probe showing 18 tools, `PATH` check, Agent Skills install, and snippets for Claude Code, Cursor/Claude Desktop, Codex CLI, Gemini CLI, and Antigravity).

| Pooled Multi-Account Overview (`1 Overview`) | Uncapped Multi-Level Treemap (`2 Treemap`) |
|---|---|
| ![Pooled 9 TB Google Drive overview with health grade, categories, and staleness](assets/screenshot-overview.png) | ![Multi-level DaisyDisk storage treemap over local SQLite metadata](assets/screenshot-treemap.png) |
| **Hygiene, Plan Validation & Rollback Studio (`3 Hygiene & Plans`)** | **Guided Setup & Health Studio (`4 Setup & Health`)** |
| ![Intra-account and cross-account duplicate review with validated plan and 1-click undo](assets/screenshot-dedupe.png) | ![Guided Setup Studio with live Downloads OAuth radar](assets/screenshot-onboarding.png) |

- **Declarative Drive Organiser + Atomic Rollback (`audit` + `plan`):** Compiles `mkdir`, `move`, `trash_duplicate`, and `trash_empty_folder` actions into `plan.json`. Enforces strict JSON decoding (`DisallowUnknownFields`), offline validation (`plan validate`), `--dry-run` simulation, and atomic rollback journals (`plan rollback`). Complete `--json` support spans `audit --all`, `account set-default/set-access/remove` (with SQLite purge), `auth doctor`, and `mount status/native-status/native-remove`.
- **Git-Like Local Workspaces (`workspace bind / pull / status / diff / push`):** Materialise selected remote folders locally so agents and developers can run `python`, `duckdb`, `rg`, or `ffmpeg` on real files. Enforces `--max-size` caps (250 MB default), offline unified diffs, MD5/modified-time conflict checks before push, default `.agentdriveignore` exclusions, and trash-only deletes.
- **Zero-Kext macOS & Linux Mounts (`agentdrive mount`):** Read-only by default (pass `--read-write` explicitly; deletes stay trash-only), with zero Apple Developer licence or notarisation needed and cross-platform `agentdrive mount status [--json]` inspection:
  - *Native macOS File Provider (`--native`):* Compiles and ad-hoc signs an embedded Swift extension locally via Xcode Command Line Tools (`swiftc`) into `~/Applications/AgentDrive.app`, registering each account under Finder Locations (`~/Library/CloudStorage`) backed by an authenticated localhost HTTP bridge.
  - *Loopback WebDAV on macOS & Linux (`--mount-point`):* Serves all accounts over `127.0.0.1` with zero signing needed, SQLite-backed `PROPFIND`/`HEAD`, a RAM and persistent disk cache (default 2 GB), 4 MB aligned byte-range streaming with read-ahead prefetching, automatic Docs/Sheets/Slides export (`.md`/`.csv`/`.txt`), Spotlight/AppleDouble junk filtering, and a download-storm guard (`--storm-limit` / `--block-storms`). On macOS it mounts via `mount_webdav`; on Linux it detects user-space GVfs (`gio mount dav://...`) or `mount.davfs` and cleans up on `Ctrl+C`.

## Architecture Overview

```mermaid
flowchart LR
  subgraph Callers["AI Agents & Humans"]
    Agents["AI Agents (Claude Code / Cursor / Codex / Antigravity / Gemini CLI)"]
    Humans["Humans (CLI / 4-Tab Native TUI / Finder & Linux)"]
  end

  subgraph Interfaces["agentdrive Interfaces"]
    MCP["18-Tool Stdio MCP Server (agentdrive mcp)"]
    CLI["JSON CLI + 4-Tab Native TUI (agentdrive / agentdrive-tui)"]
    Mount["macOS File Provider (--native) + macOS/Linux WebDAV Mount"]
  end

  subgraph Core["Local SQLite Index & Safety Gates"]
    SQLite["Local SQLite Index (Zero CGo, WAL Mode) + Pooled Audit"]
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

## Honest Trade-Offs

- **One-time BYO OAuth setup (~2 minutes):** You create one private Google Cloud Desktop App OAuth client (guided by `agentdrive tui --setup` or `agentdrive auth setup` with live `~/Downloads` detection). Once imported, that single client authenticates every Google account you connect, with no third-party token broker, CASA audit, or shared API quota.
- **Zero Node.js runtime for release binaries (Node 24+ only for TUI source builds):** Installing via `curl | sh` bundles `agentdrive-tui` as a standalone ~4.6 MB native binary compiled with `scriptc` (zero Node.js required at runtime). `go install` ships only the standalone Go CLI and 18-tool MCP server; Node.js 24+ is only needed if you develop or build the TUI from a cloned repository (`npm --prefix tui install && make build-tui`).
- **Zero Apple Developer licence or notarisation needed (Native File Provider is macOS-only):** Terminal installs bypass macOS quarantine, WebDAV requires zero code signing, and `agentdrive mount --native` compiles and ad-hoc signs the embedded Swift extension locally using Xcode Command Line Tools (`swiftc`) into `~/Applications/AgentDrive.app`. On Linux, use `agentdrive mount` (GVfs `gio mount`, `mount.davfs`, or loopback WebDAV), CLI, or MCP server.
- **Headless Linux OAuth:** When `DISPLAY` and `WAYLAND_DISPLAY` are unset (SSH/containers), `agentdrive auth login` prints the Google sign-in URL plus an `ssh -L` port-forwarding command instead of attempting to open a local browser.
- **Metadata-only SQLite index and read-only Workspace exports:** SQLite stores paths, sizes, MD5 hashes, MIME types, and timestamps rather than full file bodies; full-text search delegates to Google Drive's server-side search API, while offline `--local` search matches filenames locally in SQLite. Native Google Docs, Sheets, and Slides export read-only to Markdown, CSV, and plain text.

## Documentation & Skills

- Architecture, SQLite schema, and safety invariants: [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md)
- Comparison vs Official MCP, Google Preview MCP, and `rclone`: [docs/MCP_COMPARISON.md](docs/MCP_COMPARISON.md)
- Launch kit and copy guidelines: [docs/LAUNCH_KIT.md](docs/LAUNCH_KIT.md)
- Core agent skill: [skills/agentdrive/SKILL.md](skills/agentdrive/SKILL.md)
- Meta-prompting Drive organiser playbook: [skills/agentdrive-organizer/SKILL.md](skills/agentdrive-organizer/SKILL.md)
- Meta-organiser demo walkthrough: [demos/meta-organizer/README.md](demos/meta-organizer/README.md)
