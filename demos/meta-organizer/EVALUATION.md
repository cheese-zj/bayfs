# Fresh-Context Multi-Agent Evaluation (Meta-Prompting Loop)

To validate `agentdrive` as a genuinely agent-native tool, we ran a two-round clean-room evaluation using isolated subagents with zero prior conversation context and zero Go source inspection.

## Experiment Design

- **Round 1 (Baseline):** Fresh subagent given only `bin/agentdrive`, `--help`, and the initial 40-line `skills/agentdrive/SKILL.md` on `demo seed --scenario messy` (18 items in `personal`, 3 items in `work`).
- **Intervention:** Fixed every empirical UX bug and footgun surfaced by Round 1 (`DisallowUnknownFields` strict plan parsing, `agentdrive plan schema`, full MCP plan `inputSchema`, rollback-safe `trash_empty_folder`, accurate `plan rollback --dry-run` simulation, instant SQLite `agentdrive tree` + `drive_tree`, single-printed errors, non-null JSON slices) and introduced the 4-stage meta-prompting skill (`skills/agentdrive-organizer/SKILL.md`: Scout -> Taxonomist -> Adversarial Verifier -> Reversible Executor).
- **Round 2 (Clean-Room Verification):** Brand-new fresh subagent given only the upgraded binary and both skills on a harder sandbox (`demo seed --scenario hard`: 23 items including a 420 MB duplicate `.mov`, nested duplicate receipts, colliding `budget.csv`, untitled Google Docs/Sheets, and 4 legacy/emptied folders).

## Quantitative Results

| Metric | Round 1 (Baseline, `messy`) | Round 2 (Upgraded, `hard`) |
|---|---|---|
| First-try `plan validate` pass | No (required 4 blind schema probes) | **Yes (0 guesswork)** |
| Metadata discovery calls (Stage 1) | 12+ `ls` calls + 4 schema probes | **4 local calls** (`accounts`, `tree`, `audit`) |
| Oversized video bytes downloaded | 0 B | **0 B** |
| Duplicate storage reclaimed | 232 B | **440,402,228 B (420 MB)** |
| Final `duplicate_group_count` | 0 | **0** |
| Final `name_collision_count` | 0 | **0** |
| Final `root_loose_file_count` | 0 | **0** |
| Final `clutter_file_count` | 0 | **0** |
| Final `empty_folder_count` | 2 (no `trash_empty_folder` op) | **0** |
| `plan rollback --dry-run` accuracy | 0/13 created folders predicted | **34/34 exact 1-for-1 fidelity** |
| Post-rollback state parity | Exact match | **Exact match (all 21 items)** |
| Strict schema unknown-key rejection | Silently passed & moved to `/` | **Rejected cleanly (exit 1)** |

## Key Takeaways

1. **Strict schemas beat polite defaults for AI agents:** Silently ignoring unknown JSON keys (`"dest"` instead of `"to_folder"`) caused a dangerous silent move to `/`. Enabling `DisallowUnknownFields` + `plan schema` eliminated the entire failure class.
2. **One `tree` command replaces 12+ `ls` calls:** Because SQLite already holds the full hierarchy, exposing `tree` / `drive_tree` dramatically reduced agent turns and token overhead.
3. **Cognitive separation works:** Separating read-only reconnaissance (`Scout`), declarative planning (`Taxonomist`), invariant checking (`Adversarial Verifier`), and reversible execution (`Executor`) produced zero-error, fully auditable plans on the first pass.
