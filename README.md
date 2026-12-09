# bayfs

[![Go](https://img.shields.io/badge/Go-1.26+-00ADD8?style=flat-square&logo=go&logoColor=white)](go.mod)
[![License: MIT](https://img.shields.io/badge/License-MIT-111111?style=flat-square)](LICENSE)
[![MCP: 18 tools](https://img.shields.io/badge/MCP-18%20tools-2563EB?style=flat-square)](docs/MCP_COMPARISON.md#complete-bayfs-mcp-tool-surface-18-tools-over-stdio)
[![Website](https://img.shields.io/badge/Website-bayfs.app-111111?style=flat-square)](https://bayfs.app/)

**Turn your 2–30 TB Google Drive into a local-first NAS for any Mac or Linux machine — and your AI coding agents.**

`bayfs` pools personal, Gemini / Google One, and work Google Drive accounts into one cached, mountable filesystem with a local SQLite metadata index, a standalone 4-tab terminal UI (storage treemap, pooled health analytics, 1-click rollback), and an 18-tool stdio MCP server for Claude Code, Cursor, Codex, Antigravity, and Gemini CLI.

<p align="center">
  <img src="assets/tui-showcase.gif" alt="bayfs 4-tab terminal UI: pooled 9 TB Overview health and staleness analytics, multi-level DaisyDisk storage treemap, Hygiene and Plans studio with 1-click rollback, guided OAuth setup radar, and instant Ctrl+F search" width="900">
</p>

<p align="center">

[bayfs.app](https://bayfs.app/) · [Comparison vs NAS, rclone & Official MCP](docs/MCP_COMPARISON.md) · [Promo video (MP4)](assets/showcase.mp4) · [15s Launch Cut (MP4)](assets/bayfs-launch-15s.mp4)

</p>

## Why bayfs?

Many developers already pay for 2 TB to 30 TB of Google Drive bundled with Google AI / Gemini or Google One plans, yet have no good way to use that storage across their laptops, Linux servers, and coding agents:

- **Dedicated home NAS (Synology / TrueNAS):** Requires $500+ in hardware, disks, and VPN/LAN setup, and still exposes no MCP tools or rollback safety for AI agents.
- **Raw mounts (`rclone mount`, Google Drive for desktop):** Coding agents instinctively run recursive `find` and `rg`, triggering slow cloud download storms and API rate limits. A live read-write mount also lets `rm -rf` hit cloud files directly with no diff or undo.
- **Archived `@modelcontextprotocol/server-gdrive`:** Deprecated and read-only, single account, live API call on every request, no desktop mounts.

| Dimension | `bayfs` | Home NAS | `rclone` / Drive Desktop | Archived Drive MCP |
|---|---|---|---|---|
| **Storage** | Pool your existing 2–30 TB Google Drives | $500+ box, hard drives & power | Existing Drive | Single account |
| **Any-machine mount** | Native macOS Finder (`--native`) + macOS/Linux WebDAV | SMB / NFS over LAN or VPN | Slow network scans | None |
| **AI agent tools** | 18 stdio MCP tools + JSON CLI + 2 Agent Skills | None | None | Read-only (archived) |
| **Search & audit** | Local SQLite Changes API index (zero download storms) | Live network traversal | Recursive scans pull blobs | Live API per call |
| **Safety & undo** | Isolated `BayFS/` sandbox, Git-like workspaces, 1-click rollback | Direct deletes | Direct deletes | Read-only |
| **Terminal UI** | Standalone native 4-tab TUI (pooled overview, DaisyDisk treemap, hygiene/undo, setup) | Web UI | None | None |

See [docs/MCP_COMPARISON.md](docs/MCP_COMPARISON.md) for the full technical comparison, migration notes, and all 18 MCP tool definitions.

## Quick Start

### 1. Install (macOS & Linux, Zero Go or Node.js Required)

```bash
# Recommended: installs prebuilt native binaries for bayfs (CLI, mount, 18-tool MCP) and bayfs-tui
curl -fsSL https://bayfs.app/install.sh | sh

# Or install the Go CLI & MCP server only
go install github.com/cheese-zj/bayfs/cmd/bayfs@latest

# Or build both binaries from source (Go 1.26+; Node.js 24+ only for building the TUI)
git clone https://github.com/cheese-zj/bayfs.git
cd bayfs
npm --prefix tui install
make build-all   # or `make install`
```

### 2. Try the Built-In 9 TB Offline Demo in 10 Seconds (Zero OAuth)

Explore the pooled 9 TB 3-account NAS overview, multi-level DaisyDisk treemap, duplicate cleanup, and 1-click rollback locally before connecting a real Google account:

```bash
bayfs tui
# Press 'd' on the Welcome screen to load the built-in 9 TB showcase sandbox!
```

Or seed it from the CLI:

```bash
D=/tmp/bayfs-demo && bayfs demo seed "$D"
export BAYFS_CONFIG_DIR="$D/config" BAYFS_DATA_DIR="$D/data" BAYFS_MOCK_DIR="$D/mock"
bayfs audit --all
bayfs tui
```

### 3. Connect Your Google Drives (~2-Minute One-Time Private OAuth)

One private Google Cloud Desktop App OAuth client authenticates all of your personal, studio, and work accounts with no third-party token broker, no CASA audit, and no shared rate limits:

```bash
# Guided terminal wizard with live ~/Downloads OAuth JSON radar
bayfs tui --setup

# Or via CLI
bayfs auth setup
bayfs auth login personal                   # isolated BayFS/ folder (drive.file)
bayfs auth login studio-5tb                 # pool additional 2–30 TB accounts
bayfs auth login work --mode readonly       # optional read-only access to an existing Drive
bayfs auth doctor --verify                  # verify tokens, PATH, and mount readiness
```

### 4. Mount on Any Mac or Linux Machine

```bash
# macOS: native Finder Locations mount (~/Library/CloudStorage, zero kernel extensions, zero Apple Developer licence)
bayfs mount --all --native

# Linux & macOS: kext-free loopback WebDAV mount with local cache and automatic Docs export
bayfs mount --all --mount-point ~/Drives/bayfs
```

Mounts are **read-only by default** (pass `--read-write` explicitly when needed; deletes always move to Google Drive Trash).

### 5. Wire Into Your AI Coding Agent

**Claude Code:**

```bash
claude mcp add bayfs -- bayfs mcp
```

**Cursor / Claude Desktop (`~/.cursor/mcp.json` or `claude_desktop_config.json`):**

```json
{
  "mcpServers": {
    "bayfs": {
      "command": "bayfs",
      "args": ["mcp"]
    }
  }
}
```

**Codex CLI (`~/.codex/config.toml`):**

```toml
[mcp_servers.bayfs]
command = "bayfs"
args = ["mcp"]
```

**Companion Agent Skills (`skills/`):**

```bash
npx skills add cheese-zj/bayfs
```

Installs [skills/bayfs/SKILL.md](skills/bayfs/SKILL.md) (index-first search, bounded reads, Git-like workspaces) and [skills/bayfs-organizer/SKILL.md](skills/bayfs-organizer/SKILL.md) (4-stage bulk Drive reorganisation with dry-run and rollback).

## Inside the 4-Tab Terminal UI

| Pooled Multi-Account Overview (`1 Overview`) | Uncapped Multi-Level Treemap (`2 Treemap`) |
|---|---|
| ![Pooled 9 TB Google Drive overview with health grade, categories, and staleness](assets/screenshot-overview.png) | ![Multi-level DaisyDisk storage treemap over local SQLite metadata](assets/screenshot-treemap.png) |
| **Hygiene, Plan Validation & Rollback Studio (`3 Hygiene & Plans`)** | **Guided Setup & Health Studio (`4 Setup & Health`)** |
| ![Intra-account and cross-account duplicate review with validated plan and 1-click undo](assets/screenshot-dedupe.png) | ![Guided Setup Studio with live Downloads OAuth radar](assets/screenshot-onboarding.png) |

## Core Capabilities

- **Multi-Machine Desktop & Server Mounts (`bayfs mount`):**
  - *Native macOS File Provider (`--native`):* Compiles and ad-hoc signs an embedded Swift extension locally via Xcode Command Line Tools into `~/Applications/BayFS.app` (zero Apple Developer licence needed), registering each account directly under Finder Locations.
  - *macOS & Linux Loopback WebDAV (`--mount-point`):* Serves pooled accounts over `127.0.0.1` with a SQLite metadata cache, RAM + persistent disk cache (default 2 GB), 4 MB aligned byte-range streaming with read-ahead prefetching, automatic Docs/Sheets/Slides export (`.md`/`.csv`/`.txt`), Spotlight/AppleDouble filtering, and a download-storm guard. Detects GVfs (`gio mount`) or `mount.davfs` on Linux.
- **18-Tool Stdio MCP Server (`bayfs mcp`):** JSON-RPC 2.0 with per-account `ro`/`rw` write guards:
  - *Account & Index:* `drive_accounts`, `drive_sync`, `drive_ls`, `drive_tree`, `drive_stat`
  - *Search & Read:* `drive_search` (full-text Drive API or offline SQLite `--local`), `drive_read` (bounded reads + Docs export)
  - *Direct Writes (`rw` gate, trash-only):* `drive_mkdir`, `drive_upload`, `drive_trash`
  - *Git-Like Workspaces:* `drive_workspace_pull`, `drive_workspace_status`, `drive_workspace_diff`, `drive_workspace_push`
  - *Audit & Reorganise:* `drive_audit`, `drive_plan_validate`, `drive_plan_apply`, `drive_plan_rollback`
- **Local SQLite Metadata Index & Pooled Analytics:** Pure-Go `modernc.org/sqlite` (WAL mode, zero CGo) synced via Google Drive's incremental Changes API. Computes Drive Health grades (`A`–`F`), quota/trash breakdown, file age histograms (`<30d` to `>2y`), sharing exposure, and cross-account MD5 duplicates offline in milliseconds.
- **Isolated by Default (`drive.file`):** New accounts only see an app-created `BayFS/` folder so personal files stay invisible unless you opt into `--mode readonly` or `--mode full`.
- **Declarative Reorganisation & 1-Click Rollback:** Compiles `mkdir`, `move`, `trash_duplicate`, and `trash_empty_folder` actions into strict JSON (`DisallowUnknownFields`), validates offline, previews with `--dry-run`, writes an atomic rollback journal, and restores every change in one command.
- **Git-Like Local Workspaces (`workspace bind / pull / status / diff / push`):** Pull selected remote folders locally with `--max-size` caps so humans and agents can run `python`, `duckdb`, `rg`, or `ffmpeg`, review unified diffs, and push with MD5 conflict checks.

## Honest Trade-Offs

- **One-time private OAuth (~2 minutes):** You create one private Google Cloud Desktop App OAuth client (guided by `bayfs tui --setup` with automatic `~/Downloads` detection). Once imported, that single client authenticates all of your Google accounts with no third-party token broker or shared rate limits.
- **Native File Provider is macOS-only:** Zero Apple Developer licence is needed (builds locally with Xcode Command Line Tools). On Linux desktops and headless servers, use `bayfs mount` (GVfs / `mount.davfs` / loopback WebDAV), CLI, TUI, and MCP server.
- **Headless Linux OAuth:** When `DISPLAY` and `WAYLAND_DISPLAY` are unset (SSH/containers), `bayfs auth login` prints the sign-in URL and an `ssh -L` tunnel command instead of attempting to open a local browser.
- **Metadata-only SQLite index and read-only Docs export:** SQLite stores metadata rather than full blobs; native Google Docs, Sheets, and Slides export read-only as Markdown, CSV, and plain text.

## Documentation & Skills

- Architecture, SQLite schema, and safety invariants: [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md)
- Comparison vs Home NAS, `rclone`, and Official MCP: [docs/MCP_COMPARISON.md](docs/MCP_COMPARISON.md)
- Launch kit (EN + ZH) and copy guidelines: [docs/LAUNCH_KIT.md](docs/LAUNCH_KIT.md)
- Core agent skill: [skills/bayfs/SKILL.md](skills/bayfs/SKILL.md)
- Reorganisation playbook: [skills/bayfs-organizer/SKILL.md](skills/bayfs-organizer/SKILL.md)
