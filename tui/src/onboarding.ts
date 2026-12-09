import { mkdtempSync } from "node:fs"
import { tmpdir } from "node:os"
import { basename, join } from "node:path"
import {
  createSpring,
  type Frame,
  Input,
  type Key,
  Listbox,
  type ListboxItem,
  paint,
  type Rect,
  ScrollArea,
  split,
  type StyleInput,
  text,
  truncate,
  wrap,
} from "tui"
import {
  drawHairlinePanel,
  drawShimmerText,
  drawWhiteProgressBar,
  drawWhiteRadar,
  drawWhiteSilkShader,
  PALETTE,
  whiteSpinner,
} from "./anim.ts"
import {
  type AccountSummary,
  type AgentDriveClient,
  type AuthScanResult,
  formatBytes,
  LoginController,
  type LoginOptions,
} from "./client.ts"

export type OnboardingStage = "welcome" | "client" | "account" | "ready"

export interface OnboardingCallbacks {
  onStatus: (msg: string, isErr?: boolean) => void
  onAccountsChanged: (preferredAccount?: string) => Promise<void> | void
  onEnterWorkspace: (tab?: "explorer" | "treemap") => void
  onRedraw: () => void
  getAccounts: () => readonly AccountSummary[]
  onLaunchDemo?: () => Promise<void> | void
  onCopy?: (label: string, content: string) => void
}

export interface McpClientSnippet {
  id: string
  label: string
  shortLabel: string
  targetPath: string
  copyText: string
  lines: readonly string[]
}

export const AGENT_SKILLS_INSTALL_CMD = "npx skills add cheese-zj/agentdrive"

const STDIO_MCP_JSON = JSON.stringify(
  {
    mcpServers: {
      agentdrive: {
        command: "agentdrive",
        args: ["mcp"],
      },
    },
  },
  null,
  2,
)

export const MCP_CLIENT_SNIPPETS: readonly McpClientSnippet[] = [
  {
    id: "claude",
    label: "Claude Code",
    shortLabel: "Claude",
    targetPath: "CLI registration",
    copyText: "claude mcp add agentdrive -- agentdrive mcp",
    lines: [
      "# Register the 18-tool Google Drive MCP server in Claude Code:",
      "claude mcp add agentdrive -- agentdrive mcp",
      "",
      "# Optional companion skills (agentdrive + agentdrive-organizer):",
      AGENT_SKILLS_INSTALL_CMD,
    ],
  },
  {
    id: "cursor",
    label: "Cursor / Claude Desktop",
    shortLabel: "Cursor",
    targetPath: "mcp.json / claude_desktop_config.json",
    copyText: STDIO_MCP_JSON,
    lines: STDIO_MCP_JSON.split("\n"),
  },
  {
    id: "codex",
    label: "Codex CLI",
    shortLabel: "Codex",
    targetPath: "~/.codex/config.toml",
    copyText: '[mcp_servers.agentdrive]\ncommand = "agentdrive"\nargs = ["mcp"]',
    lines: [
      "# Add to ~/.codex/config.toml:",
      "[mcp_servers.agentdrive]",
      'command = "agentdrive"',
      'args = ["mcp"]',
    ],
  },
  {
    id: "gemini",
    label: "Gemini CLI",
    shortLabel: "Gemini",
    targetPath: "~/.gemini/settings.json",
    copyText: STDIO_MCP_JSON,
    lines: [
      "# Merge into ~/.gemini/settings.json:",
      ...STDIO_MCP_JSON.split("\n"),
    ],
  },
  {
    id: "antigravity",
    label: "Antigravity",
    shortLabel: "Antigravity",
    targetPath: "~/.gemini/antigravity/mcp_config.json",
    copyText: STDIO_MCP_JSON,
    lines: [
      "# Add to ~/.gemini/antigravity/mcp_config.json:",
      ...STDIO_MCP_JSON.split("\n"),
    ],
  },
]

const STAGE_ORDER: readonly OnboardingStage[] = ["welcome", "client", "account", "ready"]
const STAGE_LABELS: Record<OnboardingStage, string> = {
  welcome: "01 Welcome",
  client: "02 OAuth Client",
  account: "03 Connect Drive",
  ready: "04 Ready & Agents",
}

const CLOUD_STEPS = [
  {
    id: "create_project",
    title: "1. Create a free Google Cloud project",
    detail: "Name it e.g. 'my-agentdrive' and click Create.",
    urlKey: "create_project" as const,
  },
  {
    id: "enable_drive_api",
    title: "2. Enable the Google Drive API",
    detail: "Verify your new project is selected at top, then click Enable.",
    urlKey: "enable_drive_api" as const,
  },
  {
    id: "auth_overview",
    title: "3. Configure Auth Platform (External)",
    detail: "Audience = External. Choose Testing (Test User) or Published App.",
    urlKey: "auth_overview" as const,
  },
  {
    id: "create_client",
    title: "4. Create 'Desktop app' OAuth Client -> Download JSON",
    detail: "Type = Desktop app (not Web). Leave AI-agent box unticked. Download JSON.",
    urlKey: "create_client" as const,
  },
]

const ISOLATION_MODES: readonly {
  id: "agent-disk" | "readonly" | "full"
  label: string
  scope: string
  detail: string
}[] = [
  {
    id: "agent-disk",
    label: "agent-disk  (Recommended)",
    scope: "drive.file",
    detail: "Isolated AgentDrive/ folder only. Personal files stay completely untouched.",
  },
  {
    id: "readonly",
    label: "readonly",
    scope: "drive.readonly",
    detail: "Search, index, and preview your entire Drive with zero write permissions.",
  },
  {
    id: "full",
    label: "full",
    scope: "drive",
    detail: "Full read-write + declarative Drive organiser (all deletes move to Trash).",
  },
]

const SURFACE_BG: StyleInput = { bg: PALETTE.surface, fg: PALETTE.ink }
const MUTED_BG: StyleInput = { bg: PALETTE.surface, fg: PALETTE.muted }
const WHITE_BOLD: StyleInput = { bg: PALETTE.surface, fg: PALETTE.white, bold: true }

interface HitBox {
  x: number
  y: number
  width: number
  height: number
  index: number
}

export class OnboardingStudio {
  private readonly client: AgentDriveClient
  private readonly cb: OnboardingCallbacks
  private readonly loginCtrl: LoginController
  private readonly scanDirOverride?: string

  stage: OnboardingStage = "welcome"
  private readonly progressSpring = createSpring(0.25, { stiffness: 170, damping: 24 })
  private readonly quotaRevealSpring = createSpring(0, { stiffness: 140, damping: 22 })
  private active = false
  private disposed = false
  private pendingFocusId: string | null = null

  // Stage 0: Welcome choice
  welcomeChoice = "connect"
  seedingDemo = false

  // Stage 1: OAuth client setup + live Downloads radar
  scan: AuthScanResult | null = null
  scanning = false
  activeStepIdx = 0
  openedSteps = new Set<number>()
  selectedCandidateIdx = 0
  manualPathMode = false
  manualPathValue = ""
  importing = false
  private pollTimer: ReturnType<typeof setInterval> | null = null
  private candidateHits: HitBox[] = []

  // Stage 2: Account connection
  accountAlias = "personal"
  selectedModeIdx = 0
  noBrowser = false
  rootFolder = "AgentDrive"
  editingRootFolder = false

  // Stage 3: Ready + MCP copy
  selectedMcpIdx = 0
  private mcpTabHits: HitBox[] = []

  constructor(client: AgentDriveClient, cb: OnboardingCallbacks, scanDirOverride?: string) {
    this.client = client
    this.cb = cb
    this.scanDirOverride = scanDirOverride
    this.loginCtrl = new LoginController(client.bin, () => client.env, () => {
      if (!this.disposed) this.cb.onRedraw()
    })
    this.refreshScanSync()
  }

  /** Starts background polling of ~/Downloads when viewing the OAuth Client stage. */
  setActive(active: boolean): void {
    this.active = active
    if (active && this.stage === "client") {
      this.startRadarPolling()
    } else if (!active) {
      this.stopRadarPolling()
    }
  }

  dispose(): void {
    this.disposed = true
    this.active = false
    this.stopRadarPolling()
    this.loginCtrl.cancel()
  }

  /** Returns true while a text input inside the onboarding studio is active/focused. */
  isEditing(frame?: Frame): boolean {
    if (this.stage === "client" && this.manualPathMode) return true
    if (this.stage === "account" && this.editingRootFolder) return true
    const focused = frame?.focused ?? ""
    return (
      focused.startsWith("onboarding-client-path") ||
      focused.startsWith("onboarding-account-alias") ||
      focused.startsWith("onboarding-root-folder")
    )
  }

  /** Returns true when a user-triggered login, import, or demo seed is in flight. */
  hasRunningWork(): boolean {
    return this.loginCtrl.isRunning() || this.importing || this.seedingDemo
  }

  /** Jumps directly to Stage 2 (03 Connect Drive) pre-filled to re-authenticate or add an account. */
  openLoginFor(accountName?: string): void {
    this.refreshScanSync()
    const clean = (accountName ?? "").trim()
    const accounts = this.cb.getAccounts()
    if (clean) {
      this.accountAlias = clean
      const existing = accounts.find((a) => a.name === clean)
      if (existing) {
        const modeIdx = ISOLATION_MODES.findIndex((m) => m.id === existing.mode)
        this.selectedModeIdx = modeIdx >= 0 ? modeIdx : 0
        if (existing.mode === "agent-disk" && existing.root_folder_name) {
          this.rootFolder = existing.root_folder_name
        } else {
          this.rootFolder = "AgentDrive"
        }
      }
    } else {
      const taken = new Set(accounts.map((a) => a.name))
      if (!taken.has("personal")) {
        this.accountAlias = "personal"
      } else if (!taken.has("work")) {
        this.accountAlias = "work"
      } else {
        let idx = accounts.length + 1
        while (taken.has(`drive-${idx}`)) idx++
        this.accountAlias = `drive-${idx}`
      }
      this.selectedModeIdx = 0
      this.rootFolder = "AgentDrive"
    }
    this.editingRootFolder = false
    this.setStage("account")
    this.pendingFocusId = "onboarding-mode-list"
  }

  setStage(next: OnboardingStage): void {
    this.stage = next
    const idx = STAGE_ORDER.indexOf(next)
    this.progressSpring.to((idx + 1) / STAGE_ORDER.length)
    this.manualPathMode = false
    this.editingRootFolder = false
    if (next === "client") {
      void this.refreshScanAsync()
      if (this.active) this.startRadarPolling()
    } else {
      this.stopRadarPolling()
    }
    if (next === "account") {
      if (!this.scan) this.refreshScanSync()
      this.pendingFocusId = "onboarding-mode-list"
    }
    if (next === "ready") {
      this.quotaRevealSpring.set(0)
      this.quotaRevealSpring.to(1)
    }
    this.cb.onRedraw()
  }

  private startRadarPolling(): void {
    if (this.pollTimer || this.disposed) return
    this.pollTimer = setInterval(() => {
      if (this.disposed || !this.active) {
        this.stopRadarPolling()
        return
      }
      if (this.stage === "client" && !this.scanning && !this.importing) {
        void this.refreshScanAsync()
      }
    }, 2200)
  }

  private stopRadarPolling(): void {
    if (this.pollTimer) {
      clearInterval(this.pollTimer)
      this.pollTimer = null
    }
  }

  refreshScanSync(): void {
    try {
      this.scan = this.client.authScan(this.scanDirOverride)
      const count = this.scan.downloads_candidates?.length ?? 0
      if (count === 0 || this.selectedCandidateIdx >= count) {
        this.selectedCandidateIdx = 0
      }
    } catch {
      // Keep previous scan snapshot on transient failure.
    }
  }

  async refreshScanAsync(): Promise<void> {
    if (this.scanning || this.disposed) return
    this.scanning = true
    this.cb.onRedraw()
    try {
      const result = await this.client.authScanAsync(this.scanDirOverride)
      if (this.disposed) return
      this.scan = result
      const count = result.downloads_candidates?.length ?? 0
      if (count === 0 || this.selectedCandidateIdx >= count) {
        this.selectedCandidateIdx = 0
      }
    } catch (err) {
      if (!this.disposed) {
        this.cb.onStatus(`OAuth scan failed: ${(err as Error).message}`, true)
      }
    } finally {
      this.scanning = false
      if (!this.disposed) this.cb.onRedraw()
    }
  }

  private copyText(frame: Frame, label: string, content: string): void {
    if (this.cb.onCopy) {
      this.cb.onCopy(label, content)
    } else {
      frame.copy(content)
      this.cb.onStatus(`Copied ${label} to clipboard`)
    }
  }

  private importClientPath(pathStr: string): void {
    const clean = pathStr.trim()
    if (!clean || this.importing) return
    this.importing = true
    this.cb.onStatus("Importing Desktop App OAuth JSON...")
    this.cb.onRedraw()
    this.client
      .authImportClientAsync(clean, "default")
      .then((entry) => {
        if (this.disposed) return
        this.importing = false
        this.manualPathMode = false
        this.manualPathValue = ""
        this.refreshScanSync()
        this.cb.onStatus(`Imported OAuth client (${entry.project_id || entry.name})`)
        this.setStage("account")
      })
      .catch((err) => {
        if (this.disposed) return
        this.importing = false
        this.cb.onStatus(`Import failed: ${(err as Error).message}`, true)
        this.cb.onRedraw()
      })
  }

  private launchOfflineDemo(): void {
    if (this.seedingDemo) return
    this.seedingDemo = true
    this.cb.onStatus("Seeding realistic multi-account Drive sandbox...")
    this.cb.onRedraw()

    if (this.cb.onLaunchDemo) {
      Promise.resolve(this.cb.onLaunchDemo())
        .then(() => {
          if (this.disposed) return
          this.seedingDemo = false
          this.cb.onRedraw()
        })
        .catch((err) => {
          if (this.disposed) return
          this.seedingDemo = false
          this.cb.onStatus(`Demo seed failed: ${(err as Error).message}`, true)
          this.cb.onRedraw()
        })
      return
    }

    const dest = mkdtempSync(join(tmpdir(), "agentdrive-demo-tui-"))
    this.client
      .seedDemoSandboxAsync(dest, "hard")
      .then((res) => {
        if (this.disposed) return
        this.seedingDemo = false
        this.client.setEnv({
          ...this.client.env,
          AGENTDRIVE_CONFIG_DIR: res.config_dir,
          AGENTDRIVE_DATA_DIR: res.data_dir,
          AGENTDRIVE_MOCK_DIR: res.mock_dir,
        })
        void Promise.resolve(this.cb.onAccountsChanged())
        this.cb.onStatus("Offline demo ready · personal + work Drives indexed in SQLite")
        this.cb.onEnterWorkspace("explorer")
      })
      .catch((err) => {
        if (this.disposed) return
        this.seedingDemo = false
        this.cb.onStatus(`Demo seed failed: ${(err as Error).message}`, true)
        this.cb.onRedraw()
      })
  }

  private attemptStartLogin(): void {
    if (this.loginCtrl.isRunning()) return
    if (!this.scan) this.refreshScanSync()
    if ((this.scan?.clients?.length ?? 0) === 0) {
      this.cb.onStatus("No OAuth client imported yet — press [Esc] to import client_secret_*.json first", true)
      this.cb.onRedraw()
      return
    }
    this.startLogin()
  }

  private startLogin(): void {
    const alias = this.accountAlias.trim() || "personal"
    const mode = ISOLATION_MODES[this.selectedModeIdx]?.id ?? "agent-disk"
    const options: LoginOptions = {
      noBrowser: this.noBrowser,
      rootFolder: mode === "agent-disk" ? (this.rootFolder.trim() || "AgentDrive") : undefined,
    }
    this.editingRootFolder = false
    const modeHint = this.noBrowser ? `${mode}, --no-browser` : mode
    this.cb.onStatus(`Waiting for Google OAuth sign-in for "${alias}" (${modeHint})...`)
    this.loginCtrl.start(
      alias,
      mode,
      (ok, detail) => {
        if (this.disposed) return
        if (ok) {
          void Promise.resolve(this.cb.onAccountsChanged(alias))
          this.cb.onStatus(detail)
          this.setStage("ready")
        } else {
          this.cb.onStatus(`Login failed: ${detail}`, true)
          this.cb.onRedraw()
        }
      },
      options,
    )
  }

  private shouldAnimate(): boolean {
    if (this.progressSpring.moving || this.quotaRevealSpring.moving) return true
    if (this.seedingDemo) return true
    if (this.stage === "welcome") return true
    if (this.stage === "client") {
      const hasClients = (this.scan?.clients?.length ?? 0) > 0
      return this.scanning || this.importing || !hasClients
    }
    if (this.stage === "account") {
      return this.loginCtrl.isRunning()
    }
    return false
  }

  /** Renders the entire Onboarding Studio inside `rect`. */
  draw(frame: Frame, rect: Rect): void {
    const progress = this.progressSpring.update(frame)
    const animating = this.shouldAnimate()
    if (animating) {
      frame.animate()
    }
    const timeSec = frame.time / 1000

    paint(frame, rect, { bg: PALETTE.ground, fg: PALETTE.ink })
    const [stepperBar, body] = split(rect, "rows", [3, -1])

    this.drawStepper(frame, stepperBar, progress, timeSec, animating)

    switch (this.stage) {
      case "welcome":
        this.drawWelcome(frame, body, timeSec)
        break
      case "client":
        this.drawClientStep(frame, body, timeSec)
        break
      case "account":
        this.drawAccountStep(frame, body, timeSec)
        break
      case "ready":
        this.drawReadyStep(frame, body, timeSec)
        break
    }

    if (this.pendingFocusId) {
      const target = this.pendingFocusId
      this.pendingFocusId = null
      frame.focus(target)
    }
  }

  private drawStepper(frame: Frame, rect: Rect, progress: number, timeSec: number, animating: boolean): void {
    paint(frame, rect, { bg: PALETTE.surface, fg: PALETTE.ink })
    const activeIdx = STAGE_ORDER.indexOf(this.stage)
    let x = rect.x + 2
    for (let i = 0; i < STAGE_ORDER.length; i++) {
      const st = STAGE_ORDER[i]!
      const label = STAGE_LABELS[st]
      const done = i < activeIdx
      const current = i === activeIdx
      const marker = done ? "✓ " : current ? "◆ " : "○ "
      if (current) {
        x = text(frame, x, rect.y + 1, marker, WHITE_BOLD, rect)
        if (animating) {
          x = drawShimmerText(frame, x, rect.y + 1, label, timeSec, {
            bg: PALETTE.surface,
            bold: true,
            speed: 14,
            clip: rect,
          })
        } else {
          x = text(frame, x, rect.y + 1, label, WHITE_BOLD, rect)
        }
      } else {
        x = text(
          frame,
          x,
          rect.y + 1,
          marker + label,
          { bg: PALETTE.surface, fg: done ? PALETTE.good : PALETTE.muted },
          rect,
        )
      }
      if (i < STAGE_ORDER.length - 1) {
        x = text(frame, x, rect.y + 1, "  ───  ", { bg: PALETTE.surface, fg: PALETTE.faint }, rect)
      }
    }

    const clientCount = this.scan?.clients?.length ?? 0
    const acctCount = this.cb.getAccounts().length
    const pill = `clients:${clientCount}  accounts:${acctCount}`
    if (rect.columns - (x - rect.x) > pill.length + 3) {
      text(frame, rect.x + rect.columns - pill.length - 2, rect.y + 1, pill, MUTED_BG, rect)
    }

    drawWhiteProgressBar(frame, { x: rect.x, y: rect.y + 2, columns: rect.columns, rows: 1 }, progress, {
      bg: PALETTE.surface,
      fillFg: PALETTE.white,
      trackFg: "#1f1f23",
      shimmerTime: animating ? timeSec : undefined,
    })
  }

  private drawWelcome(frame: Frame, rect: Rect, timeSec: number): void {
    const heroRows = Math.min(9, Math.max(5, Math.floor(rect.rows * 0.34)))
    const [heroRect, lowerRect] = split(rect, "rows", [heroRows, -1])

    // Top banner: signature monochrome white light-wave silk shader.
    drawWhiteSilkShader(frame, heroRect, 0.92)
    const midY = heroRect.y + Math.floor(heroRect.rows / 2)
    const bannerTitle = "  ◆  A G E N T D R I V E  "
    const bannerSub = "  Safe Google Drive MCP server · Local SQLite index · 1-click rollback  "
    const tx = heroRect.x + Math.max(1, Math.floor((heroRect.columns - bannerTitle.length) / 2))
    const sx = heroRect.x + Math.max(1, Math.floor((heroRect.columns - bannerSub.length) / 2))
    text(
      frame,
      tx,
      Math.max(heroRect.y + 1, midY - 1),
      bannerTitle,
      { bg: "#080808", fg: PALETTE.white, bold: true },
      heroRect,
    )
    if (heroRect.rows >= 5) {
      drawShimmerText(
        frame,
        sx,
        Math.min(heroRect.y + heroRect.rows - 2, midY + 1),
        truncate(bannerSub, Math.max(8, heroRect.columns - 2)),
        timeSec,
        { bg: "#080808", speed: 20, clip: heroRect },
      )
    }

    const [leftPane, rightPane] = split(lowerRect, "columns", [-1, Math.min(54, Math.floor(lowerRect.columns * 0.44))], 1)
    const menuInner = drawHairlinePanel(frame, leftPane, {
      title: "Get Started",
      badge: "↑↓ · Enter",
      focused: true,
    })

    const hasAccounts = this.cb.getAccounts().length > 0
    const items: ListboxItem[] = [
      { value: "connect", label: "▸  Connect Google Drive       Guided 2-min private BYO OAuth" },
      { value: "demo", label: "▸  Launch 10s Offline Demo    Multi-account sandbox (zero OAuth)" },
      { value: "mcp", label: "▸  Ready & Wire AI Agents     Claude, Cursor, Codex, Gemini & Antigravity" },
    ]
    if (hasAccounts) {
      items.push({ value: "workspace", label: "▸  Return to Overview         Open Overview, Treemap & Hygiene" })
    }

    const [listRect, statusRect] = split(menuInner, "rows", [-1, 3])
    Listbox.Root(
      frame,
      {
        id: "onboarding-welcome",
        label: "Onboarding Actions",
        autoFocus: true,
        typeahead: false,
        items,
        highlighted: this.welcomeChoice,
        onHighlight: (v) => {
          this.welcomeChoice = v
        },
        onValueChange: (v) => {
          this.welcomeChoice = v
          this.runWelcomeChoice(v)
        },
      },
      (root) => Listbox.Content(root, listRect),
    )

    if (this.seedingDemo) {
      drawShimmerText(
        frame,
        statusRect.x + 1,
        statusRect.y + 1,
        `${whiteSpinner(timeSec)} Seeding offline Drive sandbox & SQLite index...`,
        timeSec,
        { bg: PALETTE.surface, bold: true, clip: statusRect },
      )
    } else {
      text(
        frame,
        statusRect.x + 1,
        statusRect.y,
        truncate("Keys: [Enter] launch   [d] offline demo   [m] MCP config", Math.max(8, statusRect.columns - 2)),
        MUTED_BG,
        statusRect,
      )
      text(
        frame,
        statusRect.x + 1,
        statusRect.y + 1,
        truncate("One private OAuth client authenticates all personal & Gemini Drives.", Math.max(8, statusRect.columns - 2)),
        { bg: PALETTE.surface, fg: PALETTE.secondary },
        statusRect,
      )
    }

    // Right pane: Why BYO OAuth + Safety Guarantees card.
    const infoInner = drawHairlinePanel(frame, rightPane, {
      title: "Why agentdrive MCP",
      badge: "18 tools",
    })
    const bullets: readonly [string, string][] = [
      ["Isolated by default", "drive.file restricts agents to AgentDrive/"],
      ["Instant SQLite index", "tree/ls/audit in <5 ms with 0 API calls"],
      ["Atomic 1-click undo", "Every plan writes a rollback journal"],
      process.platform === "darwin"
        ? ["Native macOS mount", "File Provider (--native) or WebDAV, 0 kext"]
        : ["Local Drive mount", "Zero-kext WebDAV (GVfs / davfs2 / loopback)"],
      ["No CASA / no limits", "Your own private GCP Desktop App client"],
    ]
    let y = infoInner.y
    const compact = infoInner.rows < 15
    for (const [head, bodyLine] of bullets) {
      if (y + 1 >= infoInner.y + infoInner.rows) break
      text(frame, infoInner.x + 1, y, `◆ ${head}`, WHITE_BOLD, infoInner)
      text(frame, infoInner.x + 3, y + 1, truncate(bodyLine, Math.max(8, infoInner.columns - 4)), MUTED_BG, infoInner)
      y += compact ? 2 : 3
    }
  }

  private drawClientStep(frame: Frame, rect: Rect, timeSec: number): void {
    const [leftPane, rightPane] = split(rect, "columns", [-1, Math.min(54, Math.floor(rect.columns * 0.46))], 1)

    // Left: 4-step interactive Google Cloud checklist + Testing vs Published guidance.
    const stepInner = drawHairlinePanel(frame, leftPane, {
      title: "02 OAuth Client · Step 1 of 3",
      badge: "↑↓ · [o] open URL",
      focused: !this.manualPathMode,
    })

    const [stepsArea, guidanceArea, inputArea] = split(stepInner, "rows", [-1, 5, 4])
    const stepStride = stepsArea.rows >= 16 ? 4 : stepsArea.rows >= 12 ? 3 : 2
    let y = stepsArea.y
    for (let i = 0; i < CLOUD_STEPS.length; i++) {
      const s = CLOUD_STEPS[i]!
      const selected = i === this.activeStepIdx
      const opened = this.openedSteps.has(i)
      const bg = selected ? PALETTE.raised : PALETTE.surface
      const blockRows = Math.min(3, Math.max(2, stepsArea.y + stepsArea.rows - y))
      if (y + 1 >= stepsArea.y + stepsArea.rows) break
      paint(frame, { x: stepsArea.x, y, columns: stepsArea.columns, rows: blockRows }, { bg, fg: PALETTE.ink })
      const lead = selected ? "▏ " : "  "
      const mark = opened ? "✓ " : "○ "
      text(
        frame,
        stepsArea.x,
        y,
        truncate(`${lead}${mark}${s.title}`, Math.max(6, stepsArea.columns - 1)),
        { bg, fg: selected ? PALETTE.white : opened ? PALETTE.good : PALETTE.ink, bold: selected },
        stepsArea,
      )
      text(
        frame,
        stepsArea.x + 4,
        y + 1,
        truncate(s.detail, Math.max(8, stepsArea.columns - 5)),
        { bg, fg: selected ? PALETTE.secondary : PALETTE.muted },
        stepsArea,
      )
      const url = this.scan?.urls?.[s.urlKey] ?? ""
      if (url && blockRows >= 3 && y + 2 < stepsArea.y + stepsArea.rows) {
        text(
          frame,
          stepsArea.x + 4,
          y + 2,
          truncate(url, Math.max(8, stepsArea.columns - 5)),
          { bg, fg: selected ? PALETTE.accent : PALETTE.faint },
          stepsArea,
        )
      }
      y += stepStride
    }

    // Testing (7-day expiry) vs Published (no expiry, no CASA) callout card.
    paint(frame, guidanceArea, { bg: PALETTE.surface, fg: PALETTE.ink })
    if (guidanceArea.rows >= 3) {
      const gw = Math.max(12, guidanceArea.columns - 2)
      text(
        frame,
        guidanceArea.x + 1,
        guidanceArea.y,
        truncate("◆ Auth Audience: Testing vs Published", gw),
        { bg: PALETTE.surface, fg: PALETTE.warn, bold: true },
        guidanceArea,
      )
      const noteLines = [
        ...wrap("Testing: add yourself as Test User (refresh tokens expire after 7 days).", gw),
        ...wrap("Published: Publish App for non-expiring tokens (no CASA audit; click Advanced -> Continue).", gw),
      ]
      let gy = guidanceArea.y + 1
      for (const ln of noteLines) {
        if (gy >= guidanceArea.y + guidanceArea.rows) break
        text(frame, guidanceArea.x + 1, gy++, ln, { bg: PALETTE.surface, fg: PALETTE.secondary }, guidanceArea)
      }
    }

    // Manual JSON path import bar at bottom of left pane.
    paint(frame, inputArea, { bg: PALETTE.raised, fg: PALETTE.ink })
    text(
      frame,
      inputArea.x + 1,
      inputArea.y,
      truncate(
        this.manualPathMode
          ? "Paste or drag client_secret_*.json path, press Enter (Esc cancels):"
          : "Already have the JSON elsewhere? Press [p] to paste a file path.",
        Math.max(8, inputArea.columns - 2),
      ),
      { bg: PALETTE.raised, fg: this.manualPathMode ? PALETTE.white : PALETTE.muted, bold: this.manualPathMode },
      inputArea,
    )
    if (this.manualPathMode) {
      Input.Root(
        frame,
        {
          id: "onboarding-client-path",
          label: "OAuth JSON Path",
          autoFocus: true,
          placeholder: "~/Downloads/client_secret_....json",
          value: this.manualPathValue,
          onValueChange: (val) => {
            this.manualPathValue = val
          },
          onSubmit: (val) => this.importClientPath(val),
        },
        (ir) =>
          Input.Field(ir, {
            x: inputArea.x + 1,
            y: inputArea.y + 2,
            columns: Math.max(8, inputArea.columns - 2),
            rows: 1,
          }),
      )
    } else {
      text(
        frame,
        inputArea.x + 1,
        inputArea.y + 2,
        truncate("[o] Open URL  [p] Path  [r] Re-scan  [i/Enter] Import  [Esc] Back", Math.max(8, inputArea.columns - 2)),
        { bg: PALETTE.raised, fg: PALETTE.secondary },
        inputArea,
      )
    }

    // Right: Animated White Radar + Detected Candidates / Ready Clients.
    const clients = this.scan?.clients ?? []
    const candidates = this.scan?.downloads_candidates ?? []
    const radarActive = this.scanning || this.importing || clients.length === 0
    const radarInner = drawHairlinePanel(frame, rightPane, {
      title: "Live ~/Downloads OAuth Radar",
      badge: this.scanning ? "scanning" : radarActive ? "auto 2s" : "ready",
    })
    const radarHeight = Math.min(12, Math.max(6, Math.floor(radarInner.rows * 0.46)))
    const [radarRect, candRect] = split(radarInner, "rows", [radarHeight, -1])

    drawWhiteRadar(frame, radarRect, timeSec, {
      active: radarActive,
      lockedCount: candidates.length + clients.length,
      label:
        candidates.length > 0
          ? `● LOCKED · ${candidates.length} Desktop OAuth JSON file(s) detected`
          : clients.length > 0
            ? `✓ OAuth client "${clients[0]!.name}" ready (${clients[0]!.project_id || "imported"})`
            : undefined,
    })

    this.candidateHits = []
    let cy = candRect.y + 1
    if (this.importing) {
      drawShimmerText(
        frame,
        candRect.x + 1,
        cy,
        `${whiteSpinner(timeSec)} Validating Desktop App OAuth JSON...`,
        timeSec,
        { bg: PALETTE.surface, bold: true, clip: candRect },
      )
      return
    }

    if (candidates.length > 0) {
      const clampedIdx = Math.max(0, Math.min(this.selectedCandidateIdx, candidates.length - 1))
      this.selectedCandidateIdx = clampedIdx
      const header =
        candidates.length > 1
          ? `Detected (${clampedIdx + 1}/${candidates.length} · [s]/[j]/[k] pick · [Enter] import):`
          : "Detected in ~/Downloads ([Enter] to import):"
      text(frame, candRect.x + 1, cy++, truncate(header, Math.max(8, candRect.columns - 2)), WHITE_BOLD, candRect)

      const reserveClients = clients.length > 0 ? 4 : 0
      const availRows = Math.max(2, candRect.y + candRect.rows - cy - reserveClients)
      const maxVisible = Math.max(1, Math.floor(availRows / 2))
      const startIdx = Math.max(0, Math.min(clampedIdx - Math.floor(maxVisible / 2), candidates.length - maxVisible))
      const endIdx = Math.min(candidates.length, startIdx + maxVisible)

      for (let i = startIdx; i < endIdx; i++) {
        const c = candidates[i]!
        const chosen = i === clampedIdx
        const rowBg = chosen ? PALETTE.raised : PALETTE.surface
        const itemY = cy
        if (cy >= candRect.y + candRect.rows) break
        paint(frame, { x: candRect.x, y: cy, columns: candRect.columns, rows: Math.min(2, candRect.y + candRect.rows - cy) }, { bg: rowBg, fg: PALETTE.ink })
        const marker = chosen ? "▸ ● " : "  ○ "
        text(
          frame,
          candRect.x + 1,
          cy++,
          truncate(`${marker}${basename(c.path)}`, Math.max(8, candRect.columns - 2)),
          { bg: rowBg, fg: chosen ? PALETTE.white : PALETTE.secondary, bold: chosen },
          candRect,
        )
        if (cy < candRect.y + candRect.rows) {
          text(
            frame,
            candRect.x + 5,
            cy++,
            truncate(`project: ${c.project_id || "desktop-app"}`, Math.max(8, candRect.columns - 6)),
            { bg: rowBg, fg: chosen ? PALETTE.accent : PALETTE.muted },
            candRect,
          )
        }
        this.candidateHits.push({
          x: candRect.x,
          y: itemY,
          width: candRect.columns,
          height: cy - itemY,
          index: i,
        })
      }
      cy += 1
    }

    if (clients.length > 0 && cy < candRect.y + candRect.rows - 1) {
      text(
        frame,
        candRect.x + 1,
        cy++,
        truncate("Imported clients (press [n] to connect Drive):", Math.max(8, candRect.columns - 2)),
        { bg: PALETTE.surface, fg: PALETTE.good, bold: true },
        candRect,
      )
      for (const cl of clients.slice(0, 3)) {
        if (cy >= candRect.y + candRect.rows) break
        text(
          frame,
          candRect.x + 1,
          cy++,
          truncate(`  ✓ ${cl.name}  project=${cl.project_id || "-"}`, Math.max(8, candRect.columns - 2)),
          SURFACE_BG,
          candRect,
        )
      }
    } else if (candidates.length === 0 && cy < candRect.y + candRect.rows - 1) {
      text(frame, candRect.x + 1, cy++, truncate("Waiting for client_secret_*.json in ~/Downloads.", Math.max(8, candRect.columns - 2)), MUTED_BG, candRect)
      text(frame, candRect.x + 1, cy++, truncate("Follow steps 1–4 on the left; radar detects it automatically.", Math.max(8, candRect.columns - 2)), MUTED_BG, candRect)
    }
  }

  private drawAccountStep(frame: Frame, rect: Rect, timeSec: number): void {
    const [leftPane, rightPane] = split(rect, "columns", [-1, Math.min(54, Math.floor(rect.columns * 0.46))], 1)
    const loginRunning = this.loginCtrl.isRunning()
    const inAliasInput = frame.focused.startsWith("onboarding-account-alias")
    const activeMode = ISOLATION_MODES[this.selectedModeIdx] ?? ISOLATION_MODES[0]!

    const formInner = drawHairlinePanel(frame, leftPane, {
      title: "03 Connect Drive · Step 2 of 3",
      badge: "[m] mode · [Enter] login",
      focused: true,
    })

    const [aliasArea, modesArea, optionsArea, actionsArea] = split(formInner, "rows", [3, -1, 4, 2])

    // 1. Account alias input (Enter submits through the exact same OAuth client guard!).
    text(
      frame,
      aliasArea.x + 1,
      aliasArea.y,
      truncate(
        inAliasInput
          ? "Account alias (typing · [Enter] sign in · [Esc] finish):"
          : "Account alias ([e] to edit, e.g. personal, gemini-2tb, work):",
        Math.max(8, aliasArea.columns - 2),
      ),
      inAliasInput ? { bg: PALETTE.surface, fg: PALETTE.accent, bold: true } : WHITE_BOLD,
      aliasArea,
    )
    Input.Root(
      frame,
      {
        id: "onboarding-account-alias",
        label: "Account Alias",
        placeholder: "personal",
        disabled: loginRunning,
        value: this.accountAlias,
        onValueChange: (val) => {
          this.accountAlias = val
        },
        onSubmit: () => this.attemptStartLogin(),
      },
      (ir) =>
        Input.Field(ir, {
          x: aliasArea.x + 1,
          y: aliasArea.y + 1,
          columns: Math.max(12, aliasArea.columns - 2),
          rows: 1,
        }),
    )

    // 2. Isolation & OAuth scope mode selector (no broken [Tab] hint!).
    text(
      frame,
      modesArea.x + 1,
      modesArea.y,
      truncate("Choose isolation & OAuth scope ([↑/↓], [←/→], or [m]):", Math.max(8, modesArea.columns - 2)),
      MUTED_BG,
      modesArea,
    )
    const modeListRect: Rect = {
      x: modesArea.x,
      y: modesArea.y + 1,
      columns: modesArea.columns,
      rows: Math.max(3, modesArea.rows - 1),
    }
    const modeItems: ListboxItem[] = ISOLATION_MODES.map((m) => ({ value: m.id, label: m.label }))
    const cardHeight = modeListRect.rows >= 9 ? 3 : 2
    Listbox.Root(
      frame,
      {
        id: "onboarding-mode-list",
        label: "OAuth Scope Mode",
        autoFocus: !this.editingRootFolder && !loginRunning,
        disabled: loginRunning,
        typeahead: false,
        spaceSelects: false,
        items: modeItems,
        value: "",
        highlighted: activeMode.id,
        onHighlight: (val) => {
          const idx = ISOLATION_MODES.findIndex((m) => m.id === val)
          if (idx >= 0) this.selectedModeIdx = idx
        },
        onValueChange: (val, details) => {
          const idx = ISOLATION_MODES.findIndex((m) => m.id === val)
          if (idx >= 0) this.selectedModeIdx = idx
          if (details.source === "keyboard" || details.source === "agent") {
            this.attemptStartLogin()
          }
        },
      },
      (root) => {
        Listbox.Content(root, modeListRect, () => {
          let my = modeListRect.y
          for (let i = 0; i < ISOLATION_MODES.length; i++) {
            const m = ISOLATION_MODES[i]!
            if (my + 1 >= modeListRect.y + modeListRect.rows) break
            const itemRows = Math.min(cardHeight, modeListRect.y + modeListRect.rows - my)
            const itemRect: Rect = { x: modeListRect.x, y: my, columns: modeListRect.columns, rows: itemRows }
            const selected = i === this.selectedModeIdx
            const bg = selected ? PALETTE.raised : PALETTE.surface
            Listbox.Item(
              root,
              itemRect,
              () => {
                paint(frame, itemRect, { bg, fg: PALETTE.ink })
                text(
                  frame,
                  itemRect.x + 1,
                  itemRect.y,
                  truncate(`${selected ? "●" : "○"} ${m.label}   [${m.scope}]`, Math.max(8, itemRect.columns - 2)),
                  { bg, fg: selected ? PALETTE.white : PALETTE.secondary, bold: selected },
                  itemRect,
                )
                if (itemRows >= 2) {
                  text(
                    frame,
                    itemRect.x + 3,
                    itemRect.y + 1,
                    truncate(m.detail, Math.max(8, itemRect.columns - 4)),
                    { bg, fg: selected ? PALETTE.ink : PALETTE.muted },
                    itemRect,
                  )
                }
              },
              { value: m.id, label: m.label },
            )
            my += itemRows
          }
        })
      },
    )

    // 3. Toggleable login options: --no-browser (b) & --root-folder (r).
    paint(frame, optionsArea, { bg: PALETTE.raised, fg: PALETTE.ink })
    const optW = Math.max(10, optionsArea.columns - 2)
    text(
      frame,
      optionsArea.x + 1,
      optionsArea.y,
      truncate("Login options:", optW),
      { bg: PALETTE.raised, fg: PALETTE.secondary, bold: true },
      optionsArea,
    )
    const noBrLabel = this.noBrowser ? "ON  (--no-browser · SSH / headless)" : "OFF (open system browser)"
    text(
      frame,
      optionsArea.x + 1,
      optionsArea.y + 1,
      truncate(`[b] Headless mode: ${noBrLabel}`, optW),
      { bg: PALETTE.raised, fg: this.noBrowser ? PALETTE.warn : PALETTE.ink, bold: this.noBrowser },
      optionsArea,
    )
    if (this.editingRootFolder && activeMode.id === "agent-disk") {
      text(
        frame,
        optionsArea.x + 1,
        optionsArea.y + 2,
        truncate("--root-folder (Enter saves · Esc cancels):", optW),
        { bg: PALETTE.raised, fg: PALETTE.accent, bold: true },
        optionsArea,
      )
      Input.Root(
        frame,
        {
          id: "onboarding-root-folder",
          label: "Root Folder Name",
          autoFocus: true,
          disabled: loginRunning,
          placeholder: "AgentDrive",
          value: this.rootFolder,
          onValueChange: (val) => {
            this.rootFolder = val
          },
          onSubmit: (val) => {
            this.rootFolder = val.trim() || "AgentDrive"
            this.editingRootFolder = false
            this.pendingFocusId = "onboarding-mode-list"
            this.cb.onStatus(`Isolated root folder set to "${this.rootFolder}"`)
            this.cb.onRedraw()
          },
        },
        (ir) =>
          Input.Field(ir, {
            x: optionsArea.x + 1,
            y: optionsArea.y + 3,
            columns: Math.max(10, optionsArea.columns - 2),
            rows: 1,
          }),
      )
    } else if (activeMode.id === "agent-disk") {
      const folderDisplay = this.rootFolder.trim() || "AgentDrive"
      text(
        frame,
        optionsArea.x + 1,
        optionsArea.y + 2,
        truncate(`[r] --root-folder: ${folderDisplay}  (isolated folder in Drive)`, optW),
        { bg: PALETTE.raised, fg: PALETTE.ink },
        optionsArea,
      )
    } else {
      text(
        frame,
        optionsArea.x + 1,
        optionsArea.y + 2,
        truncate("[r] --root-folder: N/A (applies to agent-disk mode only)", optW),
        { bg: PALETTE.raised, fg: PALETTE.muted },
        optionsArea,
      )
    }

    // 4. Action footer + missing OAuth client warning.
    const readyClient = (this.scan?.clients?.length ?? 0) > 0
    text(
      frame,
      actionsArea.x + 1,
      actionsArea.y + (actionsArea.rows >= 2 ? 1 : 0),
      truncate(
        readyClient
          ? loginRunning
            ? "OAuth running · [c] Copy URL   [Esc] Cancel sign-in"
            : "[Enter] Sign in  [e] Alias  [m] Mode  [b] No-browser  [Esc] Back"
          : "▲ No OAuth client imported yet — press [Esc] to import JSON first.",
        Math.max(10, actionsArea.columns - 2),
      ),
      { bg: PALETTE.surface, fg: readyClient ? PALETTE.white : PALETTE.warn, bold: readyClient || !readyClient },
      actionsArea,
    )

    // Right pane: Live OAuth PKCE Progress, Always-Visible Copy URL Banner & Log Stream.
    const liveInner = drawHairlinePanel(frame, rightPane, {
      title: "OAuth PKCE & Initial SQLite Sync",
      badge: this.loginCtrl.state,
    })
    const hasAuthUrl = this.loginCtrl.authUrl.length > 0
    let orbRect: Rect
    let urlBannerRect: Rect | null = null
    let logRect: Rect
    if (hasAuthUrl) {
      const parts = split(liveInner, "rows", [8, 3, -1])
      orbRect = parts[0]!
      urlBannerRect = parts[1]!
      logRect = parts[2]!
    } else {
      const parts = split(liveInner, "rows", [9, -1])
      orbRect = parts[0]!
      logRect = parts[1]!
    }

    drawWhiteRadar(frame, orbRect, timeSec, {
      active: loginRunning,
      lockedCount: this.loginCtrl.state === "success" ? 2 : hasAuthUrl ? 1 : 0,
      label: loginRunning
        ? `${whiteSpinner(timeSec)} Waiting for Google sign-in in browser...`
        : this.loginCtrl.state === "success"
          ? `✓ Connected "${this.loginCtrl.accountName}"`
          : this.loginCtrl.state === "error"
            ? `✗ ${truncate(this.loginCtrl.errorMessage, Math.max(10, orbRect.columns - 4))}`
            : "Press [Enter] on the left to start PKCE browser sign-in",
    })

    if (hasAuthUrl && urlBannerRect) {
      paint(frame, urlBannerRect, { bg: PALETTE.raised, fg: PALETTE.white })
      text(
        frame,
        urlBannerRect.x + 1,
        urlBannerRect.y,
        truncate("◆ Press [c] to copy the OAuth URL", Math.max(8, urlBannerRect.columns - 2)),
        { bg: PALETTE.raised, fg: PALETTE.white, bold: true },
        urlBannerRect,
      )
      text(
        frame,
        urlBannerRect.x + 1,
        urlBannerRect.y + 1,
        truncate(this.loginCtrl.authUrl, Math.max(8, urlBannerRect.columns - 2)),
        { bg: PALETTE.raised, fg: PALETTE.accent },
        urlBannerRect,
      )
    }

    const logLines =
      this.loginCtrl.logs.length > 0
        ? this.loginCtrl.logs
        : [
            "What happens when you press Enter:",
            "  1. Starts a local 127.0.0.1 PKCE callback server.",
            this.noBrowser
              ? "  2. Prints the Google sign-in URL (--no-browser)."
              : "  2. Opens Google sign-in in your default browser.",
            "  3. Saves tokens with 0600 permissions locally.",
            "  4. Indexes Drive metadata into local SQLite.",
          ]

    ScrollArea.Root(
      frame,
      {
        id: "onboarding-login-log",
        label: "OAuth Log",
        lines: logLines,
        stickToEnd: true,
      },
      (root) => ScrollArea.Viewport(root, logRect),
    )
  }

  private drawReadyStep(frame: Frame, rect: Rect, timeSec: number): void {
    const [topBanner, body] = split(rect, "rows", [5, -1])
    drawWhiteSilkShader(frame, topBanner, 0.72)
    const accts = this.cb.getAccounts()
    const headline =
      accts.length > 0
        ? `  ✓  ${accts.length} Google Drive account(s) connected & indexed in SQLite  `
        : "  ◆  Wire agentdrive into Claude Code, Cursor, Codex, Gemini CLI, or Antigravity  "
    const hx = topBanner.x + Math.max(1, Math.floor((topBanner.columns - headline.length) / 2))
    text(
      frame,
      hx,
      topBanner.y + Math.floor(topBanner.rows / 2),
      truncate(headline, Math.max(8, topBanner.columns - 2)),
      { bg: "#080808", fg: PALETTE.white, bold: true },
      topBanner,
    )

    const [leftPane, rightPane] = split(body, "columns", [-1, Math.min(62, Math.floor(body.columns * 0.54))], 1)

    // Left: Connected accounts with INDEPENDENT per-account quota bars.
    const acctInner = drawHairlinePanel(frame, leftPane, {
      title: "04 Ready & Agents · Step 3 of 3",
      badge: "[a] add another",
    })
    const reveal = Math.max(0, Math.min(1, this.quotaRevealSpring.update(frame)))
    const shimmer = this.quotaRevealSpring.moving ? timeSec : undefined
    let ay = acctInner.y
    if (accts.length === 0) {
      text(frame, acctInner.x + 1, ay + 1, "No accounts connected yet.", MUTED_BG, acctInner)
      text(
        frame,
        acctInner.x + 1,
        ay + 3,
        truncate("Press [a] to connect Google Drive or [d] for the 10s demo.", Math.max(8, acctInner.columns - 2)),
        WHITE_BOLD,
        acctInner,
      )
    } else {
      for (const a of accts.slice(0, 6)) {
        if (ay + 3 >= acctInner.y + acctInner.rows) break
        const star = a.default ? "★ " : "◆ "
        text(
          frame,
          acctInner.x + 1,
          ay,
          truncate(`${star}${a.name}  (${a.email || a.mode})`, Math.max(8, acctInner.columns - 2)),
          WHITE_BOLD,
          acctInner,
        )
        text(
          frame,
          acctInner.x + 3,
          ay + 1,
          truncate(`mode=${a.mode}  access=${a.access}  indexed=${a.indexed_files} items`, Math.max(8, acctInner.columns - 4)),
          MUTED_BG,
          acctInner,
        )
        const ratio = a.quota_limit > 0 ? Math.min(1, Math.max(0.02, a.quota_usage / a.quota_limit)) : 0.12
        const barW = Math.max(10, Math.min(26, acctInner.columns - 26))
        drawWhiteProgressBar(
          frame,
          { x: acctInner.x + 3, y: ay + 2, columns: barW, rows: 1 },
          ratio * reveal,
          {
            bg: PALETTE.surface,
            fillFg: ratio >= 0.9 ? PALETTE.bad : ratio >= 0.75 ? PALETTE.warn : PALETTE.white,
            shimmerTime: shimmer,
          },
        )
        const pct = a.quota_limit > 0 ? `${Math.round(ratio * 100)}%` : "mock"
        const freeLabel = a.quota_limit > 0 ? ` ${pct} · ${formatBytes(a.quota_free)} free` : " local mock"
        text(
          frame,
          acctInner.x + 3 + barW,
          ay + 2,
          truncate(freeLabel, Math.max(6, acctInner.columns - barW - 4)),
          { bg: PALETTE.surface, fg: ratio >= 0.9 ? PALETTE.bad : PALETTE.good },
          acctInner,
        )
        ay += 4
      }
    }

    const footY = acctInner.y + acctInner.rows - 1
    if (footY > ay) {
      text(
        frame,
        acctInner.x + 1,
        footY,
        truncate("[Enter] Overview   [a] Add Account   [d] Offline Demo", Math.max(8, acctInner.columns - 2)),
        WHITE_BOLD,
        acctInner,
      )
    }

    // Right: One-Key Copy MCP Config Switcher (5 agent clients + Agent Skills).
    const mcpInner = drawHairlinePanel(frame, rightPane, {
      title: "Copy MCP Client Config",
      badge: "[←/→] client · [c] copy · [s] skills",
      focused: true,
    })
    const [tabLine, codeArea, skillsArea] = split(mcpInner, "rows", [2, -1, 3])
    this.mcpTabHits = []
    let tx = tabLine.x + 1
    for (let i = 0; i < MCP_CLIENT_SNIPPETS.length; i++) {
      const s = MCP_CLIENT_SNIPPETS[i]!
      const active = i === this.selectedMcpIdx
      const style: StyleInput = active
        ? { bg: PALETTE.white, fg: "#000000", bold: true }
        : { bg: PALETTE.raised, fg: PALETTE.secondary }
      const pill = ` ${s.shortLabel} `
      const startX = tx
      tx = text(frame, tx, tabLine.y, pill, style, tabLine)
      this.mcpTabHits.push({ x: startX, y: tabLine.y, width: tx - startX, height: 1, index: i })
      tx += 1
    }

    const activeSnippet = MCP_CLIENT_SNIPPETS[this.selectedMcpIdx] ?? MCP_CLIENT_SNIPPETS[0]!
    paint(frame, codeArea, { bg: PALETTE.raised, fg: PALETTE.ink })
    text(
      frame,
      codeArea.x + 2,
      codeArea.y,
      truncate(`${activeSnippet.label} · ${activeSnippet.targetPath}`, Math.max(8, codeArea.columns - 4)),
      { bg: PALETTE.raised, fg: PALETTE.accent, bold: true },
      codeArea,
    )
    for (let i = 0; i < activeSnippet.lines.length; i++) {
      if (codeArea.y + 2 + i >= codeArea.y + codeArea.rows - 1) break
      const ln = activeSnippet.lines[i]!
      const isComment = ln.startsWith("#")
      text(
        frame,
        codeArea.x + 2,
        codeArea.y + 2 + i,
        truncate(ln, Math.max(8, codeArea.columns - 4)),
        { bg: PALETTE.raised, fg: isComment ? PALETTE.muted : PALETTE.white },
        codeArea,
      )
    }
    text(
      frame,
      codeArea.x + 2,
      codeArea.y + codeArea.rows - 1,
      truncate(`Press [c] to copy ${activeSnippet.label} config`, Math.max(8, codeArea.columns - 4)),
      { bg: PALETTE.raised, fg: PALETTE.accent },
      codeArea,
    )

    // Companion Agent Skills strip.
    paint(frame, skillsArea, { bg: PALETTE.surface, fg: PALETTE.ink })
    text(
      frame,
      skillsArea.x + 1,
      skillsArea.y + 1,
      truncate(`Agent Skills ([s] copy): ${AGENT_SKILLS_INSTALL_CMD}`, Math.max(8, skillsArea.columns - 2)),
      { bg: PALETTE.surface, fg: PALETTE.good, bold: true },
      skillsArea,
    )
    if (skillsArea.rows >= 3) {
      text(
        frame,
        skillsArea.x + 1,
        skillsArea.y + 2,
        truncate("Installs agentdrive + agentdrive-organizer skills.", Math.max(8, skillsArea.columns - 2)),
        MUTED_BG,
        skillsArea,
      )
    }
  }

  private runWelcomeChoice(choice: string): void {
    if (choice === "connect") {
      this.setStage("client")
    } else if (choice === "demo") {
      this.launchOfflineDemo()
    } else if (choice === "mcp") {
      this.setStage("ready")
    } else if (choice === "workspace") {
      this.cb.onEnterWorkspace("explorer")
    }
  }

  /** Handles keys when the Onboarding Studio is active. Returns true if consumed. */
  handleKey(key: Key, frame: Frame): boolean {
    const inClientInput = frame.focused.startsWith("onboarding-client-path")
    const inAliasInput = frame.focused.startsWith("onboarding-account-alias")
    const inRootInput = frame.focused.startsWith("onboarding-root-folder")

    if (key.name === "escape") {
      if (this.manualPathMode) {
        this.manualPathMode = false
        this.cb.onRedraw()
        return true
      }
      if (this.editingRootFolder) {
        this.editingRootFolder = false
        this.pendingFocusId = "onboarding-mode-list"
        this.cb.onRedraw()
        return true
      }
      if (inAliasInput) {
        frame.focus("onboarding-mode-list")
        this.cb.onRedraw()
        return true
      }
      if (this.stage === "client") {
        this.setStage("welcome")
        return true
      }
      if (this.stage === "account") {
        if (this.loginCtrl.isRunning()) {
          this.loginCtrl.cancel()
        } else {
          this.setStage("client")
        }
        return true
      }
      if (this.stage === "ready") {
        if (this.cb.getAccounts().length > 0) {
          this.cb.onEnterWorkspace("explorer")
        } else {
          this.setStage("welcome")
        }
        return true
      }
      if (this.stage === "welcome" && this.cb.getAccounts().length > 0) {
        this.cb.onEnterWorkspace("explorer")
        return true
      }
      return false
    }

    if (inClientInput || inRootInput) return false

    // Stage 0: Welcome
    if (this.stage === "welcome") {
      const choices = this.cb.getAccounts().length > 0 ? ["connect", "demo", "mcp", "workspace"] : ["connect", "demo", "mcp"]
      if (key.name === "up" || key.name === "down") {
        const idx = Math.max(0, choices.indexOf(this.welcomeChoice))
        const nextIdx = key.name === "down" ? (idx + 1) % choices.length : (idx - 1 + choices.length) % choices.length
        this.welcomeChoice = choices[nextIdx] ?? "connect"
        this.cb.onRedraw()
        return true
      }
      if (key.name === "enter") {
        this.runWelcomeChoice(this.welcomeChoice)
        return true
      }
      if (key.name === "char" && key.alone) {
        if (key.text === "d") {
          this.launchOfflineDemo()
          return true
        }
        if (key.text === "m") {
          this.setStage("ready")
          return true
        }
      }
      return false
    }

    // Stage 1: OAuth Client Setup + Live Radar
    if (this.stage === "client") {
      if (key.name === "mouse" && key.mouse?.action === "press" && key.mouse.button === "left") {
        const mx = key.mouse.x
        const my = key.mouse.y
        for (const h of this.candidateHits) {
          if (mx >= h.x && mx < h.x + h.width && my >= h.y && my < h.y + h.height) {
            this.selectedCandidateIdx = h.index
            this.cb.onRedraw()
            return true
          }
        }
      }

      if (key.name === "up") {
        this.activeStepIdx = (this.activeStepIdx - 1 + CLOUD_STEPS.length) % CLOUD_STEPS.length
        this.cb.onRedraw()
        return true
      }
      if (key.name === "down") {
        this.activeStepIdx = (this.activeStepIdx + 1) % CLOUD_STEPS.length
        this.cb.onRedraw()
        return true
      }
      if (key.name === "char" && key.alone) {
        const candidates = this.scan?.downloads_candidates ?? []
        if (candidates.length > 1) {
          if (key.text === "]" || key.text === "j" || key.text === "s") {
            this.selectedCandidateIdx = (this.selectedCandidateIdx + 1) % candidates.length
            const picked = candidates[this.selectedCandidateIdx]
            if (picked) this.cb.onStatus(`Selected OAuth JSON: ${basename(picked.path)}`)
            this.cb.onRedraw()
            return true
          }
          if (key.text === "[" || key.text === "k") {
            this.selectedCandidateIdx = (this.selectedCandidateIdx - 1 + candidates.length) % candidates.length
            const picked = candidates[this.selectedCandidateIdx]
            if (picked) this.cb.onStatus(`Selected OAuth JSON: ${basename(picked.path)}`)
            this.cb.onRedraw()
            return true
          }
        }
        if (key.text === "o") {
          const step = CLOUD_STEPS[this.activeStepIdx]
          const url = step ? this.scan?.urls?.[step.urlKey] : ""
          if (url) {
            this.openedSteps.add(this.activeStepIdx)
            const opened = this.client.openExternal(url)
            this.cb.onStatus(opened ? `Opened ${step!.title} in browser` : `Open URL manually: ${url}`)
            this.cb.onRedraw()
          }
          return true
        }
        if (key.text === "r") {
          void this.refreshScanAsync()
          this.cb.onStatus("Re-scanned ~/Downloads for client_secret_*.json")
          return true
        }
        if (key.text === "p") {
          this.manualPathMode = true
          this.pendingFocusId = "onboarding-client-path"
          this.cb.onRedraw()
          return true
        }
        if (key.text === "n") {
          if ((this.scan?.clients?.length ?? 0) > 0) {
            this.setStage("account")
          } else {
            this.cb.onStatus("Import a client_secret_*.json first (or press [o] to create one)", true)
          }
          return true
        }
        if (key.text === "i") {
          const cand = candidates[this.selectedCandidateIdx]
          if (cand) {
            this.importClientPath(cand.path)
          } else {
            this.cb.onStatus("No client_secret_*.json detected yet; press [p] to enter path", true)
          }
          return true
        }
      }
      if (key.name === "enter") {
        const cand = this.scan?.downloads_candidates?.[this.selectedCandidateIdx]
        if (cand) {
          this.importClientPath(cand.path)
        } else if ((this.scan?.clients?.length ?? 0) > 0) {
          this.setStage("account")
        } else {
          const step = CLOUD_STEPS[this.activeStepIdx]
          const url = step ? this.scan?.urls?.[step.urlKey] : ""
          if (url) {
            this.openedSteps.add(this.activeStepIdx)
            this.client.openExternal(url)
            this.cb.onStatus(`Opened ${step!.title} in browser`)
          }
        }
        return true
      }
      return false
    }

    // Stage 2: Account Connection
    if (this.stage === "account") {
      if (key.name === "up") {
        this.selectedModeIdx = (this.selectedModeIdx - 1 + ISOLATION_MODES.length) % ISOLATION_MODES.length
        this.cb.onRedraw()
        return true
      }
      if (key.name === "down") {
        this.selectedModeIdx = (this.selectedModeIdx + 1) % ISOLATION_MODES.length
        this.cb.onRedraw()
        return true
      }
      if (inAliasInput) return false

      if (key.name === "left") {
        this.selectedModeIdx = (this.selectedModeIdx - 1 + ISOLATION_MODES.length) % ISOLATION_MODES.length
        this.cb.onRedraw()
        return true
      }
      if (key.name === "right") {
        this.selectedModeIdx = (this.selectedModeIdx + 1) % ISOLATION_MODES.length
        this.cb.onRedraw()
        return true
      }

      if (key.name === "char" && key.alone) {
        if (key.text === "c" && this.loginCtrl.authUrl) {
          this.copyText(frame, "Google OAuth URL", this.loginCtrl.authUrl)
          return true
        }
        if (key.text === "m" && !this.loginCtrl.isRunning()) {
          this.selectedModeIdx = (this.selectedModeIdx + 1) % ISOLATION_MODES.length
          const mode = ISOLATION_MODES[this.selectedModeIdx]
          if (mode) this.cb.onStatus(`Isolation mode: ${mode.id} (${mode.scope})`)
          this.cb.onRedraw()
          return true
        }
        if (key.text === "b" && !this.loginCtrl.isRunning()) {
          this.noBrowser = !this.noBrowser
          this.cb.onStatus(
            this.noBrowser
              ? "Enabled --no-browser (prints OAuth URL for SSH / headless Linux)"
              : "Disabled --no-browser (opens system browser automatically)",
          )
          this.cb.onRedraw()
          return true
        }
        if (key.text === "r" && !this.loginCtrl.isRunning()) {
          const mode = ISOLATION_MODES[this.selectedModeIdx]?.id ?? "agent-disk"
          if (mode !== "agent-disk") {
            this.cb.onStatus("--root-folder only applies to agent-disk mode", true)
            return true
          }
          this.editingRootFolder = true
          this.pendingFocusId = "onboarding-root-folder"
          this.cb.onRedraw()
          return true
        }
        if (key.text === "e" && !this.loginCtrl.isRunning()) {
          frame.focus("onboarding-account-alias")
          this.cb.onRedraw()
          return true
        }
      }
      if (key.name === "enter") {
        this.attemptStartLogin()
        return true
      }
      return false
    }

    // Stage 3: Ready & Agents
    if (this.stage === "ready") {
      if (key.name === "mouse" && key.mouse?.action === "press" && key.mouse.button === "left") {
        const mx = key.mouse.x
        const my = key.mouse.y
        for (const h of this.mcpTabHits) {
          if (mx >= h.x && mx < h.x + h.width && my >= h.y && my < h.y + h.height) {
            this.selectedMcpIdx = h.index
            this.cb.onRedraw()
            return true
          }
        }
      }
      if (key.name === "left") {
        this.selectedMcpIdx = (this.selectedMcpIdx - 1 + MCP_CLIENT_SNIPPETS.length) % MCP_CLIENT_SNIPPETS.length
        this.cb.onRedraw()
        return true
      }
      if (key.name === "right") {
        this.selectedMcpIdx = (this.selectedMcpIdx + 1) % MCP_CLIENT_SNIPPETS.length
        this.cb.onRedraw()
        return true
      }
      if (key.name === "char" && key.alone) {
        if (key.text === "c") {
          const active = MCP_CLIENT_SNIPPETS[this.selectedMcpIdx] ?? MCP_CLIENT_SNIPPETS[0]!
          this.copyText(frame, `${active.label} MCP config`, active.copyText)
          return true
        }
        if (key.text === "s") {
          this.copyText(frame, "Agent Skills install command", AGENT_SKILLS_INSTALL_CMD)
          return true
        }
        if (key.text === "a") {
          this.openLoginFor()
          return true
        }
        if (key.text === "d") {
          this.launchOfflineDemo()
          return true
        }
      }
      if (key.name === "enter" && this.cb.getAccounts().length > 0) {
        this.cb.onEnterWorkspace("explorer")
        return true
      }
      return false
    }

    return false
  }
}
