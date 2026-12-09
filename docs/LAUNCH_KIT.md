# agentdrive Launch Kit & Directory Submission Copy

Ready-to-publish technical copy for MCP directories, `skills.sh`, Hacker News, Reddit, and X/Twitter, followed by the repository's **Anti-AI-Slop Pattern Scanner** checklist.

Canonical links used across all listings:

- Repository: `https://github.com/cheese-zj/agentdrive`
- Documentation site: `https://cheese-zj.github.io/agentdrive/`
- Licence: MIT
- Install (CLI + standalone native TUI, zero Node.js): `curl -fsSL https://cheese-zj.github.io/agentdrive/install.sh | sh`
- Install (Go CLI & MCP server only): `go install github.com/cheese-zj/agentdrive/cmd/agentdrive@latest`
- Offline demo (zero OAuth): `agentdrive demo seed /tmp/agentdrive-demo --scenario hard`

---

## 1. MCP Directories & Registries

### Canonical Listing Copy (Reuse Across Registries)

**One-line description (142 chars):**
Local-first Google Drive CLI, SQLite Changes API index, Git-like workspace sync, declarative rollback organiser, and 18-tool stdio MCP server.

**Two-paragraph technical description:**

`agentdrive` ships two prebuilt native binaries (MIT licence) that connect AI coding agents (Claude Code, Codex, Antigravity, Gemini CLI, Cursor) to one or more Google Drive accounts over stdio MCP (`agentdrive mcp`) or JSON CLI (`agentdrive`), plus a standalone ~4.6 MB native terminal UI (`agentdrive-tui`). By default, each account uses Google's `drive.file` scope inside an isolated `AgentDrive/` folder so personal files stay invisible unless you explicitly opt into `readonly` or `full` mode. One private BYO Google Cloud Desktop App OAuth client authenticates all of your Google accounts (including bundled 2 TB–30 TB Google AI / Gemini / Google One storage) with no third-party token broker or shared rate limits.

Metadata syncs incrementally via the Drive Changes API into a local SQLite database (`modernc.org/sqlite`, zero CGo), so `drive_tree`, `drive_ls`, `drive_stat`, `drive_audit`, pooled `audit --all` (Drive Health score `0–100` / grade `A`–`F`, staleness buckets, sharing exposure, cross-account MD5 duplicates), and offline filename search return immediately with zero network downloads. For local analysis and edits, agents bind a folder into a Git-like workspace (`pull`, `status`, `diff`, `push` with conflict checks and trash-only deletes). For bulk cleanups, agents compile a strict declarative `plan.json` (`DisallowUnknownFields`), validate offline, dry-run, apply with an atomic rollback journal, and undo cleanly in one call. The bundled standalone 4-tab analytical & onboarding TUI (`agentdrive-tui`, compiled with Vercel Labs `scriptc`, ~97 ms startup, zero Node.js at runtime) covers `1 Overview`, `2 Treemap` (uncapped `--limit 0` DaisyDisk view), `3 Hygiene & Plans` (6-category triage + Rollback Journal Picker), and `4 Setup & Health` (guided OAuth wizard, `auth doctor`, external `mount status`, live 18-tool MCP probe), plus `Ctrl+F` filter modal, `Ctrl+K` palette, and zero-kext macOS (`--native` File Provider + `mount_webdav`) and Linux (GVfs `gio mount`, `mount.davfs`, loopback WebDAV) mounts.

**Tags:**
`google-drive`, `mcp`, `mcp-server`, `go`, `sqlite`, `cli`, `tui`, `macos`, `linux`, `file-provider`, `webdav`, `workspace-sync`, `claude-code`, `codex`, `agent-skills`

**Install & run commands:**

```bash
# Recommended: install both agentdrive (CLI, 18-tool MCP, mount) and standalone native agentdrive-tui (zero Node.js)
curl -fsSL https://cheese-zj.github.io/agentdrive/install.sh | sh

# Or install the standalone Go CLI & MCP server only
# go install github.com/cheese-zj/agentdrive/cmd/agentdrive@latest

# Optional: one-time ~2 min BYO OAuth setup and account login
agentdrive tui --setup           # or `agentdrive auth setup` in CLI mode
agentdrive auth login personal
agentdrive auth doctor --verify

# Start the 18-tool stdio MCP server
agentdrive mcp
```

**Client configuration snippet (Claude Desktop, Cursor, Codex, Antigravity):**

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

**18 exposed MCP tools (`protocolVersion: "2024-11-05"`):**
`drive_accounts`, `drive_sync`, `drive_ls`, `drive_tree`, `drive_stat`, `drive_search`, `drive_read`, `drive_mkdir`, `drive_upload`, `drive_trash`, `drive_workspace_pull`, `drive_workspace_status`, `drive_workspace_diff`, `drive_workspace_push`, `drive_audit`, `drive_plan_validate`, `drive_plan_apply`, `drive_plan_rollback`.

### 1A. Official MCP Registry (`registry.modelcontextprotocol.io`)

Draft `server.json` for publication via `mcp-publisher` once a tagged release binary/package is published:

```json
{
  "$schema": "https://static.modelcontextprotocol.io/schemas/2025-07-09/server.schema.json",
  "name": "io.github.cheese-zj/agentdrive",
  "title": "agentdrive (Google Drive MCP Server)",
  "description": "Local-first Google Drive CLI, SQLite Changes API index, Git-like workspace sync, declarative rollback organiser, and 18-tool stdio MCP server.",
  "version": "0.2.0",
  "repository": {
    "url": "https://github.com/cheese-zj/agentdrive",
    "source": "github"
  },
  "websiteUrl": "https://cheese-zj.github.io/agentdrive/"
}
```

Publish steps:

```bash
brew install mcp-publisher
mcp-publisher login github
mcp-publisher publish
curl "https://registry.modelcontextprotocol.io/v0/servers?search=agentdrive"
```

### 1B. Smithery, Glama, and PulseMCP Submission Notes

- **Repository URL:** `https://github.com/cheese-zj/agentdrive`
- **Homepage / Docs URL:** `https://cheese-zj.github.io/agentdrive/`
- **Transport:** `stdio` (`agentdrive mcp`)
- **Language / Runtime:** Go (zero CGo) + standalone native `scriptc` TUI binary (zero Node.js at runtime; Node 24+ only for TUI source builds)
- **Licence:** MIT
- **Auth model:** Local BYO Google Cloud Desktop App OAuth (`drive.file` isolated `AgentDrive/` by default; opt-in `readonly` / `full`); zero hosted relay.
- **Reviewer smoke test (no Google credentials needed):**

```bash
agentdrive demo seed /tmp/agentdrive-demo --scenario hard
AGENTDRIVE_CONFIG_DIR=/tmp/agentdrive-demo/config \
AGENTDRIVE_DATA_DIR=/tmp/agentdrive-demo/data \
AGENTDRIVE_MOCK_DIR=/tmp/agentdrive-demo/mock \
agentdrive mcp
```

### 1C. `awesome-mcp-servers` PR Entry

Single Markdown line for the **Cloud Storage** / **File Systems** section:

```markdown
- [cheese-zj/agentdrive](https://github.com/cheese-zj/agentdrive) - Local-first Google Drive MCP server (18 stdio tools) and Go CLI with an incremental SQLite Changes API index, `drive.file` folder isolation, Git-like workspace pull/diff/push, and strict declarative cleanup plans with atomic rollback journals.
```

PR description:

> Adds `cheese-zj/agentdrive` (MIT, Go): an actively maintained local-first Google Drive MCP server (18 stdio tools) replacing the archived read-only `@modelcontextprotocol/server-gdrive`. Features `drive.file` isolation by default, local SQLite metadata synced via the Drive Changes API, Git-like workspace sync with conflict checks, and schema-validated reorganisation plans with rollback journals. Includes an offline `demo seed` sandbox for zero-OAuth testing.

---

## 2. `skills.sh` / Claude Code & Codex Agent Skills Listing

`agentdrive` ships two composable Agent Skills in `skills/` following the open `SKILL.md` format:

1. **`agentdrive`** (`skills/agentdrive/SKILL.md`): core operational rules for reading, searching, syncing workspaces, and avoiding recursive `find`/`rg` download storms over mounted cloud folders.
2. **`agentdrive-organizer`** (`skills/agentdrive-organizer/SKILL.md`): 4-stage cognitive protocol (`Scout -> Taxonomist -> Adversarial Verifier -> Reversible Executor`) for safe bulk auditing, MD5 deduplication, naming normalisation, and atomic rollback.

### Install Commands

```bash
# Inspect available skills in the repository
npx skills add cheese-zj/agentdrive --list

# Install both skills into the current project
npx skills add cheese-zj/agentdrive

# Install globally across projects
npx skills add cheese-zj/agentdrive -g

# Install an individual skill for a specific agent (e.g. Claude Code)
npx skills add cheese-zj/agentdrive --skill agentdrive -a claude-code
npx skills add cheese-zj/agentdrive --skill agentdrive-organizer -a claude-code
```

### Skill Directory Summaries

**`agentdrive` (`skills/agentdrive/SKILL.md`)**
- **Summary:** Operate Google Drive safely via `agentdrive` CLI (`--json`) or its 18-tool stdio MCP server. Enforces local SQLite discovery (`accounts`, `tree`, `ls`, `audit`), server-side or offline search, bounded reads (`--max-bytes`), Git-like `workspace` pull/diff/push, declarative `plan.json` edits, and trash-only deletes.
- **Prerequisite:** `curl -fsSL https://cheese-zj.github.io/agentdrive/install.sh | sh` (installs CLI, 18-tool MCP server, and standalone native TUI; or `go install github.com/cheese-zj/agentdrive/cmd/agentdrive@latest` for Go CLI & MCP only)

**`agentdrive-organizer` (`skills/agentdrive-organizer/SKILL.md`)**
- **Summary:** Four-stage Drive cleanup playbook (`Scout -> Taxonomist -> Adversarial Verifier -> Reversible Executor`). Keeps read-only reconnaissance separate from plan compilation, enforces a 4 KB content-peeking cap on ambiguous Docs/text only, validates strict `plan.json` schemas offline (`DisallowUnknownFields`), requires `--dry-run`, and outputs a before/after audit plus the exact rollback command.

---

## 3. Show HN Post

### Title Options (Pick One)

1. `Show HN: Agentdrive – Local-first Google Drive CLI, 18-tool MCP server, and TUI` *(Recommended, 79 chars)*
2. `Show HN: Agentdrive – Put 2–30 TB of Google Drive to work for AI agents safely` *(78 chars)*

URL: `https://github.com/cheese-zj/agentdrive`

### Maker Comment

Hi HN,

I built `agentdrive` (MIT, Go) after realising I was paying for terabytes of Google Drive storage bundled with Google AI / Gemini plans while my coding agents (Claude Code, Codex) had no safe, fast way to use it.

The existing options all ran into awkward failure modes:

- **POSIX mounts (`rclone mount`, Google Drive for desktop):** Coding agents instinctively run recursive `find` and `rg`. Over a mounted cloud filesystem, grepping downloads files over the network and trips Drive API rate limits. A live read-write mount also gives an agent `rm -rf` with no diff, dry-run, or remote conflict check, and Google Docs/Sheets break on naive POSIX writes.
- **Archived `@modelcontextprotocol/server-gdrive`:** Deprecated in `servers-archived`, read-only (`drive.readonly`), single account, no local cache.
- **Google's preview remote MCP (`drivemcp.googleapis.com/mcp/v1`):** Behind the Workspace Developer Preview and GCP IAM setup, remote HTTP only, no local SQLite index, no multi-account personal storage pooling, and no local workspace sync for running `duckdb`, `python`, or `ffmpeg`.

So I structured `agentdrive` around four architectural invariants:

1. **Local SQLite metadata via the Drive Changes API:** `modernc.org/sqlite` (zero CGo) caches paths, sizes, MD5 hashes, MIME types, and parent links per account. `tree`, `ls`, `stat`, `audit`, and offline filename search run locally in milliseconds with zero blob downloads. Full-text search uses Drive's server-side search API without pulling files.
2. **Isolated by default (`drive.file`):** New accounts default to `agent-disk` mode, which only exposes an app-created `AgentDrive/` folder. Your personal Drive stays invisible unless you explicitly add an account with `--mode readonly` or `--mode full`. One private BYO Google Cloud Desktop App OAuth client works across all your accounts (no CASA audit, no third-party token relay, no shared rate limits).
3. **Strict declarative plans + atomic rollback journals:** Instead of letting an agent run ad-hoc `mv` and `rm` loops, bulk cleanup compiles to a single `plan.json` (`mkdir`, `move`, `trash_duplicate`, `trash_empty_folder`), validates offline against SQLite invariants, previews via `--dry-run`, executes with trash-only deletes, and records an atomic rollback journal (`agentdrive plan rollback <journal.json>`).
4. **Git-like local workspaces + zero-kext mounts + standalone native 4-tab TUI:** `workspace bind/pull/status/diff/push` materialises files locally with `--max-size` guards and MD5/timestamp conflict checks. Because `agentdrive mount` already mounts Drive onto macOS Finder (`--native` File Provider compiled and ad-hoc signed locally via `swiftc` with zero Apple Developer licence needed, or `mount_webdav`) and Linux (GVfs `gio mount`, `mount.davfs`, or loopback WebDAV), the bundled standalone ~4.6 MB native TUI (`agentdrive-tui`, compiled with Vercel Labs `scriptc`, ~97 ms startup, zero Node.js at runtime) skips duplicating a file manager and focuses on 4 tabs: `1 Overview` (pooled multi-account quota, Drive Health score `A`–`F`, staleness & sharing), `2 Treemap` (uncapped `--limit 0` DaisyDisk view with `Bytes` vs `Item Count`), `3 Hygiene & Plans` (6-category triage including cross-account duplicates + interactive Rollback Journal Picker), and `4 Setup & Health` (guided OAuth wizard, `auth doctor`, external `mount status`, live 18-tool MCP probe), plus a `Ctrl+F` Analytical Filter modal and `Ctrl+K` Command Palette.

**One small schema lesson while testing with agents:**
Early on, an agent wrote `"dest"` instead of `"to_folder"` in `plan.json`. Standard Go `json.Unmarshal` silently ignored the unknown field and moved the file to `/`. Switching to strict `DisallowUnknownFields` decoding and exposing the full plan JSON schema in `plan schema` and MCP `inputSchema` prevented that whole class of silent mis-moves.

**Honest trade-offs:**
- Connecting real Google accounts requires a one-time ~2-minute BYO OAuth Desktop client setup in Google Cloud Console (`agentdrive auth setup` or the TUI wizard guides you through it and auto-imports `client_secret_*.json` from `~/Downloads`).
- Prebuilt releases (`curl | sh`) bundle both `agentdrive` (static Go CLI + 18-tool MCP server + mount) and `agentdrive-tui` (standalone ~4.6 MB native binary compiled with `scriptc`) for macOS and Linux (`arm64`/`amd64`) with zero Node.js required at runtime. Node 24+ is only needed when developing or building the TUI from a cloned repository (`make build-tui`).
- Zero Apple Developer licence or notarisation is needed: terminal installs bypass quarantine, WebDAV needs zero signing, and `--native` File Provider (macOS-only) compiles and ad-hoc signs locally via Xcode Command Line Tools (`swiftc`). Linux users get GVfs (`gio mount`), `mount.davfs`, or loopback WebDAV, plus the full CLI, native TUI, and MCP server.
- Google Docs/Sheets/Slides export cleanly as Markdown/CSV/text for reading, but structured in-place editing of Workspace document trees is not built yet.

If you want to poke at the CLI, pooled audit engine, 18-tool MCP server, or standalone native TUI without touching Google OAuth, there is an offline sandbox seeded in 10 seconds:

```bash
curl -fsSL https://cheese-zj.github.io/agentdrive/install.sh | sh
agentdrive demo seed /tmp/agentdrive-demo --scenario hard
export AGENTDRIVE_CONFIG_DIR="/tmp/agentdrive-demo/config"
export AGENTDRIVE_DATA_DIR="/tmp/agentdrive-demo/data"
export AGENTDRIVE_MOCK_DIR="/tmp/agentdrive-demo/mock"
agentdrive audit --all
agentdrive audit personal:/
agentdrive tree personal:/ --limit 0
agentdrive tui
```

Docs & comparison against archived `server-gdrive`, Google's preview remote MCP, and `rclone`: https://cheese-zj.github.io/agentdrive/

Happy to answer questions on the SQLite sync model, File Provider bridge, or the strict-schema findings.

---

## 4. r/ClaudeAI Post

### Title

`I built agentdrive: safely put your 2 TB–30 TB Google Drive storage to work with Claude Code (18 MCP tools, drive.file isolation, 1-click rollback)`

### Body

Many of us are sitting on 2 TB to 30 TB of Google Drive storage bundled with Google AI / Gemini or Google One plans, yet connecting Claude Code or Claude Desktop to Drive usually means choosing between:

- The archived, read-only `@modelcontextprotocol/server-gdrive`
- Google's Workspace Developer Preview remote MCP (`drivemcp.googleapis.com/mcp/v1`), which requires preview enrolment and has no local workspace sync
- Mounting Drive with `rclone` or Drive for desktop, where `find` / `rg` triggers download storms and a bad command can wipe live files

I built **`agentdrive`** (open source, MIT, single Go binary) so Claude can use that Drive space safely without touching your personal files.

### Safety model for Claude

- **Isolated `AgentDrive/` folder by default (`drive.file` scope):** When you run `agentdrive auth login personal`, Google only grants access to files inside an app-created `AgentDrive/` folder. Your personal Drive stays invisible to the agent. If you *do* want Claude to inspect an existing work or personal Drive, you can explicitly add `--mode readonly` or `--mode full` using the exact same OAuth client.
- **Local SQLite metadata index (Changes API):** `drive_tree`, `drive_ls`, `drive_stat`, and `drive_audit` hit a local SQLite index in milliseconds with zero file downloads. Claude does not waste context or API quota walking folders one `ls` at a time.
- **Git-like workspaces for real local work:** Bind a Drive folder locally (`workspace bind`), pull only matching files with a `--max-size` cap, let Claude run `python`, `duckdb`, `rg`, or `ffmpeg` locally, review `drive_workspace_diff`, and push with live conflict checks. Deletes always go to Google Drive Trash, never permanent delete.
- **Strict reorganisation plans + 1-click rollback:** Instead of `mv`/`rm` loops, Claude compiles a strict `plan.json` (`DisallowUnknownFields` rejects hallucinated keys), runs offline `drive_plan_validate`, previews with `dry_run`, executes with an atomic rollback journal, and can undo every move/rename/trash cleanly.

### Setup with Claude Code (18 stdio MCP tools)

```bash
# 1. Install both agentdrive (CLI + 18-tool MCP) and standalone native agentdrive-tui (zero Node.js)
curl -fsSL https://cheese-zj.github.io/agentdrive/install.sh | sh

# 2. One-time guided BYO OAuth setup (~2 min; works across all your Google accounts)
agentdrive tui --setup           # or `agentdrive auth setup` in CLI mode
agentdrive auth login personal
agentdrive auth login gemini-2tb

# 3. Register all 18 MCP tools in Claude Code
claude mcp add agentdrive -- agentdrive mcp

# 4. Optional: install both Agent Skills (core rules + 4-stage Drive organiser)
npx skills add cheese-zj/agentdrive -a claude-code
```

For Claude Desktop (`claude_desktop_config.json`):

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

### Try it in 10 seconds with zero OAuth

If you want to test the pooled audit, tree, MCP tools, or the standalone native 4-tab analytical & onboarding terminal UI (Overview health score, DaisyDisk storage treemap, 6-category Hygiene & Plans with Rollback Journal Picker, guided Setup & Health) before setting up Google Cloud OAuth:

```bash
agentdrive demo seed /tmp/agentdrive-demo --scenario hard
export AGENTDRIVE_CONFIG_DIR="/tmp/agentdrive-demo/config"
export AGENTDRIVE_DATA_DIR="/tmp/agentdrive-demo/data"
export AGENTDRIVE_MOCK_DIR="/tmp/agentdrive-demo/mock"
agentdrive audit --all
agentdrive tui
```

**Trade-offs to know up front:** connecting real Google accounts takes one ~2-minute BYO OAuth setup in Google Cloud Console (so your tokens never pass through a third-party server, and you never share API quotas). Prebuilt installs (`curl | sh`) bundle both `agentdrive` and `agentdrive-tui` as standalone native binaries with zero Node.js required at runtime (Node 24+ is only needed when building the TUI from source).

Repo: https://github.com/cheese-zj/agentdrive
Docs & comparison: https://cheese-zj.github.io/agentdrive/

---

## 5. r/macapps & r/commandline Posts

### 5A. r/macapps Variant

**Title:**
`[Open Source] agentdrive – Mount multiple Google Drives natively in Finder (File Provider + kext-free WebDAV) with a terminal DaisyDisk storage treemap`

**Body:**

I built **`agentdrive`** (MIT, Go + Swift File Provider + standalone native `scriptc` TUI), a local-first Google Drive tool for macOS developers and power users who juggle multiple Google accounts (for example, bundled 2 TB–30 TB Google AI / Google One accounts alongside work Drives) and want fast Finder access without kernel extensions, an Apple Developer licence, or third-party cloud brokers.

**What it does on macOS:**

- **Native macOS File Provider (`agentdrive mount --native`):** Embeds a small Swift File Provider host + extension compiled and ad-hoc signed locally into `~/Applications/AgentDrive.app` (zero Apple Developer licence or notarisation needed). Each connected Google account registers directly in Finder's **Locations** sidebar under `~/Library/CloudStorage` with zero kernel extensions and no `127.0.0.1` wrapper.
- **Kext-free WebDAV fallback (`agentdrive mount --all --mount-point ~/Drives/agentdrive --open`):** Backed by a local SQLite metadata cache synced via Google's Changes API, a 3-tier RAM + persistent disk cache (default 2 GB), 4 MB aligned byte-range streaming with read-ahead prefetching, Spotlight suppression (`.metadata_never_index`), AppleDouble (`._*`) sidecar handling, a download-storm guard (`--storm-limit` / `--block-storms`), and cross-platform `agentdrive mount status` detection.
- **Read-only by default:** Pass `--read-write` explicitly if you want writes through Finder. Deletes always move to Google Drive Trash, and native Google Docs/Sheets/Slides export cleanly as Markdown/CSV/text without getting corrupted by accidental overwrites.
- **Standalone native 4-tab analytical & onboarding TUI (`agentdrive tui` / `agentdrive-tui`):** Compiled into a ~4.6 MB native executable with Vercel Labs `scriptc` (~97 ms startup, zero Node.js required at runtime). Instead of duplicating Finder, it focuses on what Finder cannot do: **`1 Overview`** (pooled multi-account quota, Drive Health score `A`–`F`, staleness histogram, sharing exposure), **`2 Treemap`** (uncapped `--limit 0` DaisyDisk view with `Bytes` vs `Item Count` toggle `m` and Reveal in Mounted Folder `f`), **`3 Hygiene & Plans`** (6-category triage including cross-account duplicates + Rollback Journal Picker), and **`4 Setup & Health`** (4-stage OAuth wizard with live `~/Downloads` radar, `auth doctor`, account manager, external `mount status`, live 18-tool MCP probe), plus a global `Ctrl+F` Analytical Filter modal and `Ctrl+K` palette.
- **AI-agent ready when you want it:** Ships an 18-tool stdio MCP server (`agentdrive mcp`) with `drive.file` folder isolation by default (`AgentDrive/`).

**Honest prerequisites & trade-offs:**
- **One-time BYO OAuth (~2 min):** You create one private Google Cloud Desktop App OAuth client (guided inside `agentdrive auth setup` or the TUI wizard, with `~/Downloads/client_secret_*.json` auto-detection). That single client works across all your Google accounts with no shared quotas or third-party servers.
- **`--native` File Provider:** macOS-only; zero Apple Developer licence or notarisation needed, though it requires Xcode Command Line Tools (`xcode-select --install`) once so `swiftc` can compile and ad-hoc sign `AgentDrive.app` locally, plus toggling AgentDrive on once in System Settings -> Login Items & Extensions -> File Providers.
- **Zero Node.js runtime in releases:** `curl | sh` installs both `agentdrive` and `agentdrive-tui` as standalone native binaries; Node 24+ is only needed if you build the TUI from source (`make build-tui`).

Install both native binaries and try the offline demo sandbox first with zero OAuth:

```bash
curl -fsSL https://cheese-zj.github.io/agentdrive/install.sh | sh
agentdrive demo seed /tmp/agentdrive-demo --scenario hard
AGENTDRIVE_CONFIG_DIR=/tmp/agentdrive-demo/config \
AGENTDRIVE_DATA_DIR=/tmp/agentdrive-demo/data \
AGENTDRIVE_MOCK_DIR=/tmp/agentdrive-demo/mock \
agentdrive tui
```

GitHub: https://github.com/cheese-zj/agentdrive
Site: https://cheese-zj.github.io/agentdrive/

---

### 5B. r/commandline Variant

**Title:**
`agentdrive: Go CLI, local SQLite Changes API index, Git-like workspace sync, and standalone 4-tab native TUI with DaisyDisk treemap for Google Drive`

**Body:**

I built **`agentdrive`** (MIT, Go + standalone native `scriptc` TUI) to treat Google Drive like a local-first Unix tool instead of a slow FUSE mount.

**Core workflow:**

- **Instant local SQLite index (`modernc.org/sqlite`, zero CGo):** Syncs metadata incrementally via the Drive Changes API. `agentdrive tree --limit 0`, `ls`, `stat`, `audit [target]`, pooled `audit --all` (Drive Health score `A`–`F`, staleness buckets, sharing exposure, cross-account MD5 duplicates), and `search --local` run offline in milliseconds with zero blob downloads. Every command supports `--json` (including `auth doctor`, `mount status`, and `account set-default/set-access/remove`).
- **Multi-account BYO OAuth (`auth setup` + `auth login`):** One private Google Cloud Desktop App client authenticates unlimited personal and work Google accounts. Accounts default to Google's `drive.file` scope (`AgentDrive/` isolated folder), with opt-in `--mode readonly` and `--mode full`.
- **Git-like workspace sync (`workspace bind / pull / status / diff / push`):** Bind a local project directory to a remote Drive folder, pull selectively with `--max-size`, edit with `rg`/`duckdb`/`python`/`ffmpeg`, inspect unified diffs, and push with MD5/timestamp conflict checks and trash-only deletes.
- **Declarative cleanup plans with atomic rollback (`audit` + `plan validate / apply / rollback`):** Compile `mkdir`, `move`, `trash_duplicate`, and `trash_empty_folder` operations into strict JSON (`DisallowUnknownFields`), validate offline, dry-run, apply with a rollback journal, and revert in one command.
- **Standalone native 4-tab analytical & onboarding TUI (`agentdrive tui` / `agentdrive-tui`, ~4.6 MB compiled with `scriptc`, zero Node.js at runtime):** `1 Overview` (pooled quota, Drive Health score `A`–`F`, staleness & sharing), `2 Treemap` (uncapped DaisyDisk map with `Bytes` vs `Item Count`), `3 Hygiene & Plans` (6-category triage + interactive Rollback Journal Picker), and `4 Setup & Health` (OAuth wizard, `auth doctor`, external `mount status`, live 18-tool MCP probe), plus `Ctrl+F` Analytical Filter modal and `Ctrl+K` palette.
- **18-tool stdio MCP server (`agentdrive mcp`):** Exposes the same index, workspace, and rollback-plan primitives to Claude Code, Codex, and other MCP hosts.

**Trade-offs:**
- Connecting live Google accounts requires a one-time ~2-minute Google Cloud Desktop OAuth client setup (`agentdrive auth setup` or `agentdrive tui --setup` walks through it and auto-imports from `~/Downloads`).
- Prebuilt installs (`curl | sh`) bundle both `agentdrive` and `agentdrive-tui` with zero Node.js runtime dependency; Node 24+ is only needed when developing or building the TUI from source (`make build-tui`).
- Native File Provider mount (`--native`) is macOS-only and compiles locally with `swiftc` (zero Apple Developer licence needed); Linux supports GVfs (`gio mount`), `mount.davfs`, and loopback WebDAV.

Install both native binaries and test offline in 10 seconds (zero OAuth):

```bash
curl -fsSL https://cheese-zj.github.io/agentdrive/install.sh | sh
agentdrive demo seed /tmp/agentdrive-demo --scenario hard
AGENTDRIVE_CONFIG_DIR=/tmp/agentdrive-demo/config \
AGENTDRIVE_DATA_DIR=/tmp/agentdrive-demo/data \
AGENTDRIVE_MOCK_DIR=/tmp/agentdrive-demo/mock \
agentdrive audit --all
agentdrive tui
```

Repo: https://github.com/cheese-zj/agentdrive
Docs: https://cheese-zj.github.io/agentdrive/

---

## 6. X / Twitter Launch Sequence (3 Posts)

Attach a 30–45 second screen capture to Post 1 showing:
1. `agentdrive tui` opening the DaisyDisk storage treemap on the seeded Drive
2. Selecting duplicate/empty-folder cleanup -> applying plan -> hitting undo rollback
3. Native macOS Finder Locations view via `agentdrive mount --native`

### Post 1 (Hook + Demo Video)

> Sitting on 2–30 TB of bundled Google Drive storage?
>
> I built agentdrive (MIT, Go): Drive CLI, 18-tool MCP server, macOS/Linux mounts, and 4-tab native TUI (DaisyDisk treemap).
>
> Demo: treemap -> 1-click dedupe -> rollback -> Finder.
>
> https://github.com/cheese-zj/agentdrive

### Post 2 (Architecture & Safety)

> Why not mount Drive with rclone for Claude Code or Codex?
>
> Recursive find/rg causes download storms, and live rm -rf has no diff or undo.
>
> agentdrive syncs SQLite via Changes API, isolates agents in AgentDrive/ (drive.file), and runs strict plan.json rollbacks.

### Post 3 (Install & Offline Demo)

> Install prebuilt macOS & Linux binaries:
> curl -fsSL https://cheese-zj.github.io/agentdrive/install.sh | sh
>
> Try offline (zero OAuth): agentdrive demo seed
> CLI + standalone native TUI bundled (zero Node.js); BYO OAuth takes ~2 min once.
>
> https://cheese-zj.github.io/agentdrive/

---

## 7. Anti-AI-Slop Pattern Scanner Checklist

Run this gate before merging changes to `README.md`, `docs/`, `site/`, or release notes. Every piece of public-facing copy must pass all four checks.

### Check 1: Banned Buzzwords (Zero Occurrences Allowed)

Reject any occurrence (including inflected forms like `-ing`, `-ed`, `-ly`, `-ness`) of:

| Category | Banned Terms |
|---|---|
| Hype verbs | `supercharge`, `revolutionize`, `revolutionise`, `unlock`, `unleash`, `elevate`, `empower`, `delve`, `harness`, `streamline`, `transform`, `turbocharge`, `reimagined` |
| Empty superlatives & clichés | `game-changer`, `seamless`, `seamlessly`, `effortless`, `effortlessly`, `paradigm`, `cutting-edge`, `next-generation`, `blazing-fast`, `robust`, `comprehensive`, `future-proof`, `landscape`, `tapestry`, `magic`, `magical`, `powerhouse` |

### Check 2: Banned Rhetorical Crutches

Reject copy containing:

- Contrast-formula hype: `"Not just X — it's Y"`, `"Not only X, but Y"`
- Persona padding: `"Whether you're X or Y"`
- Infomercial openings: `"Say goodbye to..."`, `"In today's..."`
- Excessive em-dashes (`—`): prefer full stops, colons, parentheses, or commas. Keep em-dash count near zero in prose.
- Emoji bullet spam: do not prefix feature bullets or headings with decorative emojis.
- Unverifiable adjectives: replace claims like "fast" or "safe" with concrete behaviour ("queries local SQLite with zero network calls", "trash-only deletes with MD5 conflict checks").

### Check 3: Honest Engineering Balance

- State concrete prerequisites and trade-offs explicitly (one-time ~2-min BYO OAuth setup, zero Node.js runtime in release binaries with Node 24+ only for building the TUI from source, macOS + `swiftc` with zero Apple Developer licence for `--native` File Provider, metadata-only SQLite index, read-only Workspace exports).
- Cite exact tool names, CLI flags, and file paths verified against `internal/mcp/server.go`.

### Check 4: Spelling & Style Consistency

- Use Australian/UK spelling in prose (`organise`, `reorganise`, `reorganisation`, `visualise`, `optimise`, `materialise`, `behaviour`, `colour`, `licence`, `enrolment`, `normalise`, `initialise`).
- Preserve exact filenames, CLI flags, Go identifiers, and search keywords untouched (for example, `agentdrive-organizer`, `demos/meta-organizer`, `internal/organize`).

### Automated Negative-Pattern Scanner Command

Run this `rg` scan across public docs and site copy before publishing (exclude Section 7 of `docs/LAUNCH_KIT.md` itself, which defines the ban list):

```bash
rg -n -i \
  '\b(supercharg\w*|revolutioni[sz]\w*|game[- ]chang\w*|unlock\w*|unleash\w*|seamless\w*|effortless\w*|elevat\w*|empower\w*|delv\w*|harness\w*|paradigm\w*|cutting[- ]edge|next[- ]gen(eration)?|blazing[- ]fast|robust\w*|comprehensive\w*|streamlin\w*|future[- ]proof\w*|landscape\w*|tapestry|transform\w*|turbocharg\w*|magic(al)?|powerhouse\w*|reimagin\w*)\b|not just .*(it.?s|but)|whether you.?re|say goodbye to|in today.?s' \
  README.md docs/MCP_COMPARISON.md site/
```

To check `docs/LAUNCH_KIT.md` itself, scan everything above `## 7. Anti-AI-Slop Pattern Scanner Checklist`:

```bash
awk '/^## 7\. Anti-AI-Slop/{exit} {print}' docs/LAUNCH_KIT.md | \
  rg -n -i \
    '\b(supercharg\w*|revolutioni[sz]\w*|game[- ]chang\w*|unlock\w*|unleash\w*|seamless\w*|effortless\w*|elevat\w*|empower\w*|delv\w*|harness\w*|paradigm\w*|cutting[- ]edge|next[- ]gen(eration)?|blazing[- ]fast|robust\w*|comprehensive\w*|streamlin\w*|future[- ]proof\w*|landscape\w*|tapestry|transform\w*|turbocharg\w*|magic(al)?|powerhouse\w*|reimagin\w*)\b|not just .*(it.?s|but)|whether you.?re|say goodbye to|in today.?s'
```

Expected exit code for clean copy: `1` (zero matches).
