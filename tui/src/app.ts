import { homedir, tmpdir } from "node:os"
import { join } from "node:path"
import {
  center,
  createMarkdown,
  defaultTheme,
  Dialog,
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
  MountController,
  type PlanDoc,
  type PlanOperation,
  type ValidationReport,
  type WorkspaceDiffEntry,
  type WorkspaceStatusResponse,
} from "./client.ts"
import { buildSizeTree, drawTreemap, type SizeNode, sortTree, type TreemapTile } from "./treemap.ts"

export type TabKey = "explorer" | "treemap" | "dedupe" | "mount" | "search"

export interface InitialTuiOptions {
  account?: string
  tab?: TabKey
  planPath?: string
  workspaceDir?: string
  onExit?: (code: number) => void
}

const theme: Theme = {
  ...defaultTheme,
  primary: { fg: "#52a8ff", bold: true },
  selected: { bg: "#1f6feb", fg: "#ffffff", bold: true },
  highlight: { bg: "#1f3a5f", fg: "#ffffff" },
  heading: { fg: "#ededed", bold: true },
  muted: { fg: "#8b949e" },
}

const HEADER_BG: StyleInput = { bg: "#161b22", fg: "#f0f6fc", bold: true }
const FOOTER_BG: StyleInput = { bg: "#161b22", fg: "#8b949e" }
const ACCENT: StyleInput = { fg: "#52a8ff", bold: true }
const GOOD: StyleInput = { fg: "#3ecf8e", bold: true }
const WARN: StyleInput = { fg: "#ffb224", bold: true }
const BAD: StyleInput = { fg: "#ff6166", bold: true }
const MUTED: StyleInput = { fg: "#8b949e" }
const MODAL_BG: StyleInput = { bg: "#161b22", fg: "#e6edf3" }

const TAB_ITEMS: readonly ListboxItem[] = [
  { value: "explorer", label: "1 Explorer" },
  { value: "treemap", label: "2 Treemap" },
  { value: "dedupe", label: "3 Dedupe & Plan" },
  { value: "mount", label: "4 Mount & Sync" },
  { value: "search", label: "5 Search" },
]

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
  const mountCtrl = new MountController(client.bin, client.env, triggerRedraw)
  let workspaceDir = opts.workspaceDir ?? process.cwd()
  let wsStatus: WorkspaceStatusResponse | null = null
  let wsDiffs: WorkspaceDiffEntry[] = []
  let wsHighlight = ""
  let wsLog: string[] = []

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
        "> Press **p** to download, **o** to open in macOS, or **O** for Drive web.",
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
        label: "Open selected file locally in macOS Preview/app",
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
          client.openExternal(e.web_view_link)
          setStatus(`Opened ${e.name} in browser`)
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
        label: mountCtrl.isRunning() ? "Stop live macOS WebDAV Mount" : "Start live macOS WebDAV Mount",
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
          activeTab = "search"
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
    const needle = q.trim().toLowerCase()
    if (!needle) return actions
    return actions.filter((a) => a.label.toLowerCase().includes(needle) || a.id.includes(needle))
  }

  // Initial state load (pure local SQLite — instant!).
  loadAccounts()
  if (activeAccount) {
    loadDirectory("/")
    loadAuditAndDedupe()
    loadTreemap()
  }
  loadPlanState()
  loadWorkspace()

  let mdCache: ReturnType<typeof createMarkdown> | null = null

  // --- Draw routines ---
  function drawHeader(frame: Frame, rect: Rect) {
    const [topRow, tabRow] = split(rect, "rows", [1, 1])
    paint(frame, topRow, HEADER_BG)

    const acct = currentAccountObj()
    let x = text(frame, topRow.x + 1, topRow.y, "◆ agentdrive", { ...HEADER_BG, fg: "#52a8ff" })
    if (acct) {
      const badge = `  ${acct.name} (${acct.mode} · ${acct.access})`
      x = text(frame, x, topRow.y, badge, { ...HEADER_BG, fg: acct.access === "rw" ? "#3ecf8e" : "#ffb224" })
    }
    if (mountCtrl.isRunning()) {
      x = text(frame, x + 2, topRow.y, "● MOUNTED", { ...HEADER_BG, fg: "#3ecf8e" })
    }
    if (busy) {
      x = text(frame, x + 2, topRow.y, "◌ WORKING", { ...HEADER_BG, fg: "#ffb224" })
    }

    if (acct && acct.quota_limit > 0 && topRow.columns - x > 34) {
      const usedRatio = Math.min(1, Math.max(0, acct.quota_usage / acct.quota_limit))
      const label = ` ${formatBytes(acct.quota_free)} free / ${formatBytes(acct.quota_limit)} `
      const meterW = Math.min(14, Math.max(8, topRow.columns - x - label.length - 4))
      const startX = topRow.x + topRow.columns - meterW - label.length - 1
      if (startX > x + 2) {
        drawMeter(frame, { x: startX, y: topRow.y, columns: meterW, rows: 1 }, usedRatio, {
          style: usedRatio > 0.85 ? WARN : ACCENT,
          track: { bg: "#161b22", fg: "#30363d" },
        })
        text(frame, startX + meterW, topRow.y, label, { bg: "#161b22", fg: "#8b949e" })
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
          if (activeTab === "treemap") loadTreemap(treemapScope?.path)
          if (activeTab === "dedupe") {
            loadAuditAndDedupe()
            loadPlanState()
          }
          if (activeTab === "mount") loadWorkspace()
        },
      },
      (root) => Tabs.List(root, tabRow),
    )
  }

  function drawExplorer(frame: Frame, rect: Rect) {
    const [leftCol, midCol, rightCol] = split(rect, "columns", [21, -1, -1])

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
        typeahead: false,
        items: acctItems,
        value: activeAccount,
        onValueChange: (val) => {
          if (val !== activeAccount) {
            activeAccount = val
            loadDirectory("/")
            loadAuditAndDedupe()
            loadTreemap()
          }
        },
      },
      (root) => Listbox.Content(root, acctInner),
    )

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
          } else {
            schedulePreview(found, true)
          }
        },
      },
      (root) => Table.Content(root, filesInner),
    )

    const prevInner = drawBox(frame.cells, rightCol, {
      border: "rounded",
      style: frame.styles.style(MUTED),
      title: truncate(previewTitle, Math.max(10, rightCol.columns - 4)),
      titleStyle: frame.styles.style(theme.heading),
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
      text(frame, rect.x + 2, rect.y + 1, "No indexed files for treemap.", MUTED)
      return
    }
    const [leftPane, rightPane] = split(rect, "columns", [Math.min(46, Math.floor(rect.columns * 0.4)), -1])

    const listInner = drawBox(frame.cells, leftPane, {
      border: "rounded",
      style: frame.styles.style(MUTED),
      title: `${activeAccount}:${treemapScope.path} (${treemapSortBySize ? "by size" : "by name"})`,
      titleStyle: frame.styles.style(ACCENT),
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

    const mapInner = drawBox(frame.cells, rightPane, {
      border: "rounded",
      style: frame.styles.style(MUTED),
      title: `Storage Treemap · ${formatBytes(treemapScope.size)} across ${treemapScope.files} file(s)`,
      titleStyle: frame.styles.style(theme.heading),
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
    const kpiInner = drawBox(frame.cells, topStrip, {
      border: "rounded",
      style: frame.styles.style(MUTED),
      title: `Drive Audit & 1-Click Dedupe — ${activeAccount}:/`,
      titleStyle: frame.styles.style(ACCENT),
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
        ACCENT,
      )
    }

    // Left: Interactive Dedupe & Empty-Folder Selector.
    const candInner = drawBox(frame.cells, leftPane, {
      border: "rounded",
      style: frame.styles.style(MUTED),
      title: "Cleanup Candidates (Space toggle · A all · g compile plan)",
      titleStyle: frame.styles.style(WARN),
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
    const planInner = drawBox(frame.cells, planTop, {
      border: "rounded",
      style: frame.styles.style(MUTED),
      title: `Plan Review ([d] dry-run · [e] apply · [u] rollback)`,
      titleStyle: frame.styles.style(theme.heading),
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

    const logInner = drawBox(frame.cells, logBottom, {
      border: "rounded",
      style: frame.styles.style(MUTED),
      title: `Execution & Rollback Journals (${journals.length})`,
      titleStyle: frame.styles.style(MUTED),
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

    // Left: Live macOS WebDAV Mount Controller
    const mountInner = drawBox(frame.cells, leftPane, {
      border: "rounded",
      style: frame.styles.style(MUTED),
      title: "macOS Kext-Free WebDAV Mount Controller",
      titleStyle: frame.styles.style(ACCENT),
    })
    const [mHeader, mLogs] = split(mountInner, "rows", [6, -1])
    const running = mountCtrl.isRunning()
    text(
      frame,
      mHeader.x + 1,
      mHeader.y,
      running ? "Status: ● RUNNING" : "Status: ○ STOPPED",
      running ? GOOD : MUTED,
    )
    text(
      frame,
      mHeader.x + 1,
      mHeader.y + 1,
      `Scope:  ${mountCtrl.config.all ? "All accounts (--all)" : mountCtrl.config.account || activeAccount}   Mode: ${mountCtrl.config.readWrite ? "READ-WRITE" : "READ-ONLY (safe)"}`,
      mountCtrl.config.readWrite ? WARN : theme.heading,
    )
    text(frame, mHeader.x + 1, mHeader.y + 2, `URL:    http://${mountCtrl.config.addr}`, MUTED)
    text(frame, mHeader.x + 1, mHeader.y + 3, `Mount:  ${mountCtrl.config.mountPoint}`, MUTED)
    text(
      frame,
      mHeader.x + 1,
      mHeader.y + 4,
      "[s] Start/Stop  [w] Toggle RO/RW  [M] All/Single  [f] Open in Finder",
      ACCENT,
    )

    const logBox = drawBox(frame.cells, mLogs, {
      border: "single",
      style: frame.styles.style(MUTED),
      title: "Live Mount & Storm-Guard Log",
      titleStyle: frame.styles.style(MUTED),
    })
    const mLines = mountCtrl.lines()
    ScrollArea.Root(
      frame,
      {
        id: "mount-log",
        label: "Mount Log",
        lines: mLines.length > 0 ? mLines : ["Press [s] to start local WebDAV mount (zero kernel extensions)."],
        stickToEnd: true,
      },
      (root) => ScrollArea.Viewport(root, logBox),
    )

    // Right: Git-like Workspace Control Center
    const wsInner = drawBox(frame.cells, rightPane, {
      border: "rounded",
      style: frame.styles.style(MUTED),
      title: "Git-Like Local Workspace (bind · pull · diff · push)",
      titleStyle: frame.styles.style(theme.heading),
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
    text(frame, wsTop.x + 1, wsTop.y + 1, "[p] Pull   [d] Push Dry-Run   [P] Push   [b] Rebind", ACCENT)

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

    const diffBox = drawBox(frame.cells, wsDiffRect, {
      border: "single",
      style: frame.styles.style(MUTED),
      title: wsHighlight && wsHighlight !== "__clean__" ? `Diff: ${wsHighlight}` : "Diff / Workspace Log",
      titleStyle: frame.styles.style(MUTED),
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
    const barInner = drawBox(frame.cells, bar, {
      border: "rounded",
      style: frame.styles.style(MUTED),
      title: `Multi-Account Search [${searchRemote ? (searchBusy ? "REMOTE · SEARCHING..." : "REMOTE FULL-TEXT") : "LOCAL SQLITE · INSTANT"}] (ctrl+t toggle)`,
      titleStyle: frame.styles.style(ACCENT),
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

    const resInner = drawBox(frame.cells, resultsRect, {
      border: "rounded",
      style: frame.styles.style(MUTED),
      title: `Results (${searchHits.length}) — press Enter to jump to Explorer`,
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
              (lr) => Listbox.Content(lr, listRect),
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
      mount: [
        { action: "", keys: ["s"], description: "start/stop mount" },
        { action: "", keys: ["f"], description: "finder" },
        { action: "", keys: ["b"], description: "bind ws" },
        { action: "", keys: ["p/d/P"], description: "pull/dry/push" },
      ],
      search: [
        { action: "", keys: ["ctrl+t"], description: "local/remote" },
        { action: "", keys: ["enter"], description: "jump to explorer" },
        { action: "", keys: ["1-5"], description: "tabs" },
        { action: "", keys: ["ctrl+q"], description: "quit" },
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
    paint(frame, frame.rect, { bg: "#0a0a0a", fg: "#ededed" })
    const [header, body, footer] = split(frame.rect, "rows", [2, -1, 1])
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
    }
    drawFooter(frame, footer)
    drawModalOverlay(frame)
  }

  function keys(key: Key, frame: Frame): boolean {
    if (key.ctrl && key.name === "char" && key.text === "q") {
      if (!quitting) {
        quitting = true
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

    // Global 1-5 tab hotkeys.
    if (key.name === "char" && key.alone) {
      if (key.text === "1") {
        activeTab = "explorer"
        return true
      }
      if (key.text === "2") {
        activeTab = "treemap"
        loadTreemap(treemapScope?.path)
        return true
      }
      if (key.text === "3") {
        activeTab = "dedupe"
        loadAuditAndDedupe()
        loadPlanState()
        return true
      }
      if (key.text === "4") {
        activeTab = "mount"
        loadWorkspace()
        return true
      }
      if (key.text === "5") {
        activeTab = "search"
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
          client.openExternal(e.web_view_link)
          setStatus(`Opened ${e.name} in browser`)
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
            setStatus(`Started mount on http://${mountCtrl.config.addr}`)
          }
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
          client.openExternal(mountCtrl.config.mountPoint)
          setStatus(`Opened ${mountCtrl.config.mountPoint} in Finder`)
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
    cleanup: () => mountCtrl.stop(),
  }
}
