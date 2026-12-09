# Google Drive for AI Agents: Comparing agentdrive, Archived MCP, Google Preview MCP, and POSIX Mounts

Choosing how to connect AI coding agents (Claude Code, Codex, Antigravity, Gemini CLI, Cursor) to Google Drive comes down to four architectural options:

1. **`agentdrive`**: a local-first Go binary exposing a JSON CLI, an 18-tool stdio MCP server, two Agent Skills, a standalone native 4-tab analytical & onboarding terminal UI (`agentdrive-tui`, zero Node.js required), and zero-kext macOS and Linux mounts backed by a local SQLite Changes API index.
2. **`@modelcontextprotocol/server-gdrive` (Archived)**: the original read-only Node reference server, now deprecated in `modelcontextprotocol/servers-archived`.
3. **Google Preview Remote MCP (`drivemcp.googleapis.com/mcp/v1`)**: Google's hosted Streamable HTTP server under the Workspace Developer Preview Program.
4. **POSIX mounts (`rclone mount` / Google Drive for desktop)**: FUSE, VFS, or cloud-storage mounts that expose Drive as a regular directory tree.

This document compares all four on transport, authentication, blast radius, search behaviour, local editing, reorganisation safety, and operational trade-offs.

## At-a-Glance Comparison

| Dimension | `agentdrive` | `@modelcontextprotocol/server-gdrive` | `drivemcp.googleapis.com/mcp/v1` | POSIX Mounts (`rclone` / Drive for desktop) |
|---|---|---|---|---|
| **Maintenance status** | Active (MIT licence) | Archived and deprecated on npm | Google Workspace Developer Preview | Active (MIT for `rclone`; proprietary for Drive for desktop) |
| **Runtime & transport** | Zero-CGo Go binary (CLI, stdio MCP, mount) + standalone native `scriptc` TUI binary (~4.6 MB, zero Node.js at runtime) | Node.js stdio MCP | Remote Google-hosted Streamable HTTP | Local FUSE / VFS / File Provider filesystem |
| **Auth & onboarding** | Guided BYO OAuth Desktop client (~2 min once); one client covers all accounts; live `auth doctor [--verify]` | Manual GCP OAuth JSON placement | Workspace Developer Preview enrolment, GCP project APIs (`drive.googleapis.com` + `drivemcp.googleapis.com`), IAM & OAuth 2.0 | Built-in app OAuth or BYO OAuth (`rclone`) |
| **Default blast radius** | Isolated `AgentDrive/` folder (`drive.file`), local `ro`/`rw` gate, trash-only deletes | Read-only (`drive.readonly`) | Bound to granted OAuth scope + MCP host approval elicitation | Live filesystem access; `rm -rf` and overwrites hit Drive directly |
| **Multi-account personal storage (2 TB–30 TB)** | Native named profiles (`personal`, `gemini-2tb`, `work`) under one OAuth client + pooled `audit --all` cross-account analytics | Single account | Single authenticated user per client configuration | One mount point per account or remote |
| **Metadata & search model** | Local SQLite synced via Drive Changes API; instant `tree --limit 0`/`ls`/`stat`/`audit [--all]`, offline SQLite filename search, server-side full-text search | Live Drive API call per request | Live Drive API call per request; no local SQLite index | Live VFS traversal; recursive `find`/`rg` causes download storms |
| **MCP tool surface** | 18 stdio tools + 2 Agent Skills (`agentdrive`, `agentdrive-organizer`) | 1 search tool + resource read | Core file tools (`search_files`, `list_recent_files`, `get_file_metadata`, `get_file_permissions`, `read_file_content`, `download_file_content`, `create_file`, `copy_file`) + preview collaboration tools | None (POSIX syscalls only) |
| **Local editing & binary workflows** | Git-like `workspace bind/pull/status/diff/push` with conflict checks and `--max-size` guard | None | Single-file `download_file_content` / `create_file` | Direct POSIX I/O; no unified diff, dry-run, or conflict guard |
| **Bulk reorganisation & undo** | Strict declarative `plan.json` (`DisallowUnknownFields`), offline `validate`, `--dry-run`, atomic rollback journal, 1-click rollback | None | None | Manual `mv`/`rm` loops with no atomic undo |
| **Google Docs / Sheets / Slides** | Auto-exported read-only (Markdown, CSV, plain text) with strict byte caps (`--max-bytes`) | Auto-exported on resource read | Workspace-aware `read_file_content` and `create_file` | `.gdoc`/`.gsheet` stub files; breaks naive POSIX writes |
| **Desktop mounts & terminal UI** | macOS File Provider (`--native`, zero Apple Developer licence) + macOS & Linux WebDAV (`mount_webdav`, GVfs `gio mount`, `mount.davfs`) + standalone native 4-tab analytical TUI (pooled overview, uncapped treemap, hygiene/rollback, onboarding) | None | None | Finder / Explorer / Linux mount; no terminal treemap or plan review |

## 1. vs. Archived `@modelcontextprotocol/server-gdrive`

The official MCP reference server for Google Drive was moved out of `modelcontextprotocol/servers` into `modelcontextprotocol/servers-archived` and marked deprecated on npm. It receives no security patches or updates because MCP maintainers stopped shipping vendor-specific integrations in the core monorepo.

Technical gaps if you still rely on it:

- **Read-only scope only (`drive.readonly`):** Agents can search and read exported text, but cannot create folders, upload artefacts, sync a local workspace, or organise files.
- **No local metadata cache:** Every search or resource fetch hits Google's API live, with no tree listing or storage audit.
- **Single-account manual setup:** Credentials require manual JSON file placement with no profile switching or per-account read-only/read-write guards.

### Migrating from `server-gdrive` to `agentdrive`

Install both native binaries (`agentdrive` CLI/MCP server and standalone `agentdrive-tui`), run the guided setup once, and point your MCP host at `agentdrive mcp`:

```bash
# Recommended: installs both agentdrive and standalone native agentdrive-tui (zero Node.js required)
curl -fsSL https://cheese-zj.github.io/agentdrive/install.sh | sh

# Or install the standalone Go CLI & MCP server only:
# go install github.com/cheese-zj/agentdrive/cmd/agentdrive@latest

agentdrive tui --setup                   # or `agentdrive auth setup` in CLI mode
agentdrive auth login personal           # isolated AgentDrive/ disk (drive.file)
agentdrive auth login work --mode readonly
agentdrive auth doctor --verify          # verify tokens, PATH, and mount readiness
```

Replace the deprecated `npx @modelcontextprotocol/server-gdrive` entry in your MCP client config:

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

## 2. vs. Google Preview Remote MCP (`drivemcp.googleapis.com/mcp/v1`)

Google provides a hosted remote MCP server at `https://drivemcp.googleapis.com/mcp/v1` (with an alternative `/mcp/v1self` endpoint) over Streamable HTTP. Accessing it requires enrolling in the Google Workspace Developer Preview Program and enabling both `drive.googleapis.com` and `drivemcp.googleapis.com` in a Google Cloud project with OAuth 2.0 and IAM configured.

Its core toolset focuses on direct Drive operations: `search_files`, `list_recent_files`, `get_file_metadata`, `get_file_permissions`, `read_file_content`, `download_file_content`, `create_file`, and `copy_file` (alongside preview Workspace collaboration tools such as shared drives, revisions, access requests, and comment threads).

### Where Google's Preview MCP is a better fit

- **Enrolled Workspace enterprise environments:** Organisations already in the Developer Preview that want a Google-managed endpoint with zero local binaries.
- **Cloud-only MCP clients:** Hosted agents that can only connect over remote Streamable HTTP and cannot spawn a local stdio process.
- **Workspace collaboration metadata:** Workflows centred on file ACLs (`get_file_permissions`), comment replies, revisions, or shared-drive administration.

### Where `agentdrive` is a better fit

- **Personal multi-terabyte storage pooling:** Many developers hold 2 TB–30 TB of Google Drive quota bundled with Google AI / Gemini or Google One plans. `agentdrive` pools multiple personal and work accounts under named profiles without waiting on Workspace Developer Preview enrolment, with pooled `audit --all` quota, health score (`A`–`F`), and cross-account MD5 duplicate analytics.
- **Zero-latency local SQLite metadata index:** `drive_tree`, `drive_ls`, `drive_stat`, `drive_audit`, and offline `drive_search` (`local: true`) query a local WAL-mode SQLite database (`modernc.org/sqlite`, zero CGo) kept fresh via Drive's incremental Changes API.
- **Local tool execution via Git-like workspaces:** Remote HTTP MCP tools cannot hand a 50 MB CSV or Parquet file to local `duckdb`, `python`, `rg`, or `ffmpeg`. `agentdrive` binds a folder (`workspace bind`), pulls files selectively with `--max-size` guards, lets agents edit locally with standard CLI tools, shows unified diffs (`drive_workspace_diff`), and pushes back with MD5/modified-time conflict checks.
- **Safe bulk reorganisation with atomic undo:** `agentdrive` compiles moves, renames, MD5 duplicate removals, and empty-folder cleanups into a strict declarative `plan.json` validated offline before a single Drive API write occurs, writing a rollback journal for 1-click reversal.
- **Human analytical & onboarding surfaces:** Bundles a standalone native 4-tab terminal UI (`agentdrive tui` / `agentdrive-tui`, ~4.6 MB compiled with `scriptc`, ~97 ms startup, zero Node.js required) covering pooled `1 Overview` health/staleness/sharing analytics, an uncapped `2 Treemap` (`Bytes` vs `Item Count`), `3 Hygiene & Plans` with an interactive Rollback Journal Picker, `4 Setup & Health` (`auth doctor`, external `mount status`, live 18-tool MCP probe), plus `Ctrl+F` Analytical Filter modal, `Ctrl+K` palette, and opt-in macOS & Linux mounts.

## 3. vs. POSIX Mounts (`rclone mount` and Google Drive for desktop)

Mounting Google Drive as a local POSIX directory feels tempting for coding agents, because agents already have shell tools (`find`, `rg`, `mv`, `rm`). In practice, a bare POSIX mount breaks down in four ways for agentic workflows:

1. **Search storms:** Coding agents routinely run recursive `find` and `rg` across a directory. Over a cloud mount, content search downloads file bodies over the network one by one, stalling the agent and triggering Drive API throttling.
2. **Unbounded blast radius:** A live read-write mount gives an LLM direct `rm -rf` and overwrite capability against cloud data, with no dry-run preview, no unified diff, and no conflict check if a file changed remotely.
3. **Opaque Google Docs, Sheets, and Slides:** Native Workspace documents have no raw byte representation. POSIX mounts surface them as `.gdoc`/`.gsheet` stubs or read-only exports that fail on naive writes.
4. **Uncapped context-window reads:** Standard shell reads over a mount impose no byte ceiling, making it easy for an agent to pull megabytes of log data or binary noise into context.

### Where POSIX mounts are still the right tool

- **`rclone`:** Unmatched if you need a single CLI across 70+ non-Google object stores (S3, Backblaze B2, OneDrive, SFTP) or scripted headless server-to-server backups.
- **Google Drive for desktop:** Best for non-technical desktop sync where the user only needs standard consumer Finder/Explorer syncing without creating a Google Cloud OAuth Desktop client.

### How `agentdrive mount` handles macOS & Linux mounts safely

When you still want Finder or Linux file-manager browsing alongside an agent workflow, `agentdrive mount` separates human browsing from agent automation with zero kernel extensions and zero Apple Developer licence needed:

- **Read-only by default:** Pass `--read-write` explicitly if you want writes through the mount (deletes remain trash-only; native Google Docs stay protected). Inspect active mounts anytime with `agentdrive mount status [--json]`.
- **Native macOS File Provider (`--native`):** Compiles and ad-hoc signs an embedded Swift File Provider extension locally via Xcode Command Line Tools (`swiftc`) into `~/Applications/AgentDrive.app`, registering each account directly under Finder Locations (`~/Library/CloudStorage`).
- **Zero-kext WebDAV on macOS & Linux (`--mount-point`):** Serves all accounts over `127.0.0.1` with zero code signing needed, backed by the SQLite index (zero-download `PROPFIND`/`HEAD`), a 3-tier RAM + persistent disk cache (default 2 GB), 4 MB aligned byte-range streaming with read-ahead prefetching, `.metadata_never_index` Spotlight suppression, AppleDouble (`._*`) handling, and a download-storm guard (`--storm-limit` / `--block-storms` returning HTTP 429). On macOS it mounts via `mount_webdav`; on Linux it detects user-space GVfs (`gio mount dav://...`) or `mount.davfs` and cleans up on exit.

## Complete `agentdrive` MCP Tool Surface (18 Tools over Stdio)

`agentdrive mcp` speaks JSON-RPC 2.0 over stdio (`protocolVersion: "2024-11-05"`). Every tool enforces local `ro`/`rw` account gates and returns structured JSON.

| Category | Tool Name | Execution Path | Purpose & Safety Guard |
|---|---|---|---|
| **Account & Index** | `drive_accounts` | Local config + SQLite | Lists connected accounts, isolation mode (`agent-disk`/`readonly`/`full`), `rw`/`ro` guard, indexed file count, and free quota. |
| | `drive_sync` | Drive Changes API -> SQLite | Incrementally syncs remote changes into local SQLite (supports `all` and `full` rebuild). |
| | `drive_ls` | Local SQLite (optional refresh) | Lists a folder instantly with zero blob downloads. |
| | `drive_tree` | Local SQLite | Returns a recursive folder tree in a single call with zero Drive API calls. |
| | `drive_stat` | Local SQLite / Drive metadata | Returns canonical ID, MIME type, size, MD5, modified time, and web link; reports duplicate filename collisions explicitly. |
| **Search & Read** | `drive_search` | Drive API (default) or SQLite (`local: true`) | Server-side full-text search across one or all accounts without downloading files, or instant offline filename search. |
| | `drive_read` | Drive API (bounded) | Reads text files or auto-exported Google Docs (Markdown), Sheets (CSV), and Slides (text) capped at `max_bytes` (default 64 KB). |
| **Direct Writes** | `drive_mkdir` | Drive API (`rw` gate) | Creates a folder path in a writable account. |
| | `drive_upload` | Drive API (`rw` gate) | Uploads one local file to a remote path or folder. |
| | `drive_trash` | Drive API (`rw` gate) | Moves a file or folder to Google Drive Trash (reversible; never permanently deletes). |
| **Git-Like Workspace** | `drive_workspace_pull` | Drive API -> Local dir | Selectively pulls files from a bound folder with `max_file_bytes` cap (default 250 MB) and local-modification protection. |
| | `drive_workspace_status` | Local dir + SQLite | Reports local additions, edits, deletions, remote updates, and conflicts. |
| | `drive_workspace_diff` | Local dir (offline) | Returns unified text diffs against the last pulled baseline. |
| | `drive_workspace_push` | Local dir -> Drive API (`rw` gate) | Pushes local edits with `dry_run`, MD5/timestamp conflict checks, and opt-in trash-only deletes (`allow_delete`). |
| **Audit & Reorganise** | `drive_audit` | Local SQLite (optional refresh) | Computes Drive Health score (`0–100`, grade `A`–`F`), quota/trash breakdown, `age_buckets`, `stale_largest`, `shared_largest`, sharing/ownership counts, exact MD5 duplicate groups, name collisions, root loose files, clutter patterns, empty folders, and largest files. |
| | `drive_plan_validate` | Local SQLite (offline) | Strictly parses (`DisallowUnknownFields`) and validates a declarative `plan.json` against safety invariants before any API call. |
| | `drive_plan_apply` | Drive API (`rw` gate) | Dry-runs or executes a validated plan (`mkdir`, `move`, `trash_duplicate`, `trash_empty_folder`) and writes an atomic rollback journal. |
| | `drive_plan_rollback` | Drive API (`rw` gate) | Previews (`dry_run`) or reverses every operation recorded in a rollback journal. |

## Honest Trade-Offs and Current Limitations

Before adopting `agentdrive`, weigh these real constraints:

- **One-time BYO OAuth setup (~2 minutes):** You create one private Google Cloud Desktop App OAuth client (guided by `agentdrive auth setup` or the in-TUI onboarding wizard, with automatic detection of `client_secret_*.json` in `~/Downloads`). The upside is zero third-party token brokers, no CASA security audit, and no shared API rate limits across all your accounts. The downside is a one-time setup step in Google Cloud Console.
- **Zero Node.js runtime for release binaries (Node 24+ only for TUI source builds):** Installing via `curl | sh` bundles `agentdrive-tui` as a standalone ~4.6 MB native executable compiled with Vercel Labs `scriptc` (zero Node.js required at runtime, ~97 ms startup). `go install` installs only the standalone Go CLI and 18-tool MCP server; Node.js 24+ is only needed when developing or building the TUI from a cloned repository (`npm --prefix tui install && make build-tui`).
- **Zero Apple Developer licence or notarisation needed (Native File Provider is macOS-only):** Terminal installs bypass quarantine, WebDAV requires zero signing, and `agentdrive mount --native` compiles and ad-hoc signs the embedded Swift extension locally using Xcode Command Line Tools (`swiftc`) into `~/Applications/AgentDrive.app`. On Linux, use `agentdrive mount` (GVfs `gio mount`, `mount.davfs`, or loopback WebDAV), the CLI, or the MCP server.
- **Metadata-only local index:** SQLite stores paths, sizes, MD5 hashes, MIME types, and timestamps, not full-text file bodies. Full-text search uses Google Drive's server-side search index (`drive_search`); offline `--local` search matches filenames locally in SQLite.
- **Read-only Workspace document exports:** Google Docs, Sheets, and Slides export cleanly to Markdown, CSV, and plain text for reading, but structured in-place editing of native Workspace document trees is not yet implemented.

## Decision Guide

- **Use `agentdrive`** when you want AI agents (Claude Code, Codex, Antigravity, Gemini CLI, Cursor) to inspect, search, edit via local tools, or safely reorganise personal or work Google Drives (especially 2 TB–30 TB Gemini/Google One plans) with `drive.file` isolation, local SQLite speed, and atomic rollback.
- **Use `drivemcp.googleapis.com/mcp/v1`** when your organisation is already enrolled in the Google Workspace Developer Preview, runs cloud-hosted Streamable HTTP MCP clients, or specifically needs Workspace ACL/permission and comment tools without installing a local binary.
- **Use `rclone`** when you manage multi-vendor object storage beyond Google Drive or run scripted headless transfers on Linux servers.
- **Use Google Drive for desktop** when a human user only needs standard consumer Finder sync and no agent tooling.
- **Do not start new setups on `@modelcontextprotocol/server-gdrive`:** it is archived, read-only, and unmaintained.

## Try `agentdrive` Offline in 10 Seconds (Zero OAuth)

Verify the CLI, SQLite audit, 18-tool MCP server, and TUI locally before touching your Google account:

```bash
curl -fsSL https://cheese-zj.github.io/agentdrive/install.sh | sh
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

Repository: `https://github.com/cheese-zj/agentdrive`
Documentation site: `https://cheese-zj.github.io/agentdrive/`
