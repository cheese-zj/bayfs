---
name: agentdrive
description: Operate Google Drive safely via agentdrive (local SQLite metadata index, server-side search, bounded reads, Git-like pull/diff/push workspaces, Drive audits, declarative reorganisation plans with rollback journals, kext-free WebDAV mount, and Vercel Labs TUI). Use whenever reading, searching, storing, organising, or syncing files in Google Drive.
---

# agentdrive Skill

Use `agentdrive` (CLI with `--json`, or its 18-tool stdio MCP server `agentdrive mcp`) instead of running recursive `find`/`rg` over a mounted cloud filesystem.

## Core Rules

1. **Discover accounts first:** Run `agentdrive accounts --json` to see connected accounts, isolation modes (`agent-disk`, `readonly`, `full`), local write guards (`rw`/`ro`), and free storage quotas.
2. **Explore via SQLite (instant, zero API calls):**
   - Full folder hierarchy in one call: `agentdrive tree <account>:/ --json`
   - Single directory listing: `agentdrive ls <account>:/path --json`
   - Health & messiness audit: `agentdrive audit <account>:/ --json`
   - Refresh remote changes incrementally: `agentdrive sync <account> --json`
3. **Search without bulk-downloading:**
   - Server-side full-text search across all accounts: `agentdrive search "<query>" --all --json`
   - Instant offline filename search: `agentdrive search "<query>" --all --local --json`
4. **Inspect before reading or pulling:**
   - Check MIME type and size first: `agentdrive stat <account>:/path --json`
   - Bounded text / Google Doc read (Docs -> Markdown, Sheets -> CSV, Slides -> text):
     `agentdrive read <account>:/path --max-bytes 16384 --json`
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
   - Interactive visual review for humans: `agentdrive tui --plan <plan.json>`
   - For multi-step Drive sorting, also load `skills/agentdrive-organizer/SKILL.md`.
7. **Direct single-item operations (writable `rw` accounts only):**
   - `agentdrive mkdir <account>:/path`
   - `agentdrive upload <local-file> <account>:/path`
   - `agentdrive mv <account>:/src <account>:/dest [--rename new-name]`
   - `agentdrive rm <account>:/path` (always moves to Google Drive Trash — reversible)
8. **Optional kext-free macOS Finder mount:**
   - Read-only by default (zero-download `PROPFIND`/`HEAD`, 3-tier RAM + persistent disk cache, aligned byte-range streaming with read-ahead prefetching, Spotlight `.metadata_never_index`, AppleDouble `._*` sidecar overlay, deterministic duplicate disambiguation):
     `agentdrive mount --all --mount-point ~/Drives/agentdrive --open`
   - Pass `--read-write` for writes (coalesces macOS 0-byte creates, protects native Google Docs, trashes deletes reversibly).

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
