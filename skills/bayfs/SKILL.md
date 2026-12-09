---
name: bayfs
description: Operate Google Drive safely via bayfs (local SQLite metadata index, pooled multi-account audits, server-side search, bounded reads, single-file downloads, Git-like pull/diff/push workspaces, declarative reorganisation plans with rollback journals, zero-kext macOS and Linux mounts, and standalone native 4-tab TUI). Use whenever reading, searching, storing, organising, or syncing files in Google Drive.
---

# bayfs Skill

Use `bayfs` (CLI with `--json`, or its 18-tool stdio MCP server `bayfs mcp`) instead of running recursive `find`/`rg` over a mounted cloud filesystem.

## Core Rules

1. **Discover accounts & verify health first:**
   - List accounts, isolation modes (`agent-disk`, `readonly`, `full`), local write guards (`rw`/`ro`), and free quotas: `bayfs accounts --json`
   - Diagnose token expiry, live token refresh, `PATH`, and File Provider readiness: `bayfs auth doctor [--verify] --json`
2. **Explore via SQLite (instant, zero API calls):**
   - Full folder hierarchy in one call (pass `--limit 0` for uncapped `parent_id`-tagged trees): `bayfs tree <account>:/ --limit 0 --json`
   - Single directory listing: `bayfs ls <account>:/path --json`
   - Single-account Drive Health (`0–100`, grade `A`–`F`), staleness, sharing, quota/trash, and messiness audit: `bayfs audit <account>:/ --json`
   - Pooled multi-account audit (combined quota, cross-account MD5 duplicates, composite health score, staleness & sharing analytics): `bayfs audit --all --json`
   - Refresh remote changes incrementally: `bayfs sync <account> --json`
3. **Search without bulk-downloading:**
   - Server-side full-text search across all accounts: `bayfs search "<query>" --all --json`
   - Instant offline SQLite filename search: `bayfs search "<query>" --all --local --json`
4. **Inspect before reading, downloading, or pulling:**
   - Check MIME type and size first: `bayfs stat <account>:/path --json`
   - Bounded text / Google Doc read (Docs -> Markdown, Sheets -> CSV, Slides -> text):
     `bayfs read <account>:/path --max-bytes 16384 --json`
   - Download one remote file (or export a Google Doc/Sheet/Slide) to disk with a size guard:
     `bayfs download <account>:/path [local-path] --max-size 262144000 --json`
   - Handle duplicate Drive filenames by ID: `<account>:id:<file_id>`.
5. **Use Git-like workspaces (`workspace` / `ws`) for local analysis & edits:**
   - Bind a local folder: `bayfs workspace bind <account>:/<folder> --dir <path> --json`
   - Pull selectively with size guard: `bayfs workspace pull [filters...] --dir <path> --max-size 262144000 --json`
   - Check changes & diffs: `bayfs workspace status --dir <path> --json` and `bayfs workspace diff --dir <path>`
   - Preview then push: `bayfs workspace push --dir <path> --dry-run --json` then `bayfs workspace push --dir <path> --json`
6. **Use Declarative Plans for Drive Reorganisation (never blind `mv`/`rm` loops):**
   - Get strict JSON schema & example: `bayfs plan schema`
   - Validate offline: `bayfs plan validate <plan.json> --json`
   - Preview dry-run: `bayfs plan apply <plan.json> --dry-run --json`
   - Apply (saves atomic rollback journal): `bayfs plan apply <plan.json> --json`
   - Undo cleanly anytime: `bayfs plan rollback <journal.json> [--dry-run] --json`
   - List journals: `bayfs plan journals --json`
   - Interactive visual review for humans in Tab 3 (`Hygiene & Plans`) of the standalone native 4-tab TUI: `bayfs tui --plan <plan.json>`
   - For multi-step Drive sorting, also load `skills/bayfs-organizer/SKILL.md`.
7. **Direct single-item & account operations (writable `rw` accounts only for Drive writes):**
   - `bayfs mkdir <account>:/path`
   - `bayfs upload <local-file> <account>:/path`
   - `bayfs mv <account>:/src <account>:/dest [--rename new-name]`
   - `bayfs rm <account>:/path` (always moves to Google Drive Trash, reversible)
   - Account controls with full `--json` output: `bayfs account set-default <account> --json`, `bayfs account set-access <account> <rw|ro> --json`, `bayfs account remove <account> --json` (deletes token and purges SQLite rows).
8. **Optional zero-kext macOS & Linux mounts (read-only by default):**
   - Inspect active WebDAV mounts and macOS File Provider domains: `bayfs mount status --json`
   - **macOS native File Provider (`--native`):** `bayfs mount --native --all` (compiles and ad-hoc signs locally via Xcode CLT `swiftc`, zero Apple Developer licence needed; registers accounts under Finder Locations `~/Library/CloudStorage`; manage with `bayfs mount native-status --json` and `bayfs mount native-remove --json`).
   - **macOS & Linux WebDAV:** Backed by zero-download `PROPFIND`/`HEAD`, 3-tier RAM + persistent disk cache, 4 MB aligned byte-range streaming with read-ahead prefetching, Spotlight `.metadata_never_index`, AppleDouble `._*` isolation, and deterministic duplicate disambiguation:
     - macOS (`mount_webdav`): `bayfs mount --all --mount-point ~/Drives/bayfs --open`
     - Linux (GVfs `gio mount dav://...`, `mount.davfs`, or loopback WebDAV on `127.0.0.1:8787`): `bayfs mount --all --mount-point ~/Drives/bayfs`
   - Pass `--read-write` explicitly for writes (coalesces 0-byte creates, protects native Google Docs, trashes deletes reversibly).
9. **Standalone native 4-tab TUI for human onboarding & analytics (`bayfs tui`):**
   - Bundled as `bayfs-tui` (zero Node.js required) with four analytical tabs (`1 Overview`, `2 Treemap`, `3 Hygiene & Plans`, `4 Setup & Health`), global `Ctrl+F` Analytical Filter modal, and `Ctrl+K` Command Palette. Pass `--agent` explicitly only when opt-in TUI automation is required (off by default).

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
