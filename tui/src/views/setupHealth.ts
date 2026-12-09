import { existsSync } from "node:fs"
import { dirname } from "node:path"
import {
  type Color,
  type Frame,
  type Key,
  paint,
  type Rect,
  ScrollArea,
  split,
  type StyleInput,
  Table,
  type TableRow,
  text,
  truncate,
  wrap,
} from "tui"
import { drawHairlinePanel, PALETTE, whiteSpinner } from "../anim.ts"
import {
  type AccountSummary,
  type AgentDriveClient,
  type AuthDoctorReport,
  type DoctorCheck,
  formatBytes,
  type MCPProbeResult,
  type MountStatusResponse,
} from "../client.ts"
import { AGENT_SKILLS_INSTALL_CMD, MCP_CLIENT_SNIPPETS, OnboardingStudio } from "../onboarding.ts"
import type { SetupHealthCallbacks, SetupHealthController, SetupSubView } from "./contracts.ts"

const SUB_VIEWS: readonly { id: SetupSubView; label: string; keyHint: string }[] = [
  { id: "wizard", label: "Wizard", keyHint: "F1" },
  { id: "health", label: "Health & Accounts", keyHint: "F2" },
  { id: "mounts", label: "Mounts", keyHint: "F3" },
  { id: "agents", label: "Agents & MCP", keyHint: "F4" },
]

interface MountCommandSnippet {
  id: string
  label: string
  badge: string
  detail: string
  command: string
}

const MACOS_MOUNT_COMMANDS: readonly MountCommandSnippet[] = [
  {
    id: "native-ro",
    label: "Native Finder (Recommended · Read-Only)",
    badge: "zero Developer licence",
    detail: "Mounts directly in Finder Locations (~/Library/CloudStorage) via macOS File Provider.",
    command: "agentdrive mount --all --native",
  },
  {
    id: "native-rw",
    label: "Native Finder (Read-Write)",
    badge: "editable",
    detail: "Enables file edits and uploads through native macOS File Provider.",
    command: "agentdrive mount --all --native --read-write",
  },
  {
    id: "webdav-ro",
    label: "Loopback WebDAV (Read-Only · No Xcode CLT)",
    badge: "zero build",
    detail: "Mounts via macOS mount_webdav over 127.0.0.1 with instant SQLite browsing.",
    command: "agentdrive mount --all --mount-point ~/Drives/agentdrive --open",
  },
  {
    id: "webdav-rw",
    label: "Loopback WebDAV (Read-Write)",
    badge: "editable",
    detail: "Loopback WebDAV mount with write support enabled.",
    command: "agentdrive mount --all --mount-point ~/Drives/agentdrive --read-write --open",
  },
]

const LINUX_MOUNT_COMMANDS: readonly MountCommandSnippet[] = [
  {
    id: "gvfs-ro",
    label: "User-Space GVfs / WebDAV (Read-Only)",
    badge: "recommended",
    detail: "Mounts locally at ~/Drives/agentdrive with zero root or FUSE kernel modules.",
    command: "agentdrive mount --all --mount-point ~/Drives/agentdrive",
  },
  {
    id: "gvfs-rw",
    label: "User-Space GVfs / WebDAV (Read-Write)",
    badge: "editable",
    detail: "Enables writes through the local WebDAV mount point.",
    command: "agentdrive mount --all --mount-point ~/Drives/agentdrive --read-write",
  },
  {
    id: "loopback-ro",
    label: "Loopback WebDAV Server (Read-Only)",
    badge: "headless / gio",
    detail: "Serves http://127.0.0.1:8787 for gio mount, davfs2, or file managers.",
    command: "agentdrive mount --all",
  },
  {
    id: "loopback-rw",
    label: "Loopback WebDAV Server (Read-Write)",
    badge: "editable",
    detail: "Serves read-write loopback WebDAV on http://127.0.0.1:8787.",
    command: "agentdrive mount --all --read-write",
  },
]

const SURFACE_BG: StyleInput = { bg: PALETTE.surface, fg: PALETTE.ink }
const MUTED_BG: StyleInput = { bg: PALETTE.surface, fg: PALETTE.muted }
const WHITE_BOLD: StyleInput = { bg: PALETTE.surface, fg: PALETTE.white, bold: true }

interface HitBox<T> {
  x: number
  y: number
  width: number
  height: number
  value: T
}

interface StyledLine {
  text: string
  style: StyleInput
}

function formatSyncTime(raw?: string): string {
  if (!raw || !raw.trim()) return "never"
  const ts = Date.parse(raw)
  if (!Number.isFinite(ts)) return raw.slice(0, 10)
  const diffSec = Math.max(0, Math.floor((Date.now() - ts) / 1000))
  if (diffSec < 60) return "just now"
  if (diffSec < 3600) return `${Math.floor(diffSec / 60)}m ago`
  if (diffSec < 86400) return `${Math.floor(diffSec / 3600)}h ago`
  if (diffSec < 86400 * 30) return `${Math.floor(diffSec / 86400)}d ago`
  return raw.slice(0, 10)
}

function formatQuotaSummary(a: AccountSummary): string {
  const driveUsed = a.quota_drive_usage ?? a.quota_usage
  const trashUsed = a.quota_trash_usage ?? 0
  const limitLabel = a.quota_limit > 0 ? formatBytes(a.quota_limit) : "mock"
  return `${formatBytes(driveUsed)} / ${formatBytes(trashUsed)} / ${limitLabel}`
}

function checkStatusGlyph(status: string): { glyph: string; color: Color } {
  if (status === "ok") return { glyph: "✓", color: PALETTE.good }
  if (status === "warn") return { glyph: "▲", color: PALETTE.warn }
  return { glyph: "✗", color: PALETTE.bad }
}

function buildDoctorLines(checks: readonly DoctorCheck[], width: number): StyledLine[] {
  const safeW = Math.max(16, width)
  const out: StyledLine[] = []
  for (const c of checks) {
    const { glyph, color } = checkStatusGlyph(c.status)
    out.push({
      text: truncate(`${glyph} ${c.item}`, safeW),
      style: { bg: PALETTE.surface, fg: color, bold: true },
    })
    const detail = (c.detail ?? "").trim()
    if (detail) {
      for (const ln of wrap(detail, Math.max(12, safeW - 3))) {
        out.push({
          text: `   ${ln}`,
          style: { bg: PALETTE.surface, fg: c.status === "ok" ? PALETTE.secondary : PALETTE.ink },
        })
      }
    }
  }
  return out
}

export function createSetupHealthStudio(
  client: AgentDriveClient,
  callbacks: SetupHealthCallbacks,
): SetupHealthController {
  const isDarwin = process.platform === "darwin"
  let isActive = false
  let disposed = false
  let lastFrame: Frame | null = null

  const triggerRedraw = () => {
    if (!disposed) lastFrame?.redraw()
  }

  let activeSubView: SetupSubView = callbacks.getAccounts().length === 0 ? "wizard" : "health"
  let explicitSubView = false

  // Health & Accounts state
  let doctorReport: AuthDoctorReport | null = null
  let doctorLoading = false
  let doctorVerifying = false
  let doctorError = ""
  let selectedAccountName = callbacks.getActiveAccount() || callbacks.getAccounts()[0]?.name || ""
  let confirmRemoveAccount: string | null = null
  let accountActionBusy = false

  // Mounts state (external status only — zero child mount processes)
  let mountStatus: MountStatusResponse | null = callbacks.getMountStatus()
  let mountLoading = false
  let mountError = ""
  let selectedMountCmdIdx = 0
  let confirmNativeRemove = false
  let mountCmdHits: HitBox<number>[] = []

  // Agents & MCP state
  let mcpProbe: MCPProbeResult | null = null
  let mcpProbing = false
  let selectedMcpIdx = 0
  let mcpClientHits: HitBox<number>[] = []

  // Top sub-navigation clickable hitboxes
  let subNavHits: HitBox<SetupSubView>[] = []

  const onboarding = new OnboardingStudio(
    client,
    {
      onStatus: (msg, isErr) => callbacks.setStatus(msg, Boolean(isErr)),
      onAccountsChanged: (preferredAccount) => {
        void Promise.resolve(callbacks.onAccountsChanged(preferredAccount)).finally(() => {
          if (!disposed) {
            void refreshDoctor(false)
            triggerRedraw()
          }
        })
      },
      onEnterWorkspace: () => callbacks.onOpenOverview(),
      onRedraw: triggerRedraw,
      getAccounts: callbacks.getAccounts,
      onLaunchDemo: () => callbacks.onLaunchDemo(),
      onCopy: (label, content) => callbacks.onCopy(label, content),
    },
    callbacks.scanDir,
  )

  function syncSelectedAccount(): AccountSummary | undefined {
    const accounts = callbacks.getAccounts()
    if (accounts.length === 0) {
      selectedAccountName = ""
      return undefined
    }
    const existing = accounts.find((a) => a.name === selectedAccountName)
    if (existing) return existing
    const active = accounts.find((a) => a.name === callbacks.getActiveAccount())
    const fallback = active ?? accounts[0]!
    selectedAccountName = fallback.name
    return fallback
  }

  async function refreshDoctor(verify: boolean): Promise<void> {
    if (disposed) return
    if (verify ? doctorVerifying : doctorLoading) return
    if (verify) {
      doctorVerifying = true
      callbacks.setStatus("Verifying live OAuth tokens via auth doctor --verify...")
    } else {
      doctorLoading = true
    }
    doctorError = ""
    triggerRedraw()
    try {
      const report = await client.authDoctorAsync(verify)
      if (disposed) return
      doctorReport = report
      if (verify) {
        const issues = (report.checks ?? []).filter((c) => c.status !== "ok").length
        callbacks.setStatus(
          issues === 0
            ? "Live token verification passed · all checks healthy"
            : `Live verification finished · ${issues} warning/error check(s) found`,
          issues > 0,
        )
      }
    } catch (err) {
      if (disposed) return
      doctorError = (err as Error).message
      callbacks.setStatus(`auth doctor failed: ${doctorError}`, true)
    } finally {
      doctorLoading = false
      doctorVerifying = false
      triggerRedraw()
    }
  }

  async function refreshMounts(): Promise<void> {
    if (disposed || mountLoading) return
    mountLoading = true
    mountError = ""
    triggerRedraw()
    try {
      const status = await client.mountStatusAsync()
      if (disposed) return
      mountStatus = status
      callbacks.onMountStatusChanged(status)
    } catch (err) {
      if (disposed) return
      mountError = (err as Error).message
      callbacks.setStatus(`Mount status check failed: ${mountError}`, true)
    } finally {
      mountLoading = false
      triggerRedraw()
    }
  }

  async function runMCPProbe(): Promise<void> {
    if (disposed || mcpProbing) return
    mcpProbing = true
    callbacks.setStatus("Probing agentdrive MCP stdio server...")
    triggerRedraw()
    try {
      const res = await client.probeMCPAsync()
      if (disposed) return
      mcpProbe = res
      if (res.ok) {
        callbacks.setStatus(`MCP ready · ${res.serverName || "agentdrive"} (${res.toolCount} tools)`)
      } else {
        callbacks.setStatus(`MCP probe failed: ${res.error || "unknown error"}`, true)
      }
    } catch (err) {
      if (disposed) return
      mcpProbe = { ok: false, toolCount: 0, error: (err as Error).message }
      callbacks.setStatus(`MCP probe failed: ${(err as Error).message}`, true)
    } finally {
      mcpProbing = false
      triggerRedraw()
    }
  }

  function refreshCurrentSubView(): void {
    if (activeSubView === "wizard") {
      void onboarding.refreshScanAsync()
    } else if (activeSubView === "health") {
      void refreshDoctor(false)
    } else if (activeSubView === "mounts") {
      void refreshMounts()
    } else if (activeSubView === "agents") {
      void refreshDoctor(false)
      void runMCPProbe()
    }
  }

  function switchSubView(next: SetupSubView, markExplicit = true): void {
    activeSubView = next
    if (markExplicit) explicitSubView = true
    confirmRemoveAccount = null
    confirmNativeRemove = false
    onboarding.setActive(isActive && next === "wizard")
    if (next === "health") {
      void refreshDoctor(false)
    } else if (next === "mounts") {
      mountStatus = callbacks.getMountStatus() ?? mountStatus
      void refreshMounts()
    } else if (next === "agents") {
      if (!doctorReport && !doctorLoading) void refreshDoctor(false)
      if (!mcpProbe && !mcpProbing) void runMCPProbe()
    } else if (next === "wizard") {
      onboarding.refreshScanSync()
    }
    triggerRedraw()
  }

  function cycleSubView(delta: number): void {
    const idx = SUB_VIEWS.findIndex((s) => s.id === activeSubView)
    const nextIdx = (idx + delta + SUB_VIEWS.length) % SUB_VIEWS.length
    const target = SUB_VIEWS[nextIdx]
    if (target) switchSubView(target.id, true)
  }

  function revealActiveMount(): void {
    const latest = mountStatus ?? callbacks.getMountStatus()
    const activeAcct = callbacks.getActiveAccount()
    let targetPath: string | null = null

    if (latest?.native_file_provider?.domains && latest.native_file_provider.domains.length > 0) {
      const domains = latest.native_file_provider.domains
      const preferred =
        domains.find((d) => (d.id === activeAcct || d.display_name === activeAcct) && d.url && existsSync(d.url)) ??
        domains.find((d) => d.url && existsSync(d.url))
      if (preferred?.url) {
        targetPath = preferred.url
      } else if (latest.native_file_provider.cloud_storage_dir && existsSync(latest.native_file_provider.cloud_storage_dir)) {
        targetPath = latest.native_file_provider.cloud_storage_dir
      }
    }

    if (!targetPath && latest?.webdav_mounts && latest.webdav_mounts.length > 0) {
      const firstMount = latest.webdav_mounts[0]
      if (firstMount?.mount_point) {
        targetPath = firstMount.mount_point
      }
    }

    if (!targetPath) {
      callbacks.setStatus(
        "No active mount detected — press [c] to copy a mount command and run it in a terminal first",
        true,
      )
      return
    }

    const opened = client.openExternal(targetPath)
    if (opened) {
      callbacks.setStatus(
        isDarwin ? `Opened ${targetPath} in Finder` : `Opened ${targetPath} in file manager`,
      )
    } else {
      callbacks.setStatus(`No desktop display; active mount is at ${targetPath}`, true)
    }
  }

  async function runAccountMutation(label: string, fn: () => Promise<string>, preferredAccount?: string): Promise<void> {
    if (disposed) return
    if (accountActionBusy) {
      callbacks.setStatus("Account update already in progress — please wait a moment", true)
      return
    }
    accountActionBusy = true
    callbacks.setStatus(`${label}...`)
    triggerRedraw()
    let succeeded = false
    try {
      const doneMsg = await fn()
      if (disposed) return
      await Promise.resolve(callbacks.onAccountsChanged(preferredAccount))
      callbacks.setStatus(doneMsg)
      succeeded = true
    } catch (err) {
      if (!disposed) {
        callbacks.setStatus(`${label} failed: ${(err as Error).message}`, true)
      }
    } finally {
      accountActionBusy = false
      triggerRedraw()
    }
    if (succeeded && !disposed) {
      void refreshDoctor(false)
    }
  }

  function selectedAccountHasDoctorIssue(accountName: string): boolean {
    const check = (doctorReport?.checks ?? []).find((c) => c.item === `account:${accountName}`)
    return Boolean(check && check.status !== "ok")
  }

  // --- Drawing helpers ---

  function drawSubNav(frame: Frame, rect: Rect): void {
    paint(frame, rect, { bg: PALETTE.surface, fg: PALETTE.ink })
    subNavHits = []
    let x = rect.x + 1
    for (const item of SUB_VIEWS) {
      const active = item.id === activeSubView
      const label = ` ${item.keyHint} ${item.label} `
      const style: StyleInput = active
        ? { bg: PALETTE.white, fg: "#000000", bold: true }
        : { bg: PALETTE.raised, fg: PALETTE.secondary }
      const startX = x
      x = text(frame, x, rect.y, label, style, rect)
      subNavHits.push({ x: startX, y: rect.y, width: Math.max(0, x - startX), height: 1, value: item.id })
      x += 1
    }

    const hint = "[[ / ]] / [g] switch"
    if (rect.columns - (x - rect.x) > hint.length + 2) {
      text(frame, rect.x + rect.columns - hint.length - 1, rect.y, hint, MUTED_BG, rect)
    }
  }

  function drawHealthSubView(frame: Frame, rect: Rect, timeSec: number): void {
    const [leftPane, rightPane] = split(rect, "columns", [Math.max(40, Math.floor(rect.columns * 0.48)), -1], 1)

    // Left Pane: Live auth doctor diagnostics
    const doctorBadge = doctorVerifying
      ? `${whiteSpinner(timeSec)} verifying`
      : doctorLoading
        ? `${whiteSpinner(timeSec)} checking`
        : doctorReport?.verified
          ? "verified live"
          : "[r] refresh · [v] verify"

    const docInner = drawHairlinePanel(frame, leftPane, {
      title: "Health Diagnostics",
      badge: doctorBadge,
    })

    const [metaRect, checksRect, docFootRect] = split(docInner, "rows", [6, -1, 2])
    const mw = Math.max(12, metaRect.columns - 2)

    if (doctorReport) {
      let mx = metaRect.x + 1
      mx = text(frame, mx, metaRect.y, truncate(`CLI ${doctorReport.cli_version || "dev"}`, Math.max(12, mw - 20)) + "  ", WHITE_BOLD, metaRect)
      text(
        frame,
        mx,
        metaRect.y,
        doctorReport.on_path ? " ✓ ON PATH " : " ✗ NOT ON PATH ",
        doctorReport.on_path
          ? { bg: PALETTE.raised, fg: PALETTE.good, bold: true }
          : { bg: PALETTE.raised, fg: PALETTE.bad, bold: true },
        metaRect,
      )
      let bx = metaRect.x + 1
      if (isDarwin) {
        bx = text(
          frame,
          bx,
          metaRect.y + 1,
          doctorReport.native_fp_installed ? " Native FP ✓ " : " Native FP ○ ",
          { bg: PALETTE.raised, fg: doctorReport.native_fp_installed ? PALETTE.good : PALETTE.muted },
          metaRect,
        ) + 1
      }
      if (doctorReport.mock_mode) {
        bx = text(frame, bx, metaRect.y + 1, " MOCK MODE ", { bg: PALETTE.raised, fg: PALETTE.warn, bold: true }, metaRect) + 1
      }
      text(
        frame,
        bx,
        metaRect.y + 1,
        doctorReport.verified ? " tokens verified live " : " local check ([v] verify) ",
        { bg: PALETTE.surface, fg: doctorReport.verified ? PALETTE.good : PALETTE.muted },
        metaRect,
      )
      text(frame, metaRect.x + 1, metaRect.y + 2, truncate(`Binary: ${doctorReport.binary_path || "-"}`, mw), MUTED_BG, metaRect)
      text(frame, metaRect.x + 1, metaRect.y + 3, truncate(`Config: ${doctorReport.config_dir || "-"}`, mw), MUTED_BG, metaRect)
      text(frame, metaRect.x + 1, metaRect.y + 4, truncate(`Index:  ${doctorReport.index_db || "-"}`, mw), MUTED_BG, metaRect)
    } else if (doctorLoading || doctorVerifying) {
      text(
        frame,
        metaRect.x + 1,
        metaRect.y + 1,
        truncate(`${whiteSpinner(timeSec)} Running agentdrive auth doctor...`, mw),
        WHITE_BOLD,
        metaRect,
      )
    } else if (doctorError) {
      text(
        frame,
        metaRect.x + 1,
        metaRect.y + 1,
        truncate(`✗ ${doctorError}`, mw),
        { bg: PALETTE.surface, fg: PALETTE.bad, bold: true },
        metaRect,
      )
    } else {
      text(frame, metaRect.x + 1, metaRect.y + 1, "Press [r] to run diagnostics.", MUTED_BG, metaRect)
    }

    const checks = doctorReport?.checks ?? []
    const styledLines = buildDoctorLines(checks, Math.max(16, checksRect.columns - 2))
    if (styledLines.length > 0) {
      ScrollArea.Root(
        frame,
        {
          id: "setup-doctor-checks",
          label: "Doctor Checks",
          total: styledLines.length,
        },
        (root) => {
          ScrollArea.Viewport(root, checksRect, (vp) => {
            const offset = vp.api.offset()
            for (let row = 0; row < vp.rect.rows && offset + row < styledLines.length; row++) {
              const item = styledLines[offset + row]!
              text(frame, vp.rect.x + 1, vp.rect.y + row, truncate(item.text, Math.max(4, vp.rect.columns - 1)), item.style, vp.rect)
            }
          })
        },
      )
    } else if (!doctorLoading && !doctorVerifying && !doctorError) {
      text(frame, checksRect.x + 1, checksRect.y, "No diagnostic checks reported yet.", MUTED_BG, checksRect)
    }

    text(
      frame,
      docFootRect.x + 1,
      docFootRect.y + (docFootRect.rows >= 2 ? 1 : 0),
      truncate("[r] Refresh  [v] Verify tokens (--verify)  [w] Wizard", Math.max(8, docFootRect.columns - 2)),
      { bg: PALETTE.surface, fg: PALETTE.secondary },
      docFootRect,
    )

    // Right Pane: Interactive Account Manager
    const accounts = callbacks.getAccounts()
    const selectedAcct = syncSelectedAccount()
    const acctInner = drawHairlinePanel(frame, rightPane, {
      title: "Account Manager",
      badge: accountActionBusy ? `${whiteSpinner(timeSec)} working` : `${accounts.length} connected`,
      focused: true,
    })

    const confirmRows = confirmRemoveAccount ? 3 : 0
    const parts = split(acctInner, "rows", confirmRows > 0 ? [-1, 4, confirmRows, 2] : [-1, 4, 2])
    const tableRect = parts[0]!
    const detailRect = parts[1]!
    const confirmRect = confirmRows > 0 ? parts[2]! : null
    const footRect = confirmRows > 0 ? parts[3]! : parts[2]!

    if (accounts.length === 0) {
      text(frame, tableRect.x + 1, tableRect.y + 1, "No Google Drive accounts connected yet.", WHITE_BOLD, tableRect)
      text(
        frame,
        tableRect.x + 1,
        tableRect.y + 3,
        truncate("Press [w] for Guided Onboarding or [a] to connect an account.", Math.max(8, tableRect.columns - 2)),
        MUTED_BG,
        tableRect,
      )
    } else {
      const rows: TableRow[] = accounts.map((a) => ({
        value: a.name,
        cells: [
          a.default ? "*" : "",
          a.name,
          a.mode,
          a.access,
          String(a.indexed_files),
          formatQuotaSummary(a),
          formatSyncTime(a.last_sync_at),
        ],
      }))
      Table.Root(
        frame,
        {
          id: "setup-accounts-table",
          label: "Connected Accounts",
          autoFocus: true,
          typeahead: false,
          spaceSelects: false,
          columns: [
            { label: "*", width: 2 },
            { label: "Account", width: 10 },
            { label: "Mode", width: 10 },
            { label: "RW", width: 3 },
            { label: "Files", width: 5, align: "right" },
            { label: "Drive / Trash / Limit" },
            { label: "Sync", width: 8, align: "right" },
          ],
          rows,
          highlighted: selectedAccountName,
          onHighlight: (val) => {
            selectedAccountName = val
          },
          onValueChange: (val) => {
            selectedAccountName = val
          },
        },
        (root) => Table.Content(root, tableRect),
      )
    }

    // Selected account detail strip
    paint(frame, detailRect, { bg: PALETTE.raised, fg: PALETTE.ink })
    const dw = Math.max(10, detailRect.columns - 2)
    if (selectedAcct) {
      const role = selectedAcct.default ? "DEFAULT" : "secondary"
      text(
        frame,
        detailRect.x + 1,
        detailRect.y,
        truncate(`◆ ${selectedAcct.name} (${role}) · ${selectedAcct.email || "no email"}`, dw),
        { bg: PALETTE.raised, fg: PALETTE.white, bold: true },
        detailRect,
      )
      text(
        frame,
        detailRect.x + 1,
        detailRect.y + 1,
        truncate(
          `mode=${selectedAcct.mode}  access=${selectedAcct.access}  client=${selectedAcct.client_name || "-"}  root=${selectedAcct.root_folder_name || "My Drive"}`,
          dw,
        ),
        { bg: PALETTE.raised, fg: PALETTE.secondary },
        detailRect,
      )
      const driveU = formatBytes(selectedAcct.quota_drive_usage ?? selectedAcct.quota_usage)
      const trashU = formatBytes(selectedAcct.quota_trash_usage ?? 0)
      const freeU = selectedAcct.quota_limit > 0 ? formatBytes(selectedAcct.quota_free) : "mock"
      const limitU = selectedAcct.quota_limit > 0 ? formatBytes(selectedAcct.quota_limit) : "mock"
      text(
        frame,
        detailRect.x + 1,
        detailRect.y + 2,
        truncate(`Drive: ${driveU} · Trash: ${trashU} · Free: ${freeU} / ${limitU}`, dw),
        { bg: PALETTE.raised, fg: PALETTE.good },
        detailRect,
      )
      text(
        frame,
        detailRect.x + 1,
        detailRect.y + 3,
        truncate(`Last sync: ${selectedAcct.last_sync_at || "not synced yet"}`, dw),
        { bg: PALETTE.raised, fg: PALETTE.muted },
        detailRect,
      )
    } else {
      text(frame, detailRect.x + 1, detailRect.y + 1, "Select an account to manage default, access, re-auth, or removal.", { bg: PALETTE.raised, fg: PALETTE.muted }, detailRect)
    }

    // Inline 2-step removal confirmation
    if (confirmRemoveAccount && confirmRect) {
      paint(frame, confirmRect, { bg: "#261214", fg: PALETTE.white })
      const cw = Math.max(10, confirmRect.columns - 2)
      text(
        frame,
        confirmRect.x + 1,
        confirmRect.y,
        truncate(`▲ Confirm removing account "${confirmRemoveAccount}"`, cw),
        { bg: "#261214", fg: PALETTE.bad, bold: true },
        confirmRect,
      )
      text(
        frame,
        confirmRect.x + 1,
        confirmRect.y + 1,
        truncate(`Press [y] to confirm removing ${confirmRemoveAccount} and purging its SQLite index, [Esc] to cancel`, cw),
        { bg: "#261214", fg: PALETTE.white },
        confirmRect,
      )
    }

    text(
      frame,
      footRect.x + 1,
      footRect.y + (footRect.rows >= 2 ? 1 : 0),
      truncate("[d] Default  [t] rw/ro  [a] Add  [L] Re-auth  [x] Remove", Math.max(8, footRect.columns - 2)),
      { bg: PALETTE.surface, fg: PALETTE.white },
      footRect,
    )
  }

  function drawMountsSubView(frame: Frame, rect: Rect, timeSec: number): void {
    const [leftPane, rightPane] = split(rect, "columns", [-1, Math.min(62, Math.floor(rect.columns * 0.52))], 1)
    const status = mountStatus ?? callbacks.getMountStatus()
    const osName = status?.os || process.platform
    const osBadge = osName === "darwin" ? "macOS" : osName === "linux" ? "Linux" : osName

    // Left Pane: Live external OS mount status
    const statusInner = drawHairlinePanel(frame, leftPane, {
      title: "Live OS Mount Status (External)",
      badge: mountLoading ? `${whiteSpinner(timeSec)} scanning` : osBadge,
    })

    const confirmRows = confirmNativeRemove ? 3 : 0
    const parts = split(statusInner, "rows", confirmRows > 0 ? [-1, confirmRows, 2] : [-1, 2])
    const bodyRect = parts[0]!
    const confirmRect = confirmRows > 0 ? parts[1]! : null
    const footRect = confirmRows > 0 ? parts[2]! : parts[1]!
    const bw = Math.max(12, bodyRect.columns - 2)
    let y = bodyRect.y

    if (mountError) {
      text(frame, bodyRect.x + 1, y++, truncate(`✗ ${mountError}`, bw), { bg: PALETTE.surface, fg: PALETTE.bad, bold: true }, bodyRect)
      y++
    }

    // macOS Native File Provider section
    const native = status?.native_file_provider
    if (native?.supported || isDarwin) {
      text(frame, bodyRect.x + 1, y++, truncate("◆ macOS Native File Provider", bw), WHITE_BOLD, bodyRect)
      const installed = Boolean(native?.installed)
      text(
        frame,
        bodyRect.x + 3,
        y++,
        truncate(
          installed
            ? `✓ Installed · ${native?.app_path || "~/Applications/AgentDrive.app"}`
            : `○ Not installed yet (${native?.app_path || "~/Applications/AgentDrive.app"})`,
          bw - 2,
        ),
        { bg: PALETTE.surface, fg: installed ? PALETTE.good : PALETTE.muted },
        bodyRect,
      )
      if (y < bodyRect.y + bodyRect.rows) {
        text(
          frame,
          bodyRect.x + 3,
          y++,
          truncate(`CloudStorage: ${native?.cloud_storage_dir || "~/Library/CloudStorage"}`, bw - 2),
          MUTED_BG,
          bodyRect,
        )
      }
      if (native?.error && y < bodyRect.y + bodyRect.rows) {
        text(frame, bodyRect.x + 3, y++, truncate(`▲ ${native.error}`, bw - 2), { bg: PALETTE.surface, fg: PALETTE.warn }, bodyRect)
      }

      const domains = native?.domains ?? []
      if (domains.length === 0) {
        if (y < bodyRect.y + bodyRect.rows) {
          text(frame, bodyRect.x + 3, y++, truncate("No File Provider domains registered.", bw - 2), MUTED_BG, bodyRect)
        }
      } else {
        for (const d of domains) {
          if (y >= bodyRect.y + bodyRect.rows - 4) break
          const healthy = Boolean(d.user_enabled) && !d.is_disconnected
          const stateStr = `${d.user_enabled ? "enabled" : "disabled"}${d.is_disconnected ? " · disconnected" : ""}`
          text(
            frame,
            bodyRect.x + 3,
            y++,
            truncate(`${healthy ? "●" : "▲"} ${d.display_name || d.id}  [${stateStr}]`, bw - 2),
            { bg: PALETTE.surface, fg: healthy ? PALETTE.good : PALETTE.warn, bold: healthy },
            bodyRect,
          )
          if (d.url && y < bodyRect.y + bodyRect.rows - 3) {
            text(frame, bodyRect.x + 5, y++, truncate(d.url, bw - 4), { bg: PALETTE.surface, fg: PALETTE.accent }, bodyRect)
          }
        }
      }

      if (y + 2 < bodyRect.y + bodyRect.rows) {
        y++
        const guideLines = wrap(
          "1-time macOS setup: System Settings -> General -> Login Items & Extensions -> File Providers -> AgentDrive ON ([o] open).",
          bw - 2,
        )
        for (const ln of guideLines) {
          if (y >= bodyRect.y + bodyRect.rows - 2) break
          text(frame, bodyRect.x + 3, y++, ln, { bg: PALETTE.surface, fg: PALETTE.secondary }, bodyRect)
        }
      }
      y++
    }

    // Active WebDAV Mounts section
    if (y < bodyRect.y + bodyRect.rows) {
      text(frame, bodyRect.x + 1, y++, truncate("◆ Active WebDAV Mounts", bw), WHITE_BOLD, bodyRect)
      const webdavs = status?.webdav_mounts ?? []
      if (webdavs.length === 0) {
        if (y < bodyRect.y + bodyRect.rows) {
          text(frame, bodyRect.x + 3, y++, truncate("No active WebDAV mount detected.", bw - 2), MUTED_BG, bodyRect)
        }
      } else {
        for (const m of webdavs) {
          if (y >= bodyRect.y + bodyRect.rows) break
          text(
            frame,
            bodyRect.x + 3,
            y++,
            truncate(`● ${m.mount_point}`, bw - 2),
            { bg: PALETTE.surface, fg: PALETTE.good, bold: true },
            bodyRect,
          )
          if (y < bodyRect.y + bodyRect.rows) {
            text(
              frame,
              bodyRect.x + 5,
              y++,
              truncate(`source=${m.source}  fs=${m.fs_type}`, bw - 4),
              MUTED_BG,
              bodyRect,
            )
          }
        }
      }
    }

    if (confirmNativeRemove && confirmRect) {
      paint(frame, confirmRect, { bg: "#261214", fg: PALETTE.white })
      const cw = Math.max(10, confirmRect.columns - 2)
      text(
        frame,
        confirmRect.x + 1,
        confirmRect.y,
        truncate("▲ Unregister all macOS File Provider domains?", cw),
        { bg: "#261214", fg: PALETTE.bad, bold: true },
        confirmRect,
      )
      text(
        frame,
        confirmRect.x + 1,
        confirmRect.y + 1,
        truncate("Press [y] to confirm `agentdrive mount native-remove --all`, [Esc] to cancel", cw),
        { bg: "#261214", fg: PALETTE.white },
        confirmRect,
      )
    }

    const leftFoot = isDarwin
      ? "[r] Refresh  [f] Finder  [o] Settings  [R] Unregister FP"
      : "[r] Refresh  [f] Open File Manager"
    text(
      frame,
      footRect.x + 1,
      footRect.y + (footRect.rows >= 2 ? 1 : 0),
      truncate(leftFoot, Math.max(8, footRect.columns - 2)),
      { bg: PALETTE.surface, fg: PALETTE.white },
      footRect,
    )

    // Right Pane: Copyable OS-tailored Mount Commands & Guide
    const cmds = isDarwin ? MACOS_MOUNT_COMMANDS : LINUX_MOUNT_COMMANDS
    selectedMountCmdIdx = Math.max(0, Math.min(selectedMountCmdIdx, cmds.length - 1))

    const cmdInner = drawHairlinePanel(frame, rightPane, {
      title: `${isDarwin ? "macOS" : "Linux"} Mount Commands`,
      badge: "[↑/↓] select · [c] copy",
      focused: true,
    })
    const [cmdListRect, cmdNoteRect] = split(cmdInner, "rows", [-1, 3])
    const cw = Math.max(12, cmdListRect.columns - 2)
    mountCmdHits = []
    let cy = cmdListRect.y
    for (let i = 0; i < cmds.length; i++) {
      const item = cmds[i]!
      const selected = i === selectedMountCmdIdx
      const bg = selected ? PALETTE.raised : PALETTE.surface
      const rowsAvail = cmdListRect.y + cmdListRect.rows - cy
      if (rowsAvail < 2) break
      const cardRows = Math.min(rowsAvail >= 4 ? 4 : 3, rowsAvail)
      paint(frame, { x: cmdListRect.x, y: cy, columns: cmdListRect.columns, rows: cardRows }, { bg, fg: PALETTE.ink })
      const startY = cy
      text(
        frame,
        cmdListRect.x + 1,
        cy++,
        truncate(`${selected ? "▸ " : "  "}${item.label}  [${item.badge}]`, cw),
        { bg, fg: selected ? PALETTE.white : PALETTE.secondary, bold: selected },
        cmdListRect,
      )
      text(
        frame,
        cmdListRect.x + 3,
        cy++,
        truncate(item.command, cw - 2),
        { bg, fg: selected ? PALETTE.accent : PALETTE.ink, bold: selected },
        cmdListRect,
      )
      if (cardRows >= 3 && cy < cmdListRect.y + cmdListRect.rows) {
        text(
          frame,
          cmdListRect.x + 3,
          cy++,
          truncate(item.detail, cw - 2),
          { bg, fg: PALETTE.muted },
          cmdListRect,
        )
      }
      mountCmdHits.push({ x: cmdListRect.x, y: startY, width: cmdListRect.columns, height: cy - startY, value: i })
      if (cardRows >= 4 && cy < cmdListRect.y + cmdListRect.rows) {
        cy++
      }
    }

    paint(frame, cmdNoteRect, { bg: PALETTE.raised, fg: PALETTE.ink })
    const nw = Math.max(10, cmdNoteRect.columns - 2)
    text(
      frame,
      cmdNoteRect.x + 1,
      cmdNoteRect.y,
      truncate("Run mounts in a separate terminal (or tmux) so quitting the TUI never unmounts Drive.", nw),
      { bg: PALETTE.raised, fg: PALETTE.secondary },
      cmdNoteRect,
    )
    text(
      frame,
      cmdNoteRect.x + 1,
      cmdNoteRect.y + 1,
      truncate("[c] Copy command   [↑/↓] Choose RO / --read-write", nw),
      { bg: PALETTE.raised, fg: PALETTE.white, bold: true },
      cmdNoteRect,
    )
  }

  function drawAgentsSubView(frame: Frame, rect: Rect, timeSec: number): void {
    const [leftPane, rightPane] = split(rect, "columns", [Math.max(40, Math.floor(rect.columns * 0.45)), -1], 1)

    // Left Pane: Live Readiness Probe (PATH + MCP stdio + Agent Skills)
    const probeInner = drawHairlinePanel(frame, leftPane, {
      title: "MCP & Skills Readiness",
      badge: mcpProbing ? `${whiteSpinner(timeSec)} probing` : "[p] probe · [s] skills",
    })
    const [probeBody, probeFoot] = split(probeInner, "rows", [-1, 2])
    const pw = Math.max(12, probeBody.columns - 2)
    let y = probeBody.y

    // 1. PATH status
    text(frame, probeBody.x + 1, y++, truncate("◆ 1. CLI Binary on PATH", pw), WHITE_BOLD, probeBody)
    if (doctorReport) {
      if (doctorReport.on_path) {
        text(
          frame,
          probeBody.x + 3,
          y++,
          truncate(`✓ ON PATH · ${doctorReport.binary_path}`, pw - 2),
          { bg: PALETTE.surface, fg: PALETTE.good, bold: true },
          probeBody,
        )
      } else {
        for (const ln of wrap("✗ NOT ON PATH — MCP clients require `agentdrive` on PATH.", Math.max(12, pw - 2))) {
          if (y >= probeBody.y + probeBody.rows) break
          text(frame, probeBody.x + 3, y++, ln, { bg: PALETTE.surface, fg: PALETTE.bad, bold: true }, probeBody)
        }
        const binDir = doctorReport.binary_path ? dirname(doctorReport.binary_path) : "/usr/local/bin"
        const fixCmd = `Fix: export PATH="${binDir}:$PATH"`
        for (const ln of wrap(fixCmd, Math.max(12, pw - 2))) {
          if (y >= probeBody.y + probeBody.rows) break
          text(frame, probeBody.x + 3, y++, ln, { bg: PALETTE.surface, fg: PALETTE.warn }, probeBody)
        }
      }
    } else if (doctorLoading) {
      text(frame, probeBody.x + 3, y++, `${whiteSpinner(timeSec)} Checking PATH...`, MUTED_BG, probeBody)
    } else {
      text(frame, probeBody.x + 3, y++, "Press [p] to inspect PATH & MCP readiness.", MUTED_BG, probeBody)
    }
    y++

    // 2. Live MCP Server Probe
    if (y < probeBody.y + probeBody.rows) {
      text(frame, probeBody.x + 1, y++, truncate("◆ 2. Live MCP Stdio Server Probe", pw), WHITE_BOLD, probeBody)
      if (mcpProbing) {
        text(
          frame,
          probeBody.x + 3,
          y++,
          truncate(`${whiteSpinner(timeSec)} Handshaking initialize + tools/list via stdio...`, pw - 2),
          { bg: PALETTE.surface, fg: PALETTE.white },
          probeBody,
        )
      } else if (mcpProbe?.ok) {
        const ver = mcpProbe.serverVersion ? mcpProbe.serverVersion : ""
        const readyLine = `✓ READY — ${mcpProbe.serverName || "agentdrive"} · ${mcpProbe.toolCount} stdio tools`
        text(
          frame,
          probeBody.x + 3,
          y++,
          truncate(readyLine, pw - 2),
          { bg: PALETTE.surface, fg: PALETTE.good, bold: true },
          probeBody,
        )
        if (ver && y < probeBody.y + probeBody.rows) {
          text(
            frame,
            probeBody.x + 5,
            y++,
            truncate(`version: ${ver}`, pw - 4),
            MUTED_BG,
            probeBody,
          )
        }
      } else if (mcpProbe && !mcpProbe.ok) {
        for (const ln of wrap(`✗ PROBE FAILED — ${mcpProbe.error || "Unknown error"}`, Math.max(12, pw - 2))) {
          if (y >= probeBody.y + probeBody.rows) break
          text(frame, probeBody.x + 3, y++, ln, { bg: PALETTE.surface, fg: PALETTE.bad, bold: true }, probeBody)
        }
      } else {
        text(frame, probeBody.x + 3, y++, "Press [p] to run a live stdio MCP handshake.", MUTED_BG, probeBody)
      }
      y++
    }

    // 3. Companion Agent Skills
    if (y + 2 < probeBody.y + probeBody.rows) {
      text(frame, probeBody.x + 1, y++, truncate("◆ 3. Companion Agent Skills", pw), WHITE_BOLD, probeBody)
      text(
        frame,
        probeBody.x + 3,
        y++,
        truncate(AGENT_SKILLS_INSTALL_CMD, pw - 2),
        { bg: PALETTE.surface, fg: PALETTE.accent, bold: true },
        probeBody,
      )
      for (const ln of wrap(
        "Installs agentdrive + agentdrive-organizer skills for safe planning, dedupe, and Drive workflows. Press [s] to copy.",
        Math.max(12, pw - 2),
      )) {
        if (y >= probeBody.y + probeBody.rows) break
        text(frame, probeBody.x + 3, y++, ln, MUTED_BG, probeBody)
      }
    }

    text(
      frame,
      probeFoot.x + 1,
      probeFoot.y + (probeFoot.rows >= 2 ? 1 : 0),
      truncate("[p] Re-probe MCP & PATH   [s] Copy Agent Skills", Math.max(8, probeFoot.columns - 2)),
      { bg: PALETTE.surface, fg: PALETTE.white },
      probeFoot,
    )

    // Right Pane: Selectable Copyable MCP Config Snippets (5 clients)
    const snippetInner = drawHairlinePanel(frame, rightPane, {
      title: "MCP Config Snippets (5 Clients)",
      badge: "[↑/↓] select · [c] copy",
      focused: true,
    })
    const [clientListRect, codeRect] = split(snippetInner, "rows", [6, -1])
    mcpClientHits = []
    for (let i = 0; i < MCP_CLIENT_SNIPPETS.length; i++) {
      const s = MCP_CLIENT_SNIPPETS[i]!
      const rowY = clientListRect.y + i
      if (rowY >= clientListRect.y + clientListRect.rows) break
      const selected = i === selectedMcpIdx
      const bg = selected ? PALETTE.raised : PALETTE.surface
      paint(frame, { x: clientListRect.x, y: rowY, columns: clientListRect.columns, rows: 1 }, { bg, fg: PALETTE.ink })
      const line = `${selected ? "▸ ● " : "  ○ "}${s.label}  (${s.targetPath})`
      text(
        frame,
        clientListRect.x + 1,
        rowY,
        truncate(line, Math.max(8, clientListRect.columns - 2)),
        { bg, fg: selected ? PALETTE.white : PALETTE.secondary, bold: selected },
        clientListRect,
      )
      mcpClientHits.push({
        x: clientListRect.x,
        y: rowY,
        width: clientListRect.columns,
        height: 1,
        value: i,
      })
    }

    const activeSnippet = MCP_CLIENT_SNIPPETS[selectedMcpIdx] ?? MCP_CLIENT_SNIPPETS[0]!
    paint(frame, codeRect, { bg: PALETTE.raised, fg: PALETTE.ink })
    const codeW = Math.max(10, codeRect.columns - 4)
    text(
      frame,
      codeRect.x + 2,
      codeRect.y,
      truncate(`${activeSnippet.label} · ${activeSnippet.targetPath}`, codeW),
      { bg: PALETTE.raised, fg: PALETTE.accent, bold: true },
      codeRect,
    )
    for (let i = 0; i < activeSnippet.lines.length; i++) {
      if (codeRect.y + 2 + i >= codeRect.y + codeRect.rows - 1) break
      const ln = activeSnippet.lines[i]!
      const isComment = ln.startsWith("#")
      text(
        frame,
        codeRect.x + 2,
        codeRect.y + 2 + i,
        truncate(ln, codeW),
        { bg: PALETTE.raised, fg: isComment ? PALETTE.muted : PALETTE.white },
        codeRect,
      )
    }
    text(
      frame,
      codeRect.x + 2,
      codeRect.y + codeRect.rows - 1,
      truncate(`[c] Copy ${activeSnippet.label} snippet   [s] Copy Agent Skills`, codeW),
      { bg: PALETTE.raised, fg: PALETTE.good, bold: true },
      codeRect,
    )
  }

  // --- Key handlers per sub-view ---

  function handleHealthKey(key: Key): boolean {
    if (confirmRemoveAccount) {
      if (key.name === "escape" || (key.name === "char" && key.alone && (key.text === "n" || key.text === "N"))) {
        confirmRemoveAccount = null
        callbacks.setStatus("Cancelled account removal")
        triggerRedraw()
        return true
      }
      if (key.name === "char" && key.alone && (key.text === "y" || key.text === "Y")) {
        const target = confirmRemoveAccount
        confirmRemoveAccount = null
        void runAccountMutation(`Removing account "${target}"`, async () => {
          const res = await client.removeAccountAsync(target)
          return `Removed "${res.account}" (${res.purged_files} indexed file(s) purged)`
        })
        return true
      }
      return true
    }

    const accounts = callbacks.getAccounts()
    const selectedAcct = syncSelectedAccount()

    if (key.name === "down" && accounts.length > 0) {
      const idx = Math.max(0, accounts.findIndex((a) => a.name === selectedAccountName))
      selectedAccountName = accounts[(idx + 1) % accounts.length]!.name
      triggerRedraw()
      return true
    }
    if (key.name === "up" && accounts.length > 0) {
      const idx = Math.max(0, accounts.findIndex((a) => a.name === selectedAccountName))
      selectedAccountName = accounts[(idx - 1 + accounts.length) % accounts.length]!.name
      triggerRedraw()
      return true
    }

    if (key.name === "char" && key.alone) {
      if (key.text === "j" && accounts.length > 0) {
        const idx = Math.max(0, accounts.findIndex((a) => a.name === selectedAccountName))
        selectedAccountName = accounts[(idx + 1) % accounts.length]!.name
        triggerRedraw()
        return true
      }
      if (key.text === "k" && accounts.length > 0) {
        const idx = Math.max(0, accounts.findIndex((a) => a.name === selectedAccountName))
        selectedAccountName = accounts[(idx - 1 + accounts.length) % accounts.length]!.name
        triggerRedraw()
        return true
      }
      if (key.text === "r") {
        void refreshDoctor(false)
        callbacks.setStatus("Refreshed auth doctor diagnostics")
        return true
      }
      if (key.text === "v") {
        void refreshDoctor(true)
        return true
      }
      if (key.text === "w") {
        switchSubView("wizard", true)
        return true
      }
      if (key.text === "a") {
        const target = selectedAcct && selectedAccountHasDoctorIssue(selectedAcct.name) ? selectedAcct.name : undefined
        explicitSubView = true
        activeSubView = "wizard"
        onboarding.openLoginFor(target)
        onboarding.setActive(isActive)
        triggerRedraw()
        return true
      }
      if (key.text === "L" && selectedAcct) {
        explicitSubView = true
        activeSubView = "wizard"
        onboarding.openLoginFor(selectedAcct.name)
        onboarding.setActive(isActive)
        triggerRedraw()
        return true
      }
      if (key.text === "d" && selectedAcct) {
        void runAccountMutation(
          `Setting "${selectedAcct.name}" as default`,
          async () => {
            const res = await client.setDefaultAccountAsync(selectedAcct.name)
            return `Default account set to "${res.default_account}"`
          },
          selectedAcct.name,
        )
        return true
      }
      if (key.text === "t" && selectedAcct) {
        const nextAccess: "rw" | "ro" = selectedAcct.access === "rw" ? "ro" : "rw"
        void runAccountMutation(
          `Updating "${selectedAcct.name}" access to ${nextAccess}`,
          async () => {
            const res = await client.setAccountAccessAsync(selectedAcct.name, nextAccess)
            return `Account "${res.account}" access set to ${res.access}`
          },
          selectedAcct.name,
        )
        return true
      }
      if (key.text === "x" && selectedAcct) {
        confirmRemoveAccount = selectedAcct.name
        callbacks.setStatus(
          `Press [y] to confirm removing ${selectedAcct.name} and purging its SQLite index, [Esc] to cancel`,
          true,
        )
        triggerRedraw()
        return true
      }
    }
    return false
  }

  function handleMountsKey(key: Key): boolean {
    if (confirmNativeRemove) {
      if (key.name === "escape" || (key.name === "char" && key.alone && (key.text === "n" || key.text === "N"))) {
        confirmNativeRemove = false
        callbacks.setStatus("Cancelled Native File Provider removal")
        triggerRedraw()
        return true
      }
      if (key.name === "char" && key.alone && (key.text === "y" || key.text === "Y")) {
        confirmNativeRemove = false
        callbacks.setStatus("Unregistering macOS File Provider domains...")
        triggerRedraw()
        void client
          .nativeRemoveAsync()
          .then((res) => {
            if (disposed) return
            const count = res.removed?.length ?? 0
            callbacks.setStatus(`Unregistered ${count} Native File Provider domain(s)`)
            void refreshMounts()
          })
          .catch((err) => {
            if (!disposed) {
              callbacks.setStatus(`Native File Provider removal failed: ${(err as Error).message}`, true)
            }
          })
        return true
      }
      return true
    }

    const cmds = isDarwin ? MACOS_MOUNT_COMMANDS : LINUX_MOUNT_COMMANDS

    if (key.name === "mouse" && key.mouse?.action === "press" && key.mouse.button === "left") {
      const mx = key.mouse.x
      const my = key.mouse.y
      for (const h of mountCmdHits) {
        if (mx >= h.x && mx < h.x + h.width && my >= h.y && my < h.y + h.height) {
          selectedMountCmdIdx = h.value
          triggerRedraw()
          return true
        }
      }
    }

    if (key.name === "up") {
      selectedMountCmdIdx = (selectedMountCmdIdx - 1 + cmds.length) % cmds.length
      triggerRedraw()
      return true
    }
    if (key.name === "down") {
      selectedMountCmdIdx = (selectedMountCmdIdx + 1) % cmds.length
      triggerRedraw()
      return true
    }
    if (key.name === "char" && key.alone) {
      if (key.text === "j") {
        selectedMountCmdIdx = (selectedMountCmdIdx + 1) % cmds.length
        triggerRedraw()
        return true
      }
      if (key.text === "k") {
        selectedMountCmdIdx = (selectedMountCmdIdx - 1 + cmds.length) % cmds.length
        triggerRedraw()
        return true
      }
      if (key.text === "r") {
        void refreshMounts()
        callbacks.setStatus("Refreshed external mount status")
        return true
      }
      if (key.text === "f") {
        revealActiveMount()
        return true
      }
      if (key.text === "c") {
        const picked = cmds[selectedMountCmdIdx] ?? cmds[0]!
        callbacks.onCopy(picked.label, picked.command)
        return true
      }
      if (key.text === "o" && isDarwin) {
        const opened = client.openExternal("x-apple.systempreferences:com.apple.LoginItems-Settings.extension")
        callbacks.setStatus(
          opened
            ? "Opened macOS System Settings -> Login Items & Extensions"
            : "Open System Settings -> General -> Login Items & Extensions -> File Providers",
          !opened,
        )
        return true
      }
      if (key.text === "R" && isDarwin) {
        confirmNativeRemove = true
        callbacks.setStatus("Press [y] to unregister macOS File Provider domains, [Esc] to cancel", true)
        triggerRedraw()
        return true
      }
    }
    return false
  }

  function handleAgentsKey(key: Key): boolean {
    if (key.name === "mouse" && key.mouse?.action === "press" && key.mouse.button === "left") {
      const mx = key.mouse.x
      const my = key.mouse.y
      for (const h of mcpClientHits) {
        if (mx >= h.x && mx < h.x + h.width && my >= h.y && my < h.y + h.height) {
          selectedMcpIdx = h.value
          triggerRedraw()
          return true
        }
      }
    }

    if (key.name === "up" || key.name === "left") {
      selectedMcpIdx = (selectedMcpIdx - 1 + MCP_CLIENT_SNIPPETS.length) % MCP_CLIENT_SNIPPETS.length
      triggerRedraw()
      return true
    }
    if (key.name === "down" || key.name === "right") {
      selectedMcpIdx = (selectedMcpIdx + 1) % MCP_CLIENT_SNIPPETS.length
      triggerRedraw()
      return true
    }
    if (key.name === "char" && key.alone) {
      if (key.text === "j") {
        selectedMcpIdx = (selectedMcpIdx + 1) % MCP_CLIENT_SNIPPETS.length
        triggerRedraw()
        return true
      }
      if (key.text === "k") {
        selectedMcpIdx = (selectedMcpIdx - 1 + MCP_CLIENT_SNIPPETS.length) % MCP_CLIENT_SNIPPETS.length
        triggerRedraw()
        return true
      }
      if (key.text === "p") {
        void refreshDoctor(false)
        void runMCPProbe()
        return true
      }
      if (key.text === "s") {
        callbacks.onCopy("Agent Skills install command", AGENT_SKILLS_INSTALL_CMD)
        return true
      }
      if (key.text === "c") {
        const picked = MCP_CLIENT_SNIPPETS[selectedMcpIdx] ?? MCP_CLIENT_SNIPPETS[0]!
        callbacks.onCopy(`${picked.label} MCP config`, picked.copyText)
        return true
      }
    }
    return false
  }

  return {
    setActive(active: boolean) {
      isActive = active
      if (active && !explicitSubView) {
        activeSubView = callbacks.getAccounts().length === 0 ? "wizard" : "health"
      }
      onboarding.setActive(active && activeSubView === "wizard")
      if (active) {
        if (activeSubView === "health") {
          void refreshDoctor(false)
        } else if (activeSubView === "mounts") {
          mountStatus = callbacks.getMountStatus() ?? mountStatus
          void refreshMounts()
        } else if (activeSubView === "agents") {
          if (!doctorReport && !doctorLoading) void refreshDoctor(false)
          if (!mcpProbe && !mcpProbing) void runMCPProbe()
        } else if (activeSubView === "wizard") {
          onboarding.refreshScanSync()
        }
      }
    },

    isEditing() {
      if (activeSubView === "wizard") {
        return onboarding.isEditing(lastFrame ?? undefined)
      }
      return false
    },

    hasRunningWork() {
      return (
        onboarding.hasRunningWork() ||
        doctorLoading ||
        doctorVerifying ||
        mountLoading ||
        mcpProbing ||
        accountActionBusy
      )
    },

    openSubView(view: SetupSubView) {
      switchSubView(view, true)
    },

    openLoginFor(accountName?: string) {
      explicitSubView = true
      activeSubView = "wizard"
      confirmRemoveAccount = null
      confirmNativeRemove = false
      onboarding.openLoginFor(accountName)
      onboarding.setActive(isActive)
      triggerRedraw()
    },

    refresh() {
      refreshCurrentSubView()
    },

    draw(frame: Frame, area: Rect) {
      lastFrame = frame
      paint(frame, area, { bg: PALETTE.ground, fg: PALETTE.ink })
      if (area.columns < 4 || area.rows < 4) return

      // Only animate non-wizard views while async spinners are actively running.
      if (
        activeSubView !== "wizard" &&
        (doctorLoading || doctorVerifying || mountLoading || mcpProbing || accountActionBusy)
      ) {
        frame.animate()
      }
      const timeSec = frame.time / 1000

      const [subNavRect, bodyRect] = split(area, "rows", [1, -1])
      drawSubNav(frame, subNavRect)

      switch (activeSubView) {
        case "wizard":
          onboarding.draw(frame, bodyRect)
          break
        case "health":
          drawHealthSubView(frame, bodyRect, timeSec)
          break
        case "mounts":
          drawMountsSubView(frame, bodyRect, timeSec)
          break
        case "agents":
          drawAgentsSubView(frame, bodyRect, timeSec)
          break
      }
    },

    handleKey(key: Key, frame: Frame): boolean {
      lastFrame = frame
      const confirming = confirmRemoveAccount !== null || confirmNativeRemove

      // Clickable sub-navigation pills (always responsive unless confirming deletion)
      if (!confirming && key.name === "mouse" && key.mouse?.action === "press" && key.mouse.button === "left") {
        const mx = key.mouse.x
        const my = key.mouse.y
        for (const hit of subNavHits) {
          if (mx >= hit.x && mx < hit.x + hit.width && my >= hit.y && my < hit.y + hit.height) {
            switchSubView(hit.value, true)
            return true
          }
        }
      }

      const editing = activeSubView === "wizard" && onboarding.isEditing(frame)

      // Direct F1-F4 sub-view shortcuts
      if (!confirming && !editing) {
        if (key.name === "f1") {
          switchSubView("wizard", true)
          return true
        }
        if (key.name === "f2") {
          switchSubView("health", true)
          return true
        }
        if (key.name === "f3") {
          switchSubView("mounts", true)
          return true
        }
        if (key.name === "f4") {
          switchSubView("agents", true)
          return true
        }
      }

      // Delegate to active sub-view first
      let consumed = false
      switch (activeSubView) {
        case "wizard":
          consumed = onboarding.handleKey(key, frame)
          break
        case "health":
          consumed = handleHealthKey(key)
          break
        case "mounts":
          consumed = handleMountsKey(key)
          break
        case "agents":
          consumed = handleAgentsKey(key)
          break
      }
      if (consumed) return true

      // Fallback sub-view cycling ([ / ] and g) when not editing text or confirming
      if (!confirming && !editing && key.name === "char" && key.alone) {
        if (key.text === "[") {
          cycleSubView(-1)
          return true
        }
        if (key.text === "]" || key.text === "g") {
          cycleSubView(1)
          return true
        }
      }
      return false
    },

    cleanup() {
      disposed = true
      isActive = false
      onboarding.dispose()
    },
  }
}
