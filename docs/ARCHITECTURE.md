# agentdrive Architecture & Design

`agentdrive` is an agent-native Google Drive CLI, local metadata indexer, workspace sync tool, and MCP server written in Go.

Its core premise: many developers now hold 2 TB–30 TB of bundled Google Drive storage (via Google AI / Gemini plans), yet POSIX mounts (`rclone`, Google Drive for desktop) are poor primary interfaces for AI agents.

## Why Not a Dumb POSIX Mount?

1. **Search storms:** Agents run `find` and `rg` recursively. Over a mounted cloud filesystem, grepping downloads every file over the network and triggers Drive API throttling.
2. **Unsafe blast radius:** A live read-write mount lets an agent `rm -rf` or overwrite cloud files with no dry-run, diff, or conflict check.
3. **Opaque Google Docs/Sheets:** Native Workspace files have no raw bytes and break on naive POSIX writes.
4. **Missing token discipline:** Dumping raw API responses or huge binary files wastes agent context windows.

## Design Principles

- **Local-first metadata, lazy blobs:** Sync file trees across multiple Google accounts into local SQLite via the Drive Changes API. `ls`, `find`, `tree`, and `stat` hit SQLite in milliseconds with zero network calls. Blobs download only on explicit `pull` or bounded `read`.
- **Isolated by default (Angle A), extensible to full Drive (Angle B):**
  - Default profile mode is `agent-disk` (`drive.file` scope), rooted at an app-created `AgentDrive/` folder. Agents cannot see or damage personal Drive files outside this workspace.
  - Opt-in modes (`readonly` with `drive.readonly`, `full` with `drive`) unlock existing personal/work Drives using the exact same BYO OAuth client ID.
- **One BYO OAuth client, unlimited accounts:** Users set up one private Desktop App OAuth client in Google Cloud (guided step-by-step with deep links and auto-import from `~/Downloads`). No CASA audit, no shared rate limits, no 7-day token expiry once set to "In Production", and one client authenticates all of the user's Google accounts.
- **Git-like workspace safety:** Bind a local directory to a remote Drive folder. Agents edit normal local files with standard tools (`python`, `duckdb`, `rg`, `ffmpeg`), inspect `status` and `diff`, and push with conflict detection, dry-run previews, and trash-only deletes.
- **Single binary, three agent surfaces:** CLI (`--json` everywhere), stdio MCP server (`agentdrive mcp`), and an installable agent skill (`skills/agentdrive/SKILL.md`).

## High-Level Component Layout

```
cmd/agentdrive/         Main Go binary entrypoint
internal/
  config/               XDG paths, config.json, account profiles, OAuth client registry
  auth/                 BYO OAuth guided wizard, Downloads auto-detector, PKCE loopback server, token store
  drive/                Drive Backend interface + Google Drive v3 adapter + FakeBackend + disk-persisted LocalMockBackend
  index/                Pure-Go SQLite metadata cache, Change Token incremental sync, path resolution & disambiguation
  workspace/            Git-like local workspace binding (.agentdrive/workspace.json), pull, status, diff, push, ignore rules
  organize/             Instant SQLite Drive audit, strict declarative plan validator, executor, and atomic rollback journal
  mount/                Kext-free local WebDAV loopback server (SQLite browsing, LRU cache, Finder junk filter, 429 storm guard)
  app/                  Shared service runtime consumed by CLI and MCP
  mcp/                  JSON-RPC 2.0 stdio MCP server (18 tools with strict plan JSON schemas)
  cli/                  Cobra command tree (`auth`, `accounts`, `ls`, `tree`, `audit`, `plan`, `mount`, `tui`, `workspace`, `demo`, `mcp`)
tui/                    Interactive terminal UI powered by Vercel Labs `tui` (`Explorer`, `Audit`, `Plan & Rollback`, `Search`)
skills/
  agentdrive/           Core agent skill (Claude Code, Codex, Antigravity, Gemini CLI)
  agentdrive-organizer/ 4-stage Meta-Prompting Drive Organizer playbook (Scout -> Taxonomist -> Verifier -> Executor)
demos/meta-organizer/   Zero-OAuth runnable demo walkthrough
```

## Storage Layout

- Config directory (`~/.config/agentdrive/` or `$AGENTDRIVE_CONFIG_DIR`):
  - `config.json`: accounts, default account, OAuth client registry, safety defaults
  - `clients/<name>.json`: imported Google Desktop App `client_secret_*.json` (`0600`)
  - `tokens/<account>.json`: OAuth2 refresh/access tokens (`0600`)
- Data directory (`~/.local/share/agentdrive/` or `$AGENTDRIVE_DATA_DIR`):
  - `index.db`: SQLite database (WAL mode) storing file metadata, sync tokens, and cached quota snapshots
- Workspace directory (any local project directory):
  - `.agentdrive/workspace.json`: bound account, remote root ID/path, baseline file states, export preferences
  - `.agentdriveignore`: gitignore-style exclusions (defaults ignore `.DS_Store`, `._*`, `.agentdrive/`, `.git/`, `node_modules/`)

## SQLite Schema (`index.db`)

- `accounts_state`: `account` PK, `root_folder_id`, `root_folder_name`, `change_token`, `last_sync_at`, `quota_limit`, `quota_usage`, `quota_drive_usage`, `quota_trash_usage`, `email`
- `files`: `(account, id)` PK, `name`, `mime_type`, `size`, `md5`, `modified_time`, `trashed`, `is_folder`, `parents_json`, `web_view_link`, `shared`, `owned_by_me`
- `file_parents`: `(account, file_id, parent_id)` PK — indexed for O(1) folder listing and path resolution

### Duplicate Filename Handling

Google Drive allows multiple files with the exact same name in one folder.
- Every item has a canonical Drive ID (`id:<file_id>`), accepted anywhere a path is expected.
- When resolving a path like `personal:/notes/report.md`, if multiple non-trashed siblings match, `agentdrive` reports the collision clearly with each file's ID, size, and modified time instead of silently picking the wrong file.

## Safety Invariants

1. **Local access gate:** Every mutating operation (`push`, `upload`, `mkdir`, `rm`) checks `account.Access == "rw"` before touching the API.
2. **Trash-only deletes:** `agentdrive` only sets `trashed = true`; it never calls permanent `files.delete`.
3. **No silent clobber:** `push` verifies the remote file's `md5` / `modifiedTime` matches the workspace baseline before uploading (overridable only with `--force`).
4. **Size guards:** `pull` enforces `--max-size` (default 250 MB per file unless overridden) and `read` enforces strict byte limits (default 64 KB) to protect local disks and agent context windows.
5. **No noise uploads:** macOS junk (`.DS_Store`, `._*`) and VCS internals (`.git/`, `.agentdrive/`) are ignored by default.

## Roadmap

- **v1 (Current):** Guided BYO OAuth onboarding, multi-account profiles, SQLite incremental index, hybrid search, Git-like workspace (`bind`, `pull`, `status`, `diff`, `push`), bounded `read`, stdio MCP server, agent skill.
- **v2:** Optional read-only / scoped local NFSv3 mount (`agentdrive mount` via pure-Go NFSv3, zero kernel extensions), native Google Docs/Sheets structured patching, macOS Keychain token backend, multi-account pooled storage routing.
