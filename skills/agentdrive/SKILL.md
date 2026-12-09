---
name: agentdrive
description: Operate Google Drive safely via agentdrive (local SQLite metadata index, pooled multi-account audits, server-side search, bounded reads, single-file downloads, Git-like pull/diff/push workspaces, declarative reorganisation plans with rollback journals, zero-kext macOS and Linux mounts, and standalone native 4-tab TUI). Use whenever reading, searching, storing, organising, or syncing files in Google Drive.
---

# agentdrive Skill

Use `agentdrive` (CLI with `--json`, or its 18-tool stdio MCP server `agentdrive mcp`) instead of running recursive `find`/`rg` over a mounted cloud filesystem.

## Core Rules

1. **Discover accounts & verify health first:**
   - List accounts, isolation modes (`agent-disk`, `readonly`, `full`), local write guards (`rw`/`ro`), and free quotas: `agentdrive accounts --json`
   - Diagnose token expiry, live token refresh, `PATH`, and File Provider readiness: `agentdrive auth doctor [--verify] --json`
2. **Explore via SQLite (instant, zero API calls):**
   - Full folder hierarchy in one call (pass `--limit 0` for uncapped `parent_id`-tagged trees): `agentdrive tree <account>:/ --limit 0 --json`
   - Single directory listing: `agentdrive ls <account>:/path --json`
   - Single-account Drive Health (`0–100`, grade `A`–`F`), staleness, sharing, quota/trash, and messiness audit: `agentdrive audit <account>:/ --json`
   - Pooled multi-account audit (combined quota, cross-account MD5 duplicates, composite health score, staleness & sharing analytics): `agentdrive audit --all --json`
   - Refresh remote changes incrementally: `agentdrive sync <account> --json`
3. **Search without bulk-downloading:**
   - Server-side full-text search across all accounts: `agentdrive search "<query>" --all --json`
   - Instant offline SQLite filename search: `agentdrive search "<query>" --all --local --json`
4. **Inspect before reading, downloading, or pulling:**
   - Check MIME type and size first: `agentdrive stat <account>:/path --json`
   - Bounded text / Google Doc read (Docs -> Markdown, Sheets -> CSV, Slides -> text):
     `agentdrive read <account>:/path --max-bytes 16384 --json`
   - Download one remote file (or export a Google Doc/Sheet/Slide) to disk with a size guard:
     `agentdrive download <account>:/path [local-path] --max-size 262144000 --json`
   - Handle duplicate Drive filenames by ID: `<account>:id:<file_id>`.
5. **Use Git-like workspaces (`workspace` / `ws`) for local analysis & edits:**
   - Bind a local folder: `agentdrive workspace bind <account>:/<folder> --dir <path> --json`
   - Pull selectively with size guard: `agentdrive workspace pull [filters...] --dir <path> --max-size 262144000 --json`
   - Check changes & diffs: `agentdrive workspace status --dir <path> --json` and `agentdrive workspace diff --dir <path>`
   - Preview then push: `agentdrive workspace push --dir <path> --dry-run --json` then `agentdrive workspace push --dir <path> --json`
6. **Use Declarative Plans for Drive Reorganisation (never blind `mv`/`rm` loops):**
   - Get strict JSON schema & example: `agentdrive plan schema`
   - Validate offline: `agentdrive plan validate <plan.json> --json`
   - Preview dry-run: `agentdrive plan apply <plan.json> --dry-run --json`
   - Apply (saves atomic rollback journal): `agentdrive plan apply <plan.json> --json`
   - Undo cleanly anytime: `agentdrive plan rollback <journal.json> [--dry-run] --json`
   - List journals: `agentdrive plan journals --json`
   - Interactive visual review for humans in Tab 3 (`Hygiene & Plans`) of the standalone native 4-tab TUI: `agentdrive tui --plan <plan.json>`
   - For multi-step Drive sorting, also load `skills/agentdrive-organizer/SKILL.md`.
7. **Direct single-item & account operations (writable `rw` accounts only for Drive writes):**
   - `agentdrive mkdir <account>:/path`
   - `agentdrive upload <local-file> <account>:/path`
   - `agentdrive mv <account>:/src <account>:/dest [--rename new-name]`
   - `agentdrive rm <account>:/path` (always moves to Google Drive Trash, reversible)
   - Account controls with full `--json` output: `agentdrive account set-default <account> --json`, `agentdrive account set-access <account> <rw|ro> --json`, `agentdrive account remove <account> --json` (deletes token and purges SQLite rows).
8. **Optional zero-kext macOS & Linux mounts (read-only by default):**
   - Inspect active WebDAV mounts and macOS File Provider domains: `agentdrive mount status --json`
   - **macOS native File Provider (`--native`):** `agentdrive mount --native --all` (compiles and ad-hoc signs locally via Xcode CLT `swiftc`, zero Apple Developer licence needed; registers accounts under Finder Locations `~/Library/CloudStorage`; manage with `agentdrive mount native-status --json` and `agentdrive mount native-remove --json`).
   - **macOS & Linux WebDAV:** Backed by zero-download `PROPFIND`/`HEAD`, 3-tier RAM + persistent disk cache, 4 MB aligned byte-range streaming with read-ahead prefetching, Spotlight `.metadata_never_index`, AppleDouble `._*` isolation, and deterministic duplicate disambiguation:
     - macOS (`mount_webdav`): `agentdrive mount --all --mount-point ~/Drives/agentdrive --open`
     - Linux (GVfs `gio mount dav://...`, `mount.davfs`, or loopback WebDAV on `127.0.0.1:8787`): `agentdrive mount --all --mount-point ~/Drives/agentdrive`
   - Pass `--read-write` explicitly for writes (coalesces 0-byte creates, protects native Google Docs, trashes deletes reversibly).
9. **Standalone native 4-tab TUI for human onboarding & analytics (`agentdrive tui`):**
   - Bundled as `agentdrive-tui` (zero Node.js required) with four analytical tabs (`1 Overview`, `2 Treemap`, `3 Hygiene & Plans`, `4 Setup & Health`), global `Ctrl+F` Analytical Filter modal, and `Ctrl+K` Command Palette. Pass `--agent` explicitly only when opt-in TUI automation is required (off by default).

## Strict `plan.json` Schema Reference

Unknown JSON keys are rejected strictly. Allowed `op` values:

```json
{
  "version": 1,
  "account": "personal",
  "summary": "Short description of reorganisation",
  "operations": [
    { "op": "mkdir", "path": "/Finance/2026", "reason": "Group invoices" },
    { "op": "move", "file_id": "fil_0002", "to_folder": "/Finance/2026", "rename": "2026-02-15-invoice.pdf", "reason": "Normalise name" },
    { "op": "trash_duplicate", "file_id": "fil_0003", "keep_id": "fil_0002", "reason": "Exact MD5 duplicate" },
    { "op": "trash_empty_folder", "file_id": "fld_0014", "reason": "Remove unused empty folder" }
  ]
}
```

## Safety Boundaries

- Never override `--force` or `--allow-delete` without explicit user approval.
- Never attempt writes on `ro` / `readonly` accounts.
- Never run `read` on large binaries, videos, or archives; move them via metadata (`plan` / `mv`) without downloading a single byte.
