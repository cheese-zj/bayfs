import {
  type Color,
  type Frame,
  type Key,
  paint,
  type Rect,
  split,
  type StyleInput,
  Table,
  type TableColumn,
  type TableRow,
  text,
  truncate,
} from "tui"
import { drawHairlinePanel, drawWhiteProgressBar, PALETTE, whiteSpinner } from "../anim.ts"
import {
  type AccountSummary,
  type AuditFileRef,
  type AuditReport,
  type AuditSummary,
  type AgeBucket,
  type CategoryStat,
  type CrossAccountFileRef,
  formatBytes,
  type PooledAuditReport,
} from "../client.ts"

export type SpotlightKind = "largest" | "stale" | "shared"

export interface OverviewItemRef {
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

export interface OverviewData {
  isPooled: boolean
  accounts: readonly AccountSummary[]
  activeAccount: AccountSummary | undefined
  pooled: PooledAuditReport | null
  audit: AuditReport | null
  cachedAudits: ReadonlyMap<string, AuditReport>
  loading: boolean
}

export interface OverviewCallbacks {
  getData: () => OverviewData
  onSelectAccount: (accountName: string) => void
  onInspect: (item: OverviewItemRef) => void
  onRevealInMount: (account: string, path: string) => void
  onOpenInDriveWeb: (account: string, id: string, name: string) => void
  onSync: (full: boolean) => void
  onOpenHygiene: () => void
  onOpenSetup: () => void
  setStatus: (msg: string, isError?: boolean) => void
}

export interface OverviewController {
  draw(frame: Frame, area: Rect): void
  handleKey(key: Key, frame: Frame): boolean
  cycleSpotlight(): void
  getSpotlight(): SpotlightKind
  getHighlightedItem(): OverviewItemRef | null
}

const SPOTLIGHT_ORDER: readonly SpotlightKind[] = ["largest", "stale", "shared"]
const SPOTLIGHT_LABELS: Record<SpotlightKind, string> = {
  largest: "Largest Files",
  stale: "Stale >1y Giants",
  shared: "Shared Giants",
}

const CATEGORY_LABELS: Record<string, string> = {
  documents: "Documents",
  video: "Video",
  images: "Images",
  archives: "Archives",
  code_data: "Code & Data",
  spreadsheets: "Spreadsheets",
  presentations: "Presentations",
  audio: "Audio",
  other: "Other",
}

function isFocused(frame: Frame, id: string): boolean {
  return frame.focused === id || frame.focused.startsWith(`${id}/`)
}

function gradeColor(grade: string | undefined): Color {
  const g = (grade ?? "").toUpperCase()
  if (g === "A") return PALETTE.good
  if (g === "B") return PALETTE.accent
  if (g === "C") return PALETTE.warn
  return PALETTE.bad
}

function ageBucketColor(label: string): Color {
  if (label === "<30d") return PALETTE.good
  if (label === "30d-6m") return PALETTE.white
  if (label === "6m-1y") return PALETTE.secondary
  if (label === "1y-2y") return PALETTE.warn
  if (label === ">2y") return PALETTE.bad
  return PALETTE.muted
}

function shortDate(iso: string | undefined): string {
  if (!iso || iso.startsWith("0001-")) return "-"
  return iso.slice(0, 10)
}

function formatSyncAge(iso: string | undefined): string {
  if (!iso || iso.startsWith("0001-")) return "never"
  const ts = Date.parse(iso)
  if (!Number.isFinite(ts)) return iso.slice(0, 10)
  const diffSec = Math.max(0, Math.floor((Date.now() - ts) / 1000))
  if (diffSec < 60) return "just now"
  if (diffSec < 3600) return `${Math.floor(diffSec / 60)}m ago`
  if (diffSec < 86400) return `${Math.floor(diffSec / 3600)}h ago`
  return `${Math.floor(diffSec / 86400)}d ago`
}

function formatFileTags(f: { mime_type: string; shared?: boolean; owned_by_me?: boolean }): string {
  const tags: string[] = []
  if (f.mime_type.startsWith("application/vnd.google-apps.")) tags.push("DOC")
  if (f.shared) tags.push("SHARED")
  if (f.owned_by_me === false) tags.push("EXT")
  else if (tags.length === 0) tags.push("mine")
  return tags.join("·")
}

function drawSegmentedQuotaBar(
  frame: Frame,
  rect: Rect,
  limit: number,
  driveBytes: number,
  trashBytes: number,
  otherBytes: number,
): void {
  if (rect.columns <= 0 || rect.rows <= 0) return
  if (limit <= 0) {
    drawWhiteProgressBar(frame, rect, 0, { bg: PALETTE.surface, trackFg: "#262626" })
    return
  }
  const cols = rect.columns
  const driveRatio = Math.max(0, driveBytes) / limit
  const trashRatio = Math.max(0, trashBytes) / limit
  const otherRatio = Math.max(0, otherBytes) / limit

  let driveCells = Math.round(driveRatio * cols)
  let trashCells = Math.round(trashRatio * cols)
  let otherCells = Math.round(otherRatio * cols)

  // Guarantee a visible 1-cell indicator for non-zero usage segments when space allows.
  if (driveBytes > 0 && driveCells === 0) driveCells = 1
  if (trashBytes > 0 && trashCells === 0) trashCells = 1
  if (otherBytes > 0 && otherCells === 0) otherCells = 1

  const totalUsedCells = driveCells + trashCells + otherCells
  if (totalUsedCells > cols) {
    const scale = cols / totalUsedCells
    driveCells = Math.floor(driveCells * scale)
    trashCells = Math.floor(trashCells * scale)
    otherCells = Math.max(0, cols - driveCells - trashCells)
  }

  for (let i = 0; i < cols; i++) {
    const x = rect.x + i
    if (i < driveCells) {
      text(frame, x, rect.y, "█", { bg: PALETTE.surface, fg: PALETTE.white }, rect)
    } else if (i < driveCells + trashCells) {
      text(frame, x, rect.y, "█", { bg: PALETTE.surface, fg: PALETTE.warn }, rect)
    } else if (i < driveCells + trashCells + otherCells) {
      text(frame, x, rect.y, "█", { bg: PALETTE.surface, fg: PALETTE.accent }, rect)
    } else {
      text(frame, x, rect.y, "░", { bg: PALETTE.surface, fg: "#262626" }, rect)
    }
  }
}

export function createOverviewView(callbacks: OverviewCallbacks): OverviewController {
  let spotlight: SpotlightKind = "largest"
  let highlightedAccount = ""
  let highlightedItemKey = ""
  let lastSpotlightItems: OverviewItemRef[] = []

  function toItemRef(account: string, f: AuditFileRef): OverviewItemRef {
    return {
      account,
      id: f.id,
      name: f.name,
      path: f.path,
      mime_type: f.mime_type,
      size: f.size,
      modified_time: f.modified_time,
      shared: f.shared,
      owned_by_me: f.owned_by_me,
    }
  }

  function toCrossItemRef(f: CrossAccountFileRef): OverviewItemRef {
    return {
      account: f.account,
      id: f.id,
      name: f.name,
      path: f.path,
      mime_type: f.mime_type,
      size: f.size,
      modified_time: f.modified_time,
      shared: f.shared,
      owned_by_me: f.owned_by_me,
    }
  }

  function resolveSpotlightItems(data: OverviewData): OverviewItemRef[] {
    if (data.isPooled && data.pooled) {
      if (spotlight === "largest") {
        return (data.pooled.largest_files ?? []).map((f: CrossAccountFileRef) => toCrossItemRef(f))
      }
      if (spotlight === "stale") {
        return (data.pooled.stale_largest ?? []).map((f: CrossAccountFileRef) => toCrossItemRef(f))
      }
      // Shared giants across pooled accounts (collect from cached audits + pooled lists).
      const seen = new Set<string>()
      const collected: OverviewItemRef[] = []
      for (const [acct, rep] of data.cachedAudits.entries()) {
        for (const f of rep.shared_largest ?? []) {
          const key = `${acct}:${f.id}`
          if (seen.has(key)) continue
          seen.add(key)
          collected.push(toItemRef(acct, f))
        }
      }
      for (const f of [...(data.pooled.largest_files ?? []), ...(data.pooled.stale_largest ?? [])]) {
        if (!f.shared) continue
        const key = `${f.account}:${f.id}`
        if (seen.has(key)) continue
        seen.add(key)
        collected.push(toCrossItemRef(f))
      }
      collected.sort((a, b) => b.size - a.size || a.path.localeCompare(b.path))
      return collected
    }

    const acctName = data.activeAccount?.name ?? data.audit?.summary.account ?? ""
    if (!data.audit || !acctName) return []
    const src =
      spotlight === "largest"
        ? (data.audit.largest_files ?? [])
        : spotlight === "stale"
          ? (data.audit.stale_largest ?? [])
          : (data.audit.shared_largest ?? [])
    return src.map((f) => toItemRef(acctName, f))
  }

  function getHighlightedItem(): OverviewItemRef | null {
    if (lastSpotlightItems.length === 0) return null
    return (
      lastSpotlightItems.find((i) => `${i.account}:${i.id}` === highlightedItemKey) ??
      lastSpotlightItems[0] ??
      null
    )
  }

  function cycleSpotlight(): void {
    const idx = SPOTLIGHT_ORDER.indexOf(spotlight)
    spotlight = SPOTLIGHT_ORDER[(idx + 1) % SPOTLIGHT_ORDER.length] ?? "largest"
    highlightedItemKey = ""
    callbacks.setStatus(`Spotlight: ${SPOTLIGHT_LABELS[spotlight]}`)
  }

  function drawCategoryChart(frame: Frame, area: Rect, byCategory: Record<string, CategoryStat> | undefined): void {
    const entries = Object.entries(byCategory ?? {})
      .filter(([, stat]) => stat.count > 0 || stat.bytes > 0)
      .sort((a, b) => b[1].bytes - a[1].bytes || b[1].count - a[1].count)

    const inner = drawHairlinePanel(frame, area, {
      title: "Storage by Category",
      badge: `${entries.length} types`,
    })
    if (inner.rows <= 0 || inner.columns < 16) return

    if (entries.length === 0) {
      text(frame, inner.x + 1, inner.y, "No indexed files yet — press [r] to sync Drive metadata.", { fg: PALETTE.muted }, inner)
      return
    }

    const totalBytes = entries.reduce((acc, [, s]) => acc + Math.max(0, s.bytes), 0)
    const maxBytes = entries[0]?.[1].bytes ?? 0
    const maxCount = Math.max(1, ...entries.map(([, s]) => s.count))
    const visible = entries.slice(0, inner.rows)

    const labelW = Math.min(13, Math.max(8, Math.floor(inner.columns * 0.24)))
    const metaW = Math.min(24, Math.max(14, Math.floor(inner.columns * 0.42)))
    const barW = Math.max(4, inner.columns - labelW - metaW - 3)

    for (let i = 0; i < visible.length; i++) {
      const [key, stat] = visible[i]!
      const rowY = inner.y + i
      const label = (CATEGORY_LABELS[key] ?? key).slice(0, labelW).padEnd(labelW, " ")
      const ratio = maxBytes > 0 ? stat.bytes / maxBytes : stat.count / maxCount
      const pct = totalBytes > 0 ? Math.round((stat.bytes / totalBytes) * 100) : 0
      const meta = `${formatBytes(stat.bytes).padStart(9, " ")} · ${String(stat.count).padStart(4, " ")}f · ${String(pct).padStart(2, " ")}%`

      text(frame, inner.x + 1, rowY, label, { bg: PALETTE.surface, fg: i === 0 ? PALETTE.white : PALETTE.ink }, inner)
      drawWhiteProgressBar(
        frame,
        { x: inner.x + 1 + labelW + 1, y: rowY, columns: barW, rows: 1 },
        ratio,
        {
          bg: PALETTE.surface,
          fillFg: i === 0 ? PALETTE.white : i === 1 ? "#d4d4d8" : PALETTE.secondary,
          trackFg: "#202024",
        },
      )
      text(
        frame,
        inner.x + 1 + labelW + 1 + barW + 1,
        rowY,
        truncate(meta, Math.max(4, inner.columns - labelW - barW - 3)),
        { bg: PALETTE.surface, fg: PALETTE.secondary },
        inner,
      )
    }
  }

  function drawAgeHistogram(
    frame: Frame,
    area: Rect,
    buckets: readonly AgeBucket[] | undefined,
    stale1yCount: number,
    stale1yBytes: number,
    stale2yCount: number,
    stale2yBytes: number,
    sharedCount: number,
    sharedBytes: number,
  ): void {
    const inner = drawHairlinePanel(frame, area, {
      title: "File Age & Staleness",
      badge: stale1yCount > 0 ? `${stale1yCount} stale >1y` : "fresh",
    })
    if (inner.rows <= 0 || inner.columns < 16) return

    const list = buckets ?? []
    if (list.length === 0) {
      text(frame, inner.x + 1, inner.y, "No modification timestamps indexed yet.", { fg: PALETTE.muted }, inner)
      return
    }

    const summaryRows = inner.rows >= 7 ? 2 : inner.rows >= 5 ? 1 : 0
    const chartRows = Math.max(1, inner.rows - summaryRows)
    const maxBytes = Math.max(0, ...list.map((b) => b.bytes))
    const maxCount = Math.max(1, ...list.map((b) => b.count))

    const labelW = 8
    const metaW = Math.min(20, Math.max(12, Math.floor(inner.columns * 0.36)))
    const barW = Math.max(4, inner.columns - labelW - metaW - 3)

    const visible = list.slice(0, chartRows)
    for (let i = 0; i < visible.length; i++) {
      const b = visible[i]!
      const rowY = inner.y + i
      const ratio = maxBytes > 0 ? b.bytes / maxBytes : b.count / maxCount
      const col = ageBucketColor(b.label)
      text(frame, inner.x + 1, rowY, b.label.padEnd(labelW, " "), { bg: PALETTE.surface, fg: col }, inner)
      drawWhiteProgressBar(
        frame,
        { x: inner.x + 1 + labelW + 1, y: rowY, columns: barW, rows: 1 },
        ratio,
        { bg: PALETTE.surface, fillFg: col, trackFg: "#202024" },
      )
      const meta = `${formatBytes(b.bytes).padStart(9, " ")} (${b.count}f)`
      text(
        frame,
        inner.x + 1 + labelW + 1 + barW + 1,
        rowY,
        truncate(meta, Math.max(4, inner.columns - labelW - barW - 3)),
        { bg: PALETTE.surface, fg: PALETTE.secondary },
        inner,
      )
    }

    if (summaryRows >= 1) {
      const sy = inner.y + inner.rows - summaryRows
      const staleLine = `Stale >1y: ${stale1yCount} (${formatBytes(stale1yBytes)}) · >2y: ${stale2yCount} (${formatBytes(stale2yBytes)})`
      text(
        frame,
        inner.x + 1,
        sy,
        truncate(staleLine, Math.max(8, inner.columns - 2)),
        { bg: PALETTE.surface, fg: stale1yCount > 0 ? PALETTE.warn : PALETTE.muted },
        inner,
      )
    }
    if (summaryRows >= 2) {
      const sy2 = inner.y + inner.rows - 1
      const shareLine = `Shared Exposure: ${sharedCount} file(s) (${formatBytes(sharedBytes)})`
      text(
        frame,
        inner.x + 1,
        sy2,
        truncate(shareLine, Math.max(8, inner.columns - 2)),
        { bg: PALETTE.surface, fg: sharedCount > 0 ? PALETTE.accent : PALETTE.muted },
        inner,
      )
    }
  }

  function drawTopBanner(frame: Frame, area: Rect, data: OverviewData): void {
    const [healthRect, storageRect] = split(area, "columns", [Math.min(54, Math.floor(area.columns * 0.44)), -1])

    const score = data.isPooled
      ? (data.pooled?.combined_health_score ?? 0)
      : (data.audit?.summary.health_score ?? 0)
    const grade = data.isPooled
      ? (data.pooled?.combined_health_grade ?? "-")
      : (data.audit?.summary.health_grade ?? "-")
    const notes = data.isPooled
      ? (data.pooled?.health_notes ?? [])
      : (data.audit?.summary.health_notes ?? [])
    const gColor = gradeColor(grade)

    const hInner = drawHairlinePanel(frame, healthRect, {
      title: "Drive Health & Agent-Readiness",
      badge: grade !== "-" ? `GRADE ${grade} · ${score}/100` : "PENDING",
      titleColor: PALETTE.white,
    })
    if (hInner.rows >= 1) {
      const scoreBadge = `GRADE ${grade}  ${score}/100`
      const xEnd = text(frame, hInner.x + 1, hInner.y, scoreBadge, { bg: PALETTE.surface, fg: gColor, bold: true }, hInner)
      const barStart = xEnd + 2
      const barCols = Math.max(6, hInner.x + hInner.columns - barStart - 1)
      if (barCols >= 6) {
        drawWhiteProgressBar(frame, { x: barStart, y: hInner.y, columns: barCols, rows: 1 }, score / 100, {
          bg: PALETTE.surface,
          fillFg: gColor,
          trackFg: "#242428",
        })
      }
    }
    if (notes.length === 0) {
      if (hInner.rows >= 2) {
        text(
          frame,
          hInner.x + 1,
          hInner.y + 1,
          "✓ Clean structure — low duplication and agent-ready paths.",
          { bg: PALETTE.surface, fg: PALETTE.good },
          hInner,
        )
      }
    } else {
      const maxNotes = Math.max(0, hInner.rows - 1)
      for (let i = 0; i < Math.min(maxNotes, notes.length); i++) {
        const line = `• ${notes[i]}`
        text(
          frame,
          hInner.x + 1,
          hInner.y + 1 + i,
          truncate(line, Math.max(8, hInner.columns - 2)),
          { bg: PALETTE.surface, fg: i === 0 ? PALETTE.warn : PALETTE.secondary },
          hInner,
        )
      }
    }

    // Storage Breakdown & Quota panel
    let limit = 0
    let usage = 0
    let driveUsage = 0
    let trashUsage = 0
    let otherUsage = 0
    let free = 0

    if (data.isPooled && data.pooled) {
      limit = data.pooled.total_quota_limit
      usage = data.pooled.total_quota_usage
      driveUsage = data.pooled.total_quota_drive_usage
      trashUsage = data.pooled.total_quota_trash_usage
      otherUsage = data.pooled.total_quota_other_usage
      free = data.pooled.total_quota_free
    } else {
      const s = data.audit?.summary
      const a = data.activeAccount
      limit = s?.quota_limit ?? a?.quota_limit ?? 0
      usage = s?.quota_usage ?? a?.quota_usage ?? 0
      driveUsage = s?.quota_drive_usage ?? a?.quota_drive_usage ?? s?.total_bytes ?? 0
      trashUsage = s?.quota_trash_usage ?? a?.quota_trash_usage ?? 0
      otherUsage = s?.quota_other_usage ?? Math.max(0, usage - driveUsage - trashUsage)
      free = a?.quota_free ?? Math.max(0, limit - usage)
    }

    const usedPct = limit > 0 ? Math.min(100, Math.round((usage / limit) * 100)) : 0
    const sInner = drawHairlinePanel(frame, storageRect, {
      title: data.isPooled ? `Pooled Quota (${data.accounts.length} Accounts)` : `Storage Quota · ${data.activeAccount?.name ?? ""}`,
      badge: limit > 0 ? `${usedPct}% used · ${formatBytes(free)} free` : formatBytes(driveUsage),
    })

    if (sInner.rows >= 1) {
      const headline =
        limit > 0
          ? `${formatBytes(usage)} used of ${formatBytes(limit)}  (${formatBytes(free)} free)`
          : `${formatBytes(driveUsage)} indexed in Drive`
      text(frame, sInner.x + 1, sInner.y, truncate(headline, Math.max(8, sInner.columns - 2)), { bg: PALETTE.surface, fg: PALETTE.white, bold: true }, sInner)
    }
    if (sInner.rows >= 2) {
      drawSegmentedQuotaBar(
        frame,
        { x: sInner.x + 1, y: sInner.y + 1, columns: Math.max(4, sInner.columns - 2), rows: 1 },
        limit,
        driveUsage,
        trashUsage,
        otherUsage,
      )
    }
    if (sInner.rows >= 3) {
      let cx = sInner.x + 1
      cx = text(frame, cx, sInner.y + 2, `■ Drive ${formatBytes(driveUsage)}`, { bg: PALETTE.surface, fg: PALETTE.white }, sInner)
      cx = text(frame, cx + 2, sInner.y + 2, `■ Trash ${formatBytes(trashUsage)}`, { bg: PALETTE.surface, fg: trashUsage > 0 ? PALETTE.warn : PALETTE.muted }, sInner)
      text(
        frame,
        cx + 2,
        sInner.y + 2,
        truncate(`■ Gmail/Photos ${formatBytes(otherUsage)}`, Math.max(4, sInner.x + sInner.columns - cx - 3)),
        { bg: PALETTE.surface, fg: otherUsage > 0 ? PALETTE.accent : PALETTE.muted },
        sInner,
      )
    }
    if (sInner.rows >= 4) {
      const waste = data.isPooled
        ? (data.pooled?.total_wasted_duplicate_bytes ?? 0)
        : (data.audit?.summary.wasted_duplicate_bytes ?? 0)
      const cross = data.isPooled ? (data.pooled?.cross_account_duplicate_groups ?? 0) : 0
      const filesCount = data.isPooled ? (data.pooled?.total_files ?? 0) : (data.audit?.summary.total_files ?? 0)
      const dirsCount = data.isPooled ? (data.pooled?.total_folders ?? 0) : (data.audit?.summary.total_folders ?? 0)
      const extra = data.isPooled
        ? `Indexed: ${filesCount} files · ${dirsCount} dirs · Dups reclaim: ${formatBytes(waste)}${cross > 0 ? ` · ${cross} cross-acct` : ""} · [h] Hygiene`
        : `Indexed: ${filesCount} files · ${dirsCount} dirs · Docs: ${data.audit?.summary.google_native_count ?? 0} · Dups reclaim: ${formatBytes(waste)} · [h] Hygiene`
      text(
        frame,
        sInner.x + 1,
        sInner.y + 3,
        truncate(extra, Math.max(8, sInner.columns - 2)),
        { bg: PALETTE.surface, fg: waste > 0 ? PALETTE.warn : PALETTE.secondary },
        sInner,
      )
    }
  }

  function drawBottomRow(frame: Frame, area: Rect, data: OverviewData): void {
    const items = resolveSpotlightItems(data)
    lastSpotlightItems = items
    if (items.length > 0 && !items.some((i) => `${i.account}:${i.id}` === highlightedItemKey)) {
      highlightedItemKey = `${items[0]!.account}:${items[0]!.id}`
    }

    if (data.isPooled) {
      const leftW = Math.min(64, Math.max(36, Math.floor(area.columns * 0.48)))
      const [poolRect, spotRect] = split(area, "columns", [leftW, -1])

      // Left: Account Pool Table (Enter focuses account!)
      const poolInner = drawHairlinePanel(frame, poolRect, {
        title: "Account Pool (Enter focus account)",
        badge: `${data.accounts.length} accts`,
        focused: isFocused(frame, "overview-accounts"),
      })
      const summaryByAcct = new Map<string, AuditSummary>()
      for (const s of data.pooled?.accounts ?? []) {
        summaryByAcct.set(s.account, s)
      }
      const acctRows: TableRow[] = data.accounts.map((a) => {
        const s = summaryByAcct.get(a.name)
        const driveUsed = s?.quota_drive_usage ?? a.quota_drive_usage ?? s?.total_bytes ?? a.quota_usage
        const trashUsed = s?.quota_trash_usage ?? a.quota_trash_usage ?? 0
        const grade = s?.health_grade ?? "-"
        const shortMode = a.mode === "agent-disk" ? "disk" : a.mode === "readonly" ? "ro" : a.mode
        return {
          value: a.name,
          cells: [
            a.default ? `${a.name}*` : a.name,
            `${shortMode}/${a.access}`,
            String(s?.total_files ?? a.indexed_files),
            formatBytes(driveUsed),
            trashUsed > 0 ? formatBytes(trashUsed) : "-",
            formatBytes(a.quota_free),
            grade,
            formatSyncAge(s?.last_sync_at ?? a.last_sync_at),
          ],
        }
      })
      if (!data.accounts.some((a) => a.name === highlightedAccount)) {
        highlightedAccount = data.accounts[0]?.name ?? ""
      }
      const wide = poolInner.columns >= 54
      const cols: TableColumn[] = wide
        ? [
            { label: "Account", width: 9 },
            { label: "Mode", width: 7 },
            { label: "Files", width: 5, align: "right" },
            { label: "Drive", width: 7, align: "right" },
            { label: "Trash", width: 6, align: "right" },
            { label: "Free", width: 7, align: "right" },
            { label: "Grd", width: 3, align: "right" },
            { label: "Sync" },
          ]
        : [
            { label: "Account" },
            { label: "Mode", width: 7 },
            { label: "Drive", width: 7, align: "right" },
            { label: "Free", width: 7, align: "right" },
            { label: "Grd", width: 3, align: "right" },
          ]
      const adaptedRows: TableRow[] = wide
        ? acctRows
        : acctRows.map((r) => ({
            value: r.value,
            cells: [r.cells[0]!, r.cells[1]!, r.cells[3]!, r.cells[5]!, r.cells[6]!],
          }))

      Table.Root(
        frame,
        {
          id: "overview-accounts",
          label: "Account Pool",
          typeahead: false,
          columns: cols,
          rows: adaptedRows,
          highlighted: highlightedAccount,
          onHighlight: (v) => (highlightedAccount = v),
          onValueChange: (v) => {
            callbacks.onSelectAccount(v)
          },
        },
        (root) => Table.Content(root, poolInner),
      )

      drawSpotlightTable(frame, spotRect, items, true)
      return
    }

    // Single-account mode: Left = Account Summary & Ownership Breakdown, Right = Actionable Highlights
    const leftW = Math.min(40, Math.max(30, Math.floor(area.columns * 0.34)))
    const [summaryRect, spotRect] = split(area, "columns", [leftW, -1])
    drawSingleAccountSummary(frame, summaryRect, data.activeAccount, data.audit?.summary)
    drawSpotlightTable(frame, spotRect, items, false)
  }

  function drawSingleAccountSummary(
    frame: Frame,
    area: Rect,
    acct: AccountSummary | undefined,
    s: AuditSummary | undefined,
  ): void {
    const inner = drawHairlinePanel(frame, area, {
      title: "Account & Ownership",
      badge: acct ? `${acct.mode} · ${acct.access}` : undefined,
    })
    if (inner.rows <= 0) return

    const rows: { text: string; style: StyleInput }[] = [
      {
        text: `Account:  ${acct?.name ?? s?.account ?? "-"}${acct?.email ? ` (${acct.email})` : ""}`,
        style: { bg: PALETTE.surface, fg: PALETTE.white, bold: true },
      },
      {
        text: `Indexed:  ${s?.total_files ?? acct?.indexed_files ?? 0} files · ${s?.total_folders ?? 0} dirs · ${s?.google_native_count ?? 0} Docs`,
        style: { bg: PALETTE.surface, fg: PALETTE.ink },
      },
      {
        text: `Owned:    ${s?.owned_by_me_count ?? 0} (${formatBytes(s?.owned_by_me_bytes ?? 0)})`,
        style: { bg: PALETTE.surface, fg: PALETTE.good },
      },
      {
        text: `SharedIn: ${s?.shared_with_me_count ?? 0} (${formatBytes(s?.shared_with_me_bytes ?? 0)})`,
        style: { bg: PALETTE.surface, fg: (s?.shared_with_me_count ?? 0) > 0 ? PALETTE.accent : PALETTE.secondary },
      },
      {
        text: `Shared:   ${s?.shared_file_count ?? 0} exposed (${formatBytes(s?.shared_file_bytes ?? 0)})`,
        style: { bg: PALETTE.surface, fg: (s?.shared_file_count ?? 0) > 0 ? PALETTE.warn : PALETTE.secondary },
      },
      {
        text: `Orphans:  ${s?.orphan_file_count ?? 0}   Collisions: ${s?.name_collision_count ?? 0}`,
        style: { bg: PALETTE.surface, fg: (s?.orphan_file_count ?? 0) + (s?.name_collision_count ?? 0) > 0 ? PALETTE.warn : PALETTE.muted },
      },
      {
        text: `Clutter:  ${s?.clutter_file_count ?? 0}   Loose: ${s?.root_loose_file_count ?? 0}   Empty: ${s?.empty_folder_count ?? 0}`,
        style: { bg: PALETTE.surface, fg: PALETTE.secondary },
      },
      {
        text: `Synced:   ${formatSyncAge(s?.last_sync_at ?? acct?.last_sync_at)}  ([r] sync · [R] full)`,
        style: { bg: PALETTE.surface, fg: PALETTE.muted },
      },
    ]

    for (let i = 0; i < Math.min(inner.rows, rows.length); i++) {
      const r = rows[i]!
      text(frame, inner.x + 1, inner.y + i, truncate(r.text, Math.max(8, inner.columns - 2)), r.style, inner)
    }
  }

  function drawSpotlightTable(frame: Frame, area: Rect, items: readonly OverviewItemRef[], showAccount: boolean): void {
    const inner = drawHairlinePanel(frame, area, {
      title: `Highlights · ${SPOTLIGHT_LABELS[spotlight]} ([c/t])`,
      badge: `${items.length} items`,
      focused: isFocused(frame, "overview-spotlight"),
    })
    if (items.length === 0) {
      const emptyMsg =
        spotlight === "stale"
          ? "No untouched files older than 1 year detected."
          : spotlight === "shared"
            ? "No shared giant files detected in current scope."
            : "No indexed files in current scope."
      text(frame, inner.x + 1, inner.y + 1, emptyMsg, { bg: PALETTE.surface, fg: PALETTE.muted }, inner)
      return
    }

    const columns: TableColumn[] = showAccount
      ? [
          { label: "Acct", width: 9 },
          { label: "Path" },
          { label: "Size", width: 9, align: "right" },
          { label: "Modified", width: 10 },
          { label: "Tags", width: 10 },
        ]
      : [
          { label: "Path" },
          { label: "Size", width: 10, align: "right" },
          { label: "Modified", width: 10 },
          { label: "Tags", width: 11 },
        ]

    const rows: TableRow[] = items.map((f) => ({
      value: `${f.account}:${f.id}`,
      cells: showAccount
        ? [f.account, f.path, formatBytes(f.size), shortDate(f.modified_time), formatFileTags(f)]
        : [f.path, formatBytes(f.size), shortDate(f.modified_time), formatFileTags(f)],
    }))

    Table.Root(
      frame,
      {
        id: "overview-spotlight",
        label: SPOTLIGHT_LABELS[spotlight],
        typeahead: false,
        columns,
        rows,
        highlighted: highlightedItemKey,
        onHighlight: (v) => (highlightedItemKey = v),
        onValueChange: (v) => {
          const picked = items.find((i) => `${i.account}:${i.id}` === v)
          if (picked) callbacks.onInspect(picked)
        },
      },
      (root) => Table.Content(root, inner),
    )
  }

  function draw(frame: Frame, area: Rect): void {
    const data = callbacks.getData()
    paint(frame, area, { bg: PALETTE.ground, fg: PALETTE.ink })

    if (data.accounts.length === 0) {
      const inner = drawHairlinePanel(frame, area, { title: "Overview — No Google Drive Connected" })
      text(frame, inner.x + 2, inner.y + 1, "Connect a Google Drive account or launch the offline demo in Setup & Health.", { bg: PALETTE.surface, fg: PALETTE.white, bold: true }, inner)
      text(frame, inner.x + 2, inner.y + 3, "Press [4] to open Setup & Health.", { bg: PALETTE.surface, fg: PALETTE.accent }, inner)
      return
    }

    const hasReport = data.isPooled ? Boolean(data.pooled) : Boolean(data.audit)
    if (!hasReport) {
      const inner = drawHairlinePanel(frame, area, {
        title: data.isPooled ? "Google Drive Intelligence · All Accounts" : `Google Drive Intelligence · ${data.activeAccount?.name ?? ""}`,
      })
      const spin = whiteSpinner(frame.time / 1000)
      text(
        frame,
        inner.x + 2,
        inner.y + 1,
        data.loading ? `${spin} Analysing local SQLite index & storage metrics...` : "Press [r] to sync Drive metadata.",
        { bg: PALETTE.surface, fg: PALETTE.white },
        inner,
      )
      return
    }

    const topH = area.rows >= 28 ? 7 : 6
    const midH = area.rows >= 28 ? 10 : 8
    const [topRow, midRow, botRow] = split(area, "rows", [topH, midH, -1])

    drawTopBanner(frame, topRow, data)

    const [catRect, ageRect] = split(midRow, "columns", [-1, -1])
    if (data.isPooled && data.pooled) {
      drawCategoryChart(frame, catRect, data.pooled.by_category)
      const stale1yC = data.pooled.accounts.reduce((a, s) => a + (s.stale_1y_count ?? 0), 0)
      const stale1yB = data.pooled.accounts.reduce((a, s) => a + (s.stale_1y_bytes ?? 0), 0)
      const stale2yC = data.pooled.accounts.reduce((a, s) => a + (s.stale_2y_count ?? 0), 0)
      const stale2yB = data.pooled.accounts.reduce((a, s) => a + (s.stale_2y_bytes ?? 0), 0)
      const sharedC = data.pooled.accounts.reduce((a, s) => a + (s.shared_file_count ?? 0), 0)
      const sharedB = data.pooled.accounts.reduce((a, s) => a + (s.shared_file_bytes ?? 0), 0)
      drawAgeHistogram(frame, ageRect, data.pooled.age_buckets, stale1yC, stale1yB, stale2yC, stale2yB, sharedC, sharedB)
    } else if (data.audit) {
      const s = data.audit.summary
      drawCategoryChart(frame, catRect, data.audit.by_category)
      drawAgeHistogram(
        frame,
        ageRect,
        data.audit.age_buckets,
        s.stale_1y_count ?? 0,
        s.stale_1y_bytes ?? 0,
        s.stale_2y_count ?? 0,
        s.stale_2y_bytes ?? 0,
        s.shared_file_count ?? 0,
        s.shared_file_bytes ?? 0,
      )
    }

    drawBottomRow(frame, botRow, data)
  }

  function handleKey(key: Key, frame: Frame): boolean {
    const data = callbacks.getData()
    if (data.accounts.length === 0) {
      if (key.name === "enter") {
        callbacks.onOpenSetup()
        return true
      }
      return false
    }

    if (key.name === "char" && key.alone) {
      if (key.text === "c" || key.text === "t") {
        cycleSpotlight()
        return true
      }
      if (key.text === "v") {
        const item = getHighlightedItem()
        if (item) {
          callbacks.onInspect(item)
          return true
        }
        callbacks.setStatus("No highlighted file to inspect", true)
        return true
      }
      if (key.text === "f") {
        const item = getHighlightedItem()
        if (item) {
          callbacks.onRevealInMount(item.account, item.path)
          return true
        }
        callbacks.setStatus("No highlighted file to reveal", true)
        return true
      }
      if (key.text === "O") {
        const item = getHighlightedItem()
        if (item) {
          callbacks.onOpenInDriveWeb(item.account, item.id, item.name)
          return true
        }
        callbacks.setStatus("No highlighted file to open in Drive Web", true)
        return true
      }
      if (key.text === "r") {
        callbacks.onSync(false)
        return true
      }
      if (key.text === "R") {
        callbacks.onSync(true)
        return true
      }
      if (key.text === "h") {
        callbacks.onOpenHygiene()
        return true
      }
    }

    if (key.name === "enter" && !isFocused(frame, "overview-accounts")) {
      const item = getHighlightedItem()
      if (item) {
        callbacks.onInspect(item)
        return true
      }
    }
    return false
  }

  return {
    draw,
    handleKey,
    cycleSpotlight,
    getSpotlight: () => spotlight,
    getHighlightedItem,
  }
}
