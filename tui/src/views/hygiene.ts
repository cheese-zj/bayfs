import { tmpdir } from "node:os"
import { basename, join } from "node:path"
import {
  type Frame,
  type Key,
  paint,
  type Rect,
  ScrollArea,
  split,
  type StyleInput,
  Table,
  type TableColumn,
  type TableRow,
  text,
  truncate,
} from "tui"
import { drawHairlinePanel, PALETTE, whiteSpinner } from "../anim.ts"
import {
  type AccountSummary,
  type AgentDriveClient,
  type AuditFileRef,
  type AuditReport,
  formatBytes,
  type PlanDoc,
  type PlanOperation,
  type PooledAuditReport,
  type ValidationReport,
} from "../client.ts"

export type HygieneCategory = "duplicates" | "clutter" | "collisions" | "root_loose" | "empty_folders" | "stale"

export interface HygieneInspectRef {
  account: string
  id: string
  name: string
  path: string
  mime_type: string
  size: number
  modified_time?: string
  shared?: boolean
  owned_by_me?: boolean
}

export interface HygieneData {
  account: AccountSummary | undefined
  isAutoFromAll: boolean
  audit: AuditReport | null
  pooled: PooledAuditReport | null
  journals: readonly string[]
  generation: number
  loading: boolean
  hasAccounts: boolean
}

export interface HygieneCallbacks {
  getData: () => HygieneData
  onInspect: (item: HygieneInspectRef) => void
  onRevealInMount: (account: string, path: string) => void
  onOpenInDriveWeb: (account: string, id: string, name: string) => void
  onTrash: (account: string, id: string, name: string) => void
  onRunAsync: (label: string, fn: () => Promise<string>) => void
  onOpenSetup: () => void
  setStatus: (msg: string, isError?: boolean) => void
  triggerRedraw: () => void
}

export interface HygieneController {
  draw(frame: Frame, area: Rect): void
  handleKey(key: Key, frame: Frame): boolean
  loadPlanFromPath(path: string): Promise<void>
  clearStalePlanForAccount(accountName: string): void
  compilePlan(): void
  executePlan(mode: "dry" | "apply"): void
  rollbackSelected(dryRun: boolean): void
  getHighlightedItem(): HygieneInspectRef | null
  getCategory(): HygieneCategory
  setCategory(cat: HygieneCategory): void
}

interface SelectableCandidate {
  key: string
  kind: "trash_duplicate" | "trash_empty_folder"
  account: string
  fileID: string
  keepID?: string
  path: string
  name: string
  mimeType: string
  keepPath?: string
  size: number
  reason: string
  selected: boolean
  crossAccount?: boolean
  keepAccount?: string
}

interface GenericHygieneRow {
  key: string
  account: string
  id: string
  name: string
  path: string
  mimeType: string
  size: number
  modifiedTime?: string
  shared?: boolean
  ownedByMe?: boolean
  tag: string
  detail: string
  selectable?: SelectableCandidate
}

const CATEGORIES: readonly { id: HygieneCategory; label: string }[] = [
  { id: "duplicates", label: "Duplicates" },
  { id: "clutter", label: "Clutter" },
  { id: "collisions", label: "Collisions" },
  { id: "root_loose", label: "Root Loose" },
  { id: "empty_folders", label: "Empty Dirs" },
  { id: "stale", label: "Stale >1y" },
]

interface PillHitbox {
  id: HygieneCategory
  x1: number
  x2: number
  y: number
}

function isFocused(frame: Frame, id: string): boolean {
  return frame.focused === id || frame.focused.startsWith(`${id}/`)
}

function shortDate(iso: string | undefined): string {
  if (!iso || iso.startsWith("0001-")) return "-"
  return iso.slice(0, 10)
}

function pickCleanestKeeper<T extends { path: string }>(files: readonly T[]): T[] {
  return [...files].sort((a, b) => {
    const score = (p: string) =>
      (/copy of /i.test(p) ? 4 : 0) + (/\(\d+\)/.test(p) ? 3 : 0) + (/scan_|untitled|img_|dsc_/i.test(p) ? 1 : 0)
    return score(a.path) - score(b.path) || a.path.length - b.path.length || a.path.localeCompare(b.path)
  })
}

export function createHygieneView(
  client: AgentDriveClient,
  callbacks: HygieneCallbacks,
  initialPlanPath?: string,
): HygieneController {
  let category: HygieneCategory = "duplicates"
  let syncedAccount = ""
  let syncedGeneration = -1

  // Plan candidates built from the active account's audit + optional cross-account duplicates.
  let planCandidates: SelectableCandidate[] = []
  let crossAcctCandidates: SelectableCandidate[] = []
  let highlightedKey = ""
  let currentRows: GenericHygieneRow[] = []
  let pillHitboxes: PillHitbox[] = []

  // Loaded / compiled plan state
  let planPath = initialPlanPath ?? ""
  let planAccount = ""
  let planDoc: PlanDoc | null = null
  let planValidation: ValidationReport | null = null
  let planValidating = false
  let planSeq = 0
  let planLog: string[] = []

  // Rollback journal picker state
  let selectedJournalIdx = 0

  function syncCandidatesFromAudit(data: HygieneData): void {
    const acctName = data.account?.name ?? ""
    if (acctName === syncedAccount && data.generation === syncedGeneration && data.audit !== null) {
      return
    }
    if (!data.audit || !acctName) {
      if (!data.audit) {
        planCandidates = []
        crossAcctCandidates = []
      }
      return
    }
    const accountSwitched = syncedAccount !== "" && syncedAccount !== acctName
    syncedAccount = acctName
    syncedGeneration = data.generation

    const prevSelected = accountSwitched
      ? new Set<string>()
      : new Set(planCandidates.filter((c) => c.selected).map((c) => c.key))
    const hadPrevious = !accountSwitched && planCandidates.length > 0

    const nextPlan: SelectableCandidate[] = []
    for (const g of data.audit.duplicate_groups ?? []) {
      if (g.files.length < 2) continue
      const sorted = pickCleanestKeeper(g.files)
      const keeper = sorted[0]!
      for (let i = 1; i < sorted.length; i++) {
        const dup = sorted[i]!
        const key = `dup:${acctName}:${dup.id}`
        nextPlan.push({
          key,
          kind: "trash_duplicate",
          account: acctName,
          fileID: dup.id,
          keepID: keeper.id,
          path: dup.path,
          name: dup.name,
          mimeType: dup.mime_type,
          keepPath: keeper.path,
          size: dup.size,
          reason: `Exact MD5 duplicate of ${keeper.path}`,
          selected: hadPrevious ? prevSelected.has(key) : true,
        })
      }
    }

    for (const emp of data.audit.empty_folders ?? []) {
      const key = `emp:${acctName}:${emp.id}`
      nextPlan.push({
        key,
        kind: "trash_empty_folder",
        account: acctName,
        fileID: emp.id,
        path: emp.path,
        name: emp.name,
        mimeType: emp.mime_type,
        size: 0,
        reason: "Unused empty folder",
        selected: prevSelected.has(key),
      })
    }
    planCandidates = nextPlan

    // Cross-account duplicates from PooledAuditReport (shown visibly for inspection/trash!).
    const nextCross: SelectableCandidate[] = []
    for (const cg of data.pooled?.cross_account_duplicates ?? []) {
      if (cg.files.length < 2) continue
      const sorted = pickCleanestKeeper(cg.files)
      const keeper = sorted[0]!
      for (let i = 1; i < sorted.length; i++) {
        const dup = sorted[i]!
        nextCross.push({
          key: `xdup:${dup.account}:${dup.id}`,
          kind: "trash_duplicate",
          account: dup.account,
          fileID: dup.id,
          keepID: keeper.id,
          path: dup.path,
          name: dup.name,
          mimeType: dup.mime_type,
          keepPath: keeper.path,
          keepAccount: keeper.account,
          size: dup.size,
          reason: `Cross-account duplicate of [${keeper.account}] ${keeper.path}`,
          selected: false,
          crossAccount: true,
        })
      }
    }
    crossAcctCandidates = nextCross
  }

  function clearStalePlanForAccount(accountName: string): void {
    if (!planDoc) return
    if (planAccount && accountName && planAccount !== accountName) {
      planDoc = null
      planValidation = null
      planPath = ""
      planAccount = ""
      planLog = [`Cleared previous plan (belonged to another account); press [g] to compile for "${accountName}".`]
    }
  }

  async function loadPlanFromPath(nextPath: string): Promise<void> {
    if (!nextPath.trim()) {
      planPath = ""
      planDoc = null
      planValidation = null
      planAccount = ""
      callbacks.triggerRedraw()
      return
    }
    const seq = ++planSeq
    planPath = nextPath
    planValidating = true
    try {
      const doc = client.loadPlanFile(nextPath)
      planDoc = doc
      planAccount = doc.account
      callbacks.triggerRedraw()
      const report = await client.planValidateAsync(nextPath)
      if (seq !== planSeq) return
      planValidation = report
      planValidating = false
      if (!report.valid) {
        const errCount = report.errors?.length ?? 0
        callbacks.setStatus(`Loaded invalid plan (${errCount} error(s)) — inspect Validation Diagnostics`, true)
      } else {
        callbacks.setStatus(`Validated plan (${doc.operations.length} ops · reclaim ${formatBytes(report.bytes_reclaimed)})`)
      }
      callbacks.triggerRedraw()
    } catch (err) {
      if (seq !== planSeq) return
      planValidating = false
      planDoc = null
      planValidation = null
      callbacks.setStatus(`Plan load failed: ${(err as Error).message}`, true)
      callbacks.triggerRedraw()
    }
  }

  function compilePlan(): void {
    const data = callbacks.getData()
    const acct = data.account
    if (!acct) {
      callbacks.setStatus("No active account configured", true)
      return
    }
    if (acct.access !== "rw") {
      callbacks.setStatus(`Account "${acct.name}" is read-only (access=ro) — switch access in Setup & Health`, true)
      return
    }
    const chosen = planCandidates.filter((c) => c.selected)
    if (chosen.length === 0) {
      callbacks.setStatus("Select at least one duplicate or empty folder with Space first", true)
      return
    }
    const ops: PlanOperation[] = chosen.map((c): PlanOperation => ({
      op: c.kind,
      path: undefined,
      file_id: c.fileID,
      to_folder: undefined,
      rename: undefined,
      keep_id: c.kind === "trash_duplicate" ? c.keepID : undefined,
      reason: c.reason,
    }))
    const reclaim = chosen.reduce((acc, c) => acc + c.size, 0)
    const doc: PlanDoc = {
      version: 1,
      account: acct.name,
      summary: `TUI hygiene plan: ${chosen.length} item(s), reclaim ${formatBytes(reclaim)}`,
      operations: ops,
    }
    const dest = join(tmpdir(), `agentdrive-tui-plan-${acct.name}.json`)
    try {
      client.savePlanFile(dest, doc)
      planLog = [
        `Compiled plan -> ${dest}`,
        `Ops: ${ops.length} (${chosen.filter((c) => c.kind === "trash_duplicate").length} dups, ${chosen.filter((c) => c.kind === "trash_empty_folder").length} empty dirs)`,
        `Press [d] Dry-Run · [e] Apply Live · [u] Rollback`,
      ]
      void loadPlanFromPath(dest)
    } catch (err) {
      callbacks.setStatus(`Plan compile failed: ${(err as Error).message}`, true)
    }
  }

  function executePlan(mode: "dry" | "apply"): void {
    const data = callbacks.getData()
    if (!planPath || !planDoc) {
      callbacks.setStatus("No plan loaded — press [g] to compile a dedupe/empty plan or pass --plan", true)
      return
    }
    if (mode === "apply") {
      const targetAcct = data.account
      if (!targetAcct || targetAcct.access !== "rw") {
        callbacks.setStatus(`Account "${planDoc.account}" is read-only (access=ro) — cannot apply live plan`, true)
        return
      }
      if (planValidation && !planValidation.valid) {
        callbacks.setStatus("Cannot apply invalid plan — resolve validation errors first", true)
        return
      }
    }
    const pathToRun = planPath
    callbacks.onRunAsync(mode === "dry" ? "Dry-running cleanup plan" : "Applying cleanup plan", async () => {
      const res = await client.planApplyAsync(pathToRun, mode === "dry")
      planValidation = res.validation
      planLog = res.actions.length > 0 ? [...res.actions] : ["(no operations executed)"]
      if (!res.dry_run && res.journal_path) {
        selectedJournalIdx = 0
        planLog = [...planLog, `Journal saved: ${res.journal_path}`]
        return `Applied ${res.applied} op(s) — press [u] anytime to rollback`
      }
      return `Dry-run previewed ${res.actions.length} op(s) (Drive untouched)`
    })
  }

  function rollbackSelected(dryRun: boolean): void {
    const data = callbacks.getData()
    const journals = data.journals
    if (journals.length === 0) {
      callbacks.setStatus("No rollback journals saved yet", true)
      return
    }
    const idx = Math.max(0, Math.min(selectedJournalIdx, journals.length - 1))
    const journalPath = journals[idx]!
    callbacks.onRunAsync(
      dryRun ? `Previewing rollback of ${basename(journalPath)}` : `Rolling back ${basename(journalPath)}`,
      async () => {
        const rb = await client.planRollbackAsync(journalPath, dryRun)
        planLog = [
          `${dryRun ? "[dry-run] " : ""}Rollback (${basename(journalPath)}): ${rb.reverted} op(s)`,
          ...rb.actions,
        ]
        return dryRun
          ? `Rollback dry-run previewed ${rb.actions.length} action(s)`
          : `Rolled back ${rb.reverted} operation(s)`
      },
    )
  }

  function buildRowsForCategory(data: HygieneData): GenericHygieneRow[] {
    const acctName = data.account?.name ?? ""
    const audit = data.audit
    if (!audit || !acctName) return []

    switch (category) {
      case "duplicates": {
        const within = planCandidates
          .filter((c) => c.kind === "trash_duplicate")
          .map((c): GenericHygieneRow => ({
            key: c.key,
            account: c.account,
            id: c.fileID,
            name: c.name,
            path: c.path,
            mimeType: c.mimeType,
            size: c.size,
            tag: "DUP",
            detail: `keep: ${c.keepPath ?? c.keepID ?? ""}`,
            selectable: c,
          }))
        const cross = crossAcctCandidates.map((c): GenericHygieneRow => ({
          key: c.key,
          account: c.account,
          id: c.fileID,
          name: c.name,
          path: `[${c.account}] ${c.path}`,
          mimeType: c.mimeType,
          size: c.size,
          tag: "X-DUP",
          detail: `keep: [${c.keepAccount ?? ""}] ${c.keepPath ?? ""}`,
          selectable: c,
        }))
        return [...within, ...cross]
      }
      case "clutter":
        return (audit.clutter_files ?? []).map((f: AuditFileRef): GenericHygieneRow => ({
          key: `clutter:${f.id}`,
          account: acctName,
          id: f.id,
          name: f.name,
          path: f.path,
          mimeType: f.mime_type,
          size: f.size,
          modifiedTime: f.modified_time,
          shared: f.shared,
          ownedByMe: f.owned_by_me,
          tag: f.hint || "clutter",
          detail: `Clutter pattern: ${f.hint || "naming"} · ${f.path}`,
        }))
      case "collisions": {
        const out: GenericHygieneRow[] = []
        for (const col of audit.name_collisions ?? []) {
          const sibCount = col.files.length
          for (const f of col.files) {
            out.push({
              key: `col:${f.id}`,
              account: acctName,
              id: f.id,
              name: f.name,
              path: f.path,
              mimeType: f.mime_type,
              size: f.size,
              modifiedTime: f.modified_time,
              shared: f.shared,
              ownedByMe: f.owned_by_me,
              tag: `${sibCount}x dup`,
              detail: `Sibling path collision (${sibCount} items at ${col.path}) — confuses POSIX mounts & agents`,
            })
          }
        }
        return out
      }
      case "root_loose":
        return (audit.root_loose_files ?? []).map((f: AuditFileRef): GenericHygieneRow => ({
          key: `loose:${f.id}`,
          account: acctName,
          id: f.id,
          name: f.name,
          path: f.path,
          mimeType: f.mime_type,
          size: f.size,
          modifiedTime: f.modified_time,
          shared: f.shared,
          ownedByMe: f.owned_by_me,
          tag: "ROOT",
          detail: `Unorganised root-level file at ${f.path}`,
        }))
      case "empty_folders":
        return planCandidates
          .filter((c) => c.kind === "trash_empty_folder")
          .map((c): GenericHygieneRow => ({
            key: c.key,
            account: c.account,
            id: c.fileID,
            name: c.name,
            path: c.path,
            mimeType: c.mimeType,
            size: 0,
            tag: "EMPTY",
            detail: `Empty folder · press [Space] to include in cleanup plan`,
            selectable: c,
          }))
      case "stale":
        return (audit.stale_largest ?? []).map((f: AuditFileRef): GenericHygieneRow => ({
          key: `stale:${f.id}`,
          account: acctName,
          id: f.id,
          name: f.name,
          path: f.path,
          mimeType: f.mime_type,
          size: f.size,
          modifiedTime: f.modified_time,
          shared: f.shared,
          ownedByMe: f.owned_by_me,
          tag: shortDate(f.modified_time),
          detail: `Untouched since ${shortDate(f.modified_time)} · ${formatBytes(f.size)}`,
        }))
    }
  }

  function categoryCounts(data: HygieneData): Record<HygieneCategory, number> {
    const a = data.audit
    const dupCount = planCandidates.filter((c) => c.kind === "trash_duplicate").length + crossAcctCandidates.length
    const collisionCount = (a?.name_collisions ?? []).reduce((acc, c) => acc + c.files.length, 0)
    return {
      duplicates: dupCount,
      clutter: a?.clutter_files?.length ?? 0,
      collisions: collisionCount,
      root_loose: a?.root_loose_files?.length ?? 0,
      empty_folders: planCandidates.filter((c) => c.kind === "trash_empty_folder").length,
      stale: a?.stale_largest?.length ?? 0,
    }
  }

  function getHighlightedRow(): GenericHygieneRow | null {
    if (currentRows.length === 0) return null
    return currentRows.find((r) => r.key === highlightedKey) ?? currentRows[0] ?? null
  }

  function getHighlightedItem(): HygieneInspectRef | null {
    const row = getHighlightedRow()
    if (!row) return null
    return {
      account: row.account,
      id: row.id,
      name: row.name,
      path: row.selectable?.crossAccount ? row.selectable.path : row.path,
      mime_type: row.mimeType,
      size: row.size,
      modified_time: row.modifiedTime,
      shared: row.shared,
      owned_by_me: row.ownedByMe,
    }
  }

  function toggleRowSelection(rowKey: string): void {
    const row = currentRows.find((r) => r.key === rowKey)
    if (!row?.selectable) return
    if (row.selectable.crossAccount) {
      callbacks.setStatus("Cross-account duplicates span 2 accounts — press [v] to inspect or [x] to trash individually", false)
      return
    }
    row.selectable.selected = !row.selectable.selected
    callbacks.triggerRedraw()
  }

  function setCategory(next: HygieneCategory): void {
    if (next === category) return
    category = next
    highlightedKey = ""
    callbacks.triggerRedraw()
  }

  function cycleCategory(delta: number): void {
    const idx = CATEGORIES.findIndex((c) => c.id === category)
    const nextIdx = (idx + delta + CATEGORIES.length) % CATEGORIES.length
    category = CATEGORIES[nextIdx]!.id
    highlightedKey = ""
    callbacks.setStatus(`Hygiene view: ${CATEGORIES[nextIdx]!.label}`)
  }

  function draw(frame: Frame, area: Rect): void {
    const data = callbacks.getData()
    paint(frame, area, { bg: PALETTE.ground, fg: PALETTE.ink })

    if (!data.hasAccounts) {
      const inner = drawHairlinePanel(frame, area, { title: "Hygiene & Plans — No Google Drive Connected" })
      text(frame, inner.x + 2, inner.y + 1, "Press [4] Setup & Health to connect a Google Drive or start the offline demo.", { bg: PALETTE.surface, fg: PALETTE.muted }, inner)
      return
    }

    if (!data.audit) {
      const inner = drawHairlinePanel(frame, area, { title: `Hygiene & Plans · ${data.account?.name ?? ""}` })
      const spin = whiteSpinner(frame.time / 1000)
      text(
        frame,
        inner.x + 2,
        inner.y + 1,
        data.loading ? `${spin} Running SQLite hygiene audit (duplicates, clutter, collisions, staleness)...` : "No audit loaded yet. Press [r] on Overview to sync.",
        { bg: PALETTE.surface, fg: PALETTE.white },
        inner,
      )
      return
    }

    syncCandidatesFromAudit(data)
    const rows = buildRowsForCategory(data)
    currentRows = rows
    if (rows.length > 0 && !rows.some((r) => r.key === highlightedKey)) {
      highlightedKey = rows[0]!.key
    } else if (rows.length === 0) {
      highlightedKey = ""
    }

    const [topStrip, body] = split(area, "rows", [5, -1])
    const [leftPane, rightPane] = split(body, "columns", [-1, -1])

    // Top KPI + Category Filter Bar
    const s = data.audit.summary
    const crossGroups = data.pooled?.cross_account_duplicate_groups ?? 0
    const acctLabel = data.isAutoFromAll ? `${s.account} (auto · [a])` : s.account
    const topBadge = crossGroups > 0 ? `${s.duplicate_group_count} dups · ${crossGroups} cross-acct` : `${s.duplicate_group_count} dup groups`
    const kpiInner = drawHairlinePanel(frame, topStrip, {
      title: `Hygiene & Plan Studio — ${acctLabel}:/`,
      badge: topBadge,
    })

    const selectedPlanItems = planCandidates.filter((c) => c.selected)
    const selectedBytes = selectedPlanItems.reduce((acc, c) => acc + c.size, 0)

    if (kpiInner.rows >= 1) {
      const kpiLine = `Waste: ${formatBytes(s.wasted_duplicate_bytes)} (${s.duplicate_group_count} grps${crossGroups > 0 ? ` + ${crossGroups} cross-acct` : ""})   Selected: ${selectedPlanItems.length} (${formatBytes(selectedBytes)})   [g] compile plan  [←/→/c] category`
      text(
        frame,
        kpiInner.x + 1,
        kpiInner.y,
        truncate(kpiLine, Math.max(8, kpiInner.columns - 2)),
        { bg: PALETTE.surface, fg: s.duplicate_group_count > 0 || crossGroups > 0 ? PALETTE.warn : PALETTE.good, bold: true },
        kpiInner,
      )
    }

    // Category filter pills row (clickable + ←/→/c/Alt+1..6)
    pillHitboxes = []
    if (kpiInner.rows >= 2) {
      const counts = categoryCounts(data)
      let px = kpiInner.x + 1
      const py = kpiInner.y + 1
      const maxX = kpiInner.x + kpiInner.columns - 1
      for (let i = 0; i < CATEGORIES.length; i++) {
        const cat = CATEGORIES[i]!
        const cnt = counts[cat.id]
        const active = cat.id === category
        const pill = ` ${cat.label} (${cnt}) `
        if (px + pill.length > maxX) break
        const style: StyleInput = active
          ? { bg: PALETTE.white, fg: "#050505", bold: true }
          : { bg: "#18181b", fg: cnt > 0 ? PALETTE.ink : PALETTE.muted }
        const nextX = text(frame, px, py, pill, style, kpiInner)
        pillHitboxes.push({ id: cat.id, x1: px, x2: nextX, y: py })
        px = nextX + 1
      }
    }

    // Left Pane: Category Candidate Table + Untruncated Detail Strip
    const catMeta = CATEGORIES.find((c) => c.id === category)!
    const isPlanCategory = category === "duplicates" || category === "empty_folders"
    const leftTitle = isPlanCategory
      ? `${catMeta.label} ([Space] select · [A] all · [g] compile)`
      : `${catMeta.label} ([v] preview · [f] mount · [O] web · [x] trash)`
    const leftInner = drawHairlinePanel(frame, leftPane, {
      title: leftTitle,
      badge: `${rows.length} items`,
      titleColor: category === "duplicates" || category === "collisions" ? PALETTE.warn : PALETTE.white,
      focused: isFocused(frame, "hygiene-list"),
    })
    const detailRows = category === "duplicates" && leftInner.rows >= 8 ? 2 : 1
    const [tableRect, detailStrip] = split(leftInner, "rows", [-1, detailRows])

    if (rows.length === 0) {
      text(
        frame,
        tableRect.x + 1,
        tableRect.y + 1,
        `✓ Zero issues found in ${catMeta.label}.`,
        { bg: PALETTE.surface, fg: PALETTE.good },
        tableRect,
      )
    } else {
      let columns: TableColumn[]
      let tableRows: TableRow[]

      if (category === "duplicates") {
        columns = [
          { label: "Sel", width: 4 },
          { label: "Kind", width: 5 },
          { label: "Victim Path" },
          { label: "Keeper" },
          { label: "Save", width: 8, align: "right" },
        ]
        tableRows = rows.map((r) => ({
          value: r.key,
          cells: [
            r.selectable?.crossAccount ? " - " : r.selectable?.selected ? "[x]" : "[ ]",
            r.tag,
            r.path,
            r.detail,
            formatBytes(r.size),
          ],
        }))
      } else if (category === "empty_folders") {
        columns = [
          { label: "Sel", width: 4 },
          { label: "Kind", width: 6 },
          { label: "Empty Folder Path" },
        ]
        tableRows = rows.map((r) => ({
          value: r.key,
          cells: [r.selectable?.selected ? "[x]" : "[ ]", r.tag, r.path],
        }))
      } else if (category === "clutter") {
        columns = [
          { label: "Hint", width: 13 },
          { label: "Path" },
          { label: "Size", width: 9, align: "right" },
        ]
        tableRows = rows.map((r) => ({
          value: r.key,
          cells: [r.tag, r.path, formatBytes(r.size)],
        }))
      } else if (category === "collisions") {
        columns = [
          { label: "Sibs", width: 7 },
          { label: "Colliding Path" },
          { label: "ID", width: 11 },
          { label: "Size", width: 8, align: "right" },
        ]
        tableRows = rows.map((r) => ({
          value: r.key,
          cells: [r.tag, r.path, r.id, formatBytes(r.size)],
        }))
      } else if (category === "stale") {
        columns = [
          { label: "Modified", width: 10 },
          { label: "Stale Path (>1y)" },
          { label: "Size", width: 9, align: "right" },
        ]
        tableRows = rows.map((r) => ({
          value: r.key,
          cells: [r.tag, r.path, formatBytes(r.size)],
        }))
      } else {
        // root_loose
        columns = [
          { label: "Root Loose Path" },
          { label: "Modified", width: 10 },
          { label: "Size", width: 9, align: "right" },
        ]
        tableRows = rows.map((r) => ({
          value: r.key,
          cells: [r.path, shortDate(r.modifiedTime), formatBytes(r.size)],
        }))
      }

      Table.Root(
        frame,
        {
          id: "hygiene-list",
          label: catMeta.label,
          typeahead: false,
          columns,
          rows: tableRows,
          highlighted: highlightedKey,
          onHighlight: (k) => (highlightedKey = k),
          onValueChange: (k) => {
            const found = rows.find((r) => r.key === k)
            if (!found) return
            if (found.selectable && !found.selectable.crossAccount) {
              toggleRowSelection(k)
            } else {
              const item = getHighlightedItem()
              if (item) callbacks.onInspect(item)
            }
          },
        },
        (root) => Table.Content(root, tableRect),
      )
    }

    // Bottom detail strip showing full victim + keeper path (or category hint) for active row.
    const activeRow = getHighlightedRow()
    if (activeRow && detailStrip.rows >= 1) {
      if (category === "duplicates" && detailStrip.rows >= 2) {
        text(
          frame,
          detailStrip.x + 1,
          detailStrip.y,
          truncate(`Trash: ${activeRow.path}`, Math.max(8, detailStrip.columns - 2)),
          { bg: PALETTE.surface, fg: PALETTE.warn },
          detailStrip,
        )
        text(
          frame,
          detailStrip.x + 1,
          detailStrip.y + 1,
          truncate(activeRow.detail, Math.max(8, detailStrip.columns - 2)),
          { bg: PALETTE.surface, fg: PALETTE.good },
          detailStrip,
        )
      } else {
        const stripText =
          category === "duplicates"
            ? `${activeRow.path}  →  ${activeRow.detail}`
            : activeRow.detail
        text(
          frame,
          detailStrip.x + 1,
          detailStrip.y,
          truncate(stripText, Math.max(8, detailStrip.columns - 2)),
          { bg: PALETTE.surface, fg: category === "duplicates" ? PALETTE.accent : PALETTE.secondary },
          detailStrip,
        )
      }
    }

    // Right Pane: Top = Plan Review & Validation Studio, Bottom = Rollback Journal Picker & Log
    const [planTop, logBottom] = split(rightPane, "rows", [-2, -1])
    drawPlanReviewPane(frame, planTop)
    drawJournalLogPane(frame, logBottom, data.journals)
  }

  function drawPlanReviewPane(frame: Frame, rect: Rect): void {
    const planInner = drawHairlinePanel(frame, rect, {
      title: "Plan Review ([g] compile · [d] dry-run · [e] apply · [l] reload)",
      badge: planValidating
        ? "VALIDATING"
        : planValidation
          ? planValidation.valid
            ? "✓ VALID"
            : "✗ INVALID"
          : "NO PLAN",
      focused: isFocused(frame, "hygiene-plan-ops"),
    })

    if (!planDoc && !planValidating) {
      text(frame, planInner.x + 1, planInner.y + 1, "No cleanup plan loaded yet.", { bg: PALETTE.surface, fg: PALETTE.white, bold: true }, planInner)
      text(frame, planInner.x + 1, planInner.y + 2, "• Select duplicates / empty folders on the left with [Space] and press [g].", { bg: PALETTE.surface, fg: PALETTE.secondary }, planInner)
      text(frame, planInner.x + 1, planInner.y + 3, "• Or launch with `agentdrive tui --plan <ai-plan.json>` to review an AI plan.", { bg: PALETTE.surface, fg: PALETTE.muted }, planInner)
      return
    }

    const errors = planValidation?.errors ?? []
    const warnings = planValidation?.warnings ?? []
    const diagLines: { text: string; isError: boolean }[] = [
      ...errors.map((e) => ({ text: `✗ ERR: ${e}`, isError: true })),
      ...warnings.map((w) => ({ text: `⚠ WARN: ${w}`, isError: false })),
    ]
    const diagRows = diagLines.length > 0 ? Math.min(4, diagLines.length) : 0
    const headerRows = 2 + diagRows

    const [pBanner, pTableRect] = split(planInner, "rows", [Math.min(headerRows, Math.max(2, planInner.rows - 2)), -1])

    if (planValidating) {
      const spin = whiteSpinner(frame.time / 1000)
      text(frame, pBanner.x + 1, pBanner.y, `${spin} Validating plan against SQLite index...`, { bg: PALETTE.surface, fg: PALETTE.white }, pBanner)
    } else if (planDoc && planValidation) {
      const badge = planValidation.valid ? "✓ VALID" : "✗ INVALID"
      const breakdown = `${badge}  mkdir=${planValidation.mkdirs}  mv=${planValidation.moves}  ren=${planValidation.renames}  dup=${planValidation.trashed_duplicates}  emp=${planValidation.trashed_empty_folders ?? 0}  save=${formatBytes(planValidation.bytes_reclaimed)}`
      text(
        frame,
        pBanner.x + 1,
        pBanner.y,
        truncate(breakdown, Math.max(8, pBanner.columns - 2)),
        { bg: PALETTE.surface, fg: planValidation.valid ? PALETTE.good : PALETTE.bad, bold: true },
        pBanner,
      )
      if (pBanner.rows >= 2) {
        const sub = `${planDoc.account}: ${planDoc.summary ?? basename(planPath)}`
        text(frame, pBanner.x + 1, pBanner.y + 1, truncate(sub, Math.max(8, pBanner.columns - 2)), { bg: PALETTE.surface, fg: PALETTE.secondary }, pBanner)
      }
      // Render validation errors & warnings prominently in red / amber!
      for (let i = 0; i < diagRows && 2 + i < pBanner.rows; i++) {
        const d = diagLines[i]!
        text(
          frame,
          pBanner.x + 1,
          pBanner.y + 2 + i,
          truncate(d.text, Math.max(8, pBanner.columns - 2)),
          { bg: PALETTE.surface, fg: d.isError ? PALETTE.bad : PALETTE.warn, bold: d.isError },
          pBanner,
        )
      }
    }

    const opRows: TableRow[] = (planDoc?.operations ?? []).map((op, i) => ({
      value: String(i),
      cells: [
        op.op,
        op.path ?? op.file_id ?? "",
        op.to_folder
          ? `${op.to_folder}${op.rename ? "/" + op.rename : ""}`
          : op.keep_id
            ? `keep:${op.keep_id}${op.reason ? ` · ${op.reason}` : ""}`
            : (op.reason ?? ""),
      ],
    }))

    if (pTableRect.rows >= 2) {
      Table.Root(
        frame,
        {
          id: "hygiene-plan-ops",
          label: "Plan Operations",
          typeahead: false,
          columns: [
            { label: "Op", width: 18 },
            { label: "Target", width: 13 },
            { label: "Detail / Reason" },
          ],
          rows: opRows,
        },
        (root) => Table.Content(root, pTableRect),
      )
    }
  }

  function drawJournalLogPane(frame: Frame, rect: Rect, journals: readonly string[]): void {
    const safeIdx = journals.length > 0 ? Math.max(0, Math.min(selectedJournalIdx, journals.length - 1)) : 0
    selectedJournalIdx = safeIdx
    const selectedJournal = journals[safeIdx]

    const logInner = drawHairlinePanel(frame, rect, {
      title: `Rollback Journals (${journals.length}) · [/] pick · [u] undo · [U] dry-run`,
      badge: selectedJournal ? `${safeIdx + 1}/${journals.length}` : "NONE",
      titleColor: PALETTE.secondary,
    })

    const [pickerRow, scrollRect] = split(logInner, "rows", [1, -1])
    if (selectedJournal) {
      const label = `▸ Selected [${safeIdx + 1}/${journals.length}]: ${basename(selectedJournal)}`
      text(
        frame,
        pickerRow.x + 1,
        pickerRow.y,
        truncate(label, Math.max(8, pickerRow.columns - 2)),
        { bg: PALETTE.surface, fg: PALETTE.white, bold: true },
        pickerRow,
      )
    } else {
      text(
        frame,
        pickerRow.x + 1,
        pickerRow.y,
        "No rollback journals yet — applying a live plan writes a reversible journal.",
        { bg: PALETTE.surface, fg: PALETTE.muted },
        pickerRow,
      )
    }

    const lines =
      planLog.length > 0
        ? planLog
        : journals.length > 0
          ? journals.map((j, idx) => `${idx === safeIdx ? "▸" : " "} [${idx + 1}] ${basename(j)}`)
          : ["Ready. Compile with [g], dry-run with [d], apply live with [e]."]

    ScrollArea.Root(
      frame,
      {
        id: "hygiene-log",
        label: "Execution Log",
        lines,
        stickToEnd: planLog.length > 0,
      },
      (root) => ScrollArea.Viewport(root, scrollRect),
    )
  }

  function handleKey(key: Key, _frame: Frame): boolean {
    const data = callbacks.getData()
    if (!data.hasAccounts) {
      if (key.name === "enter") {
        callbacks.onOpenSetup()
        return true
      }
      return false
    }

    // Mouse click on category filter pills
    if (key.name === "mouse" && key.mouse?.action === "press" && key.mouse.button === "left") {
      const mx = key.mouse.x
      const my = key.mouse.y
      for (const box of pillHitboxes) {
        if (my === box.y && mx >= box.x1 && mx < box.x2) {
          setCategory(box.id)
          return true
        }
      }
    }

    // Category switching via Left/Right arrows or Alt+1..6
    if (key.name === "left") {
      cycleCategory(-1)
      return true
    }
    if (key.name === "right") {
      cycleCategory(1)
      return true
    }
    if (key.alt && key.name === "char" && key.text >= "1" && key.text <= "6") {
      const idx = Number(key.text) - 1
      const cat = CATEGORIES[idx]
      if (cat) {
        setCategory(cat.id)
        return true
      }
    }

    if (key.name === "char" && key.alone) {
      if (key.text === "c") {
        cycleCategory(1)
        return true
      }
      if (key.text === "C") {
        cycleCategory(-1)
        return true
      }
      if (key.text === " ") {
        if (highlightedKey) {
          toggleRowSelection(highlightedKey)
          return true
        }
      }
      if (key.text === "A") {
        const subset =
          category === "empty_folders"
            ? planCandidates.filter((c) => c.kind === "trash_empty_folder")
            : category === "duplicates"
              ? planCandidates.filter((c) => c.kind === "trash_duplicate")
              : planCandidates
        if (subset.length === 0) {
          callbacks.setStatus("No selectable cleanup candidates in current view", true)
          return true
        }
        const allSel = subset.every((c) => c.selected)
        for (const c of subset) c.selected = !allSel
        callbacks.setStatus(allSel ? "Cleared selections" : `Selected ${subset.length} cleanup candidate(s)`)
        return true
      }
      if (key.text === "g") {
        compilePlan()
        return true
      }
      if (key.text === "d") {
        executePlan("dry")
        return true
      }
      if (key.text === "e") {
        executePlan("apply")
        return true
      }
      if (key.text === "l") {
        if (planPath) {
          void loadPlanFromPath(planPath)
        } else {
          callbacks.setStatus("No plan file to reload — press [g] to compile a cleanup plan", true)
        }
        return true
      }
      if (key.text === "L") {
        void loadPlanFromPath("")
        planLog = ["Cleared loaded plan."]
        callbacks.setStatus("Cleared loaded plan")
        return true
      }
      if (key.text === "[") {
        if (data.journals.length > 0) {
          selectedJournalIdx = (selectedJournalIdx - 1 + data.journals.length) % data.journals.length
          callbacks.setStatus(`Selected journal: ${basename(data.journals[selectedJournalIdx]!)}`)
        }
        return true
      }
      if (key.text === "]") {
        if (data.journals.length > 0) {
          selectedJournalIdx = (selectedJournalIdx + 1) % data.journals.length
          callbacks.setStatus(`Selected journal: ${basename(data.journals[selectedJournalIdx]!)}`)
        }
        return true
      }
      if (key.text === "u") {
        rollbackSelected(false)
        return true
      }
      if (key.text === "U") {
        rollbackSelected(true)
        return true
      }
      if (key.text === "v") {
        const item = getHighlightedItem()
        if (item) callbacks.onInspect(item)
        else callbacks.setStatus("No item highlighted to inspect", true)
        return true
      }
      if (key.text === "f") {
        const item = getHighlightedItem()
        if (item) callbacks.onRevealInMount(item.account, item.path)
        else callbacks.setStatus("No item highlighted to reveal", true)
        return true
      }
      if (key.text === "O") {
        const item = getHighlightedItem()
        if (item) callbacks.onOpenInDriveWeb(item.account, item.id, item.name)
        else callbacks.setStatus("No item highlighted to open in Drive Web", true)
        return true
      }
      if (key.text === "x") {
        const item = getHighlightedItem()
        if (item) {
          callbacks.onTrash(item.account, item.id, item.name)
          return true
        }
      }
    }

    return false
  }

  return {
    draw,
    handleKey,
    loadPlanFromPath,
    clearStalePlanForAccount,
    compilePlan,
    executePlan,
    rollbackSelected,
    getHighlightedItem,
    getCategory: () => category,
    setCategory,
  }
}
