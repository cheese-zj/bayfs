---
name: agentdrive-organizer
description: Meta-prompting playbook for safely auditing and reorganising a messy Google Drive with agentdrive using a 4-stage Scout -> Taxonomist -> Adversarial Verifier -> Reversible Executor protocol. Use when asked to sort, deduplicate, clean up, or restructure Google Drive folders.
---

# agentdrive Meta-Prompting Drive Organiser

Never sort a Google Drive by running ad-hoc `mv` and `rm` commands in a loop. Always run this 4-stage cognitive protocol so every move is content-verified, schema-validated, previewed, and 100% reversible.

---

## Stage 1: Scout (Read-Only Reconnaissance)

Adopt a **read-only Scout** mindset. Do not propose folder names yet; collect ground truth cleanly with minimal tokens:

1. **Inventory accounts & rules:**
   - Run `agentdrive accounts --json`. Identify writable target accounts (`access: "rw"`) vs read-only reference accounts (`access: "ro"`).
   - For multi-account storage pooling, run `agentdrive audit --all --json` first to inspect combined quota, cross-account MD5 duplicates, composite Drive Health score (`0–100`, grade `A`–`F`), staleness buckets, and sharing exposure.
   - Check read-only reference accounts (e.g. `work`) via `agentdrive tree work:/ --limit 0 --json` for naming handbooks, conventions, or archive rules before deciding names.
2. **Full local picture in 2 calls per target account (zero Drive API calls):**
   - `agentdrive audit <account>:/ --json`
   - `agentdrive tree <account>:/ --limit 0 --json`
3. **Bounded Content-Peeking Budget:**
   - Only inspect **ambiguous text/Doc files** (`Untitled*`, `Scan_*`, `Document_*`, generic `notes.md`/`dump.csv`, or colliding names like duplicate `budget.csv`).
   - Always inspect by ID when paths collide (`<account>:id:<file_id>`).
   - Cap reads strictly at `--max-bytes 4096`.
   - **Hard skip rule:** Never call `read` on videos, audio, images, archives, or non-Google-Doc files larger than 256 KB. Classify them from `stat` metadata, filename, and parent folder alone.

Output a compact internal **File Classification Table** (`file_id`, current path, real semantic topic, date if found inside content, duplicate group if any).

---

## Stage 2: Taxonomist (Declarative Plan Synthesis)

Switch to a **Taxonomist** mindset. Design a clean, minimal, durable folder structure and compile it into one `plan.json`:

1. **Taxonomy principles:**
   - Keep folder depth **shallow (2–3 levels max)** and MECE (mutually exclusive, collectively exhaustive), e.g., `/Finance/2026`, `/Projects/<Name>`, `/Research/<Topic>`, `/Archive/Datasets`, `/Media/{Images,Screenshots,Videos}`.
   - Follow any user or handbook naming convention discovered in Stage 1 (default: `YYYY-MM-DD-kebab-case` when a clear date exists, or clean `kebab-case`).
   - Preserve original file extensions on normal files; do **not** append fake extensions (like `.md`/`.csv`) when renaming native Google Docs/Sheets/Slides.
   - Disambiguate colliding filenames using content-derived names (e.g., `2025-11-budget.csv` vs `2026-01-budget.csv`).
2. **Exact duplicate handling (`trash_duplicate`):**
   - For every exact MD5 duplicate group from `audit`, choose **one** canonical `keep_id` (cleanest name/location, move+rename it if needed) and emit `trash_duplicate` for every other copy citing that `keep_id`.
   - Never trash all copies. Large binary duplicates (e.g. duplicate 400 MB videos) are safe to `trash_duplicate` purely via MD5 without downloading a single byte.
3. **Empty folder cleanup (`trash_empty_folder`):**
   - Include pre-existing empty folders **and** legacy junk folders that will become empty once their files move out.
   - **Ordering rule for nested empty folders:** list child folders BEFORE their parent folder (e.g. trash `/Misc/Temp` before `/Misc`).
4. **Verify exact JSON schema:**
   - Run `agentdrive plan schema` if unsure. Unknown JSON keys are rejected strictly.

---

## Stage 3: Adversarial Verifier (Self-Critique Gate)

Switch to an **Adversarial Critic** mindset. Try to break your own plan before executing anything:

1. Run `agentdrive plan validate <plan.json> --json`: must return `"valid": true` with zero errors.
2. Run `agentdrive plan apply <plan.json> --dry-run --json`: review every action line.
3. Check these 5 invariants explicitly:
   - [ ] Zero bytes of oversized videos/binaries were downloaded during Stage 1.
   - [ ] Zero operations target read-only (`ro`) accounts.
   - [ ] Every `trash_duplicate` references an active `keep_id` with identical MD5 that is NOT trashed.
   - [ ] Every legacy emptied folder (deepest child first) is accounted for so `empty_folder_count` reaches `0`.
   - [ ] Every operation includes a clear `reason` so a human can audit it in 30 seconds.

If working interactively with a human, invite them to review and approve the plan visually in Tab 3 (`Hygiene & Plans`) of the standalone terminal UI:

```bash
agentdrive tui --plan <plan.json>
```

---

## Stage 4: Reversible Executor (Apply & Proof)

1. Apply the validated plan:
   `agentdrive plan apply <plan.json> --json`
2. Record the returned `journal_path`.
3. Verify the resulting Drive with `agentdrive audit <account>:/ --json` and `agentdrive tree <account>:/`:
   - Confirm `duplicate_group_count == 0`, `name_collision_count == 0`, `root_loose_file_count == 0`, `clutter_file_count == 0`, and `empty_folder_count == 0`.
4. Always report the exact **Before vs After** audit table AND the 1-click undo command:
   ```bash
   agentdrive plan rollback <journal_path>
   ```
