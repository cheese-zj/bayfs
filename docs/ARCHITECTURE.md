# agentdrive Architecture & Design

`agentdrive` is a local-first Google Drive CLI, SQLite metadata indexer, Git-like workspace sync tool, declarative Drive organiser with rollback journals, 18-tool stdio MCP server, standalone native 4-tab analytical & onboarding terminal UI (`agentdrive-tui`, compiled with Vercel Labs `scriptc` with zero Node.js required at runtime), and zero-kext macOS and Linux mounter written in Go (plus an embedded Swift File Provider extension on macOS, GVfs/davfs2/WebDAV mounting on Linux, and Node.js 24+ only when building the TUI from source).

Its core premise: many developers hold 2 TB–30 TB of bundled Google Drive storage (via Google AI / Gemini / Google One plans), yet bare POSIX mounts (`rclone`, Google Drive for desktop) are poor primary interfaces for AI agents.

## Why Not a Bare POSIX Mount?

1. **Search storms:** Agents run `find` and `rg` recursively. Over a mounted cloud filesystem, content grepping downloads every file over the network and triggers Drive API throttling.
2. **Unsafe blast radius:** A live read-write mount lets an agent `rm -rf` or overwrite cloud files with no dry-run, diff, or conflict check.
3. **Opaque Google Docs/Sheets:** Native Workspace files have no raw bytes and break on naive POSIX writes.
4. **Missing token discipline:** Dumping raw API responses or huge binary files wastes agent context windows.

## Design Principles

- **Local-first metadata, lazy blobs:** Sync file trees across multiple Google accounts into local SQLite via the Drive Changes API. `ls`, `tree --limit 0` (uncapped `parent_id`-tagged trees), `stat`, `audit [target]`, pooled `audit --all` (combined quota, cross-account MD5 duplicates, composite Drive Health score `0–100` / grade `A`–`F`, age/staleness buckets, sharing/ownership exposure), and offline filename search (`--local`) hit SQLite in milliseconds with zero network calls. Blobs download only on explicit `pull`, `download`, bounded `read`, or on-demand mount reads.
- **Isolated by default (Angle A), extensible to full Drive (Angle B):**
  - Default profile mode is `agent-disk` (`drive.file` scope), rooted at an app-created `AgentDrive/` folder. Agents cannot see or modify personal Drive files outside this workspace.
  - Opt-in modes (`readonly` with `drive.readonly`, `full` with `drive`) grant access to existing personal or work Drives using the exact same BYO OAuth client ID.
- **One BYO OAuth client, unlimited accounts:** Users create one private Desktop App OAuth client in Google Cloud (guided step-by-step via `agentdrive auth setup` or `agentdrive tui --setup`, with deep links and live `~/Downloads` JSON detection via `agentdrive auth scan`). No CASA audit, no shared rate limits, no 7-day token expiry once published, and one client authenticates all of the user's Google accounts.
- **Git-like workspace safety:** Bind a local directory to a remote Drive folder. Agents edit normal local files with standard tools (`python`, `duckdb`, `rg`, `ffmpeg`), inspect `status` and `diff`, and push with MD5/timestamp conflict checks, dry-run previews, and trash-only deletes.
- **Declarative bulk reorganisation with atomic undo:** Bulk renames, moves, MD5 deduplication, and empty-folder cleanup compile into a strict `plan.json` (`DisallowUnknownFields`), validate offline, dry-run, apply with a persisted rollback journal, and undo in one command or TUI click.
- **Two native binaries, four user and agent surfaces:** `agentdrive` ships the JSON CLI (`--json` everywhere), 18-tool stdio MCP server (`agentdrive mcp`), and zero-kext macOS/Linux mounter (`agentdrive mount`), while `agentdrive-tui` ships the standalone ~4.6 MB native 4-tab analytical & onboarding TUI (~97 ms startup, zero Node.js at runtime), paired with two installable Agent Skills (`skills/`).

## High-Level Component Layout

```text
cmd/agentdrive/             Main Go binary entrypoint
internal/
  config/                   XDG paths, config.json, account profiles, OAuth client registry, target parser
  auth/                     BYO OAuth guided wizard, Downloads JSON detector (`auth scan`), PKCE loopback server, token store
  drive/                    Drive Backend interface + Google Drive v3 adapter + FakeBackend + disk-persisted LocalMockBackend
  index/                    Pure-Go SQLite metadata cache (`modernc.org/sqlite`), Change Token incremental sync, path resolution
  workspace/                Git-like local workspace binding (.agentdrive/workspace.json), pull, status, diff, push, ignore rules
  organize/                 Instant SQLite Drive audit (`audit [target]` and pooled `audit --all`, Drive Health score A–F,
                            staleness/age buckets, sharing/ownership exposure), strict declarative plan validator
                            (`DisallowUnknownFields`), executor, and rollback journal
  mount/                    Shared DriveFS, 3-tier RAM/disk cache, aligned byte-range streaming, Finder junk filter, 429 storm guard,
                            WebDAV server (`webdav.go`), and localhost File Provider HTTP bridge (`fp_api.go`)
  app/                      Shared service runtime consumed by CLI, MCP, and mount servers
  mcp/                      JSON-RPC 2.0 stdio MCP server (`protocolVersion: "2024-11-05"`, 18 tools with strict plan schemas)
  cli/                      Cobra command tree (`auth` incl. `scan` and `doctor [--verify]`, `accounts`, `account` incl.
                            `set-default`/`set-access`/`remove` with SQLite purge and `--json`, `ls`, `tree --limit 0`,
                            `audit --all`, `plan`, `mount` incl. `status`, `mount_darwin.go`, `mount_linux.go`, and
                            `fileprovider_darwin.go` `--native`/`native-status`/`native-remove` with `--json`,
                            `tui` locating standalone `agentdrive-tui` with opt-in `--agent`, `workspace`, `demo`, `mcp`)
macos/
  fileprovider/             Embedded Swift `NSFileProviderReplicatedExtension` + host app + plists/entitlements (`embed.go`),
                            compiled and ad-hoc signed locally on demand via `swiftc` into `~/Applications/AgentDrive.app`
tui/                        Standalone 4-tab analytical & onboarding studio built on Vercel Labs `tui` (0.4.1) and compiled
                            via `scriptc` (100% static coverage, ~4.6 MB native binary `bin/agentdrive-tui`, ~97 ms startup,
                            zero Node.js at runtime; Node 24+ only for dev/source builds):
                            `1 Overview`, `2 Treemap`, `3 Hygiene & Plans`, and `4 Setup & Health` (`tui/src/views/`),
                            plus global `Ctrl+F` Analytical Filter modal and `Ctrl+K` Command Palette
skills/
  agentdrive/               Core agent skill (Claude Code, Codex, Antigravity, Gemini CLI, Cursor)
  agentdrive-organizer/     4-stage Meta-Prompting Drive Organiser playbook (Scout -> Taxonomist -> Verifier -> Executor)
demos/meta-organizer/       Zero-OAuth runnable demo walkthrough (`README.md`)
```

## Mount Architecture (Zero-Kext macOS & Linux Parity)

All mount modes share `internal/mount.DriveFS`: SQLite-backed directory enumeration (zero blob downloads for listings), a 3-tier memory + persistent disk cache (default 128 MB RAM + 2 GB disk), 4 MB aligned byte-range streaming with read-ahead prefetching, automatic read-only Google Docs/Sheets/Slides export (`.md`/`.csv`/`.txt`), deterministic duplicate-filename disambiguation, read-only default (opt-in `--read-write` with trash-only deletes), and a download-storm guard (`--storm-limit` / `--block-storms` returning HTTP 429). Zero Apple Developer licence or notarisation is required: terminal installs bypass macOS quarantine, WebDAV requires zero code signing, and `--native` compiles and ad-hoc signs locally with `swiftc`.

1. **Native macOS File Provider (`agentdrive mount --native`):**
   - `internal/cli/fileprovider_darwin.go` compiles and ad-hoc signs the embedded Swift sources in `macos/fileprovider/` locally using Xcode Command Line Tools (`swiftc`) into `~/Applications/AgentDrive.app` (containing `AgentDriveFileProvider.appex`), caching the build by SHA-256 hash.
   - `internal/mount/fp_api.go` serves an authenticated localhost HTTP bridge (`/_agentdrive/fp/v1/`, default `127.0.0.1:8789`) protected by a 256-bit shared token (`fp-bridge.token`).
   - Each connected account registers as a macOS File Provider domain under Finder Locations (`~/Library/CloudStorage`). Background Changes API sync signals Finder's working set automatically when remote changes arrive. Manage domains with `agentdrive mount native-status [--json]` and `agentdrive mount native-remove [--json]`.
2. **Zero-Kext Loopback WebDAV on macOS & Linux (`agentdrive mount --mount-point <dir>`):**
   - `internal/mount/webdav.go` serves one or all connected accounts over `127.0.0.1:8787` with zero kernel extensions or code signing.
   - **macOS (`mount_darwin.go`):** Mounts via `mount_webdav`, suppresses Spotlight indexing (`.metadata_never_index`), isolates AppleDouble (`._*`) sidecar writes cleanly, coalesces macOS 0-byte create patterns in `--read-write` mode, and unmounts cleanly on `SIGINT`/`SIGTERM`.
   - **Linux (`mount_linux.go`):** Automatically mounts via user-space GVfs (`gio mount dav://127.0.0.1:8787`) or `mount.davfs` (`davfs2`), or exposes the loopback WebDAV endpoint directly for any file manager, and unmounts cleanly on `SIGINT`/`SIGTERM`.
3. **Cross-Platform External Mount Status (`agentdrive mount status [--json]`):**
   - Inspects active WebDAV mounts on both macOS and Linux alongside registered macOS File Provider domains. The TUI's `4 Setup & Health` tab reads this live state without terminating or disturbing externally managed mounts on exit.

## Storage Layout

- Config directory (`~/.config/agentdrive/` or `$AGENTDRIVE_CONFIG_DIR`):
  - `config.json`: accounts, default account, OAuth client registry, safety defaults
  - `clients/<name>.json`: imported Google Desktop App `client_secret_*.json` (`0600`)
  - `tokens/<account>.json`: OAuth2 refresh/access tokens (`0600`)
  - `fp-bridge.token`: 256-bit localhost shared secret for the macOS File Provider bridge (`0600`)
- Data directory (`~/.local/share/agentdrive/` or `$AGENTDRIVE_DATA_DIR`):
  - `index.db`: SQLite database (WAL mode) storing file metadata, sync tokens, and cached quota snapshots (`account remove` purges the removed account's rows cleanly)
  - `journals/<id>.json`: atomic rollback journals written by `plan apply`
- Cache directory (`~/Library/Caches/agentdrive/mount` on macOS, `~/.cache/agentdrive/mount` on Linux, or `$AGENTDRIVE_CACHE_DIR`):
  - Persistent disk cache for WebDAV and File Provider mounts
- Native macOS File Provider bundle (when using `--native`):
  - `~/Applications/AgentDrive.app`: locally compiled host app + `AgentDriveFileProvider.appex`
- Workspace directory (any bound local project directory):
  - `.agentdrive/workspace.json`: bound account, remote root ID/path, baseline file states, export preferences
  - `.agentdriveignore`: gitignore-style exclusions (defaults ignore `.DS_Store`, `._*`, `.agentdrive/`, `.git/`, `node_modules/`)

## SQLite Schema (`index.db`)

- `accounts_state`: `account` PK, `root_folder_id`, `root_folder_name`, `change_token`, `last_sync_at`, `quota_limit`, `quota_usage`, `quota_drive_usage`, `quota_trash_usage`, `email`
- `files`: `(account, id)` PK, `name`, `mime_type`, `size`, `md5`, `modified_time`, `trashed`, `is_folder`, `parents_json`, `web_view_link`, `shared`, `owned_by_me`
- `file_parents`: `(account, file_id, parent_id)` PK, indexed for O(1) folder listing and path resolution

### Duplicate Filename Handling

Google Drive allows multiple files with the exact same name in one folder.

- Every item has a canonical Drive ID (`id:<file_id>`), accepted anywhere a path is expected.
- When resolving a path like `personal:/notes/report.md`, if multiple non-trashed siblings match, `agentdrive` reports the collision explicitly with each file's ID, size, and modified time instead of silently picking the wrong file.

## Safety Invariants

1. **Local access gate:** Every mutating operation (`push`, `upload`, `mkdir`, `mv`, `rm`, `plan apply`, `plan rollback`) checks `account.Access == "rw"` before touching the API.
2. **Trash-only deletes:** `agentdrive` only sets `trashed = true`; it never calls permanent `files.delete`.
3. **Strict plan decoding & atomic undo:** `plan.json` decoding uses `DisallowUnknownFields` so mistyped LLM keys fail fast before any API call; every `plan apply` records a rollback journal (`plan rollback`) with exact dry-run simulation.
4. **No silent clobber:** `workspace push` verifies the remote file's `md5` / `modifiedTime` matches the workspace baseline before uploading (overridable only with `--force`).
5. **Size & storm guards:** `workspace pull` enforces `--max-size` (default 250 MB per file), `read` enforces strict byte caps (default 64 KB), and `mount` defaults to read-only with an optional HTTP 429 download-storm limiter (`--storm-limit` / `--block-storms`).
6. **No noise uploads:** macOS junk (`.DS_Store`, `._*`) and VCS internals (`.git/`, `.agentdrive/`) are ignored by default.

## Roadmap

- **Current (`v0.2.0`):** Prebuilt standalone native `agentdrive-tui` binary compiled via `scriptc` (100% static coverage, ~4.6 MB, ~97 ms startup, zero Node.js required at runtime) shipped alongside `agentdrive` in `install.sh` and `make build-all` / `make install`; refocused 4-tab analytical & onboarding TUI (`1 Overview`, `2 Treemap`, `3 Hygiene & Plans`, `4 Setup & Health`) plus global `Ctrl+F` Analytical Filter modal, `Ctrl+K` Command Palette, and opt-in `--agent` automation flag; pooled multi-account `audit --all` (cross-account MD5 duplicates, composite Drive Health score `0–100` / grade `A`–`F`, age/staleness buckets, sharing/ownership exposure, quota/trash breakdown); uncapped `tree --limit 0` (`parent_id`-tagged); cross-platform `mount status` and macOS (`--native` File Provider + `mount_webdav`) and Linux (GVfs `gio mount`, `mount.davfs`, loopback WebDAV) mount parity; live `auth doctor [--verify]` diagnostics; complete `--json` output across `account` management (with SQLite purge on remove) and native File Provider subcommands; 18-tool stdio MCP server; Git-like workspaces; declarative Drive organiser with atomic rollback journals; offline demo sandbox; and two Agent Skills.
- **Next:** Structured in-place editing for native Google Docs and Sheets, macOS Keychain / OS keyring token storage backend, multi-account pooled storage placement rules, and native Windows mount integration.
