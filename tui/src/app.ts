import {
  createMarkdown,
  defaultTheme,
  drawBox,
  drawHelp,
  drawLines,
  drawMeter,
  type Frame,
  Input,
  type Key,
  type KeyHelpEntry,
  Listbox,
  type ListboxItem,
  paint,
  type Rect,
  ScrollArea,
  split,
  type StyleInput,
  Table,
  type TableRow,
  Tabs,
  text,
  type Theme,
  truncate,
} from "tui"
import {
  type AccountSummary,
  type AgentDriveClient,
  type AuditReport,
  formatBytes,
  type ListEntry,
  type PlanDoc,
  type ValidationReport,
} from "./client.ts"

export type TabKey = "explorer" | "audit" | "plan" | "search"

export interface InitialTuiOptions {
  account?: string
  tab?: TabKey
  planPath?: string
}

const theme: Theme = {
  ...defaultTheme,
  primary: { fg: "#52a8ff", bold: true },
  selected: { bg: "#1f6feb", fg: "#ffffff", bold: true },
  highlight: { bg: "#1f3a5f", fg: "#ffffff" },
  heading: { fg: "#ededed", bold: true },
  muted: { fg: "#8b949e" },
}

const SURFACE: StyleInput = { bg: "#11161d", fg: "#e6edf3" }
const HEADER_BG: StyleInput = { bg: "#161b22", fg: "#f0f6fc", bold: true }
const ACCENT: StyleInput = { fg: "#52a8ff", bold: true }
const GOOD: StyleInput = { fg: "#3ecf8e", bold: true }
const WARN: StyleInput = { fg: "#ffb224", bold: true }
const BAD: StyleInput = { fg: "#ff6166", bold: true }
const MUTED: StyleInput = { fg: "#8b949e" }

const TAB_ITEMS: readonly ListboxItem[] = [
  { value: "explorer", label: "1 Explorer" },
  { value: "audit", label: "2 Audit & Dedupe" },
  { value: "plan", label: "3 Plan & Rollback" },
  { value: "search", label: "4 Search" },
]

function isPreviewableText(entry: ListEntry): boolean {
  if (entry.is_folder) return false
  if (entry.mime_type.startsWith("application/vnd.google-apps.")) return true
  if (entry.mime_type.startsWith("text/")) return true
  if (entry.mime_type === "application/json") return true
  const lower = entry.name.toLowerCase()
  return [".md", ".txt", ".csv", ".json", ".yaml", ".yml", ".py", ".go", ".ts", ".js", ".sh", ".sql"].some((ext) =>
    lower.endsWith(ext),
  )
}

function parentPath(p: string): string {
  const clean = p.replace(/\/+$/, "")
  if (!clean || clean === "/") return "/"
  const idx = clean.lastIndexOf("/")
  return idx <= 0 ? "/" : clean.slice(0, idx)
}

export function createAgentDriveApp(client: AgentDriveClient, opts: InitialTuiOptions = {}) {
  let accounts: AccountSummary[] = []
  let activeAccount = opts.account ?? ""
  let activeTab: TabKey = opts.tab ?? "explorer"
  let currentPath = "/"
  let entries: ListEntry[] = []
  let highlightedFileID = ""
  let previewTitle = "Select a file to preview"
  let previewMarkdown = "_Use ↑/↓ to browse and press Enter on a file or folder._"
  let previewOffset = 0

  let auditReport: AuditReport | null = null
  let auditHighlight = ""

  let planPath = opts.planPath ?? ""
  let planDoc: PlanDoc | null = null
  let planValidation: ValidationReport | null = null
  let planLog: string[] = []
  let journals: string[] = []
  let lastJournal = ""

  let searchQuery = ""
  let searchRemote = false
  let searchHits: { account: string; id: string; path: string; size: number; is_folder: boolean; mime_type: string; name: string }[] = []
  let searchHighlight = ""

  let statusMessage = "Ready · instant SQLite metadata index"
  let statusError = false

  function setStatus(msg: string, isErr = false) {
    statusMessage = msg
    statusError = isErr
  }

  function currentAccountObj(): AccountSummary | undefined {
    return accounts.find((a) => a.name === activeAccount) ?? accounts[0]
  }

  function loadAccounts() {
    try {
      accounts = client.accounts()
      if (!activeAccount || !accounts.some((a) => a.name === activeAccount)) {
        const def = accounts.find((a) => a.default) ?? accounts[0]
        activeAccount = def ? def.name : ""
      }
    } catch (err) {
      setStatus(`Failed to load accounts: ${(err as Error).message}`, true)
    }
  }

  function loadDirectory(pathStr: string) {
    if (!activeAccount) return
    try {
      currentPath = pathStr || "/"
      entries = client.ls(`${activeAccount}:${currentPath}`, 200)
      highlightedFileID = entries[0]?.id ?? ""
      previewOffset = 0
      if (entries[0]) {
        loadPreview(entries[0])
      } else {
        previewTitle = `${activeAccount}:${currentPath}`
        previewMarkdown = "_Empty folder._"
      }
    } catch (err) {
      setStatus(`ls failed: ${(err as Error).message}`, true)
    }
  }

  function loadPreview(entry: ListEntry) {
    previewOffset = 0
    previewTitle = `${entry.name} (${entry.id})`
    if (entry.is_folder) {
      previewMarkdown = [
        `## Folder: \`${entry.path}\``,
        "",
        `- **Drive ID:** \`${entry.id}\``,
        `- **Account:** \`${entry.account}\``,
        "",
        "Press **Enter** to open this folder.",
      ].join("\n")
      return
    }
    const maxInline = 256 * 1024
    if (!isPreviewableText(entry) || (!entry.mime_type.startsWith("application/vnd.google-apps.") && entry.size > maxInline)) {
      previewMarkdown = [
        `## ${entry.name}`,
        "",
        `- **MIME:** \`${entry.mime_type}\``,
        `- **Size:** **${formatBytes(entry.size)}**`,
        `- **Drive ID:** \`${entry.id}\``,
        `- **Path:** \`${entry.account}:${entry.path}\``,
        "",
        "> **Size / binary guard active:** skipping automatic blob download.",
        "> Pull selectively into a local workspace with `agentdrive workspace pull`.",
      ].join("\n")
      return
    }
    try {
      const res = client.read(`${entry.account}:id:${entry.id}`, 12 * 1024)
      const header = res.exported_from
        ? `_Exported from ${res.exported_from} → ${res.mime_type} (${formatBytes(res.bytes)})_\n\n`
        : `_Read ${formatBytes(res.bytes)}${res.truncated ? " (truncated)" : ""} · ${res.mime_type}_\n\n`
      previewMarkdown = header + (res.mime_type === "text/markdown" ? res.content : "```\n" + res.content + "\n```")
    } catch (err) {
      previewMarkdown = `**Preview error:** ${(err as Error).message}`
    }
  }

  function loadAudit() {
    if (!activeAccount) return
    try {
      auditReport = client.audit(`${activeAccount}:/`, 50)
      setStatus(`Audited ${activeAccount}:/ (${auditReport.summary.total_files} files, ${auditReport.summary.duplicate_group_count} dup groups)`)
    } catch (err) {
      setStatus(`Audit failed: ${(err as Error).message}`, true)
    }
  }

  function loadPlanState() {
    try {
      journals = client.planJournals()
      if (!lastJournal && journals.length > 0) {
        lastJournal = journals[0] ?? ""
      }
    } catch {
      journals = []
    }
    if (!planPath) return
    try {
      planDoc = client.loadPlanFile(planPath)
      planValidation = client.planValidate(planPath)
      setStatus(
        planValidation.valid
          ? `Plan valid (${planDoc.operations.length} ops, reclaim ${formatBytes(planValidation.bytes_reclaimed)})`
          : `Plan has ${planValidation.errors?.length ?? 0} validation error(s)`,
        !planValidation.valid,
      )
    } catch (err) {
      setStatus(`Plan load failed: ${(err as Error).message}`, true)
    }
  }

  function runPlanAction(mode: "dry" | "apply" | "rollback") {
    try {
      if (mode === "rollback") {
        if (!lastJournal) {
          setStatus("No rollback journal available", true)
          return
        }
        const rb = client.planRollback(lastJournal, false)
        planLog = [`Rolled back ${rb.reverted} ops from ${lastJournal}`, ...rb.actions]
        setStatus(`Rolled back ${rb.reverted} operations cleanly`)
        loadDirectory(currentPath)
        loadAudit()
        loadPlanState()
        return
      }
      if (!planPath) {
        setStatus("No plan loaded — pass --plan <file.json>", true)
        return
      }
      const res = client.planApply(planPath, mode === "dry")
      planLog = res.actions
      if (!res.dry_run && res.journal_path) {
        lastJournal = res.journal_path
        planLog = [...planLog, `Journal saved: ${res.journal_path}`]
        setStatus(`Applied ${res.applied} ops — press 'u' anytime to undo`)
        loadDirectory("/")
        loadAudit()
        loadPlanState()
      } else {
        setStatus(`Dry-run previewed ${res.actions.length} ops (Drive untouched)`)
      }
    } catch (err) {
      setStatus(`Plan ${mode} error: ${(err as Error).message}`, true)
    }
  }

  function runSearch(q: string) {
    const trimmed = q.trim()
    if (!trimmed) {
      searchHits = []
      return
    }
    try {
      searchHits = client.search(trimmed, { all: true, local: !searchRemote, limit: 40 })
      searchHighlight = searchHits[0]?.id ?? ""
      setStatus(`${searchHits.length} ${searchRemote ? "remote" : "local"} hit(s) for "${trimmed}"`)
    } catch (err) {
      setStatus(`Search error: ${(err as Error).message}`, true)
    }
  }

  // Initial load.
  loadAccounts()
  if (activeAccount) {
    loadDirectory("/")
    loadAudit()
  }
  loadPlanState()

  let mdCache: ReturnType<typeof createMarkdown> | null = null

  function drawHeader(frame: Frame, rect: Rect) {
    const [topRow, tabRow] = split(rect, "rows", [1, 1])
    paint(frame, topRow, HEADER_BG)

    const acct = currentAccountObj()
    let x = text(frame, topRow.x + 1, topRow.y, "◆ agentdrive", ACCENT)
    if (acct) {
      const badge = `  ${acct.name} (${acct.mode} · ${acct.access})`
      x = text(frame, x, topRow.y, badge, acct.access === "rw" ? GOOD : WARN)

      if (acct.quota_limit > 0 && topRow.columns - x > 32) {
        const usedRatio = Math.min(1, Math.max(0, acct.quota_usage / acct.quota_limit))
        const label = ` ${formatBytes(acct.quota_free)} free / ${formatBytes(acct.quota_limit)} `
        const meterW = Math.min(16, Math.max(8, topRow.columns - x - label.length - 4))
        const startX = topRow.x + topRow.columns - meterW - label.length - 1
        if (startX > x + 2) {
          drawMeter(frame, { x: startX, y: topRow.y, columns: meterW, rows: 1 }, usedRatio, {
            style: usedRatio > 0.85 ? WARN : ACCENT,
            track: { fg: "#30363d" },
          })
          text(frame, startX + meterW, topRow.y, label, MUTED)
        }
      }
    }

    Tabs.Root(
      frame,
      {
        id: "tabs",
        label: "Navigation",
        items: TAB_ITEMS,
        value: activeTab,
        onValueChange: (val) => {
          activeTab = val as TabKey
          if (activeTab === "audit") loadAudit()
          if (activeTab === "plan") loadPlanState()
        },
      },
      (root) => Tabs.List(root, tabRow),
    )
  }

  function drawExplorer(frame: Frame, rect: Rect) {
    const [leftCol, midCol, rightCol] = split(rect, "columns", [22, -1, -1])

    // Accounts pane.
    const acctInner = drawBox(frame.cells, leftCol, {
      border: "rounded",
      style: frame.styles.style(MUTED),
      title: "Accounts",
      titleStyle: frame.styles.style(ACCENT),
    })
    const acctItems: ListboxItem[] = accounts.map((a) => ({
      value: a.name,
      label: `${a.name} [${a.access}]`,
    }))
    Listbox.Root(
      frame,
      {
        id: "accounts",
        label: "Accounts",
        items: acctItems,
        value: activeAccount,
        onValueChange: (val) => {
          if (val !== activeAccount) {
            activeAccount = val
            loadDirectory("/")
            loadAudit()
          }
        },
      },
      (root) => Listbox.Content(root, acctInner),
    )

    // File list pane.
    const filesInner = drawBox(frame.cells, midCol, {
      border: "rounded",
      style: frame.styles.style(MUTED),
      title: `${activeAccount}:${currentPath}`,
      titleStyle: frame.styles.style(theme.heading),
    })
    const rows: TableRow[] = entries.map((e) => ({
      value: e.id,
      cells: [
        e.is_folder ? "dir" : e.mime_type.startsWith("application/vnd.google-apps.") ? "doc" : "file",
        e.name,
        e.is_folder ? "-" : formatBytes(e.size),
      ],
    }))
    Table.Root(
      frame,
      {
        id: "files",
        label: "Files",
        columns: [
          { label: "Kind", width: 5 },
          { label: "Name" },
          { label: "Size", width: 10, align: "right" },
        ],
        rows,
        highlighted: highlightedFileID,
        onHighlight: (id) => {
          highlightedFileID = id
          const found = entries.find((e) => e.id === id)
          if (found) loadPreview(found)
        },
        onValueChange: (id) => {
          const found = entries.find((e) => e.id === id)
          if (!found) return
          if (found.is_folder) {
            loadDirectory(found.path)
          } else {
            loadPreview(found)
          }
        },
      },
      (root) => Table.Content(root, filesInner),
    )

    // Preview pane.
    const prevInner = drawBox(frame.cells, rightCol, {
      border: "rounded",
      style: frame.styles.style(MUTED),
      title: truncate(previewTitle, Math.max(10, rightCol.columns - 4)),
      titleStyle: frame.styles.style(theme.heading),
    })
    if (!mdCache) {
      mdCache = createMarkdown(frame.styles, theme)
    }
    const mdLines = mdCache.lines(previewMarkdown, Math.max(10, prevInner.columns - 2))
    ScrollArea.Root(
      frame,
      {
        id: "preview",
        label: "Preview",
        total: mdLines.length,
        offset: previewOffset,
        onOffsetChange: (o) => (previewOffset = o),
      },
      (root) =>
        ScrollArea.Viewport(root, prevInner, (vp) => {
          drawLines(frame, vp.rect, mdLines, vp.api.offset())
        }),
    )
  }

  function drawAudit(frame: Frame, rect: Rect) {
    if (!auditReport) {
      text(frame, rect.x + 2, rect.y + 1, "No audit data loaded. Press 'r' to refresh.", MUTED)
      return
    }
    const s = auditReport.summary
    const [topStrip, body] = split(rect, "rows", [6, -1])
    const [leftPane, rightPane] = split(body, "columns", [-1, -1])

    // Top summary box.
    const kpi = drawBox(frame.cells, topStrip, {
      border: "rounded",
      style: frame.styles.style(MUTED),
      title: `Drive Health Audit — ${s.account}:${s.scope_path}`,
      titleStyle: frame.styles.style(ACCENT),
    })
    text(
      frame,
      kpi.x + 1,
      kpi.y,
      `Files: ${s.total_files} (${formatBytes(s.total_bytes)})   Folders: ${s.total_folders} (${s.empty_folder_count} empty)   Google Docs: ${s.google_native_count}`,
      theme.heading,
    )
    text(
      frame,
      kpi.x + 1,
      kpi.y + 1,
      `Exact Duplicates: ${s.duplicate_group_count} group(s) (${formatBytes(s.wasted_duplicate_bytes)} wasted)   Name Collisions: ${s.name_collision_count}`,
      s.duplicate_group_count > 0 || s.name_collision_count > 0 ? WARN : GOOD,
    )
    text(
      frame,
      kpi.x + 1,
      kpi.y + 2,
      `Root Loose Files: ${s.root_loose_file_count}   Clutter Patterns: ${s.clutter_file_count}`,
      s.root_loose_file_count > 5 ? WARN : MUTED,
    )

    // Left: Category distribution meters.
    const catInner = drawBox(frame.cells, leftPane, {
      border: "rounded",
      style: frame.styles.style(MUTED),
      title: "Storage by Category",
      titleStyle: frame.styles.style(theme.heading),
    })
    const cats = Object.entries(auditReport.by_category).sort((a, b) => b[1].bytes - a[1].bytes)
    const maxBytes = Math.max(1, ...cats.map(([, v]) => v.bytes))
    for (let i = 0; i < cats.length && i < catInner.rows; i++) {
      const [name, stat] = cats[i]!
      const y = catInner.y + i
      const label = `${name.padEnd(14)} ${String(stat.count).padStart(4)} `
      text(frame, catInner.x + 1, y, label, SURFACE)
      const sizeStr = ` ${formatBytes(stat.bytes)}`
      const barW = Math.max(4, catInner.columns - label.length - sizeStr.length - 3)
      if (barW > 4) {
        drawMeter(frame, { x: catInner.x + 1 + label.length, y, columns: barW, rows: 1 }, stat.bytes / maxBytes, {
          style: ACCENT,
          track: { fg: "#21262d" },
        })
        text(frame, catInner.x + 1 + label.length + barW, y, sizeStr, MUTED)
      }
    }

    // Right: Duplicates + Clutter table.
    const issueInner = drawBox(frame.cells, rightPane, {
      border: "rounded",
      style: frame.styles.style(MUTED),
      title: "Duplicates & Clutter Hotspots",
      titleStyle: frame.styles.style(WARN),
    })
    const issueRows: TableRow[] = []
    for (const g of auditReport.duplicate_groups ?? []) {
      for (const f of g.files) {
        issueRows.push({
          value: `dup:${f.id}`,
          cells: ["DUP", f.path, formatBytes(f.size), f.id],
        })
      }
    }
    for (const c of auditReport.name_collisions ?? []) {
      for (const f of c.files) {
        issueRows.push({
          value: `col:${f.id}`,
          cells: ["COLLISION", c.path, formatBytes(f.size), f.id],
        })
      }
    }
    for (const cl of auditReport.clutter_files ?? []) {
      issueRows.push({
        value: `clut:${cl.id}`,
        cells: [cl.hint ?? "clutter", cl.path, formatBytes(cl.size), cl.id],
      })
    }
    Table.Root(
      frame,
      {
        id: "audit-issues",
        label: "Audit Findings",
        columns: [
          { label: "Flag", width: 13 },
          { label: "Path" },
          { label: "Size", width: 10, align: "right" },
          { label: "ID", width: 10 },
        ],
        rows: issueRows,
        highlighted: auditHighlight,
        onHighlight: (v) => (auditHighlight = v),
      },
      (root) => Table.Content(root, issueInner),
    )
  }

  function drawPlan(frame: Frame, rect: Rect) {
    const [banner, splitBody] = split(rect, "rows", [5, -1])
    const [opsPane, logPane] = split(splitBody, "rows", [-2, -1])

    const bInner = drawBox(frame.cells, banner, {
      border: "rounded",
      style: frame.styles.style(MUTED),
      title: `AI Organizer Plan & Rollback${planPath ? " — " + planPath : ""}`,
      titleStyle: frame.styles.style(ACCENT),
    })
    if (!planDoc || !planValidation) {
      text(frame, bInner.x + 1, bInner.y, "No plan loaded. Launch with `agentdrive tui --plan <plan.json>`.", MUTED)
      text(frame, bInner.x + 1, bInner.y + 1, `Saved rollback journals: ${journals.length} (press 'u' to rollback newest)`, MUTED)
    } else {
      const badge = planValidation.valid ? "✓ VALID" : "✗ INVALID"
      text(
        frame,
        bInner.x + 1,
        bInner.y,
        `${badge}  mkdir=${planValidation.mkdirs}  move=${planValidation.moves}  rename=${planValidation.renames}  trash_dup=${planValidation.trashed_duplicates}  reclaim=${formatBytes(planValidation.bytes_reclaimed)}`,
        planValidation.valid ? GOOD : BAD,
      )
      text(
        frame,
        bInner.x + 1,
        bInner.y + 1,
        truncate(planDoc.summary ?? "Press [d] Dry-Run · [a] Apply Plan · [u] Rollback Last Journal", bInner.columns - 2),
        MUTED,
      )
      if (!planValidation.valid && planValidation.errors?.length) {
        text(frame, bInner.x + 1, bInner.y + 2, truncate(`ERR: ${planValidation.errors[0]}`, bInner.columns - 2), BAD)
      }
    }

    const opsInner = drawBox(frame.cells, opsPane, {
      border: "rounded",
      style: frame.styles.style(MUTED),
      title: "Planned Operations",
      titleStyle: frame.styles.style(theme.heading),
    })
    const opRows: TableRow[] = (planDoc?.operations ?? []).map((op, i) => ({
      value: String(i),
      cells: [
        op.op,
        op.path ?? op.file_id ?? "",
        op.to_folder ? `${op.to_folder}${op.rename ? "/" + op.rename : ""}` : op.keep_id ? `keep:${op.keep_id}` : "",
        op.reason ?? "",
      ],
    }))
    Table.Root(
      frame,
      {
        id: "plan-ops",
        label: "Plan Operations",
        columns: [
          { label: "Op", width: 16 },
          { label: "Target", width: 18 },
          { label: "Destination / Keep", width: 28 },
          { label: "Reason" },
        ],
        rows: opRows,
      },
      (root) => Table.Content(root, opsInner),
    )

    const logInner = drawBox(frame.cells, logPane, {
      border: "rounded",
      style: frame.styles.style(MUTED),
      title: `Execution & Rollback Log (journals: ${journals.length})`,
      titleStyle: frame.styles.style(MUTED),
    })
    const lines = planLog.length > 0 ? planLog : journals.map((j) => `journal: ${j}`)
    ScrollArea.Root(
      frame,
      {
        id: "plan-log",
        label: "Plan Log",
        lines: lines.length > 0 ? lines : ["Press [d] to preview dry-run, [a] to apply, [u] to rollback."],
      },
      (root) => ScrollArea.Viewport(root, logInner),
    )
  }

  function drawSearch(frame: Frame, rect: Rect) {
    const [bar, resultsRect] = split(rect, "rows", [3, -1])
    const barInner = drawBox(frame.cells, bar, {
      border: "rounded",
      style: frame.styles.style(MUTED),
      title: `Multi-Account Search [${searchRemote ? "REMOTE FULL-TEXT" : "LOCAL SQLITE · INSTANT"}] (ctrl+t toggle)`,
      titleStyle: frame.styles.style(ACCENT),
    })
    Input.Root(
      frame,
      {
        id: "search-input",
        label: "Search Query",
        placeholder: "Type query and press Enter (e.g. invoice, roadmap, budget)...",
        value: searchQuery,
        onValueChange: (val) => {
          searchQuery = val
          if (!searchRemote) runSearch(val)
        },
        onSubmit: (val) => runSearch(val),
      },
      (root) => Input.Field(root, barInner),
    )

    const resInner = drawBox(frame.cells, resultsRect, {
      border: "rounded",
      style: frame.styles.style(MUTED),
      title: `Results (${searchHits.length})`,
      titleStyle: frame.styles.style(theme.heading),
    })
    const rows: TableRow[] = searchHits.map((h) => ({
      value: `${h.account}:${h.id}`,
      cells: [h.account, h.path, h.is_folder ? "<dir>" : formatBytes(h.size), h.id],
    }))
    Table.Root(
      frame,
      {
        id: "search-results",
        label: "Search Results",
        columns: [
          { label: "Account", width: 12 },
          { label: "Path" },
          { label: "Size", width: 10, align: "right" },
          { label: "ID", width: 12 },
        ],
        rows,
        highlighted: searchHighlight,
        onHighlight: (v) => (searchHighlight = v),
      },
      (root) => Table.Content(root, resInner),
    )
  }

  function drawFooter(frame: Frame, rect: Rect) {
    paint(frame, rect, { bg: "#161b22", fg: "#8b949e" })
    const hints: KeyHelpEntry[] =
      activeTab === "plan"
        ? [
            { action: "", keys: ["1-4"], description: "tabs" },
            { action: "", keys: ["d"], description: "dry-run" },
            { action: "", keys: ["a"], description: "apply" },
            { action: "", keys: ["u"], description: "undo/rollback" },
            { action: "", keys: ["ctrl+q"], description: "quit" },
          ]
        : [
            { action: "", keys: ["1-4"], description: "tabs" },
            { action: "", keys: ["↑↓"], description: "move" },
            { action: "", keys: ["enter"], description: "open" },
            { action: "", keys: ["backspace"], description: "up" },
            { action: "", keys: ["ctrl+r"], description: "sync" },
            { action: "", keys: ["ctrl+q"], description: "quit" },
          ]
    const [left, right] = split(rect, "columns", [-1, Math.min(54, Math.floor(rect.columns / 2))])
    const helpRect: Rect = { x: left.x + 1, y: left.y, columns: Math.max(1, left.columns - 2), rows: 1 }
    drawHelp(frame, helpRect, hints, { style: { bg: "#161b22", fg: "#8b949e" } })
    text(
      frame,
      right.x,
      right.y,
      truncate(statusMessage, Math.max(8, right.columns - 1)),
      statusError ? { bg: "#161b22", fg: "#ff6166", bold: true } : { bg: "#161b22", fg: "#3ecf8e", bold: true },
    )
  }

  function view(frame: Frame) {
    paint(frame, frame.rect, { bg: "#0a0a0a", fg: "#ededed" })
    const [header, body, footer] = split(frame.rect, "rows", [2, -1, 1])
    drawHeader(frame, header)
    switch (activeTab) {
      case "explorer":
        drawExplorer(frame, body)
        break
      case "audit":
        drawAudit(frame, body)
        break
      case "plan":
        drawPlan(frame, body)
        break
      case "search":
        drawSearch(frame, body)
        break
    }
    drawFooter(frame, footer)
  }

  function keys(key: Key, frame: Frame): boolean {
    if (key.ctrl && key.name === "char" && key.text === "q") {
      frame.exit(0)
      return true
    }
    if (key.ctrl && key.name === "char" && key.text === "r") {
      if (activeAccount) {
        try {
          client.sync(activeAccount)
          loadAccounts()
          loadDirectory(currentPath)
          loadAudit()
          setStatus(`Synced ${activeAccount}`)
        } catch (err) {
          setStatus(`Sync error: ${(err as Error).message}`, true)
        }
      }
      return true
    }
    if (key.ctrl && key.name === "char" && key.text === "t" && activeTab === "search") {
      searchRemote = !searchRemote
      runSearch(searchQuery)
      return true
    }

    // Don't hijack single-char shortcuts while typing in the search input.
    if (activeTab === "search" && frame.focused() === "search-input") {
      return false
    }

    if (key.name === "char" && key.alone) {
      if (key.text === "1") {
        activeTab = "explorer"
        return true
      }
      if (key.text === "2") {
        activeTab = "audit"
        loadAudit()
        return true
      }
      if (key.text === "3") {
        activeTab = "plan"
        loadPlanState()
        return true
      }
      if (key.text === "4") {
        activeTab = "search"
        return true
      }
      if (activeTab === "plan") {
        if (key.text === "d") {
          runPlanAction("dry")
          return true
        }
        if (key.text === "a") {
          runPlanAction("apply")
          return true
        }
        if (key.text === "u") {
          runPlanAction("rollback")
          return true
        }
      }
    }

    if (activeTab === "explorer" && (key.name === "backspace" || key.name === "left") && currentPath !== "/") {
      loadDirectory(parentPath(currentPath))
      return true
    }
    return false
  }

  return { view, keys, theme }
}
