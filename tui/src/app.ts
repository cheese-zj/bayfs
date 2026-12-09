import { homedir, tmpdir } from "node:os"
import { join } from "node:path"
import {
  center,
  createMarkdown,
  createSpring,
  defaultTheme,
  Dialog,
  drawHelp,
  drawLines,
  drawMatches,
  drawSparkline,
  findMatch,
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
  drawHairlinePanel,
  drawShimmerText,
  drawWhiteProgressBar,
  PALETTE,
  whiteSpinner,
} from "./anim.ts"
import {
  type AccountSummary,
  type AgentDriveClient,
  type AuditReport,
  formatBytes,
  type ListEntry,
  MountController,
  type PlanDoc,
  type PlanOperation,
  type ValidationReport,
  type WorkspaceDiffEntry,
  type WorkspaceStatusResponse,
} from "./client.ts"
import { OnboardingStudio } from "./onboarding.ts"
import { buildSizeTree, drawTreemap, type SizeNode, sortTree, type TreemapTile } from "./treemap.ts"

export type TabKey = "explorer" | "treemap" | "dedupe" | "mount" | "search" | "setup"

export interface InitialTuiOptions {
  account?: string
  tab?: TabKey
  planPath?: string
  workspaceDir?: string
  scanDir?: string
  onExit?: (code: number) => void
}

const theme: Theme = {
  ...defaultTheme,
  primary: { fg: "#ffffff", bold: true },
  selected: { bg: "#ffffff", fg: "#050505", bold: true },
  highlight: { bg: "#27272a", fg: "#ffffff", bold: true },
  heading: { fg: "#ffffff", bold: true },
  muted: { fg: "#71717a" },
  match: { fg: "#ffffff", bold: true, underline: true },
}

const HEADER_BG: StyleInput = { bg: "#0d0d0d", fg: "#ededed", bold: true }
const FOOTER_BG: StyleInput = { bg: "#0d0d0d", fg: "#71717a" }
const ACCENT: StyleInput = { fg: "#ffffff", bold: true }
const INFO: StyleInput = { fg: "#52a8ff", bold: true }
const GOOD: StyleInput = { fg: "#3ecf8e", bold: true }
const WARN: StyleInput = { fg: "#ffb224", bold: true }
const BAD: StyleInput = { fg: "#ff6166", bold: true }
const MUTED: StyleInput = { fg: "#71717a" }
const MODAL_BG: StyleInput = { bg: "#0d0d0d", fg: "#ededed" }

const TAB_ITEMS: readonly ListboxItem[] = [
  { value: "explorer", label: "1 Explorer" },
  { value: "treemap", label: "2 Treemap" },
  { value: "dedupe", label: "3 Dedupe & Plan" },
  { value: "mount", label: "4 Mount & Sync" },
  { value: "search", label: "5 Search" },
  { value: "setup", label: "6 Setup" },
]

// Exact cell geometry of Tabs.List (each tab has 1-cell padding on each side, separated cleanly).
const TAB_LAYOUT: readonly { x: number; w: number }[] = (() => {
  const out: { x: number; w: number }[] = []
  let cur = 0
  for (const item of TAB_ITEMS) {
    const w = item.label.length + 2
    out.push({ x: cur, w })
    cur += w
  }
  return out
})()

interface DedupeCandidate {
  key: string
  kind: "trash_duplicate" | "trash_empty_folder"
  fileID: string
  keepID?: string
  path: string
  keepPath?: string
  size: number
  reason: string
  selected: boolean
}

type ModalState =
  | null
  | { kind: "mkdir"; value: string }
  | { kind: "upload"; value: string }
  | { kind: "download"; target: string; label: string; value: string }
  | { kind: "rename"; fileID: string; origName: string; parentPath: string; value: string }
  | { kind: "move"; fileID: string; name: string; value: string }
  | { kind: "trash"; account: string; fileID: string; label: string }
  | { kind: "bind"; remote: string; value: string }
  | { kind: "palette"; query: string; highlighted: string }

interface PaletteAction {
  id: string
  label: string
  hint: string
  run: () => void
}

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

function joinRemotePath(base: string, name: string): string {
  const cleanBase = base.replace(/\/+$/, "")
  return cleanBase === "" || cleanBase === "/" ? `/${name}` : `${cleanBase}/${name}`
}

function isFocused(frame: Frame, id: string): boolean {
  return frame.focused === id || frame.focused.startsWith(`${id}/`)
}

export function createAgentDriveApp(client: AgentDriveClient, opts: InitialTuiOptions = {}) {
  const isDarwin = process.platform === "darwin"
  let redrawHook: (() => void) | null = null
  const triggerRedraw = () => redrawHook?.()
  let quitting = false

  let accounts: AccountSummary[] = []
  let activeAccount = opts.account ?? ""
  let activeTab: TabKey = opts.tab ?? "explorer"

  // Tab 1: Explorer state
  let currentPath = "/"
  let entries: ListEntry[] = []
  let highlightedFileID = ""
  let previewTitle = "Select a file to preview"
  let previewMarkdown = "_Use ↑/↓ to browse, Enter to open folder, ctrl+k for all actions._"
  let previewOffset = 0
  let previewSeq = 0
  let previewTimer: ReturnType<typeof setTimeout> | null = null

  // Tab 2: Treemap state
  let sizeRoot: SizeNode | null = null
  let sizeByID = new Map<string, SizeNode>()
  let treemapScope: SizeNode | null = null
  let treemapHighlightID = ""
  let treemapSortBySize = true
  let treemapTiles: TreemapTile[] = []

  // Tab 3: Dedupe & Plan state
  let auditReport: AuditReport | null = null
  let duplicateIDSet = new Set<string>()
  let dedupeCandidates: DedupeCandidate[] = []
  let dedupeHighlight = ""
  let planPath = opts.planPath ?? ""
  let planDoc: PlanDoc | null = null
  let planValidation: ValidationReport | null = null
  let planLog: string[] = []
  let journals: string[] = []
  let lastJournal = ""

  // Tab 4: Mount & Workspace state
  const mountCtrl = new MountController(client.bin, () => client.env, triggerRedraw)
  let workspaceDir = opts.workspaceDir ?? process.cwd()
  let wsStatus: WorkspaceStatusResponse | null = null
  let wsDiffs: WorkspaceDiffEntry[] = []
  let wsHighlight = ""
  let wsLog: string[] = []

  // Spring & live telemetry state (Vercel Labs motion primitives)
  const quotaSpring = createSpring(0, { stiffness: 180, damping: 24 })
  const tabXSpring = createSpring(0, { stiffness: 280, damping: 28 })
  const tabWSpring = createSpring(TAB_LAYOUT[0]!.w, { stiffness: 280, damping: 28 })
  const activityHistory: number[] = [2, 3, 2, 4, 3, 5, 3, 2, 4, 6, 3, 2]
  const recordPulse = (weight = 7) => {
    activityHistory.push(weight)
    if (activityHistory.length > 24) activityHistory.shift()
  }

  // Tab 6: Guided In-TUI Google Drive Onboarding Studio
  const onboarding = new OnboardingStudio(
    client,
    {
      onStatus: (msg, isErr) => setStatus(msg, Boolean(isErr)),
      onAccountsChanged: () => {
        loadAccounts()
        if (activeAccount) {
          loadDirectory("/")
          loadAuditAndDedupe()
          loadTreemap()
        }
        loadPlanState()
        loadWorkspace()
        syncQuotaTarget()
        recordPulse(10)
      },
      onEnterWorkspace: (target = "explorer") => {
        switchTab(target)
      },
      onRedraw: triggerRedraw,
      getAccounts: () => accounts,
    },
    opts.scanDir,
  )

  function syncQuotaTarget() {
    const acct = currentAccountObj()
    const ratio = acct && acct.quota_limit > 0 ? Math.min(1, Math.max(0, acct.quota_usage / acct.quota_limit)) : 0
    quotaSpring.to(ratio)
  }

  function switchTab(next: TabKey) {
    activeTab = next
    const idx = TAB_ITEMS.findIndex((t) => t.value === next)
    const geo = TAB_LAYOUT[idx]
    if (geo) {
      tabXSpring.to(geo.x)
      tabWSpring.to(geo.w)
    }
    onboarding.setActive(next === "setup")
    recordPulse(5)
    if (next === "treemap") loadTreemap(treemapScope?.path)
    if (next === "dedupe") {
      loadAuditAndDedupe()
      loadPlanState()
    }
    if (next === "mount") loadWorkspace()
    if (next === "setup") onboarding.refreshScanSync()
    triggerRedraw()
  }

  // Tab 5: Search state
  let searchQuery = ""
  let searchRemote = false
  let searchHits: { account: string; id: string; path: string; size: number; is_folder: boolean; mime_type: string; name: string }[] = []
  let searchHighlight = ""
  let searchBusy = false

  // Modal & status toast state
  let modal: ModalState = null
  let busy = false
  let statusMessage = "Ready · press ctrl+k for command palette"
  let statusError = false

  function setStatus(msg: string, isErr = false) {
    statusMessage = msg
    statusError = isErr
    triggerRedraw()
  }

  function currentAccountObj(): AccountSummary | undefined {
    return accounts.find((a) => a.name === activeAccount) ?? accounts[0]
  }

  function currentEntry(): ListEntry | undefined {
    return entries.find((e) => e.id === highlightedFileID)
  }

  function ensureWritableAccount(): AccountSummary | null {
    const acct = currentAccountObj()
    if (!acct) {
      setStatus("No active account configured", true)
      return null
    }
    if (acct.access !== "rw") {
      setStatus(`Account "${acct.name}" is read-only (access=ro)`, true)
      return null
    }
    return acct
  }

  function loadAccounts() {
    try {
      accounts = client.accounts()
      if (!activeAccount || !accounts.some((a) => a.name === activeAccount)) {
        const def = accounts.find((a) => a.default) ?? accounts[0]
        activeAccount = def ? def.name : ""
      }
      if (!mountCtrl.config.account && activeAccount) {
        mountCtrl.config.account = activeAccount
      }
    } catch (err) {
      setStatus(`Failed to load accounts: ${(err as Error).message}`, true)
    }
  }

  function loadDirectory(pathStr: string, selectID?: string) {
    if (!activeAccount) return
    try {
      currentPath = pathStr || "/"
      entries = client.ls(`${activeAccount}:${currentPath}`, 500)
      if (selectID && entries.some((e) => e.id === selectID)) {
        highlightedFileID = selectID
      } else {
        highlightedFileID = entries[0]?.id ?? ""
      }
      previewOffset = 0
      const active = entries.find((e) => e.id === highlightedFileID)
      if (active) {
        schedulePreview(active, true)
      } else {
        previewTitle = `${activeAccount}:${currentPath}`
        previewMarkdown = "_Empty folder. Press **n** to create a folder or **U** to upload a file._"
      }
    } catch (err) {
      setStatus(`ls failed: ${(err as Error).message}`, true)
    }
  }

  function renderPreviewResult(entry: ListEntry, res: { exported_from?: string; mime_type: string; bytes: number; truncated: boolean; content: string }) {
    const header = res.exported_from
      ? `_Exported from ${res.exported_from} → ${res.mime_type} (${formatBytes(res.bytes)})_\n\n`
      : `_Read ${formatBytes(res.bytes)}${res.truncated ? " (truncated)" : ""} · ${res.mime_type}_\n\n`
    previewMarkdown = header + (res.mime_type === "text/markdown" ? res.content : "```\n" + res.content + "\n```")
  }

  // Non-blocking debounced async preview so arrow keys NEVER stall on live Google Drive!
  function schedulePreview(entry: ListEntry, immediate = false) {
    if (previewTimer) {
      clearTimeout(previewTimer)
      previewTimer = null
    }
    const seq = ++previewSeq
    previewOffset = 0
    previewTitle = `${entry.name} (${entry.id})`

    if (entry.is_folder) {
      previewMarkdown = [
        `## Folder: \`${entry.path}\``,
        "",
        `- **Drive ID:** \`${entry.id}\``,
        `- **Account:** \`${entry.account}\``,
        "",
        "Press **Enter** to open · **n** new subfolder · **R** rename · **x** trash.",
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
        isDarwin
          ? "> Press **p** to download, **o** to open in macOS, or **O** for Drive web."
          : "> Press **p** to download, **o** to open locally, or **O** for Drive web.",
      ].join("\n")
      return
    }

    const cacheKey = `${entry.account}:${entry.id}:${entry.modified_time}`
    const cached = client.cachedPreview(cacheKey)
    if (cached) {
      renderPreviewResult(entry, cached)
      return
    }

    previewMarkdown = `_Loading preview for \`${entry.name}\`..._`
    const runFetch = () => {
      client
        .readAsync(`${entry.account}:id:${entry.id}`, cacheKey, 12 * 1024)
        .then((res) => {
          if (seq !== previewSeq) return
          renderPreviewResult(entry, res)
          triggerRedraw()
        })
        .catch((err) => {
          if (seq !== previewSeq) return
          previewMarkdown = `**Preview error:** ${(err as Error).message}`
          triggerRedraw()
        })
    }
    if (immediate) {
      runFetch()
    } else {
      previewTimer = setTimeout(runFetch, 85)
    }
  }

  function loadTreemap(keepScopePath?: string) {
    if (!activeAccount) return
    try {
      const flat = client.tree(`${activeAccount}:/`, 5000)
      const built = buildSizeTree(activeAccount, flat)
      sizeRoot = built.root
      sizeByID = built.byID
      sortTree(sizeRoot, treemapSortBySize)
      treemapScope = (keepScopePath && built.byPath.get(keepScopePath)) || sizeRoot
      treemapHighlightID = treemapScope.children[0]?.id ?? ""
    } catch (err) {
      setStatus(`Treemap load failed: ${(err as Error).message}`, true)
    }
  }

  function loadAuditAndDedupe() {
    if (!activeAccount) return
    try {
      auditReport = client.audit(`${activeAccount}:/`, 100)
      duplicateIDSet = new Set<string>()
      const prevSelected = new Set(dedupeCandidates.filter((c) => c.selected).map((c) => c.key))
      const next: DedupeCandidate[] = []

      for (const g of auditReport.duplicate_groups ?? []) {
        if (g.files.length < 2) continue
        // Pick cleanest copy (prefer no "Copy of" / "(1)" / clutter hint, shortest path) as keeper.
        const sorted = [...g.files].sort((a, b) => {
          const score = (p: string) =>
            (/copy of /i.test(p) ? 4 : 0) + (/\(\d+\)/.test(p) ? 3 : 0) + (/scan_|untitled/i.test(p) ? 1 : 0)
          return score(a.path) - score(b.path) || a.path.length - b.path.length
        })
        const keeper = sorted[0]!
        for (let i = 1; i < sorted.length; i++) {
          const dup = sorted[i]!
          duplicateIDSet.add(dup.id)
          const key = `dup:${dup.id}`
          next.push({
            key,
            kind: "trash_duplicate",
            fileID: dup.id,
            keepID: keeper.id,
            path: dup.path,
            keepPath: keeper.path,
            size: dup.size,
            reason: `Exact MD5 duplicate of ${keeper.path}`,
            selected: prevSelected.size > 0 ? prevSelected.has(key) : true, // pre-select safe MD5 duplicates!
          })
        }
      }

      for (const emp of auditReport.empty_folders ?? []) {
        const key = `emp:${emp.id}`
        next.push({
          key,
          kind: "trash_empty_folder",
          fileID: emp.id,
          path: emp.path,
          size: 0,
          reason: "Unused empty folder",
          selected: prevSelected.has(key),
        })
      }

      dedupeCandidates = next
      if (!dedupeCandidates.some((c) => c.key === dedupeHighlight)) {
        dedupeHighlight = dedupeCandidates[0]?.key ?? ""
      }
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
    } catch (err) {
      setStatus(`Plan load failed: ${(err as Error).message}`, true)
    }
  }

  function generateDedupePlan() {
    const acct = ensureWritableAccount()
    if (!acct) return
    const chosen = dedupeCandidates.filter((c) => c.selected)
    if (chosen.length === 0) {
      setStatus("Select at least one duplicate or empty folder with Space first", true)
      return
    }
    const ops: PlanOperation[] = chosen.map((c) =>
      c.kind === "trash_duplicate"
        ? { op: "trash_duplicate", file_id: c.fileID, keep_id: c.keepID, reason: c.reason }
        : { op: "trash_empty_folder", file_id: c.fileID, reason: c.reason },
    )
    const reclaim = chosen.reduce((acc, c) => acc + c.size, 0)
    const doc: PlanDoc = {
      version: 1,
      account: acct.name,
      summary: `TUI cleanup: ${chosen.length} item(s), reclaim ${formatBytes(reclaim)}`,
      operations: ops,
    }
    const dest = join(tmpdir(), `agentdrive-tui-plan-${acct.name}.json`)
    try {
      client.savePlanFile(dest, doc)
      planPath = dest
      loadPlanState()
      planLog = [`Generated validated cleanup plan at ${dest}`, `Press [d] Dry-Run · [e] Execute · [u] Undo`]
      setStatus(`Compiled plan (${ops.length} ops, reclaim ${formatBytes(reclaim)}) — press 'd' or 'e'`)
    } catch (err) {
      setStatus(`Plan compile failed: ${(err as Error).message}`, true)
    }
  }

  function loadWorkspace() {
    try {
      wsStatus = client.workspaceStatus(workspaceDir)
      wsDiffs = client.workspaceDiff(workspaceDir)
      if (!wsStatus.entries.some((e) => e.path === wsHighlight)) {
        wsHighlight = wsStatus.entries[0]?.path ?? ""
      }
    } catch {
      wsStatus = null
      wsDiffs = []
      wsHighlight = ""
    }
  }

  function refreshAllAfterMutation() {
    loadAccounts()
    loadDirectory(currentPath)
    loadAuditAndDedupe()
    loadTreemap(treemapScope?.path)
    loadPlanState()
    loadWorkspace()
    triggerRedraw()
  }

  function runAsyncAction(label: string, fn: () => Promise<string>) {
    if (busy) {
      setStatus("Another operation is already running...", true)
      return
    }
    busy = true
    setStatus(`${label}...`)
    fn()
      .then((msg) => {
        busy = false
        refreshAllAfterMutation()
        setStatus(msg)
      })
      .catch((err) => {
        busy = false
        setStatus(`${label} failed: ${(err as Error).message}`, true)
      })
  }

  function runSearch(q: string) {
    const trimmed = q.trim()
    if (!trimmed) {
      searchHits = []
      return
    }
    if (!searchRemote) {
      try {
        searchHits = client.searchLocal(trimmed, 50)
        searchHighlight = searchHits[0] ? `${searchHits[0].account}:${searchHits[0].id}` : ""
        setStatus(`${searchHits.length} instant SQLite hit(s) for "${trimmed}"`)
      } catch (err) {
        setStatus(`Search error: ${(err as Error).message}`, true)
      }
      return
    }
    searchBusy = true
    setStatus(`Searching Google Drive remotely for "${trimmed}"...`)
    client
      .searchRemoteAsync(trimmed, 50)
      .then((hits) => {
        searchBusy = false
        searchHits = hits
        searchHighlight = hits[0] ? `${hits[0].account}:${hits[0].id}` : ""
        setStatus(`${hits.length} remote full-text hit(s) for "${trimmed}"`)
      })
      .catch((err) => {
        searchBusy = false
        setStatus(`Remote search failed: ${(err as Error).message}`, true)
      })
  }

  function jumpToHit(hit: { account: string; id: string; path: string; is_folder: boolean }) {
    activeAccount = hit.account
    activeTab = "explorer"
    if (hit.is_folder) {
      loadDirectory(hit.path)
    } else {
      loadDirectory(parentPath(hit.path), hit.id)
    }
    loadAuditAndDedupe()
    loadTreemap()
    setStatus(`Jumped to ${hit.account}:${hit.path}`)
  }

  // --- Action launchers (used by hotkeys AND ctrl+k Command Palette) ---
  function openNewFolderModal() {
    if (!ensureWritableAccount()) return
    modal = { kind: "mkdir", value: "" }
  }

  function openUploadModal() {
    if (!ensureWritableAccount()) return
    modal = { kind: "upload", value: "" }
  }

  function openDownloadModal() {
    const e = currentEntry()
    if (!e || e.is_folder) {
      setStatus("Select a file to download", true)
      return
    }
    modal = {
      kind: "download",
      target: `${e.account}:id:${e.id}`,
      label: e.name,
      value: join(homedir(), "Downloads"),
    }
  }

  function openRenameModal() {
    if (!ensureWritableAccount()) return
    const e = currentEntry()
    if (!e) {
      setStatus("Select an item to rename", true)
      return
    }
    modal = { kind: "rename", fileID: e.id, origName: e.name, parentPath: currentPath, value: e.name }
  }

  function openMoveModal() {
    if (!ensureWritableAccount()) return
    const e = currentEntry()
    if (!e) {
      setStatus("Select an item to move", true)
      return
    }
    modal = { kind: "move", fileID: e.id, name: e.name, value: currentPath }
  }

  function openTrashModal(account: string, fileID: string, label: string) {
    const acct = accounts.find((a) => a.name === account)
    if (!acct || acct.access !== "rw") {
      setStatus(`Account "${account}" is read-only`, true)
      return
    }
    modal = { kind: "trash", account, fileID, label }
  }

  function buildPaletteActions(): PaletteAction[] {
    const e = currentEntry()
    return [
      { id: "mkdir", label: "New Folder in current directory", hint: "n", run: openNewFolderModal },
      { id: "upload", label: "Upload local file to current folder", hint: "U", run: openUploadModal },
      { id: "download", label: `Download selected file${e ? ` (${e.name})` : ""}`, hint: "p", run: openDownloadModal },
      { id: "rename", label: `Rename selected item${e ? ` (${e.name})` : ""}`, hint: "R", run: openRenameModal },
      { id: "move", label: `Move selected item to folder`, hint: "m", run: openMoveModal },
      {
        id: "trash",
        label: `Move selected item to Drive Trash (reversible)`,
        hint: "x",
        run: () => {
          if (e) openTrashModal(e.account, e.id, e.name)
          else setStatus("Select an item in Explorer first", true)
        },
      },
      {
        id: "open-local",
        label: isDarwin ? "Open selected file locally in macOS Preview/app" : "Open selected file in local desktop app",
        hint: "o",
        run: () => {
          if (!e || e.is_folder) {
            setStatus("Select a file to open locally", true)
            return
          }
          runAsyncAction(`Opening ${e.name}`, async () => {
            const res = await client.openLocalFileAsync(`${e.account}:id:${e.id}`, e.name)
            return `Opened ${res.local_path}`
          })
        },
      },
      {
        id: "open-web",
        label: "Open selected file in Google Drive web browser",
        hint: "O",
        run: () => {
          if (!e?.web_view_link) {
            setStatus("No web link available for selected item", true)
            return
          }
          const opened = client.openExternal(e.web_view_link)
          setStatus(opened ? `Opened ${e.name} in browser` : `Web URL: ${e.web_view_link}`)
        },
      },
      {
        id: "sync",
        label: `Sync SQLite index for ${activeAccount || "account"}`,
        hint: "ctrl+r",
        run: () => {
          if (!activeAccount) return
          runAsyncAction(`Syncing ${activeAccount}`, async () => {
            await client.syncAsync(activeAccount)
            return `Synced ${activeAccount}`
          })
        },
      },
      {
        id: "tab-treemap",
        label: "Open Storage Treemap (DaisyDisk view)",
        hint: "2",
        run: () => {
          activeTab = "treemap"
          loadTreemap()
        },
      },
      {
        id: "gen-dedupe",
        label: "Compile 1-Click Dedupe Cleanup Plan",
        hint: "g",
        run: () => {
          activeTab = "dedupe"
          loadAuditAndDedupe()
          generateDedupePlan()
        },
      },
      {
        id: "apply-plan",
        label: "Apply loaded Plan (writes rollback journal)",
        hint: "e",
        run: () => {
          activeTab = "dedupe"
          executePlanAction("apply")
        },
      },
      {
        id: "rollback-plan",
        label: "Undo / Rollback last journal",
        hint: "u",
        run: () => {
          activeTab = "dedupe"
          executePlanAction("rollback")
        },
      },
      {
        id: "toggle-mount",
        label: mountCtrl.isRunning() ? "Stop live WebDAV Mount" : "Start live WebDAV Mount",
        hint: "s",
        run: () => {
          activeTab = "mount"
          if (mountCtrl.isRunning()) {
            void mountCtrl.stop().then(() => setStatus("Mount stopped cleanly"))
          } else {
            mountCtrl.start()
            setStatus(`Started mount at ${mountCtrl.config.addr}`)
          }
        },
      },
      {
        id: "bind-ws",
        label: "Bind a local directory as a Git-like Workspace",
        hint: "b",
        run: () => {
          activeTab = "mount"
          modal = { kind: "bind", remote: `${activeAccount}:${currentPath}`, value: workspaceDir }
        },
      },
      {
        id: "tab-search",
        label: "Search across all Google accounts",
        hint: "5",
        run: () => {
          switchTab("search")
        },
      },
      {
        id: "tab-setup",
        label: "Connect Google Drive / Onboarding Wizard",
        hint: "6",
        run: () => {
          onboarding.setStage("welcome")
          switchTab("setup")
        },
      },
      ...(isDarwin
        ? [
            {
              id: "toggle-native-fp",
              label: mountCtrl.config.native ? "Switch mount backend to WebDAV" : "Switch mount backend to Native macOS File Provider (--native)",
              hint: "N",
              run: () => {
                switchTab("mount")
                if (!mountCtrl.isRunning()) {
                  mountCtrl.config.native = !mountCtrl.config.native
                  setStatus(mountCtrl.config.native ? "Mount backend: Native macOS File Provider (--native)" : "Mount backend: Kext-free WebDAV")
                } else {
                  setStatus("Stop active mount before switching backend", true)
                }
              },
            },
          ]
        : []),
      {
        id: "copy-mcp-claude",
        label: "Copy Claude Code MCP command to clipboard",
        hint: "mcp",
        run: () => {
          onboarding.setStage("ready")
          switchTab("setup")
          setStatus("Open Setup -> Wire MCP (press [c] to copy Claude Code / Cursor / Codex snippet)")
        },
      },
    ]
  }

  function executePlanAction(mode: "dry" | "apply" | "rollback") {
    if (mode === "rollback") {
      if (!lastJournal) {
        setStatus("No rollback journal available", true)
        return
      }
      runAsyncAction("Rolling back journal", async () => {
        const rb = await client.planRollbackAsync(lastJournal, false)
        planLog = [`Rolled back ${rb.reverted} op(s) from ${lastJournal}`, ...rb.actions]
        return `Rolled back ${rb.reverted} operation(s)`
      })
      return
    }
    if (!planPath) {
      setStatus("No plan loaded — press 'g' to compile a dedupe plan or pass --plan", true)
      return
    }
    runAsyncAction(mode === "dry" ? "Running plan dry-run" : "Applying plan", async () => {
      const res = await client.planApplyAsync(planPath, mode === "dry")
      planLog = res.actions
      if (!res.dry_run && res.journal_path) {
        lastJournal = res.journal_path
        planLog = [...planLog, `Journal saved: ${res.journal_path}`]
        return `Applied ${res.applied} op(s) — press 'u' anytime to undo`
      }
      return `Dry-run previewed ${res.actions.length} op(s) (Drive untouched)`
    })
  }

  function submitModal(m: NonNullable<ModalState>) {
    modal = null
    switch (m.kind) {
      case "mkdir": {
        const name = m.value.trim()
        if (!name) return
        const target = `${activeAccount}:${joinRemotePath(currentPath, name)}`
        runAsyncAction(`Creating ${name}`, async () => {
          await client.mkdirAsync(target)
          return `Created folder ${target}`
        })
        break
      }
      case "upload": {
        const local = m.value.trim()
        if (!local) return
        const dest = `${activeAccount}:${currentPath}`
        runAsyncAction(`Uploading ${local}`, async () => {
          const res = await client.uploadAsync(local, dest)
          return `Uploaded ${res.path} (${formatBytes(res.size)})`
        })
        break
      }
      case "download": {
        const dest = m.value.trim()
        runAsyncAction(`Downloading ${m.label}`, async () => {
          const res = await client.downloadAsync(m.target, dest)
          return `Downloaded ${res.name} (${formatBytes(res.bytes)}) -> ${res.local_path}`
        })
        break
      }
      case "rename": {
        const nextName = m.value.trim()
        if (!nextName || nextName === m.origName) return
        runAsyncAction(`Renaming ${m.origName}`, async () => {
          await client.moveAsync(`${activeAccount}:id:${m.fileID}`, `${activeAccount}:${m.parentPath}`, nextName)
          return `Renamed to ${nextName}`
        })
        break
      }
      case "move": {
        const destFolder = m.value.trim()
        if (!destFolder) return
        const norm = destFolder.startsWith("/") ? destFolder : `/${destFolder}`
        runAsyncAction(`Moving ${m.name}`, async () => {
          const res = await client.moveAsync(`${activeAccount}:id:${m.fileID}`, `${activeAccount}:${norm}`)
          return `Moved to ${res.account}:${res.path}`
        })
        break
      }
      case "trash": {
        runAsyncAction(`Moving ${m.label} to Drive Trash`, async () => {
          await client.trashAsync(`${m.account}:id:${m.fileID}`)
          return `Moved ${m.label} to Google Drive Trash (reversible)`
        })
        break
      }
      case "bind": {
        const dir = m.value.trim()
        if (!dir) return
        runAsyncAction(`Binding ${dir}`, async () => {
          await client.workspaceBindAsync(m.remote, dir)
          workspaceDir = dir
          return `Bound ${dir} -> ${m.remote}`
        })
        break
      }
      case "palette": {
        const actions = filterPalette(buildPaletteActions(), m.query)
        const picked = actions.find((a) => a.id === m.highlighted) ?? actions[0]
        picked?.run()
        break
      }
    }
  }

  function filterPalette(actions: PaletteAction[], q: string): PaletteAction[] {
    const needle = q.trim()
    if (!needle) return actions
    return actions.filter((a) => findMatch(a.label, needle) >= 0 || findMatch(a.id, needle) >= 0)
  }

  // Initial state load (pure local SQLite — instant!).
  loadAccounts()
  if (!opts.tab && accounts.length === 0) {
    activeTab = "setup"
  }
  const initTabIdx = Math.max(0, TAB_ITEMS.findIndex((t) => t.value === activeTab))
  const initGeo = TAB_LAYOUT[initTabIdx] ?? TAB_LAYOUT[0]!
  tabXSpring.set(initGeo.x)
  tabWSpring.set(initGeo.w)
  if (activeAccount) {
    loadDirectory("/")
    loadAuditAndDedupe()
    loadTreemap()
  }
  syncQuotaTarget()
  const initAcct = currentAccountObj()
  if (initAcct && initAcct.quota_limit > 0) {
    quotaSpring.set(Math.min(1, Math.max(0, initAcct.quota_usage / initAcct.quota_limit)))
  }
  loadPlanState()
  loadWorkspace()
  onboarding.setActive(activeTab === "setup")

  let mdCache: ReturnType<typeof createMarkdown> | null = null

  // --- Draw routines ---
  function drawHeader(frame: Frame, rect: Rect) {
    const [topRow, tabRow, railRow] = split(rect, "rows", [1, 1, 1])
    paint(frame, topRow, HEADER_BG)
    paint(frame, tabRow, { bg: PALETTE.surface, fg: PALETTE.ink })
    paint(frame, railRow, { bg: PALETTE.ground, fg: PALETTE.faint })

    const timeSec = frame.time / 1000
    const acct = currentAccountObj()
    let x = text(frame, topRow.x + 1, topRow.y, "◆ agentdrive", { ...HEADER_BG, fg: PALETTE.white, bold: true })
    if (acct) {
      const badge = `  ${acct.name} (${acct.mode} · ${acct.access})`
      x = text(frame, x, topRow.y, badge, { ...HEADER_BG, fg: acct.access === "rw" ? PALETTE.good : PALETTE.warn })
    } else {
      x = text(frame, x, topRow.y, "  setup required", { ...HEADER_BG, fg: PALETTE.secondary })
    }
    if (mountCtrl.isRunning()) {
      frame.animate()
      x = drawShimmerText(
        frame,
        x + 2,
        topRow.y,
        isDarwin && mountCtrl.config.native ? "● NATIVE FILE PROVIDER" : "● WEBDAV MOUNTED",
        timeSec,
        { bg: PALETTE.surface, bold: true },
      )
    }
    if (busy) {
      frame.animate()
      x = drawShimmerText(frame, x + 2, topRow.y, `${whiteSpinner(timeSec)} WORKING`, timeSec, {
        bg: PALETTE.surface,
        bold: true,
      })
    }

    const animQuota = quotaSpring.update(frame)
    if (acct && acct.quota_limit > 0 && topRow.columns - x > 38) {
      const label = ` ${formatBytes(acct.quota_free)} free / ${formatBytes(acct.quota_limit)} `
      const sparkW = 10
      const meterW = Math.min(14, Math.max(8, topRow.columns - x - label.length - sparkW - 6))
      const startX = topRow.x + topRow.columns - meterW - label.length - sparkW - 3
      if (startX > x + 2) {
        drawSparkline(frame, { x: startX, y: topRow.y, columns: sparkW, rows: 1 }, activityHistory, {
          min: 0,
          max: 12,
          style: { bg: PALETTE.surface, fg: PALETTE.secondary },
        })
        drawWhiteProgressBar(
          frame,
          { x: startX + sparkW + 2, y: topRow.y, columns: meterW, rows: 1 },
          animQuota,
          {
            bg: PALETTE.surface,
            fillFg: animQuota > 0.85 ? PALETTE.warn : PALETTE.white,
            trackFg: "#27272a",
          },
        )
        text(frame, startX + sparkW + 2 + meterW, topRow.y, label, { bg: PALETTE.surface, fg: PALETTE.secondary })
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
          switchTab(val as TabKey)
        },
      },
      (root) => Tabs.List(root, tabRow),
    )

    // Spring-gliding stark white indicator bar aligned exactly beneath the active tab.
    const railX = Math.round(tabXSpring.update(frame))
    const railW = Math.max(4, Math.round(tabWSpring.update(frame)))
    text(frame, railRow.x, railRow.y, "─".repeat(railRow.columns), { bg: PALETTE.ground, fg: "#1f1f23" }, railRow)
    text(
      frame,
      Math.min(railRow.x + Math.max(0, railRow.columns - railW), railRow.x + railX),
      railRow.y,
      "━".repeat(Math.min(railW, railRow.columns)),
      { bg: PALETTE.ground, fg: PALETTE.white, bold: true },
      railRow,
    )
  }

  function drawExplorer(frame: Frame, rect: Rect) {
    const [leftCol, midCol, rightCol] = split(rect, "columns", [22, -1, -1])

    const acctInner = drawHairlinePanel(frame, leftCol, {
      title: "Accounts",
      badge: `${accounts.length}`,
      focused: isFocused(frame, "accounts"),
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
        typeahead: false,
        items: acctItems,
        value: activeAccount,
        onValueChange: (val) => {
          if (val !== activeAccount) {
            activeAccount = val
            loadDirectory("/")
            loadAuditAndDedupe()
            loadTreemap()
            syncQuotaTarget()
            recordPulse(8)
          }
        },
      },
      (root) => Listbox.Content(root, acctInner),
    )

    const filesInner = drawHairlinePanel(frame, midCol, {
      title: `${activeAccount || "(none)"}:${currentPath}`,
      badge: `${entries.length} items`,
      focused: isFocused(frame, "files"),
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
        typeahead: false,
        columns: [
          { label: "Kind", width: 5 },
          { label: "Name" },
          { label: "Size", width: 10, align: "right" },
        ],
        rows,
        highlighted: highlightedFileID,
        onHighlight: (id) => {
          if (id === highlightedFileID) return
          highlightedFileID = id
          const found = entries.find((e) => e.id === id)
          if (found) schedulePreview(found, false)
        },
        onValueChange: (id) => {
          const found = entries.find((e) => e.id === id)
          if (!found) return
          if (found.is_folder) {
            loadDirectory(found.path)
            recordPulse(6)
          } else {
            schedulePreview(found, true)
          }
        },
      },
      (root) => Table.Content(root, filesInner),
    )

    const prevInner = drawHairlinePanel(frame, rightCol, {
      title: truncate(previewTitle, Math.max(10, rightCol.columns - 6)),
      focused: isFocused(frame, "preview"),
    })
    if (!mdCache) mdCache = createMarkdown(frame.styles, theme)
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

  function drawTreemapTab(frame: Frame, rect: Rect) {
    if (!treemapScope) {
      text(frame, rect.x + 2, rect.y + 1, "No indexed files for treemap. Press [6] to connect a Drive or launch the offline demo.", MUTED)
      return
    }
    const [leftPane, rightPane] = split(rect, "columns", [Math.min(46, Math.floor(rect.columns * 0.4)), -1])

    const listInner = drawHairlinePanel(frame, leftPane, {
      title: `${activeAccount}:${treemapScope.path}`,
      badge: treemapSortBySize ? "by size" : "by name",
      focused: isFocused(frame, "treemap-list"),
    })
    const rows: TableRow[] = treemapScope.children.map((n) => {
      const pct = treemapScope && treemapScope.size > 0 ? `${Math.round((n.size / treemapScope.size) * 100)}%` : "0%"
      const tag = duplicateIDSet.has(n.id) ? "DUP" : n.isFolder ? "dir" : "file"
      return {
        value: n.id,
        cells: [tag, n.name, formatBytes(n.size), pct],
      }
    })
    Table.Root(
      frame,
      {
        id: "treemap-list",
        label: "Largest Items",
        typeahead: false,
        columns: [
          { label: "Kind", width: 5 },
          { label: "Name" },
          { label: "Size", width: 10, align: "right" },
          { label: "%", width: 5, align: "right" },
        ],
        rows,
        highlighted: treemapHighlightID,
        onHighlight: (id) => (treemapHighlightID = id),
        onValueChange: (id) => {
          const picked = sizeByID.get(id)
          if (picked?.isFolder) {
            treemapScope = picked
            treemapHighlightID = picked.children[0]?.id ?? ""
          }
        },
      },
      (root) => Table.Content(root, listInner),
    )

    const mapInner = drawHairlinePanel(frame, rightPane, {
      title: `Storage Treemap · ${formatBytes(treemapScope.size)} across ${treemapScope.files} file(s)`,
    })
    const [subHeader, mapArea] = split(mapInner, "rows", [1, -1])
    const res = drawTreemap(frame, mapArea, treemapScope, treemapHighlightID, duplicateIDSet)
    treemapTiles = res.tiles
    const inspected = res.hovered?.node ?? sizeByID.get(treemapHighlightID) ?? treemapScope
    const infoLine = `${inspected.path} · ${formatBytes(inspected.size)} · ${inspected.files} file(s)${
      duplicateIDSet.has(inspected.id) ? " · ◆ EXACT DUPLICATE" : ""
    }`
    text(
      frame,
      subHeader.x + 1,
      subHeader.y,
      truncate(infoLine, Math.max(8, subHeader.columns - 2)),
      duplicateIDSet.has(inspected.id) ? WARN : MUTED,
    )
  }

  function drawDedupeTab(frame: Frame, rect: Rect) {
    const [topStrip, body] = split(rect, "rows", [5, -1])
    const [leftPane, rightPane] = split(body, "columns", [-1, -1])

    const s = auditReport?.summary
    const kpiInner = drawHairlinePanel(frame, topStrip, {
      title: `Drive Audit & 1-Click Dedupe — ${activeAccount || "(none)"}:/`,
      badge: s ? `${s.duplicate_group_count} dup groups` : undefined,
    })
    if (s) {
      const selectedCount = dedupeCandidates.filter((c) => c.selected).length
      const selectedBytes = dedupeCandidates.filter((c) => c.selected).reduce((acc, c) => acc + c.size, 0)
      text(
        frame,
        kpiInner.x + 1,
        kpiInner.y,
        `Files: ${s.total_files} (${formatBytes(s.total_bytes)})   Exact Dups: ${s.duplicate_group_count} (${formatBytes(s.wasted_duplicate_bytes)} wasted)   Empty Dirs: ${s.empty_folder_count}`,
        s.duplicate_group_count > 0 ? WARN : GOOD,
      )
      text(
        frame,
        kpiInner.x + 1,
        kpiInner.y + 1,
        `Collisions: ${s.name_collision_count}   Root Loose: ${s.root_loose_file_count}   Selected for cleanup: ${selectedCount} (${formatBytes(selectedBytes)}) — press [g] to compile plan`,
        INFO,
      )
    }

    // Left: Interactive Dedupe & Empty-Folder Selector.
    const candInner = drawHairlinePanel(frame, leftPane, {
      title: "Cleanup Candidates (Space toggle · A all · g compile plan)",
      titleColor: WARN.fg,
      focused: isFocused(frame, "dedupe-list"),
    })
    const candRows: TableRow[] = dedupeCandidates.map((c) => ({
      value: c.key,
      cells: [
        c.selected ? "[x]" : "[ ]",
        c.kind === "trash_duplicate" ? "DUP" : "EMPTY",
        c.path,
        c.size > 0 ? formatBytes(c.size) : "-",
      ],
    }))
    Table.Root(
      frame,
      {
        id: "dedupe-list",
        label: "Cleanup Candidates",
        typeahead: false,
        columns: [
          { label: "Sel", width: 4 },
          { label: "Kind", width: 6 },
          { label: "Path" },
          { label: "Save", width: 10, align: "right" },
        ],
        rows: candRows,
        highlighted: dedupeHighlight,
        onHighlight: (k) => (dedupeHighlight = k),
        onValueChange: (k) => {
          const item = dedupeCandidates.find((c) => c.key === k)
          if (item) item.selected = !item.selected
        },
      },
      (root) => Table.Content(root, candInner),
    )

    // Right: Plan Review, Execution & 1-Click Rollback.
    const [planTop, logBottom] = split(rightPane, "rows", [-2, -1])
    const planInner = drawHairlinePanel(frame, planTop, {
      title: `Plan Review ([d] dry-run · [e] apply · [u] rollback)`,
      focused: isFocused(frame, "plan-ops"),
    })
    const [pBanner, pTableRect] = split(planInner, "rows", [2, -1])
    if (!planDoc || !planValidation) {
      text(frame, pBanner.x + 1, pBanner.y, "Press [g] to compile a cleanup plan from selected items,", MUTED)
      text(frame, pBanner.x + 1, pBanner.y + 1, "or launch with `agentdrive tui --plan <ai-plan.json>`.", MUTED)
    } else {
      const badge = planValidation.valid ? "✓ VALID" : "✗ INVALID"
      text(
        frame,
        pBanner.x + 1,
        pBanner.y,
        `${badge}  ops=${planDoc.operations.length}  dup=${planValidation.trashed_duplicates}  empty=${planValidation.trashed_empty_folders ?? 0}  reclaim=${formatBytes(planValidation.bytes_reclaimed)}`,
        planValidation.valid ? GOOD : BAD,
      )
      text(frame, pBanner.x + 1, pBanner.y + 1, truncate(planDoc.summary ?? planPath, pBanner.columns - 2), MUTED)
    }
    const opRows: TableRow[] = (planDoc?.operations ?? []).map((op, i) => ({
      value: String(i),
      cells: [
        op.op,
        op.path ?? op.file_id ?? "",
        op.to_folder ? `${op.to_folder}${op.rename ? "/" + op.rename : ""}` : op.keep_id ? `keep:${op.keep_id}` : op.reason ?? "",
      ],
    }))
    Table.Root(
      frame,
      {
        id: "plan-ops",
        label: "Plan Operations",
        typeahead: false,
        columns: [
          { label: "Op", width: 18 },
          { label: "Target", width: 14 },
          { label: "Detail" },
        ],
        rows: opRows,
      },
      (root) => Table.Content(root, pTableRect),
    )

    const logInner = drawHairlinePanel(frame, logBottom, {
      title: `Execution & Rollback Journals (${journals.length})`,
      titleColor: PALETTE.secondary,
    })
    const logLines = planLog.length > 0 ? planLog : journals.map((j) => `journal: ${j}`)
    ScrollArea.Root(
      frame,
      {
        id: "plan-log",
        label: "Plan Log",
        lines: logLines.length > 0 ? logLines : ["No executions yet. Press [d] dry-run, [e] apply, or [u] rollback."],
        stickToEnd: true,
      },
      (root) => ScrollArea.Viewport(root, logInner),
    )
  }

  function drawMountWorkspaceTab(frame: Frame, rect: Rect) {
    const [leftPane, rightPane] = split(rect, "columns", [-1, -1])

    // Left: Native File Provider (macOS) + Kext-Free WebDAV Mount Controller
    const running = mountCtrl.isRunning()
    const useNative = isDarwin && mountCtrl.config.native
    const mountInner = drawHairlinePanel(frame, leftPane, {
      title: isDarwin
        ? useNative
          ? "macOS Native File Provider (--native)"
          : "macOS Kext-Free WebDAV Mount"
        : "Linux Loopback WebDAV Mount",
      badge: running ? "LIVE" : "STOPPED",
      focused: isFocused(frame, "mount-log"),
    })
    const [mHeader, mLogs] = split(mountInner, "rows", [7, -1])
    if (running) {
      drawShimmerText(frame, mHeader.x + 1, mHeader.y, "Status: ● RUNNING", frame.time / 1000, {
        bg: PALETTE.surface,
        bold: true,
      })
    } else {
      text(frame, mHeader.x + 1, mHeader.y, "Status: ○ STOPPED", MUTED)
    }
    text(
      frame,
      mHeader.x + 1,
      mHeader.y + 1,
      `Backend: ${useNative ? "Native File Provider (Finder Locations)" : "Loopback WebDAV (zero kext)"}`,
      ACCENT,
    )
    text(
      frame,
      mHeader.x + 1,
      mHeader.y + 2,
      `Scope:   ${mountCtrl.config.all ? "All accounts (--all)" : mountCtrl.config.account || activeAccount}   Mode: ${mountCtrl.config.readWrite ? "READ-WRITE" : "READ-ONLY (safe)"}`,
      mountCtrl.config.readWrite ? WARN : theme.heading,
    )
    text(
      frame,
      mHeader.x + 1,
      mHeader.y + 3,
      truncate(
        useNative
          ? `Target:  ~/Library/CloudStorage (bridge http://127.0.0.1:8789)`
          : `Mount:   ${mountCtrl.config.mountPoint} (${mountCtrl.config.addr})`,
        Math.max(12, mHeader.columns - 2),
      ),
      MUTED,
    )
    text(
      frame,
      mHeader.x + 1,
      mHeader.y + 5,
      truncate(
        isDarwin
          ? "[s] Start/Stop  [N] Native/WebDAV  [w] RO/RW  [M] Scope  [f] Finder"
          : "[s] Start/Stop  [w] RO/RW  [M] Scope  [f] File Manager",
        Math.max(12, mHeader.columns - 2),
      ),
      INFO,
    )

    const logBox = drawHairlinePanel(frame, mLogs, {
      title: "Live Mount & Storm-Guard Log",
      titleColor: PALETTE.secondary,
    })
    const mLines = mountCtrl.lines()
    ScrollArea.Root(
      frame,
      {
        id: "mount-log",
        label: "Mount Log",
        lines:
          mLines.length > 0
            ? mLines
            : [
                isDarwin
                  ? "Press [s] to start mount ([N] switches between Native File Provider and WebDAV)."
                  : "Press [s] to start WebDAV mount (GVfs / davfs2 or manual loopback URL).",
              ],
        stickToEnd: true,
      },
      (root) => ScrollArea.Viewport(root, logBox),
    )

    // Right: Git-like Workspace Control Center
    const wsInner = drawHairlinePanel(frame, rightPane, {
      title: "Git-Like Local Workspace (bind · pull · diff · push)",
      focused: isFocused(frame, "ws-status") || isFocused(frame, "ws-diff"),
    })
    if (!wsStatus) {
      text(frame, wsInner.x + 1, wsInner.y + 1, `Directory not bound: ${workspaceDir}`, MUTED)
      text(frame, wsInner.x + 1, wsInner.y + 3, "Press [b] to bind a local directory to the current Drive folder,", ACCENT)
      text(frame, wsInner.x + 1, wsInner.y + 4, "or launch with `agentdrive tui --workspace <dir>`.", MUTED)
      return
    }
    const [wsTop, wsListRect, wsDiffRect] = split(wsInner, "rows", [3, 8, -1])
    text(
      frame,
      wsTop.x + 1,
      wsTop.y,
      truncate(`${wsStatus.workspace_root} -> ${wsStatus.account}:${wsStatus.remote_path}`, wsTop.columns - 2),
      GOOD,
    )
    text(frame, wsTop.x + 1, wsTop.y + 1, "[p] Pull   [d] Push Dry-Run   [P] Push   [b] Rebind", INFO)

    const wsRows: TableRow[] = wsStatus.entries.map((e) => ({
      value: e.path,
      cells: [e.kind, e.path, e.detail ?? ""],
    }))
    Table.Root(
      frame,
      {
        id: "ws-status",
        label: "Workspace Changes",
        typeahead: false,
        columns: [
          { label: "State", width: 16 },
          { label: "File", width: 22 },
          { label: "Detail" },
        ],
        rows: wsRows.length > 0 ? wsRows : [{ value: "__clean__", cells: ["clean", "(no local/remote changes)", ""] }],
        highlighted: wsHighlight,
        onHighlight: (v) => (wsHighlight = v),
      },
      (root) => Table.Content(root, wsListRect),
    )

    const diffBox = drawHairlinePanel(frame, wsDiffRect, {
      title: wsHighlight && wsHighlight !== "__clean__" ? `Diff: ${wsHighlight}` : "Diff / Workspace Log",
      titleColor: PALETTE.secondary,
    })
    const activeDiff = wsDiffs.find((d) => d.path === wsHighlight)
    const diffLines = activeDiff
      ? (activeDiff.unified ? activeDiff.unified.split("\n") : [activeDiff.summary ?? "(binary diff)"])
      : wsLog.length > 0
        ? wsLog
        : ["Workspace is clean. Edit local files to inspect live unified diffs here."]
    ScrollArea.Root(
      frame,
      {
        id: "ws-diff",
        label: "Workspace Diff",
        lines: diffLines,
      },
      (root) => ScrollArea.Viewport(root, diffBox),
    )
  }

  function drawSearchTab(frame: Frame, rect: Rect) {
    const [bar, resultsRect] = split(rect, "rows", [3, -1])
    const barInner = drawHairlinePanel(frame, bar, {
      title: `Multi-Account Search [${searchRemote ? (searchBusy ? "REMOTE · SEARCHING..." : "REMOTE FULL-TEXT") : "LOCAL SQLITE · INSTANT"}] (ctrl+t toggle)`,
      focused: isFocused(frame, "search-input"),
    })
    Input.Root(
      frame,
      {
        id: "search-input",
        label: "Search Query",
        placeholder: "Type query and press Enter (Enter on a result jumps to Explorer)...",
        value: searchQuery,
        onValueChange: (val) => {
          searchQuery = val
          if (!searchRemote) runSearch(val)
        },
        onSubmit: (val) => runSearch(val),
      },
      (root) => Input.Field(root, barInner),
    )

    const resInner = drawHairlinePanel(frame, resultsRect, {
      title: `Results (${searchHits.length}) — press Enter to jump to Explorer`,
      focused: isFocused(frame, "search-results"),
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
        typeahead: false,
        columns: [
          { label: "Account", width: 12 },
          { label: "Path" },
          { label: "Size", width: 10, align: "right" },
          { label: "ID", width: 12 },
        ],
        rows,
        highlighted: searchHighlight,
        onHighlight: (v) => (searchHighlight = v),
        onValueChange: (v) => {
          const hit = searchHits.find((h) => `${h.account}:${h.id}` === v)
          if (hit) jumpToHit(hit)
        },
      },
      (root) => Table.Content(root, resInner),
    )
  }

  function drawModalOverlay(frame: Frame) {
    if (!modal) return
    const m = modal
    const w = Math.min(72, Math.max(44, frame.rect.columns - 10))
    const h = m.kind === "palette" ? Math.min(18, Math.max(10, frame.rect.rows - 6)) : m.kind === "trash" ? 8 : 9
    const rect = center(frame.rect, w, h)

    const titleMap: Record<NonNullable<ModalState>["kind"], string> = {
      mkdir: `New Folder in ${activeAccount}:${currentPath}`,
      upload: `Upload Local File -> ${activeAccount}:${currentPath}`,
      download: `Download ${m.kind === "download" ? m.label : ""} to local path`,
      rename: `Rename ${m.kind === "rename" ? m.origName : ""}`,
      move: `Move ${m.kind === "move" ? m.name : ""} to folder`,
      trash: "Move to Google Drive Trash (Reversible)",
      bind: `Bind Local Workspace -> ${m.kind === "bind" ? m.remote : ""}`,
      palette: "Command Palette (type to filter, Enter to run)",
    }

    Dialog.Root(
      frame,
      {
        id: "action-dialog",
        label: titleMap[m.kind],
        open: true,
        title: titleMap[m.kind],
        onOpenChange: (open) => {
          if (!open) modal = null
        },
        keys: (key) => {
          if (m.kind === "trash" && (key.name === "enter" || (key.name === "char" && key.text.toLowerCase() === "y"))) {
            submitModal(m)
            return true
          }
          if (m.kind === "palette" && (key.name === "down" || key.name === "up")) {
            const list = filterPalette(buildPaletteActions(), m.query)
            if (list.length > 0) {
              const curIdx = Math.max(0, list.findIndex((a) => a.id === m.highlighted))
              const nextIdx = key.name === "down" ? (curIdx + 1) % list.length : (curIdx - 1 + list.length) % list.length
              m.highlighted = list[nextIdx]!.id
            }
            return true
          }
          return false
        },
      },
      (root) =>
        Dialog.Content(root, rect, (part) => {
          paint(frame, part.rect, MODAL_BG)
          if (m.kind === "trash") {
            text(frame, part.rect.x + 1, part.rect.y + 1, `Move "${m.label}" (${m.account}:id:${m.fileID}) to Trash?`, WARN)
            text(frame, part.rect.x + 1, part.rect.y + 3, "This is reversible via Google Drive Trash.", MUTED)
            text(frame, part.rect.x + 1, part.rect.y + 4, "Press [Enter / y] to confirm · [Esc] to cancel", ACCENT)
            return
          }
          if (m.kind === "palette") {
            const [inRow, listRect] = split(part.rect, "rows", [2, -1])
            Input.Root(
              frame,
              {
                id: "palette-input",
                label: "Filter commands",
                placeholder: "Type action name (mkdir, upload, dedupe, mount, sync)...",
                value: m.query,
                onValueChange: (val) => {
                  m.query = val
                  const filtered = filterPalette(buildPaletteActions(), val)
                  m.highlighted = filtered[0]?.id ?? ""
                },
                onSubmit: () => submitModal(m),
              },
              (ir) => Input.Field(ir, { x: inRow.x + 1, y: inRow.y, columns: Math.max(1, inRow.columns - 2), rows: 1 }),
            )
            const filtered = filterPalette(buildPaletteActions(), m.query)
            const items: ListboxItem[] = filtered.map((a) => ({
              value: a.id,
              label: `${a.label}${a.hint ? `  [${a.hint}]` : ""}`,
            }))
            Listbox.Root(
              frame,
              {
                id: "palette-list",
                label: "Commands",
                typeahead: false,
                items,
                highlighted: m.highlighted || filtered[0]?.id || "",
                onHighlight: (v) => (m.highlighted = v),
                onValueChange: (v) => {
                  m.highlighted = v
                  submitModal(m)
                },
              },
              (lr) =>
                Listbox.Content(lr, listRect, (content) => {
                  const activeVal = content.api.current()
                  const maxRows = Math.min(filtered.length, listRect.rows)
                  for (let i = 0; i < maxRows; i++) {
                    const act = filtered[i]!
                    const rowY = listRect.y + i
                    const isSel = act.id === activeVal
                    const rowBg = isSel ? PALETTE.white : PALETTE.surface
                    const rowFg = isSel ? "#050505" : PALETTE.ink
                    paint(frame, { x: listRect.x, y: rowY, columns: listRect.columns, rows: 1 }, { bg: rowBg, fg: rowFg })
                    const lead = isSel ? "▸ " : "  "
                    const xStart = text(frame, listRect.x + 1, rowY, lead, { bg: rowBg, fg: rowFg, bold: isSel }, listRect)
                    const maxLbl = Math.max(8, listRect.columns - (act.hint ? act.hint.length + 6 : 4))
                    const lbl = truncate(act.label, maxLbl)
                    if (m.query.trim()) {
                      drawMatches(
                        frame,
                        xStart,
                        rowY,
                        lbl,
                        m.query.trim(),
                        { bg: rowBg, fg: rowFg, bold: isSel },
                        listRect,
                        { bg: rowBg, fg: isSel ? "#000000" : PALETTE.white, bold: true, underline: true },
                      )
                    } else {
                      text(frame, xStart, rowY, lbl, { bg: rowBg, fg: rowFg, bold: isSel }, listRect)
                    }
                    if (act.hint) {
                      const hText = `[${act.hint}]`
                      const hx = listRect.x + listRect.columns - hText.length - 1
                      text(frame, hx, rowY, hText, { bg: rowBg, fg: isSel ? "#3f3f46" : PALETTE.muted }, listRect)
                    }
                  }
                }),
            )
            return
          }

          // Text input modals (mkdir, upload, download, rename, move, bind)
          const hintByKind: Record<string, string> = {
            mkdir: "Folder name (supports nested paths like Finance/2026):",
            upload: "Local file path (you can drag-and-drop a file into Terminal):",
            download: "Destination folder or full local file path:",
            rename: "New filename (no slashes):",
            move: "Destination Drive folder path (e.g. /Finance/2026):",
            bind: "Local workspace directory path:",
          }
          text(frame, part.rect.x + 1, part.rect.y + 1, hintByKind[m.kind] ?? "", MUTED)
          const inputRect: Rect = { x: part.rect.x + 1, y: part.rect.y + 3, columns: Math.max(1, part.rect.columns - 2), rows: 1 }
          Input.Root(
            frame,
            {
              id: "modal-input",
              label: titleMap[m.kind],
              value: m.value,
              onValueChange: (val) => {
                m.value = val
              },
              onSubmit: () => submitModal(m),
            },
            (ir) => Input.Field(ir, inputRect),
          )
          text(frame, part.rect.x + 1, part.rect.y + 5, "Press [Enter] to submit · [Esc] to cancel", ACCENT)
        }),
    )
  }

  function drawFooter(frame: Frame, rect: Rect) {
    paint(frame, rect, FOOTER_BG)
    const hintsByTab: Record<TabKey, KeyHelpEntry[]> = {
      explorer: [
        { action: "", keys: ["ctrl+k"], description: "commands" },
        { action: "", keys: ["n"], description: "mkdir" },
        { action: "", keys: ["U"], description: "upload" },
        { action: "", keys: ["p"], description: "download" },
        { action: "", keys: ["R/m/x"], description: "ren/mv/trash" },
        { action: "", keys: ["o/O"], description: "open" },
      ],
      treemap: [
        { action: "", keys: ["ctrl+k"], description: "commands" },
        { action: "", keys: ["enter"], description: "drill in" },
        { action: "", keys: ["backspace"], description: "zoom out" },
        { action: "", keys: ["s"], description: "sort" },
        { action: "", keys: ["x"], description: "trash" },
      ],
      dedupe: [
        { action: "", keys: ["space"], description: "toggle" },
        { action: "", keys: ["A"], description: "select all" },
        { action: "", keys: ["g"], description: "compile plan" },
        { action: "", keys: ["d"], description: "dry-run" },
        { action: "", keys: ["e"], description: "apply" },
        { action: "", keys: ["u"], description: "undo" },
      ],
      mount: isDarwin
        ? [
            { action: "", keys: ["s"], description: "start/stop" },
            { action: "", keys: ["N"], description: "native/webdav" },
            { action: "", keys: ["f"], description: "finder" },
            { action: "", keys: ["b"], description: "bind ws" },
            { action: "", keys: ["p/d/P"], description: "pull/dry/push" },
          ]
        : [
            { action: "", keys: ["s"], description: "start/stop" },
            { action: "", keys: ["f"], description: "open manager" },
            { action: "", keys: ["b"], description: "bind ws" },
            { action: "", keys: ["p/d/P"], description: "pull/dry/push" },
          ],
      search: [
        { action: "", keys: ["ctrl+t"], description: "local/remote" },
        { action: "", keys: ["enter"], description: "jump to explorer" },
        { action: "", keys: ["1-6"], description: "tabs" },
        { action: "", keys: ["ctrl+q"], description: "quit" },
      ],
      setup: [
        { action: "", keys: ["↑↓"], description: "select" },
        { action: "", keys: ["enter"], description: "continue" },
        { action: "", keys: ["o/r/p"], description: "open/scan/path" },
        { action: "", keys: ["c"], description: "copy mcp" },
        { action: "", keys: ["d"], description: "offline demo" },
        { action: "", keys: ["esc"], description: "back" },
      ],
    }

    const [left, right] = split(rect, "columns", [-1, Math.min(52, Math.floor(rect.columns * 0.45))])
    const helpRect: Rect = { x: left.x + 1, y: left.y, columns: Math.max(1, left.columns - 2), rows: 1 }
    drawHelp(frame, helpRect, hintsByTab[activeTab], { style: FOOTER_BG })
    text(
      frame,
      right.x,
      right.y,
      truncate(statusMessage, Math.max(8, right.columns - 1)),
      statusError ? { ...FOOTER_BG, fg: "#ff6166", bold: true } : { ...FOOTER_BG, fg: "#3ecf8e", bold: true },
    )
  }

  function view(frame: Frame) {
    redrawHook = () => frame.redraw()
    paint(frame, frame.rect, { bg: PALETTE.ground, fg: PALETTE.ink })
    const [header, body, footer] = split(frame.rect, "rows", [3, -1, 1])
    drawHeader(frame, header)
    switch (activeTab) {
      case "explorer":
        drawExplorer(frame, body)
        break
      case "treemap":
        drawTreemapTab(frame, body)
        break
      case "dedupe":
        drawDedupeTab(frame, body)
        break
      case "mount":
        drawMountWorkspaceTab(frame, body)
        break
      case "search":
        drawSearchTab(frame, body)
        break
      case "setup":
        onboarding.draw(frame, body)
        break
    }
    drawFooter(frame, footer)
    drawModalOverlay(frame)
  }

  function keys(key: Key, frame: Frame): boolean {
    if (key.ctrl && key.name === "char" && key.text === "q") {
      if (!quitting) {
        quitting = true
        onboarding.dispose()
        void mountCtrl.stop().finally(() => opts.onExit?.(0))
      }
      return true
    }
    if (key.ctrl && key.name === "char" && key.text === "k") {
      const actions = buildPaletteActions()
      modal = { kind: "palette", query: "", highlighted: actions[0]?.id ?? "" }
      return true
    }
    if (modal) return false

    if (activeTab === "setup") {
      if (onboarding.handleKey(key, frame)) return true
      // Do not hijack digits while typing in onboarding text inputs.
      if (isFocused(frame, "onboarding-client-path") || isFocused(frame, "onboarding-account-alias")) {
        return false
      }
    }

    if (key.ctrl && key.name === "char" && key.text === "r") {
      if (activeAccount) {
        runAsyncAction(`Syncing ${activeAccount}`, async () => {
          await client.syncAsync(activeAccount)
          return `Synced ${activeAccount}`
        })
      }
      return true
    }
    if (key.ctrl && key.name === "char" && key.text === "t" && activeTab === "search") {
      searchRemote = !searchRemote
      runSearch(searchQuery)
      return true
    }

    // Mouse click on Treemap tile selects (or drills into already-selected folder).
    if (activeTab === "treemap" && key.name === "mouse" && key.mouse?.action === "press" && key.mouse.button === "left") {
      const mx = key.mouse.x
      const my = key.mouse.y
      let hit: TreemapTile | null = null
      for (const t of treemapTiles) {
        if (mx >= t.x && mx < t.x + t.columns && my >= t.y && my < t.y + t.rows) hit = t
      }
      if (hit) {
        if (hit.node.id === treemapHighlightID && hit.node.isFolder) {
          treemapScope = hit.node
          treemapHighlightID = hit.node.children[0]?.id ?? ""
        } else {
          treemapHighlightID = hit.node.id
        }
        return true
      }
    }

    // Avoid hijacking typing while focused in Search Input.
    if (activeTab === "search" && isFocused(frame, "search-input")) {
      return false
    }

    // Global 1-6 tab hotkeys.
    if (key.name === "char" && key.alone) {
      if (key.text === "1") {
        switchTab("explorer")
        return true
      }
      if (key.text === "2") {
        switchTab("treemap")
        return true
      }
      if (key.text === "3") {
        switchTab("dedupe")
        return true
      }
      if (key.text === "4") {
        switchTab("mount")
        return true
      }
      if (key.text === "5") {
        switchTab("search")
        return true
      }
      if (key.text === "6") {
        switchTab("setup")
        return true
      }

      // Explorer file-manager actions.
      if (activeTab === "explorer") {
        const e = currentEntry()
        if (key.text === "n") {
          openNewFolderModal()
          return true
        }
        if (key.text === "U") {
          openUploadModal()
          return true
        }
        if (key.text === "p") {
          openDownloadModal()
          return true
        }
        if (key.text === "R") {
          openRenameModal()
          return true
        }
        if (key.text === "m") {
          openMoveModal()
          return true
        }
        if (key.text === "x" && e) {
          openTrashModal(e.account, e.id, e.name)
          return true
        }
        if (key.text === "y" && e) {
          const ref = `${e.account}:id:${e.id}`
          frame.copy(ref)
          setStatus(`Copied ${ref} to clipboard`)
          return true
        }
        if (key.text === "o" && e && !e.is_folder) {
          runAsyncAction(`Opening ${e.name}`, async () => {
            const res = await client.openLocalFileAsync(`${e.account}:id:${e.id}`, e.name)
            return `Opened ${res.local_path}`
          })
          return true
        }
        if (key.text === "O" && e?.web_view_link) {
          const opened = client.openExternal(e.web_view_link)
          setStatus(opened ? `Opened ${e.name} in browser` : `Web URL: ${e.web_view_link}`)
          return true
        }
      }

      // Treemap actions.
      if (activeTab === "treemap") {
        if (key.text === "s" && sizeRoot) {
          treemapSortBySize = !treemapSortBySize
          sortTree(sizeRoot, treemapSortBySize)
          setStatus(`Treemap sorted by ${treemapSortBySize ? "size" : "name"}`)
          return true
        }
        if (key.text === "x") {
          const node = sizeByID.get(treemapHighlightID)
          if (node && node.id !== "__root__") {
            openTrashModal(activeAccount, node.id, node.name)
            return true
          }
        }
      }

      // Dedupe & Plan actions.
      if (activeTab === "dedupe") {
        if (key.text === "A") {
          const allSelected = dedupeCandidates.length > 0 && dedupeCandidates.every((c) => c.selected)
          for (const c of dedupeCandidates) c.selected = !allSelected
          setStatus(allSelected ? "Cleared all selections" : `Selected all ${dedupeCandidates.length} cleanup candidates`)
          return true
        }
        if (key.text === "g") {
          generateDedupePlan()
          return true
        }
        if (key.text === "d") {
          executePlanAction("dry")
          return true
        }
        if (key.text === "e") {
          executePlanAction("apply")
          return true
        }
        if (key.text === "u") {
          executePlanAction("rollback")
          return true
        }
      }

      // Mount & Workspace actions.
      if (activeTab === "mount") {
        if (key.text === "s") {
          if (mountCtrl.isRunning()) {
            void mountCtrl.stop().then(() => setStatus("Mount stopped cleanly"))
          } else {
            mountCtrl.start()
            setStatus(
              mountCtrl.config.native
                ? "Started Native macOS File Provider (--native)"
                : `Started WebDAV mount on http://${mountCtrl.config.addr}`,
            )
          }
          return true
        }
        if (key.text === "N" && !mountCtrl.isRunning()) {
          if (!isDarwin) {
            setStatus("Native File Provider (--native) is macOS-only; using Loopback WebDAV")
            return true
          }
          mountCtrl.config.native = !mountCtrl.config.native
          setStatus(
            mountCtrl.config.native
              ? "Mount backend: Native macOS File Provider (--native)"
              : "Mount backend: Kext-free WebDAV",
          )
          return true
        }
        if (key.text === "w" && !mountCtrl.isRunning()) {
          mountCtrl.config.readWrite = !mountCtrl.config.readWrite
          setStatus(`Mount mode set to ${mountCtrl.config.readWrite ? "READ-WRITE" : "READ-ONLY"}`)
          return true
        }
        if (key.text === "M" && !mountCtrl.isRunning()) {
          mountCtrl.config.all = !mountCtrl.config.all
          setStatus(`Mount scope: ${mountCtrl.config.all ? "all accounts" : activeAccount}`)
          return true
        }
        if (key.text === "f") {
          const opened = client.openExternal(mountCtrl.config.mountPoint)
          if (!opened) {
            setStatus(`No desktop display; WebDAV URL http://${mountCtrl.config.addr}`, true)
          } else {
            setStatus(isDarwin ? `Opened ${mountCtrl.config.mountPoint} in Finder` : `Opened ${mountCtrl.config.mountPoint} in file manager`)
          }
          return true
        }
        if (key.text === "b") {
          modal = { kind: "bind", remote: `${activeAccount}:${currentPath}`, value: workspaceDir }
          return true
        }
        if (key.text === "p" && wsStatus) {
          runAsyncAction("Pulling workspace", async () => {
            const r = await client.workspacePullAsync(wsStatus!.workspace_root, true)
            wsLog = [`Pulled: ${r.downloaded.length} downloaded, ${r.exported.length} exported, ${r.skipped.length} skipped`]
            return wsLog[0]!
          })
          return true
        }
        if (key.text === "d" && wsStatus) {
          runAsyncAction("Workspace push dry-run", async () => {
            const r = await client.workspacePushAsync(wsStatus!.workspace_root, true)
            wsLog = r.actions.length > 0 ? r.actions.map((a) => `[dry-run] ${a.op} ${a.path}`) : ["Nothing to push"]
            return `Dry-run: ${r.actions.length} planned action(s)`
          })
          return true
        }
        if (key.text === "P" && wsStatus) {
          runAsyncAction("Pushing workspace", async () => {
            const r = await client.workspacePushAsync(wsStatus!.workspace_root, false)
            wsLog = r.actions.length > 0 ? r.actions.map((a) => `${a.op} ${a.path}`) : ["Nothing to push"]
            return `Pushed ${r.actions.length} change(s) to Drive`
          })
          return true
        }
      }
    }

    // Directory / Treemap back-navigation.
    if (key.name === "backspace" || key.name === "left") {
      if (activeTab === "explorer" && currentPath !== "/") {
        loadDirectory(parentPath(currentPath))
        return true
      }
      if (activeTab === "treemap" && treemapScope?.parent) {
        const prevID = treemapScope.id
        treemapScope = treemapScope.parent
        treemapHighlightID = prevID
        return true
      }
    }
    return false
  }

  return {
    view,
    keys,
    theme,
    cleanup: async () => {
      onboarding.dispose()
      await mountCtrl.stop()
    },
  }
}
