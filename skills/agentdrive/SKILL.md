---
name: agentdrive
description: Operate Google Drive safely via agentdrive (local SQLite metadata index, server-side search, bounded reads, and Git-like pull/diff/push workspaces across multiple accounts). Use whenever reading, searching, storing, or syncing files in Google Drive.
---

# agentdrive Skill

Use `agentdrive` (CLI with `--json`, or its MCP tools) instead of running recursive `find`/`rg` over a mounted cloud filesystem.

## Core Rules

1. **Discover accounts first:** Run `agentdrive accounts --json` to see available Google accounts, isolation modes (`agent-disk`, `readonly`, `full`), write permissions (`rw`/`ro`), and free storage.
2. **Search remotely or via SQLite, never by bulk-downloading:**
   - Server-side full-text search: `agentdrive search "<query>" --all --json`
   - Instant offline filename search: `agentdrive search "<query>" --all --local --json`
   - Folder listing (SQLite, instant): `agentdrive ls <account>:/path --json`
3. **Check size before reading or pulling:**
   - Run `agentdrive stat <account>:/path --json` to check MIME type and byte size.
   - Use `agentdrive read <account>:/path --max-bytes 32768 --json` for text files or Google Docs/Sheets (auto-exported to Markdown/CSV).
4. **Use Git-like workspaces for multi-file analysis or edits:**
   - Bind a local directory: `agentdrive workspace bind <account>:/<folder>`
   - Pull selectively: `agentdrive workspace pull <subpath-or-glob>`
   - Inspect changes: `agentdrive workspace status --json` and `agentdrive workspace diff`
   - Always preview before writing: `agentdrive workspace push --dry-run --json`
   - Push only after reviewing dry-run output: `agentdrive workspace push`
5. **Handle duplicate Drive names by ID:** If `agentdrive` reports an ambiguous path, address the exact file with `<account>:id:<file_id>`.
6. **Respect safety boundaries:**
   - Never ask to override `--force` or `--allow-delete` without explicit user approval.
   - All deletions via `agentdrive rm` or `--allow-delete` move files to Google Drive Trash (reversible).

## First-Time User Setup

If `agentdrive accounts` shows no configured accounts, instruct the user to run:

```bash
agentdrive auth setup
agentdrive auth login personal
```

One private Google Cloud Desktop App OAuth client works for all of the user's Google accounts with no CASA audit and no 7-day token expiry once published.
