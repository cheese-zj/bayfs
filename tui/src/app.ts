import { mkdtempSync } from "node:fs"
import { tmpdir } from "node:os"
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
  Tabs,
  text,
  type Theme,
  truncate,
} from "tui"
import { drawWhiteProgressBar, PALETTE, whiteSpinner } from "./anim.ts"
import {
  type AccountSummary,
  type AgentDriveClient,
  type AuditReport,
  formatBytes,
  type MountStatusResponse,
  type PooledAuditReport,
  type ReadResult,
  type StatResult,
} from "./client.ts"
import { buildSizeTree } from "./treemap.ts"
import type { SetupSubView, TabKey } from "./views/contracts.ts"
import { createFilterModal } from "./views/filterModal.ts"
import { createHygieneView } from "./views/hygiene.ts"
import { createOverviewView } from "./views/overview.ts"
import { createSetupHealthStudio } from "./views/setupHealth.ts"
import { createTreemapView, type TreemapTreeBundle } from "./views/treemapView.ts"

export type { SetupSubView, TabKey } from "./views/contracts.ts"

export interface InitialTuiOptions {
  account?: string
  tab?: TabKey
  setupSubView?: SetupSubView
  openFilter?: boolean
  planPath?: string
  workspaceDir?: string
  scanDir?: string
  onExit?: (code: number) => void
}

const ALL_ACCOUNTS = "__all__"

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
const WARN: StyleInput = { fg: "#ffb224", bold: true }
const MUTED: StyleInput = { fg: "#71717a" }
const MODAL_BG: StyleInput = { bg: "#0d0d0d", fg: "#ededed" }

const TAB_ITEMS: readonly ListboxItem[] = [
  { value: "overview", label: "1 Overview" },
  { value: "treemap", label: "2 Treemap" },
  { value: "hygiene", label: "3 Hygiene & Plans" },
  { value: "setup", label: "4 Setup & Health" },
]

// Exact cell geometry of Tabs.List (each tab has 1-cell padding on each side).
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

interface InspectTarget {
  account: string
  id: string
  name: string
  path: string
  mime_type: string
  size: number
  is_folder?: boolean
  modified_time?: string
  web_view_link?: string
}

type ModalState =
  | null
  | { kind: "trash"; account: string; fileID: string; label: string }
  | {
      kind: "inspect"
      seq: number
      target: InspectTarget
      stat: StatResult | null
      preview: ReadResult | null
      loadingStat: boolean
      loadingPreview: boolean
      error?: string
      offset: number
    }
  | { kind: "palette"; query: string; highlighted: string }

interface PaletteAction {
  id: string
  label: string
  hint: string
  run: () => void
}

function isPreviewableText(mimeType: string, name: string, isFolder?: boolean): boolean {
  if (isFolder || mimeType === "application/vnd.google-apps.folder") return false
  if (mimeType.startsWith("application/vnd.google-apps.")) return true
  if (mimeType.startsWith("text/")) return true
  if (mimeType === "application/json") return true
  const lower = name.toLowerCase()
  return [".md", ".txt", ".csv", ".json", ".yaml", ".yml", ".py", ".go", ".ts", ".js", ".sh", ".sql", ".toml"].some((ext) =>
    lower.endsWith(ext),
  )
}

/** Computes a Markdown code fence strictly longer than any backtick run inside `content`. */
function safeMarkdownCodeFence(content: string): string {
  let maxRun = 2
  let cur = 0
  for (let i = 0; i < content.length; i++) {
    if (content[i] === "`") {
      cur++
      if (cur > maxRun) maxRun = cur
    } else {
      cur = 0
    }
  }
  const fence = "`".repeat(maxRun + 1)
  return `${fence}\n${content}\n${fence}`
}

function countActiveMounts(status: MountStatusResponse | null): { total: number; nativeCount: number; webdavCount: number } {
  if (!status) return { total: 0, nativeCount: 0, webdavCount: 0 }
  const nativeCount = (status.native_file_provider?.domains ?? []).filter((d) => !d.is_disconnected).length
  const webdavCount = (status.webdav_mounts ?? []).length
  return { total: nativeCount + webdavCount, nativeCount, webdavCount }
}

export function createAgentDriveApp(client: AgentDriveClient, opts: InitialTuiOptions = {}) {
  let redrawHook: (() => void) | null = null
  let lastFrame: Frame | null = null
  const triggerRedraw = () => redrawHook?.()
  let quitting = false

  // Accounts & global scope ("__all__" for pooled multi-account mode, or specific account name)
  let accounts: AccountSummary[] = []
  let accountScope = opts.account ?? ""
  let activeTab: TabKey = opts.tab ?? "overview"
  let mountStatus: MountStatusResponse | null = null

  // Clean generation-keyed async cache (avoids re-spawning CLI processes on tab switches)
  let dataGeneration = 0
  let pooledAuditCache: { gen: number; data: PooledAuditReport } | null = null
  const auditCache = new Map<string, { gen: number; data: AuditReport }>()
  const treeCache = new Map<string, TreemapTreeBundle>()
  let journalsCache: { gen: number; list: string[] } | null = null
  const inFlight = new Set<string>()

  // Springs for smooth non-idle-burning motion
  const quotaSpring = createSpring(0, { stiffness: 180, damping: 24 })
  const tabXSpring = createSpring(0, { stiffness: 280, damping: 28 })
  const tabWSpring = createSpring(TAB_LAYOUT[0]!.w, { stiffness: 280, damping: 28 })

  // Modal & status toast state
  let modal: ModalState = null
  let pendingFocusID: string | null = null
  let inspectSeq = 0
  let busy = false
  let statusMessage = opts.workspaceDir
    ? `Ready · note: workspaces are managed via CLI (ctrl+k commands · ctrl+f filter)`
    : "Ready · ctrl+f filter · ctrl+k commands · [a] switch account"
  let statusError = false
  let mdCache: ReturnType<typeof createMarkdown> | null = null

  function setStatus(msg: string, isErr = false): void {
    statusMessage = msg
    statusError = isErr
    triggerRedraw()
  }

  function effectiveAccount(): string {
    if (accountScope && accountScope !== ALL_ACCOUNTS && accounts.some((a) => a.name === accountScope)) {
      return accountScope
    }
    const def = accounts.find((a) => a.default) ?? accounts[0]
    return def ? def.name : ""
  }

  function effectiveAccountObj(): AccountSummary | undefined {
    const name = effectiveAccount()
    return accounts.find((a) => a.name === name) ?? accounts[0]
  }

  function isPooledScope(): boolean {
    return accountScope === ALL_ACCOUNTS && accounts.length > 0
  }

  function syncQuotaTarget(): void {
    let ratio = 0
    if (isPooledScope()) {
      const limit = pooledAuditCache?.data.total_quota_limit ?? accounts.reduce((a, b) => a + Math.max(0, b.quota_limit), 0)
      const usage = pooledAuditCache?.data.total_quota_usage ?? accounts.reduce((a, b) => a + Math.max(0, b.quota_usage), 0)
      if (limit > 0) ratio = Math.min(1, Math.max(0, usage / limit))
    } else {
      const acct = effectiveAccountObj()
      if (acct && acct.quota_limit > 0) {
        ratio = Math.min(1, Math.max(0, acct.quota_usage / acct.quota_limit))
      }
    }
    quotaSpring.to(ratio)
  }

  function invalidateCaches(): void {
    dataGeneration++
    pooledAuditCache = null
    auditCache.clear()
    treeCache.clear()
    journalsCache = null
  }

  function loadAccountsSync(preferred?: string): void {
    try {
      accounts = client.accounts()
      if (preferred && (preferred === ALL_ACCOUNTS || accounts.some((a) => a.name === preferred))) {
        accountScope = preferred
      } else if (accounts.length === 0) {
        accountScope = ""
      } else if (accountScope === ALL_ACCOUNTS && accounts.length > 1) {
        // preserve pooled mode
      } else if (!accountScope || !accounts.some((a) => a.name === accountScope)) {
        if (!opts.account && accounts.length > 1) {
          accountScope = ALL_ACCOUNTS
        } else {
          const def = accounts.find((a) => a.default) ?? accounts[0]
          accountScope = def ? def.name : ""
        }
      }
    } catch (err) {
      setStatus(`Failed to load accounts: ${(err as Error).message}`, true)
    }
  }

  async function refreshAccountsAsync(preferred?: string): Promise<void> {
    try {
      accounts = await client.accountsAsync()
      if (preferred && (preferred === ALL_ACCOUNTS || accounts.some((a) => a.name === preferred))) {
        accountScope = preferred
      } else if (accounts.length === 0) {
        accountScope = ""
      } else if (accountScope === ALL_ACCOUNTS && accounts.length > 1) {
        // keep pooled
      } else if (!accountScope || !accounts.some((a) => a.name === accountScope)) {
        const def = accounts.find((a) => a.default) ?? accounts[0]
        accountScope = def ? def.name : ""
      }
      syncQuotaTarget()
      triggerRedraw()
    } catch (err) {
      setStatus(`Account refresh failed: ${(err as Error).message}`, true)
    }
  }

  function fetchMountStatusAsync(force = false): void {
    const key = "mount-status"
    if (inFlight.has(key) || (!force && mountStatus !== null)) return
    inFlight.add(key)
    client
      .mountStatusAsync()
      .then((st) => {
        mountStatus = st
        triggerRedraw()
      })
      .catch(() => {
        // keep previous status or null gracefully
      })
      .finally(() => {
        inFlight.delete(key)
        triggerRedraw()
      })
  }

  function ensurePooledAuditAsync(): void {
    if (accounts.length === 0) return
    if (pooledAuditCache && pooledAuditCache.gen === dataGeneration) return
    const gen = dataGeneration
    const key = `pooled:${gen}`
    if (inFlight.has(key)) return
    inFlight.add(key)
    client
      .auditAllAsync(200)
      .then((rep) => {
        if (gen !== dataGeneration) return
        pooledAuditCache = { gen, data: rep }
        syncQuotaTarget()
        triggerRedraw()
      })
      .catch((err) => {
        if (gen !== dataGeneration) return
        setStatus(`Pooled audit failed: ${(err as Error).message}`, true)
      })
      .finally(() => {
        inFlight.delete(key)
        triggerRedraw()
      })
  }

  function ensureAccountAuditAsync(accountName: string): void {
    if (!accountName) return
    const existing = auditCache.get(accountName)
    if (existing && existing.gen === dataGeneration) return
    const gen = dataGeneration
    const key = `audit:${accountName}:${gen}`
    if (inFlight.has(key)) return
    inFlight.add(key)
    client
      .auditAsync(`${accountName}:/`, 200)
      .then((rep) => {
        if (gen !== dataGeneration) return
        auditCache.set(accountName, { gen, data: rep })
        triggerRedraw()
      })
      .catch((err) => {
        if (gen !== dataGeneration) return
        setStatus(`Audit failed (${accountName}): ${(err as Error).message}`, true)
      })
      .finally(() => {
        inFlight.delete(key)
        triggerRedraw()
      })
  }

  function ensureTreeAsync(accountName: string): void {
    if (!accountName) return
    const existing = treeCache.get(accountName)
    if (existing && existing.generation === dataGeneration) return
    const gen = dataGeneration
    const key = `tree:${accountName}:${gen}`
    if (inFlight.has(key)) return
    inFlight.add(key)
    client
      .treeAsync(`${accountName}:/`, 0)
      .then((flat) => {
        if (gen !== dataGeneration) return
        const built = buildSizeTree(accountName, flat)
        treeCache.set(accountName, {
          account: accountName,
          generation: gen,
          root: built.root,
          byID: built.byID,
          byPath: built.byPath,
        })
        triggerRedraw()
      })
      .catch((err) => {
        if (gen !== dataGeneration) return
        setStatus(`Treemap load failed (${accountName}): ${(err as Error).message}`, true)
      })
      .finally(() => {
        inFlight.delete(key)
        triggerRedraw()
      })
  }

  function ensureJournalsAsync(): void {
    if (journalsCache && journalsCache.gen === dataGeneration) return
    const gen = dataGeneration
    const key = `journals:${gen}`
    if (inFlight.has(key)) return
    inFlight.add(key)
    client
      .planJournalsAsync()
      .then((list) => {
        if (gen !== dataGeneration) return
        journalsCache = { gen, list }
        triggerRedraw()
      })
      .catch(() => {
        if (gen !== dataGeneration) return
        journalsCache = { gen, list: [] }
      })
      .finally(() => {
        inFlight.delete(key)
        triggerRedraw()
      })
  }

  function ensureTabData(tab: TabKey): void {
    fetchMountStatusAsync(false)
    if (accounts.length === 0) return
    const eff = effectiveAccount()
    if (tab === "overview") {
      if (isPooledScope()) {
        ensurePooledAuditAsync()
        for (const a of accounts) {
          ensureAccountAuditAsync(a.name)
        }
      } else if (eff) {
        ensureAccountAuditAsync(eff)
      }
    } else if (tab === "treemap") {
      if (eff) {
        ensureTreeAsync(eff)
        ensureAccountAuditAsync(eff)
      }
    } else if (tab === "hygiene") {
      if (eff) {
        ensureAccountAuditAsync(eff)
      }
      if (accounts.length > 1) {
        ensurePooledAuditAsync()
      }
      ensureJournalsAsync()
    } else if (tab === "setup") {
      fetchMountStatusAsync(true)
    }
  }

  function getCachedAuditMap(): ReadonlyMap<string, AuditReport> {
    const out = new Map<string, AuditReport>()
    for (const [k, v] of auditCache.entries()) {
      if (v.gen === dataGeneration) out.set(k, v.data)
    }
    return out
  }

  function getDuplicateIDSet(accountName: string): ReadonlySet<string> {
    const rep = auditCache.get(accountName)?.data
    const ids = new Set<string>()
    for (const g of rep?.duplicate_groups ?? []) {
      if (g.files.length < 2) continue
      // Mark all copies in duplicate groups except the cleanest keeper, or mark victims consistently.
      const sorted = [...g.files].sort((a, b) => a.path.length - b.path.length || a.path.localeCompare(b.path))
      for (let i = 1; i < sorted.length; i++) {
        ids.add(sorted[i]!.id)
      }
    }
    return ids
  }

  // --- Shared Cross-Tab Actions ---
  function revealInMount(account: string, remotePath: string): void {
    const resolved = client.resolveMountedPath(account, remotePath, mountStatus)
    if (!resolved) {
      setStatus(`"${account}" is not mounted in OS — press [4] Setup & Health -> Mounts to mount in Finder/OS`, true)
      return
    }
    const ok = client.openExternal(resolved)
    setStatus(ok ? `Revealed ${resolved}` : `Mounted path: ${resolved}`)
  }

  function openInDriveWeb(account: string, fileID: string, name: string, knownLink?: string): void {
    if (knownLink) {
      const ok = client.openExternal(knownLink)
      setStatus(ok ? `Opened ${name} in Google Drive Web` : `Web URL: ${knownLink}`)
      return
    }
    setStatus(`Looking up Google Drive Web link for ${name}...`)
    client
      .statAsync(`${account}:id:${fileID}`)
      .then((st) => {
        if (!st.web_view_link) {
          setStatus(`No Google Drive Web link available for "${name}"`, true)
          return
        }
        const ok = client.openExternal(st.web_view_link)
        setStatus(ok ? `Opened ${name} in Google Drive Web` : `Web URL: ${st.web_view_link}`)
      })
      .catch((err) => {
        setStatus(`Drive Web lookup failed: ${(err as Error).message}`, true)
      })
  }

  function openInspectModal(target: InspectTarget): void {
    const seq = ++inspectSeq
    const canPreview =
      isPreviewableText(target.mime_type, target.name, target.is_folder) &&
      (target.mime_type.startsWith("application/vnd.google-apps.") || target.size <= 256 * 1024)

    const cacheKey = `${target.account}:${target.id}:${target.modified_time ?? ""}`
    const cachedPreview = canPreview ? (client.cachedPreview(cacheKey) ?? null) : null

    modal = {
      kind: "inspect",
      seq,
      target,
      stat: null,
      preview: cachedPreview,
      loadingStat: true,
      loadingPreview: canPreview && !cachedPreview,
      offset: 0,
    }
    triggerRedraw()

    client
      .statAsync(`${target.account}:id:${target.id}`)
      .then((st) => {
        if (modal?.kind !== "inspect" || modal.seq !== seq) return
        modal.stat = st
        modal.loadingStat = false
        triggerRedraw()
      })
      .catch((err) => {
        if (modal?.kind !== "inspect" || modal.seq !== seq) return
        modal.loadingStat = false
        modal.error = (err as Error).message
        triggerRedraw()
      })

    if (canPreview && !cachedPreview) {
      client
        .readAsync(`${target.account}:id:${target.id}`, cacheKey, 12 * 1024)
        .then((res) => {
          if (modal?.kind !== "inspect" || modal.seq !== seq) return
          modal.preview = res
          modal.loadingPreview = false
          triggerRedraw()
        })
        .catch((err) => {
          if (modal?.kind !== "inspect" || modal.seq !== seq) return
          modal.loadingPreview = false
          modal.error = modal.error ?? (err as Error).message
          triggerRedraw()
        })
    }
  }

  function openTrashModal(account: string, fileID: string, label: string): void {
    const acct = accounts.find((a) => a.name === account)
    if (!acct) {
      setStatus(`Unknown account "${account}"`, true)
      return
    }
    if (acct.access !== "rw") {
      setStatus(`Account "${account}" is read-only (access=ro) — switch access in Setup & Health`, true)
      return
    }
    modal = { kind: "trash", account, fileID, label }
    triggerRedraw()
  }

  function runAsyncAction(label: string, fn: () => Promise<string>): void {
    if (busy) {
      setStatus("Another operation is already running...", true)
      return
    }
    busy = true
    setStatus(`${label}...`)
    fn()
      .then(async (msg) => {
        busy = false
        invalidateCaches()
        await refreshAccountsAsync()
        ensureTabData(activeTab)
        setStatus(msg)
      })
      .catch((err) => {
        busy = false
        setStatus(`${label} failed: ${(err as Error).message}`, true)
      })
  }

  function runSync(full: boolean, forceAll = false): void {
    if (accounts.length === 0) {
      setStatus("No accounts configured — press [4] Setup & Health", true)
      return
    }
    if (forceAll || isPooledScope()) {
      runAsyncAction(full ? "Rebuilding full index for all accounts" : "Syncing all accounts", async () => {
        await client.syncAllAsync(full)
        return full ? `Rebuilt full SQLite index for ${accounts.length} account(s)` : `Synced all ${accounts.length} account(s)`
      })
    } else {
      const acct = effectiveAccount()
      if (!acct) return
      runAsyncAction(full ? `Rebuilding full index for ${acct}` : `Syncing ${acct}`, async () => {
        await client.syncAsync(acct, full)
        return full ? `Rebuilt full SQLite index for ${acct}` : `Synced ${acct}`
      })
    }
  }

  function setAccountScope(next: string): void {
    accountScope = next
    const eff = effectiveAccount()
    hygieneView.clearStalePlanForAccount(eff)
    treemapView.resetAccount()
    syncQuotaTarget()
    requestTabBodyFocus(activeTab)
    ensureTabData(activeTab)
    if (next === ALL_ACCOUNTS) {
      setStatus(`Scope: All Accounts (${accounts.length} pooled)`)
    } else {
      const a = accounts.find((x) => x.name === next)
      setStatus(a ? `Account: ${a.name} (${a.mode} · ${a.access})` : `Account: ${next}`)
    }
  }

  function cycleAccountScope(): void {
    if (accounts.length === 0) {
      setStatus("No accounts configured — open [4] Setup & Health", true)
      return
    }
    if (accounts.length === 1) {
      setStatus(`Single account active: ${accounts[0]!.name} (${accounts[0]!.access})`)
      return
    }
    const ring = [ALL_ACCOUNTS, ...accounts.map((a) => a.name)]
    const curIdx = ring.indexOf(accountScope)
    const next = ring[(curIdx + 1) % ring.length] ?? ALL_ACCOUNTS
    setAccountScope(next)
  }

  // --- Instantiate Modular Views ---
  const overviewView = createOverviewView({
    getData: () => {
      const pooledMode = isPooledScope()
      const eff = effectiveAccount()
      const acct = effectiveAccountObj()
      const pooled = pooledAuditCache?.gen === dataGeneration ? pooledAuditCache.data : null
      const auditEntry = eff ? auditCache.get(eff) : undefined
      const audit = auditEntry?.gen === dataGeneration ? auditEntry.data : null
      const loading = pooledMode
        ? inFlight.has(`pooled:${dataGeneration}`)
        : Boolean(eff && inFlight.has(`audit:${eff}:${dataGeneration}`))
      return {
        isPooled: pooledMode,
        accounts,
        activeAccount: acct,
        pooled,
        audit,
        cachedAudits: getCachedAuditMap(),
        loading,
      }
    },
    onSelectAccount: (acctName) => {
      setAccountScope(acctName)
    },
    onInspect: (item) => openInspectModal(item),
    onRevealInMount: revealInMount,
    onOpenInDriveWeb: (acct, id, name) => openInDriveWeb(acct, id, name),
    onSync: (full) => runSync(full, false),
    onOpenHygiene: () => switchTab("hygiene"),
    onOpenSetup: () => switchTab("setup"),
    setStatus,
  })

  const treemapView = createTreemapView({
    getData: () => {
      const eff = effectiveAccount()
      const bundle = eff ? (treeCache.get(eff) ?? null) : null
      const freshBundle = bundle && bundle.generation === dataGeneration ? bundle : null
      const loading = Boolean(eff && inFlight.has(`tree:${eff}:${dataGeneration}`))
      return {
        account: eff,
        isAutoFromAll: isPooledScope() && accounts.length > 1,
        bundle: freshBundle,
        duplicateIDs: eff ? getDuplicateIDSet(eff) : new Set<string>(),
        loading,
        hasAccounts: accounts.length > 0,
      }
    },
    onInspect: (item) => openInspectModal(item),
    onRevealInMount: revealInMount,
    onOpenInDriveWeb: (acct, id, name) => openInDriveWeb(acct, id, name),
    onTrash: openTrashModal,
    onOpenSetup: () => switchTab("setup"),
    setStatus,
  })

  const hygieneView = createHygieneView(
    client,
    {
      getData: () => {
        const acct = effectiveAccountObj()
        const eff = acct?.name ?? ""
        const auditEntry = eff ? auditCache.get(eff) : undefined
        const audit = auditEntry?.gen === dataGeneration ? auditEntry.data : null
        const pooled = pooledAuditCache?.gen === dataGeneration ? pooledAuditCache.data : null
        const journals = journalsCache?.gen === dataGeneration ? journalsCache.list : []
        const loading = Boolean(eff && inFlight.has(`audit:${eff}:${dataGeneration}`))
        return {
          account: acct,
          isAutoFromAll: isPooledScope() && accounts.length > 1,
          audit,
          pooled,
          journals,
          generation: dataGeneration,
          loading,
          hasAccounts: accounts.length > 0,
        }
      },
      onInspect: (item) => openInspectModal(item),
      onRevealInMount: revealInMount,
      onOpenInDriveWeb: (acct, id, name) => openInDriveWeb(acct, id, name),
      onTrash: openTrashModal,
      onRunAsync: runAsyncAction,
      onOpenSetup: () => switchTab("setup"),
      setStatus,
      triggerRedraw,
    },
    opts.planPath,
  )

  const setupStudio = createSetupHealthStudio(client, {
    getAccounts: () => accounts,
    getActiveAccount: () => effectiveAccount(),
    getMountStatus: () => mountStatus,
    setStatus,
    onAccountsChanged: async (preferredAccount) => {
      invalidateCaches()
      await refreshAccountsAsync(preferredAccount)
      hygieneView.clearStalePlanForAccount(effectiveAccount())
      treemapView.resetAccount()
      fetchMountStatusAsync(true)
      ensureTabData(activeTab)
    },
    onMountStatusChanged: (st) => {
      mountStatus = st
      triggerRedraw()
    },
    onLaunchDemo: async () => {
      const demoDir = mkdtempSync(join(tmpdir(), "agentdrive-demo-"))
      setStatus("Seeding offline multi-account demo Drives...")
      try {
        const res = await client.seedDemoSandboxAsync(demoDir, "hard")
        client.setEnv({
          ...client.env,
          AGENTDRIVE_CONFIG_DIR: res.config_dir,
          AGENTDRIVE_DATA_DIR: res.data_dir,
          AGENTDRIVE_MOCK_DIR: res.mock_dir,
        })
        invalidateCaches()
        loadAccountsSync(ALL_ACCOUNTS)
        hygieneView.clearStalePlanForAccount(effectiveAccount())
        treemapView.resetAccount()
        syncQuotaTarget()
        switchTab("overview")
        setStatus("Offline demo ready — exploring seeded personal + work Drives!")
      } catch (err) {
        setStatus(`Demo seed failed: ${(err as Error).message}`, true)
      }
    },
    onOpenOverview: () => switchTab("overview"),
    onCopy: (label, content) => {
      lastFrame?.copy(content)
      setStatus(`Copied ${label} to clipboard`)
    },
    scanDir: opts.scanDir,
  })

  const filterModal = createFilterModal(client, {
    getCachedAudits: getCachedAuditMap,
    getPooledAudit: () => (pooledAuditCache?.gen === dataGeneration ? pooledAuditCache.data : null),
    onInspect: (item) => openInspectModal(item),
    onRevealInMount: revealInMount,
    onOpenInDriveWeb: (acct, id, name, webLink) => openInDriveWeb(acct, id, name, webLink),
    onJumpToTreemap: (acct, folderPath, fileID) => {
      if (accountScope !== acct) {
        setAccountScope(acct)
      }
      treemapView.jumpToPath(acct, folderPath, fileID)
      switchTab("treemap")
      setStatus(`Jumped to ${acct}:${folderPath} in Treemap`)
    },
    setStatus,
    triggerRedraw,
  })

  function requestTabBodyFocus(tab: TabKey): void {
    if (tab === "overview") {
      pendingFocusID = isPooledScope() ? "overview-accounts" : "overview-spotlight"
    } else if (tab === "treemap") {
      pendingFocusID = "treemap-list"
    } else if (tab === "hygiene") {
      pendingFocusID = "hygiene-list"
    } else {
      pendingFocusID = null
    }
  }

  // --- SINGLE unified tab transition function (zero bypasses!) ---
  function switchTab(next: TabKey): void {
    activeTab = next
    const idx = TAB_ITEMS.findIndex((t) => t.value === next)
    const geo = TAB_LAYOUT[idx]
    if (geo) {
      tabXSpring.to(geo.x)
      tabWSpring.to(geo.w)
    }
    setupStudio.setActive(next === "setup")
    requestTabBodyFocus(next)
    ensureTabData(next)
    if (next === "setup") {
      setupStudio.refresh()
    }
    triggerRedraw()
  }

  // --- Context-Aware Command Palette (zero Explorer CRUD clutter) ---
  function currentContextItem(): InspectTarget | null {
    if (activeTab === "overview") return overviewView.getHighlightedItem()
    if (activeTab === "treemap") return treemapView.getHighlightedItem()
    if (activeTab === "hygiene") return hygieneView.getHighlightedItem()
    return null
  }

  function buildPaletteActions(): PaletteAction[] {
    const ctx = currentContextItem()
    const actions: PaletteAction[] = [
      {
        id: "filter-search",
        label: "Open Analytical Filter & Multi-Account Search",
        hint: "ctrl+f",
        run: () => filterModal.open(),
      },
      {
        id: "tab-overview",
        label: "Go to 1 Overview (Drive Health, Storage & Staleness)",
        hint: "1",
        run: () => switchTab("overview"),
      },
      {
        id: "tab-treemap",
        label: "Go to 2 Treemap (Visual Storage Explorer)",
        hint: "2",
        run: () => switchTab("treemap"),
      },
      {
        id: "tab-hygiene",
        label: "Go to 3 Hygiene & Plans (Dedupe, Clutter, Rollback)",
        hint: "3",
        run: () => switchTab("hygiene"),
      },
      {
        id: "tab-setup",
        label: "Go to 4 Setup & Health (Wizard, Doctor, Mounts, MCP)",
        hint: "4",
        run: () => switchTab("setup"),
      },
      {
        id: "sync-inc",
        label: isPooledScope() ? "Sync SQLite Index for All Accounts" : `Sync SQLite Index (${effectiveAccount() || "account"})`,
        hint: "r",
        run: () => runSync(false, false),
      },
      {
        id: "sync-full",
        label: isPooledScope() ? "Rebuild Full SQLite Index (--full, All Accounts)" : `Rebuild Full SQLite Index (--full, ${effectiveAccount() || "account"})`,
        hint: "R",
        run: () => runSync(true, false),
      },
      {
        id: "refresh-mounts",
        label: "Refresh OS Mount Status (Native File Provider & WebDAV)",
        hint: "mount",
        run: () => {
          fetchMountStatusAsync(true)
          setStatus("Refreshing OS mount status...")
        },
      },
    ]

    if (ctx) {
      actions.push(
        {
          id: "ctx-inspect",
          label: `Inspect / Preview: ${ctx.name}`,
          hint: "v",
          run: () => openInspectModal(ctx),
        },
        {
          id: "ctx-mount",
          label: `Reveal in Active OS Mount: ${ctx.name}`,
          hint: "f",
          run: () => revealInMount(ctx.account, ctx.path),
        },
        {
          id: "ctx-web",
          label: `Open in Google Drive Web: ${ctx.name}`,
          hint: "O",
          run: () => openInDriveWeb(ctx.account, ctx.id, ctx.name, ctx.web_view_link),
        },
      )
    }

    if (accounts.length > 1) {
      actions.push({
        id: "acct-all",
        label: `Switch Scope: All Accounts (${accounts.length} pooled)`,
        hint: "a",
        run: () => setAccountScope(ALL_ACCOUNTS),
      })
    }
    for (const a of accounts) {
      actions.push({
        id: `acct-${a.name}`,
        label: `Switch Account: ${a.name} (${a.mode} · ${a.access})`,
        hint: "a",
        run: () => setAccountScope(a.name),
      })
    }

    actions.push(
      {
        id: "hygiene-compile",
        label: "Compile Dedupe & Empty-Folder Cleanup Plan",
        hint: "g",
        run: () => {
          switchTab("hygiene")
          hygieneView.compilePlan()
        },
      },
      {
        id: "hygiene-dry",
        label: "Dry-Run Loaded Cleanup Plan",
        hint: "d",
        run: () => {
          switchTab("hygiene")
          hygieneView.executePlan("dry")
        },
      },
      {
        id: "hygiene-apply",
        label: "Apply Loaded Cleanup Plan (Writes Rollback Journal)",
        hint: "e",
        run: () => {
          switchTab("hygiene")
          hygieneView.executePlan("apply")
        },
      },
      {
        id: "hygiene-undo",
        label: "Rollback Selected Journal",
        hint: "u",
        run: () => {
          switchTab("hygiene")
          hygieneView.rollbackSelected(false)
        },
      },
      {
        id: "treemap-mode",
        label: `Toggle Treemap Weighting (${treemapView.getMode() === "bytes" ? "Switch to Item Count" : "Switch to Byte Size"})`,
        hint: "m",
        run: () => {
          switchTab("treemap")
          treemapView.toggleMode()
        },
      },
      {
        id: "setup-wizard",
        label: "Setup: Connect Google Drive Wizard",
        hint: "setup",
        run: () => {
          setupStudio.openSubView("wizard")
          switchTab("setup")
        },
      },
      {
        id: "setup-health",
        label: "Setup: Auth Doctor & Account Health",
        hint: "setup",
        run: () => {
          setupStudio.openSubView("health")
          switchTab("setup")
        },
      },
      {
        id: "setup-mounts",
        label: "Setup: Native File Provider & WebDAV Mounts",
        hint: "setup",
        run: () => {
          setupStudio.openSubView("mounts")
          switchTab("setup")
        },
      },
      {
        id: "setup-agents",
        label: "Setup: Wire AI Agents & MCP Probe",
        hint: "setup",
        run: () => {
          setupStudio.openSubView("agents")
          switchTab("setup")
        },
      },
    )

    return actions
  }

  function filterPalette(actions: PaletteAction[], q: string): PaletteAction[] {
    const needle = q.trim()
    if (!needle) return actions
    return actions.filter((a) => findMatch(a.label, needle) >= 0 || findMatch(a.id, needle) >= 0)
  }

  // --- Initial fast boot (sync accounts only; heavy audits/trees/mounts run asynchronously) ---
  loadAccountsSync(opts.account)
  if (!opts.tab && accounts.length === 0) {
    activeTab = "setup"
  }
  const initTabIdx = Math.max(0, TAB_ITEMS.findIndex((t) => t.value === activeTab))
  const initGeo = TAB_LAYOUT[initTabIdx] ?? TAB_LAYOUT[0]!
  tabXSpring.set(initGeo.x)
  tabWSpring.set(initGeo.w)

  syncQuotaTarget()
  quotaSpring.set(quotaSpring.target)

  if (opts.setupSubView) {
    setupStudio.openSubView(opts.setupSubView)
  }
  setupStudio.setActive(activeTab === "setup")
  requestTabBodyFocus(activeTab)
  ensureTabData(activeTab)
  if (opts.planPath) {
    void hygieneView.loadPlanFromPath(opts.planPath)
  }
  if (opts.openFilter) {
    filterModal.open()
  }

  // --- Draw Routines ---
  function drawHeader(frame: Frame, rect: Rect): void {
    const [topRow, tabRow, railRow] = split(rect, "rows", [1, 1, 1])
    paint(frame, topRow, HEADER_BG)
    paint(frame, tabRow, { bg: PALETTE.surface, fg: PALETTE.ink })
    paint(frame, railRow, { bg: PALETTE.ground, fg: PALETTE.faint })

    const timeSec = frame.time / 1000
    let x = text(frame, topRow.x + 1, topRow.y, "◆ agentdrive", { ...HEADER_BG, fg: PALETTE.white, bold: true }, topRow)

    if (accounts.length === 0) {
      x = text(frame, x, topRow.y, "  setup required", { ...HEADER_BG, fg: PALETTE.secondary }, topRow)
    } else if (isPooledScope()) {
      x = text(frame, x, topRow.y, `  All Accounts (${accounts.length})`, { ...HEADER_BG, fg: PALETTE.accent, bold: true }, topRow)
    } else {
      const acct = effectiveAccountObj()
      if (acct) {
        x = text(
          frame,
          x,
          topRow.y,
          `  ${acct.name} (${acct.mode} · ${acct.access})`,
          { ...HEADER_BG, fg: acct.access === "rw" ? PALETTE.good : PALETTE.warn, bold: true },
          topRow,
        )
      }
    }

    // Real OS Mount indicator badge (NO synthetic sparkline, NO idle CPU burn!)
    const mounts = countActiveMounts(mountStatus)
    if (mounts.total > 0) {
      const mountTag =
        mounts.nativeCount > 0 && mounts.webdavCount > 0
          ? `● MOUNTED (${mounts.total})`
          : mounts.nativeCount > 0
            ? "● MOUNTED · FP"
            : "● MOUNTED · WebDAV"
      x = text(frame, x + 2, topRow.y, mountTag, { bg: PALETTE.surface, fg: PALETTE.good, bold: true }, topRow)
    } else {
      x = text(frame, x + 2, topRow.y, "○ UNMOUNTED", { bg: PALETTE.surface, fg: PALETTE.muted }, topRow)
    }

    if (busy) {
      x = text(frame, x + 2, topRow.y, `${whiteSpinner(timeSec)} WORKING`, { bg: PALETTE.surface, fg: PALETTE.white, bold: true }, topRow)
    }

    // Real pooled or active account quota bar
    const animQuota = quotaSpring.update(frame)
    let freeBytes = 0
    let limitBytes = 0
    if (isPooledScope()) {
      limitBytes = pooledAuditCache?.data.total_quota_limit ?? accounts.reduce((a, b) => a + Math.max(0, b.quota_limit), 0)
      freeBytes = pooledAuditCache?.data.total_quota_free ?? accounts.reduce((a, b) => a + Math.max(0, b.quota_free), 0)
    } else {
      const acct = effectiveAccountObj()
      if (acct) {
        limitBytes = acct.quota_limit
        freeBytes = acct.quota_free
      }
    }
    if (limitBytes > 0 && topRow.columns - x > 28) {
      const label = ` ${formatBytes(freeBytes)} free / ${formatBytes(limitBytes)} `
      const meterW = Math.min(14, Math.max(8, topRow.columns - x - label.length - 4))
      const startX = topRow.x + topRow.columns - meterW - label.length - 1
      if (startX > x + 2) {
        drawWhiteProgressBar(frame, { x: startX, y: topRow.y, columns: meterW, rows: 1 }, animQuota, {
          bg: PALETTE.surface,
          fillFg: animQuota > 0.85 ? PALETTE.warn : PALETTE.white,
          trackFg: "#27272a",
        })
        text(frame, startX + meterW, topRow.y, label, { bg: PALETTE.surface, fg: PALETTE.secondary }, topRow)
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

    // Spring-gliding stark white active tab underline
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

  function buildInspectMarkdown(m: Extract<NonNullable<ModalState>, { kind: "inspect" }>): string {
    const st = m.stat
    const t = m.target
    const isFolder = st ? st.is_folder : Boolean(t.is_folder || t.mime_type === "application/vnd.google-apps.folder")
    const lines: string[] = [
      `## ${st?.name ?? t.name}`,
      "",
      `- **Account:** \`${st?.account ?? t.account}\``,
      `- **Path:** \`${st?.path ?? t.path}\``,
      `- **Drive ID:** \`${st?.id ?? t.id}\``,
      `- **MIME:** \`${st?.mime_type ?? t.mime_type}\``,
      `- **Size:** **${isFolder ? "<folder>" : formatBytes(st?.size ?? t.size)}**`,
    ]
    if (st?.modified_time ?? t.modified_time) {
      lines.push(`- **Modified:** \`${st?.modified_time ?? t.modified_time}\``)
    }
    if (st?.md5) {
      lines.push(`- **MD5:** \`${st.md5}\``)
    }
    if (st) {
      lines.push(`- **Ownership:** ${st.owned_by_me ? "Owned by me" : "Shared with me"} · **Shared:** ${st.shared ? "Yes" : "No"}`)
    }
    if (st?.web_view_link ?? t.web_view_link) {
      lines.push(`- **Drive Web:** ${st?.web_view_link ?? t.web_view_link}`)
    }
    if (m.loadingStat) {
      lines.push("", "_Fetching metadata via `agentdrive stat`..._")
    }
    if (m.error) {
      lines.push("", `> **Note:** ${m.error}`)
    }
    lines.push("")

    if (m.loadingPreview) {
      lines.push("_Loading bounded text/Doc preview (max 12 KB)..._")
    } else if (m.preview) {
      const p = m.preview
      const hdr = p.exported_from
        ? `_Exported from ${p.exported_from} → ${p.mime_type} (${formatBytes(p.bytes)})_`
        : `_Preview (${formatBytes(p.bytes)}${p.truncated ? ", truncated" : ""}) · ${p.mime_type}_`
      lines.push(hdr, "")
      if (p.mime_type === "text/markdown") {
        lines.push(p.content)
      } else {
        lines.push(safeMarkdownCodeFence(p.content))
      }
    } else if (!isFolder) {
      lines.push("> _Binary or >256 KB file — automatic blob download skipped. Press [f] to reveal in OS mount or [O] to open in Drive Web._")
    }
    return lines.join("\n")
  }

  function drawModalOverlay(frame: Frame): void {
    if (!modal) return
    const m = modal

    if (m.kind === "trash") {
      const w = Math.min(68, Math.max(44, frame.rect.columns - 10))
      const rect = center(frame.rect, w, 8)
      Dialog.Root(
        frame,
        {
          id: "trash-dialog",
          label: "Move to Google Drive Trash",
          open: true,
          title: "Move to Google Drive Trash (Reversible)",
          onOpenChange: (open) => {
            if (!open) modal = null
          },
          keys: (key) => {
            if (key.name === "enter" || (key.name === "char" && key.text.toLowerCase() === "y")) {
              const target = m
              modal = null
              runAsyncAction(`Moving ${target.label} to Drive Trash`, async () => {
                await client.trashAsync(`${target.account}:id:${target.fileID}`)
                return `Moved "${target.label}" to Google Drive Trash (reversible)`
              })
              return true
            }
            return false
          },
        },
        (root) =>
          Dialog.Content(root, rect, (part) => {
            paint(frame, part.rect, MODAL_BG)
            text(
              frame,
              part.rect.x + 1,
              part.rect.y + 1,
              truncate(`Move "${m.label}" (${m.account}:id:${m.fileID}) to Trash?`, Math.max(10, part.rect.columns - 2)),
              WARN,
              part.rect,
            )
            text(frame, part.rect.x + 1, part.rect.y + 3, "This is reversible via Google Drive Trash.", MUTED, part.rect)
            text(frame, part.rect.x + 1, part.rect.y + 4, "Press [Enter / y] to confirm · [Esc] to cancel", ACCENT, part.rect)
          }),
      )
      return
    }

    if (m.kind === "inspect") {
      const w = Math.min(96, Math.max(54, frame.rect.columns - 8))
      const h = Math.min(24, Math.max(12, frame.rect.rows - 4))
      const rect = center(frame.rect, w, h)
      Dialog.Root(
        frame,
        {
          id: "inspect-dialog",
          label: `Inspect ${m.target.name}`,
          open: true,
          title: `Inspect · ${m.target.account}:${m.target.path}`,
          onOpenChange: (open) => {
            if (!open) modal = null
          },
          keys: (key) => {
            if (key.name === "char" && key.alone) {
              if (key.text === "f") {
                revealInMount(m.target.account, m.stat?.path ?? m.target.path)
                return true
              }
              if (key.text === "O") {
                openInDriveWeb(m.target.account, m.target.id, m.target.name, m.stat?.web_view_link ?? m.target.web_view_link)
                return true
              }
              if (key.text === "y") {
                const ref = `${m.target.account}:id:${m.target.id}`
                frame.copy(ref)
                setStatus(`Copied ${ref} to clipboard`)
                return true
              }
            }
            return false
          },
        },
        (root) =>
          Dialog.Content(root, rect, (part) => {
            paint(frame, part.rect, MODAL_BG)
            const [bodyRect, hintRect] = split(part.rect, "rows", [-1, 1])
            if (!mdCache) mdCache = createMarkdown(frame.styles, theme)
            const mdLines = mdCache.lines(buildInspectMarkdown(m), Math.max(16, bodyRect.columns - 2))
            ScrollArea.Root(
              frame,
              {
                id: "inspect-scroll",
                label: "File Preview",
                total: mdLines.length,
                offset: m.offset,
                onOffsetChange: (o) => {
                  if (modal?.kind === "inspect") modal.offset = o
                },
              },
              (sr) =>
                ScrollArea.Viewport(sr, bodyRect, (vp) => {
                  drawLines(frame, vp.rect, mdLines, vp.api.offset())
                }),
            )
            text(
              frame,
              hintRect.x + 1,
              hintRect.y,
              truncate("[↑↓/PgUp/PgDn] scroll · [f] reveal in mount · [O] Drive Web · [y] copy ID · [Esc] close", Math.max(8, hintRect.columns - 2)),
              { bg: PALETTE.surface, fg: PALETTE.accent },
              hintRect,
            )
          }),
      )
      return
    }

    // Command Palette modal
    const w = Math.min(76, Math.max(48, frame.rect.columns - 10))
    const h = Math.min(18, Math.max(10, frame.rect.rows - 6))
    const rect = center(frame.rect, w, h)
    Dialog.Root(
      frame,
      {
        id: "palette-dialog",
        label: "Command Palette",
        open: true,
        title: "Command Palette (type to filter, Enter to run)",
        onOpenChange: (open) => {
          if (!open) modal = null
        },
        keys: (key) => {
          if (key.name === "down" || key.name === "up") {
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
          const [inRow, listRect] = split(part.rect, "rows", [2, -1])
          Input.Root(
            frame,
            {
              id: "palette-input",
              label: "Filter commands",
              placeholder: "Type action (overview, treemap, hygiene, filter, sync, account, setup)...",
              value: m.query,
              onValueChange: (val) => {
                m.query = val
                const filtered = filterPalette(buildPaletteActions(), val)
                m.highlighted = filtered[0]?.id ?? ""
              },
              onSubmit: () => {
                const filtered = filterPalette(buildPaletteActions(), m.query)
                const picked = filtered.find((a) => a.id === m.highlighted) ?? filtered[0]
                modal = null
                picked?.run()
              },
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
                const picked = filtered.find((a) => a.id === v) ?? filtered[0]
                modal = null
                picked?.run()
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
        }),
    )
  }

  function drawFooter(frame: Frame, rect: Rect): void {
    paint(frame, rect, FOOTER_BG)
    const hintsByTab: Record<TabKey, KeyHelpEntry[]> = {
      overview: [
        { action: "", keys: ["a"], description: "acct" },
        { action: "", keys: ["ctrl+f"], description: "filter" },
        { action: "", keys: ["c/t"], description: "spotlight" },
        { action: "", keys: ["v"], description: "preview" },
        { action: "", keys: ["f/O"], description: "mount/web" },
        { action: "", keys: ["r/R"], description: "sync" },
        { action: "", keys: ["h"], description: "hygiene" },
      ],
      treemap: [
        { action: "", keys: ["enter"], description: "drill/view" },
        { action: "", keys: ["bksp"], description: "up" },
        { action: "", keys: ["m"], description: "bytes/items" },
        { action: "", keys: ["s"], description: "sort" },
        { action: "", keys: ["v/f/O"], description: "view/mnt/web" },
        { action: "", keys: ["x"], description: "trash" },
      ],
      hygiene: [
        { action: "", keys: ["←/→/c"], description: "cat" },
        { action: "", keys: ["space"], description: "sel" },
        { action: "", keys: ["g"], description: "plan" },
        { action: "", keys: ["d/e"], description: "dry/apply" },
        { action: "", keys: ["[/]/u"], description: "undo" },
        { action: "", keys: ["v/x"], description: "view/trash" },
      ],
      setup: [
        { action: "", keys: ["↑↓"], description: "select" },
        { action: "", keys: ["enter"], description: "action" },
        { action: "", keys: ["ctrl+f"], description: "filter" },
        { action: "", keys: ["1-4"], description: "tabs" },
        { action: "", keys: ["ctrl+k"], description: "cmds" },
        { action: "", keys: ["ctrl+q"], description: "quit" },
      ],
    }

    const [left, right] = split(rect, "columns", [-1, Math.min(54, Math.floor(rect.columns * 0.44))])
    const helpRect: Rect = { x: left.x + 1, y: left.y, columns: Math.max(1, left.columns - 2), rows: 1 }
    drawHelp(frame, helpRect, hintsByTab[activeTab], { style: FOOTER_BG })
    text(
      frame,
      right.x,
      right.y,
      truncate(statusMessage, Math.max(8, right.columns - 1)),
      statusError ? { ...FOOTER_BG, fg: PALETTE.bad, bold: true } : { ...FOOTER_BG, fg: PALETTE.good, bold: true },
      right,
    )
  }

  function view(frame: Frame): void {
    lastFrame = frame
    redrawHook = () => frame.redraw()
    paint(frame, frame.rect, { bg: PALETTE.ground, fg: PALETTE.ink })

    const [header, body, footer] = split(frame.rect, "rows", [3, -1, 1])
    drawHeader(frame, header)

    switch (activeTab) {
      case "overview":
        overviewView.draw(frame, body)
        break
      case "treemap":
        treemapView.draw(frame, body)
        break
      case "hygiene":
        hygieneView.draw(frame, body)
        break
      case "setup":
        setupStudio.draw(frame, body)
        break
    }

    drawFooter(frame, footer)

    if (pendingFocusID && !modal && !filterModal.isOpen()) {
      if (frame.focus(pendingFocusID)) {
        pendingFocusID = null
      }
    }

    // Draw Filter Modal first, then Inspect/Trash/Palette on top so Inspect stacks cleanly above Filter!
    filterModal.draw(frame)
    drawModalOverlay(frame)

    // Animate ONLY when a visible spinner or active animation is running (zero idle CPU burn!).
    const inspectLoading = modal?.kind === "inspect" && (modal.loadingStat || modal.loadingPreview)
    const foregroundLoading =
      (activeTab === "overview" &&
        (isPooledScope()
          ? !pooledAuditCache && inFlight.has(`pooled:${dataGeneration}`)
          : !auditCache.has(effectiveAccount()) && inFlight.has(`audit:${effectiveAccount()}:${dataGeneration}`))) ||
      (activeTab === "treemap" && !treeCache.has(effectiveAccount()) && inFlight.has(`tree:${effectiveAccount()}:${dataGeneration}`)) ||
      (activeTab === "hygiene" && !auditCache.has(effectiveAccount()) && inFlight.has(`audit:${effectiveAccount()}:${dataGeneration}`))
    const activeWork =
      busy ||
      foregroundLoading ||
      filterModal.isSearching() ||
      inspectLoading ||
      (activeTab === "setup" && setupStudio.hasRunningWork())
    if (activeWork) {
      frame.animate()
    }
  }

  function keys(key: Key, frame: Frame): boolean {
    if (key.ctrl && key.name === "char" && key.text === "q") {
      if (!quitting) {
        quitting = true
        filterModal.cleanup()
        setupStudio.cleanup()
        opts.onExit?.(0)
      }
      return true
    }

    // Global Command Palette & Analytical Filter triggers
    if (key.ctrl && key.name === "char" && key.text === "k") {
      if (filterModal.isOpen()) filterModal.close()
      const actions = buildPaletteActions()
      modal = { kind: "palette", query: "", highlighted: actions[0]?.id ?? "" }
      return true
    }
    if (key.ctrl && key.name === "char" && key.text === "f") {
      modal = null
      if (filterModal.isOpen()) filterModal.close()
      else filterModal.open()
      return true
    }

    // When any dialog/modal is open, let its trap handle keys.
    if (modal || filterModal.isOpen()) return false

    // Delegate to Setup & Health first when active so text inputs aren't hijacked.
    if (activeTab === "setup") {
      if (setupStudio.handleKey(key, frame)) return true
      if (setupStudio.isEditing()) return false
    }

    // Global Ctrl+R sync & Ctrl+A account switcher
    if (key.ctrl && key.name === "char" && key.text === "r") {
      runSync(false, false)
      return true
    }
    if (key.ctrl && key.name === "char" && key.text === "a") {
      cycleAccountScope()
      return true
    }

    // Global single-key navigation & scope shortcuts
    if (key.name === "char" && key.alone) {
      if (key.text === "1") {
        switchTab("overview")
        return true
      }
      if (key.text === "2") {
        switchTab("treemap")
        return true
      }
      if (key.text === "3") {
        switchTab("hygiene")
        return true
      }
      if (key.text === "4") {
        switchTab("setup")
        return true
      }
      if (key.text === "/") {
        filterModal.open()
        return true
      }
      if (key.text === "a") {
        cycleAccountScope()
        return true
      }
    }

    // Tab-specific key handlers
    switch (activeTab) {
      case "overview":
        return overviewView.handleKey(key, frame)
      case "treemap":
        return treemapView.handleKey(key, frame)
      case "hygiene":
        return hygieneView.handleKey(key, frame)
      case "setup":
        return false
    }
  }

  return {
    view,
    keys,
    theme,
    cleanup: async () => {
      filterModal.cleanup()
      setupStudio.cleanup()
    },
  }
}
