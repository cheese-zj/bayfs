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
} from "./client.ts"

export type OnboardingStage = "welcome" | "client" | "account" | "ready"

export interface OnboardingCallbacks {
  onStatus: (msg: string, isErr?: boolean) => void
  onAccountsChanged: () => void
  onEnterWorkspace: (tab?: "explorer" | "treemap") => void
  onRedraw: () => void
  getAccounts: () => readonly AccountSummary[]
}

const STAGE_ORDER: readonly OnboardingStage[] = ["welcome", "client", "account", "ready"]
const STAGE_LABELS: Record<OnboardingStage, string> = {
  welcome: "01 Welcome",
  client: "02 OAuth Client",
  account: "03 Connect Drive",
  ready: "04 Wire MCP",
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
    detail: "Audience = External. Add yourself as Test User or Publish App (no CASA audit).",
    urlKey: "auth_overview" as const,
  },
  {
    id: "create_client",
    title: "4. Create 'Desktop app' OAuth Client -> Download JSON",
    detail: "Type = Desktop app (not Web). Leave AI-agent checkbox unticked. Click Download JSON.",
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

const MCP_SNIPPETS: readonly { id: string; label: string; copyText: string; lines: readonly string[] }[] = [
  {
    id: "claude",
    label: "Claude Code",
    copyText: "claude mcp add agentdrive -- agentdrive mcp",
    lines: [
      "# Register the 18-tool Google Drive MCP server in Claude Code:",
      "claude mcp add agentdrive -- agentdrive mcp",
      "",
      "# Optional: install the companion agent skills:",
      "npx skills add cheese-zj/agentdrive",
    ],
  },
  {
    id: "cursor",
    label: "Cursor / Claude Desktop",
    copyText: JSON.stringify({ mcpServers: { agentdrive: { command: "agentdrive", args: ["mcp"] } } }, null, 2),
    lines: [
      "{",
      '  "mcpServers": {',
      '    "agentdrive": {',
      '      "command": "agentdrive",',
      '      "args": ["mcp"]',
      "    }",
      "  }",
      "}",
    ],
  },
  {
    id: "codex",
    label: "Codex CLI",
    copyText: '[mcp_servers.agentdrive]\ncommand = "agentdrive"\nargs = ["mcp"]',
    lines: [
      "# Add to ~/.codex/config.toml:",
      "[mcp_servers.agentdrive]",
      'command = "agentdrive"',
      'args = ["mcp"]',
    ],
  },
]

const SURFACE_BG: StyleInput = { bg: PALETTE.surface, fg: PALETTE.ink }
const MUTED_BG: StyleInput = { bg: PALETTE.surface, fg: PALETTE.muted }
const WHITE_BOLD: StyleInput = { bg: PALETTE.surface, fg: PALETTE.white, bold: true }

export class OnboardingStudio {
  private readonly client: AgentDriveClient
  private readonly cb: OnboardingCallbacks
  private readonly loginCtrl: LoginController
  private readonly scanDirOverride?: string

  stage: OnboardingStage = "welcome"
  private readonly progressSpring = createSpring(0.25, { stiffness: 170, damping: 24 })
  private readonly quotaSpring = createSpring(0, { stiffness: 140, damping: 22 })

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

  // Stage 2: Account connection
  accountAlias = "personal"
  selectedModeIdx = 0
  editingAlias = false

  // Stage 3: Ready + MCP copy
  selectedMcpIdx = 0

  constructor(client: AgentDriveClient, cb: OnboardingCallbacks, scanDirOverride?: string) {
    this.client = client
    this.cb = cb
    this.scanDirOverride = scanDirOverride
    this.loginCtrl = new LoginController(client.bin, () => client.env, cb.onRedraw)
    this.refreshScanSync()
  }

  /** Starts background polling of ~/Downloads when viewing the OAuth Client stage. */
  setActive(active: boolean): void {
    if (active && this.stage === "client") {
      this.startRadarPolling()
    } else if (!active) {
      this.stopRadarPolling()
    }
  }

  dispose(): void {
    this.stopRadarPolling()
    this.loginCtrl.cancel()
  }

  setStage(next: OnboardingStage): void {
    this.stage = next
    const idx = STAGE_ORDER.indexOf(next)
    this.progressSpring.to((idx + 1) / STAGE_ORDER.length)
    this.manualPathMode = false
    this.editingAlias = false
    if (next === "client") {
      void this.refreshScanAsync()
      this.startRadarPolling()
    } else {
      this.stopRadarPolling()
    }
    if (next === "ready") {
      const acct = this.cb.getAccounts()[0]
      const ratio = acct && acct.quota_limit > 0 ? acct.quota_usage / acct.quota_limit : 0.14
      this.quotaSpring.to(Math.min(1, Math.max(0.03, ratio)))
    }
    this.cb.onRedraw()
  }

  private startRadarPolling(): void {
    if (this.pollTimer) return
    this.pollTimer = setInterval(() => {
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
      if (this.selectedCandidateIdx >= (this.scan.downloads_candidates?.length ?? 0)) {
        this.selectedCandidateIdx = 0
      }
    } catch {
      // Keep previous scan snapshot on transient failure.
    }
  }

  async refreshScanAsync(): Promise<void> {
    if (this.scanning) return
    this.scanning = true
    this.cb.onRedraw()
    try {
      this.scan = await this.client.authScanAsync(this.scanDirOverride)
      if (this.selectedCandidateIdx >= (this.scan.downloads_candidates?.length ?? 0)) {
        this.selectedCandidateIdx = 0
      }
    } catch (err) {
      this.cb.onStatus(`OAuth scan failed: ${(err as Error).message}`, true)
    } finally {
      this.scanning = false
      this.cb.onRedraw()
    }
  }

  private importClientPath(pathStr: string): void {
    const clean = pathStr.trim()
    if (!clean || this.importing) return
    this.importing = true
    this.cb.onStatus(`Importing Desktop App OAuth JSON...`)
    this.cb.onRedraw()
    this.client
      .authImportClientAsync(clean, "default")
      .then((entry) => {
        this.importing = false
        this.manualPathMode = false
        this.manualPathValue = ""
        this.refreshScanSync()
        this.cb.onStatus(`Imported OAuth client (${entry.project_id || entry.name})`)
        this.setStage("account")
      })
      .catch((err) => {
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
    const dest = mkdtempSync(join(tmpdir(), "agentdrive-demo-tui-"))
    this.client
      .seedDemoSandboxAsync(dest, "hard")
      .then((res) => {
        this.seedingDemo = false
        this.client.setEnv({
          ...this.client.env,
          AGENTDRIVE_CONFIG_DIR: res.config_dir,
          AGENTDRIVE_DATA_DIR: res.data_dir,
          AGENTDRIVE_MOCK_DIR: res.mock_dir,
        })
        this.cb.onAccountsChanged()
        this.cb.onStatus("Offline demo ready · personal + work Drives indexed in SQLite")
        this.cb.onEnterWorkspace("explorer")
      })
      .catch((err) => {
        this.seedingDemo = false
        this.cb.onStatus(`Demo seed failed: ${(err as Error).message}`, true)
        this.cb.onRedraw()
      })
  }

  private startLogin(): void {
    const alias = this.accountAlias.trim() || "personal"
    const mode = ISOLATION_MODES[this.selectedModeIdx]?.id ?? "agent-disk"
    this.cb.onStatus(`Waiting for Google OAuth sign-in for "${alias}" (${mode})...`)
    this.loginCtrl.start(alias, mode, (ok, detail) => {
      if (ok) {
        this.cb.onAccountsChanged()
        this.cb.onStatus(detail)
        this.setStage("ready")
      } else {
        this.cb.onStatus(`Login failed: ${detail}`, true)
        this.cb.onRedraw()
      }
    })
  }

  /** Renders the entire Onboarding Studio inside `rect`. */
  draw(frame: Frame, rect: Rect): void {
    // Keep white animations alive smoothly while the onboarding studio is visible.
    frame.animate()
    const timeSec = frame.time / 1000
    const progress = this.progressSpring.update(frame)

    paint(frame, rect, { bg: PALETTE.ground, fg: PALETTE.ink })
    const [stepperBar, body] = split(rect, "rows", [3, -1])

    this.drawStepper(frame, stepperBar, progress, timeSec)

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
  }

  private drawStepper(frame: Frame, rect: Rect, progress: number, timeSec: number): void {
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
        x = drawShimmerText(frame, x, rect.y + 1, label, timeSec, { bg: PALETTE.surface, bold: true, speed: 14, clip: rect })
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
        x = text(frame, x, rect.y + 1, "   ───   ", { bg: PALETTE.surface, fg: PALETTE.faint }, rect)
      }
    }

    const clientCount = this.scan?.clients.length ?? 0
    const acctCount = this.cb.getAccounts().length
    const pill = `clients:${clientCount}  accounts:${acctCount}`
    if (rect.columns - (x - rect.x) > pill.length + 3) {
      text(frame, rect.x + rect.columns - pill.length - 2, rect.y + 1, pill, MUTED_BG, rect)
    }

    drawWhiteProgressBar(frame, { x: rect.x, y: rect.y + 2, columns: rect.columns, rows: 1 }, progress, {
      bg: PALETTE.surface,
      fillFg: PALETTE.white,
      trackFg: "#1f1f23",
      shimmerTime: timeSec,
    })
  }

  private drawWelcome(frame: Frame, rect: Rect, timeSec: number): void {
    const heroRows = Math.min(10, Math.max(6, Math.floor(rect.rows * 0.36)))
    const [heroRect, lowerRect] = split(rect, "rows", [heroRows, -1])

    // Top banner: signature monochrome white light-wave silk shader!
    drawWhiteSilkShader(frame, heroRect, 0.92)
    const midY = heroRect.y + Math.floor(heroRect.rows / 2)
    const bannerTitle = "  ◆  A G E N T D R I V E  "
    const bannerSub = "  Safe Google Drive MCP server · Local SQLite index · 1-click rollback  "
    const tx = heroRect.x + Math.max(1, Math.floor((heroRect.columns - bannerTitle.length) / 2))
    const sx = heroRect.x + Math.max(1, Math.floor((heroRect.columns - bannerSub.length) / 2))
    text(frame, tx, Math.max(heroRect.y + 1, midY - 1), bannerTitle, { bg: "#080808", fg: PALETTE.white, bold: true }, heroRect)
    if (heroRect.rows >= 5) {
      drawShimmerText(frame, sx, Math.min(heroRect.y + heroRect.rows - 2, midY + 1), truncate(bannerSub, heroRect.columns - 2), timeSec, {
        bg: "#080808",
        speed: 20,
        clip: heroRect,
      })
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
      { value: "mcp", label: "▸  Wire MCP Server            Claude Code, Cursor & Codex config" },
    ]
    if (hasAccounts) {
      items.push({ value: "workspace", label: "▸  Return to Workspace        Open Explorer, Treemap & Mount" })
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
        onHighlight: (v) => (this.welcomeChoice = v),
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
    const bullets = [
      ["Isolated by default", "drive.file restricts agents to AgentDrive/"],
      ["Instant SQLite index", "tree/ls/audit in <5 ms with 0 API calls"],
      ["Atomic 1-click undo", "Every plan writes a rollback journal"],
      process.platform === "darwin"
        ? ["Native macOS mount", "File Provider (--native) or WebDAV, 0 kext"]
        : ["Local Drive mount", "Zero-kext WebDAV (GVfs / davfs2 / loopback)"],
      ["No CASA / no limits", "Your own private GCP Desktop App client"],
    ]
    let y = infoInner.y
    for (const [head, bodyLine] of bullets) {
      if (y + 1 >= infoInner.y + infoInner.rows) break
      text(frame, infoInner.x + 1, y, `◆ ${head}`, WHITE_BOLD, infoInner)
      text(frame, infoInner.x + 3, y + 1, truncate(bodyLine!, Math.max(8, infoInner.columns - 4)), MUTED_BG, infoInner)
      y += 2
      if (y < infoInner.y + infoInner.rows - 1) y += 1
    }
  }

  private drawClientStep(frame: Frame, rect: Rect, timeSec: number): void {
    const [leftPane, rightPane] = split(rect, "columns", [-1, Math.min(54, Math.floor(rect.columns * 0.46))], 1)

    // Left: 4-step interactive Google Cloud checklist.
    const stepInner = drawHairlinePanel(frame, leftPane, {
      title: "Step 1 · Private Google Cloud Desktop OAuth Client (~2 min once)",
      badge: "↑↓ · [o] open browser",
      focused: !this.manualPathMode,
    })

    const [stepsArea, inputArea] = split(stepInner, "rows", [-1, 5])
    let y = stepsArea.y
    for (let i = 0; i < CLOUD_STEPS.length; i++) {
      const s = CLOUD_STEPS[i]!
      const selected = i === this.activeStepIdx
      const opened = this.openedSteps.has(i)
      const bg = selected ? PALETTE.raised : PALETTE.surface
      if (y + 2 >= stepsArea.y + stepsArea.rows) break
      paint(frame, { x: stepsArea.x, y, columns: stepsArea.columns, rows: 3 }, { bg, fg: PALETTE.ink })
      const lead = selected ? "▏ " : "  "
      const mark = opened ? "✓ " : "○ "
      text(
        frame,
        stepsArea.x,
        y,
        truncate(`${lead}${mark}${s.title}`, stepsArea.columns - 1),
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
      if (url) {
        text(
          frame,
          stepsArea.x + 4,
          y + 2,
          truncate(url, Math.max(8, stepsArea.columns - 5)),
          { bg, fg: selected ? PALETTE.accent : PALETTE.faint },
          stepsArea,
        )
      }
      y += 4
    }

    // Manual JSON path import bar at bottom of left pane.
    paint(frame, inputArea, { bg: PALETTE.raised, fg: PALETTE.ink })
    text(
      frame,
      inputArea.x + 1,
      inputArea.y,
      this.manualPathMode
        ? "Paste or drag client_secret_*.json path, then press Enter (Esc to cancel):"
        : "Already have the JSON elsewhere? Press [p] to paste a file path.",
      { bg: PALETTE.raised, fg: this.manualPathMode ? PALETTE.white : PALETTE.muted, bold: this.manualPathMode },
      inputArea,
    )
    if (this.manualPathMode) {
      Input.Root(
        frame,
        {
          id: "onboarding-client-path",
          label: "OAuth JSON Path",
          placeholder: "~/Downloads/client_secret_....json",
          value: this.manualPathValue,
          onValueChange: (val) => (this.manualPathValue = val),
          onSubmit: (val) => this.importClientPath(val),
        },
        (ir) => Input.Field(ir, { x: inputArea.x + 1, y: inputArea.y + 2, columns: Math.max(8, inputArea.columns - 2), rows: 1 }),
      )
    } else {
      text(
        frame,
        inputArea.x + 1,
        inputArea.y + 2,
        truncate("[o] Open URL  [r] Re-scan  [i/Enter] Import  [Esc] Back", Math.max(8, inputArea.columns - 2)),
        { bg: PALETTE.raised, fg: PALETTE.secondary },
        inputArea,
      )
    }

    // Right: Animated White Radar + Detected Candidates / Ready Clients.
    const radarInner = drawHairlinePanel(frame, rightPane, {
      title: "Live ~/Downloads OAuth Radar",
      badge: this.scanning ? "scanning" : "auto 2s",
    })
    const radarHeight = Math.min(13, Math.max(7, Math.floor(radarInner.rows * 0.52)))
    const [radarRect, candRect] = split(radarInner, "rows", [radarHeight, -1])

    const clients = this.scan?.clients ?? []
    const candidates = this.scan?.downloads_candidates ?? []
    drawWhiteRadar(frame, radarRect, timeSec, {
      active: true,
      lockedCount: candidates.length + clients.length,
      label:
        candidates.length > 0
          ? `● LOCKED · ${candidates.length} Desktop OAuth JSON file(s) detected`
          : clients.length > 0
            ? `✓ OAuth client "${clients[0]!.name}" ready (${clients[0]!.project_id || "imported"})`
            : undefined,
    })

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
      text(frame, candRect.x + 1, cy, "Detected in ~/Downloads (press [Enter] to import):", WHITE_BOLD, candRect)
      cy += 1
      for (let i = 0; i < Math.min(3, candidates.length); i++) {
        const c = candidates[i]!
        const chosen = i === this.selectedCandidateIdx
        text(
          frame,
          candRect.x + 1,
          cy++,
          truncate(`${chosen ? "▸ " : "  "}${basename(c.path)}`, candRect.columns - 2),
          { bg: chosen ? PALETTE.raised : PALETTE.surface, fg: chosen ? PALETTE.white : PALETTE.secondary, bold: chosen },
          candRect,
        )
        if (cy < candRect.y + candRect.rows) {
          text(
            frame,
            candRect.x + 3,
            cy++,
            truncate(`project: ${c.project_id || "desktop-app"}`, candRect.columns - 4),
            MUTED_BG,
            candRect,
          )
        }
      }
      cy += 1
    }

    if (clients.length > 0 && cy < candRect.y + candRect.rows - 1) {
      text(frame, candRect.x + 1, cy++, "Already imported (press [n] to connect an account):", { bg: PALETTE.surface, fg: PALETTE.good, bold: true }, candRect)
      for (const cl of clients.slice(0, 3)) {
        if (cy >= candRect.y + candRect.rows) break
        text(
          frame,
          candRect.x + 1,
          cy++,
          truncate(`  ✓ ${cl.name}  project=${cl.project_id || "-"}`, candRect.columns - 2),
          SURFACE_BG,
          candRect,
        )
      }
    } else if (candidates.length === 0 && cy < candRect.y + candRect.rows - 1) {
      text(frame, candRect.x + 1, cy++, "Waiting for client_secret_*.json in ~/Downloads.", MUTED_BG, candRect)
      text(frame, candRect.x + 1, cy++, "Follow steps 1–4 on the left; radar picks it up automatically.", MUTED_BG, candRect)
    }
  }

  private drawAccountStep(frame: Frame, rect: Rect, timeSec: number): void {
    const [leftPane, rightPane] = split(rect, "columns", [-1, Math.min(54, Math.floor(rect.columns * 0.46))], 1)

    const formInner = drawHairlinePanel(frame, leftPane, {
      title: "Step 2 · Connect Google Account & Safety Boundary",
      badge: "↑↓ mode · [Enter] sign in",
      focused: true,
    })

    const [aliasArea, modesArea, actionsArea] = split(formInner, "rows", [4, -1, 3])
    text(frame, aliasArea.x + 1, aliasArea.y, "Account alias (e.g. personal, gemini-2tb, work):", WHITE_BOLD, aliasArea)
    Input.Root(
      frame,
      {
        id: "onboarding-account-alias",
        label: "Account Alias",
        placeholder: "personal",
        value: this.accountAlias,
        onValueChange: (val) => (this.accountAlias = val),
        onSubmit: () => this.startLogin(),
      },
      (ir) => Input.Field(ir, { x: aliasArea.x + 1, y: aliasArea.y + 2, columns: Math.max(12, aliasArea.columns - 2), rows: 1 }),
    )

    text(frame, modesArea.x + 1, modesArea.y, "Choose isolation & OAuth scope mode ([↑/↓] or [Tab]):", MUTED_BG, modesArea)
    let my = modesArea.y + 2
    for (let i = 0; i < ISOLATION_MODES.length; i++) {
      const m = ISOLATION_MODES[i]!
      const selected = i === this.selectedModeIdx
      const bg = selected ? PALETTE.raised : PALETTE.surface
      if (my + 2 >= modesArea.y + modesArea.rows) break
      paint(frame, { x: modesArea.x, y: my, columns: modesArea.columns, rows: 3 }, { bg, fg: PALETTE.ink })
      text(
        frame,
        modesArea.x + 1,
        my,
        `${selected ? "●" : "○"} ${m.label}   [${m.scope}]`,
        { bg, fg: selected ? PALETTE.white : PALETTE.secondary, bold: selected },
        modesArea,
      )
      text(
        frame,
        modesArea.x + 3,
        my + 1,
        truncate(m.detail, Math.max(8, modesArea.columns - 4)),
        { bg, fg: selected ? PALETTE.ink : PALETTE.muted },
        modesArea,
      )
      my += 4
    }

    const readyClient = (this.scan?.clients.length ?? 0) > 0
    text(
      frame,
      actionsArea.x + 1,
      actionsArea.y + 1,
      readyClient
        ? "[Enter] Authenticate in browser & sync SQLite   [Esc] Back"
        : "No OAuth client imported yet — press [Esc] to import client_secret_*.json first.",
      { bg: PALETTE.surface, fg: readyClient ? PALETTE.white : PALETTE.warn, bold: readyClient },
      actionsArea,
    )

    // Right pane: Live OAuth PKCE Progress & Log Stream.
    const liveInner = drawHairlinePanel(frame, rightPane, {
      title: "OAuth PKCE & Initial SQLite Sync",
      badge: this.loginCtrl.state,
    })
    const [orbRect, logRect] = split(liveInner, "rows", [9, -1])
    drawWhiteRadar(frame, orbRect, timeSec, {
      active: this.loginCtrl.isRunning(),
      lockedCount: this.loginCtrl.state === "success" ? 2 : 0,
      label:
        this.loginCtrl.isRunning()
          ? `${whiteSpinner(timeSec)} Waiting for Google sign-in in browser...`
          : this.loginCtrl.state === "success"
            ? `✓ Connected "${this.loginCtrl.accountName}"`
            : this.loginCtrl.state === "error"
              ? `✗ ${truncate(this.loginCtrl.errorMessage, Math.max(10, orbRect.columns - 4))}`
              : "Press [Enter] on the left to start PKCE browser sign-in",
    })

    const logLines =
      this.loginCtrl.logs.length > 0
        ? this.loginCtrl.logs
        : [
            "What happens when you press Enter:",
            "  1. Starts a local 127.0.0.1 PKCE callback server.",
            "  2. Opens Google sign-in in your default browser.",
            "  3. Saves tokens with 0600 permissions locally.",
            "  4. Indexes Drive metadata into local SQLite.",
            "",
            this.loginCtrl.authUrl ? "Press [c] to copy the OAuth URL." : "",
          ].filter(Boolean)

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
    const [topBanner, body] = split(rect, "rows", [6, -1])
    drawWhiteSilkShader(frame, topBanner, 0.72)
    const accts = this.cb.getAccounts()
    const headline =
      accts.length > 0
        ? `  ✓  ${accts.length} Google Drive account(s) connected & indexed in SQLite  `
        : "  ◆  Wire agentdrive into Claude Code, Cursor, Codex, or Gemini CLI  "
    const hx = topBanner.x + Math.max(1, Math.floor((topBanner.columns - headline.length) / 2))
    text(frame, hx, topBanner.y + 2, truncate(headline, topBanner.columns - 2), { bg: "#080808", fg: PALETTE.white, bold: true }, topBanner)

    const [leftPane, rightPane] = split(body, "columns", [-1, Math.min(58, Math.floor(body.columns * 0.52))], 1)

    // Left: Connected accounts & spring-animated quota meters.
    const acctInner = drawHairlinePanel(frame, leftPane, {
      title: "Connected Accounts & Storage",
      badge: "[a] add another",
    })
    const animRatio = this.quotaSpring.update(frame)
    let ay = acctInner.y
    if (accts.length === 0) {
      text(frame, acctInner.x + 1, ay + 1, "No accounts connected yet.", MUTED_BG, acctInner)
      text(frame, acctInner.x + 1, ay + 3, "Press [a] to connect your Google Drive or [d] for the 10s demo.", WHITE_BOLD, acctInner)
    } else {
      for (const a of accts.slice(0, 5)) {
        if (ay + 3 >= acctInner.y + acctInner.rows) break
        text(frame, acctInner.x + 1, ay, `◆ ${a.name}  (${a.email || a.mode})`, WHITE_BOLD, acctInner)
        text(
          frame,
          acctInner.x + 3,
          ay + 1,
          `mode=${a.mode}  access=${a.access}  indexed=${a.indexed_files} items`,
          MUTED_BG,
          acctInner,
        )
        const target = a.quota_limit > 0 ? a.quota_usage / a.quota_limit : 0.12
        const barW = Math.max(12, Math.min(28, acctInner.columns - 26))
        drawWhiteProgressBar(frame, { x: acctInner.x + 3, y: ay + 2, columns: barW, rows: 1 }, Math.min(target, animRatio), {
          bg: PALETTE.surface,
          fillFg: PALETTE.white,
          shimmerTime: timeSec,
        })
        const freeLabel = a.quota_limit > 0 ? ` ${formatBytes(a.quota_free)} free` : " local mock"
        text(frame, acctInner.x + 3 + barW, ay + 2, freeLabel, { bg: PALETTE.surface, fg: PALETTE.good }, acctInner)
        ay += 4
      }
    }

    const footY = acctInner.y + acctInner.rows - 2
    if (footY > ay) {
      text(
        frame,
        acctInner.x + 1,
        footY,
        "[Enter] Open Explorer   [2] Storage Treemap   [a] Add Account",
        WHITE_BOLD,
        acctInner,
      )
    }

    // Right: One-Key Copy MCP Config Switcher.
    const mcpInner = drawHairlinePanel(frame, rightPane, {
      title: "Copy MCP Client Config",
      badge: "[←/→] switch · [c] copy",
      focused: true,
    })
    const [tabLine, codeArea] = split(mcpInner, "rows", [2, -1])
    let tx = tabLine.x + 1
    for (let i = 0; i < MCP_SNIPPETS.length; i++) {
      const s = MCP_SNIPPETS[i]!
      const active = i === this.selectedMcpIdx
      const style: StyleInput = active
        ? { bg: PALETTE.white, fg: "#000000", bold: true }
        : { bg: PALETTE.raised, fg: PALETTE.secondary }
      tx = text(frame, tx, tabLine.y, ` ${s.label} `, style, tabLine) + 1
    }

    const activeSnippet = MCP_SNIPPETS[this.selectedMcpIdx] ?? MCP_SNIPPETS[0]!
    paint(frame, codeArea, { bg: PALETTE.raised, fg: PALETTE.ink })
    for (let i = 0; i < activeSnippet.lines.length; i++) {
      if (codeArea.y + 1 + i >= codeArea.y + codeArea.rows - 1) break
      const ln = activeSnippet.lines[i]!
      const isComment = ln.startsWith("#")
      text(
        frame,
        codeArea.x + 2,
        codeArea.y + 1 + i,
        truncate(ln, Math.max(8, codeArea.columns - 4)),
        { bg: PALETTE.raised, fg: isComment ? PALETTE.muted : PALETTE.white },
        codeArea,
      )
    }
    text(
      frame,
      codeArea.x + 2,
      codeArea.y + codeArea.rows - 1,
      "Press [c] to copy snippet to clipboard",
      { bg: PALETTE.raised, fg: PALETTE.accent },
      codeArea,
    )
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

  /** Handles keys when the Setup / Onboarding tab is active. Returns true if consumed. */
  handleKey(key: Key, frame: Frame): boolean {
    const inClientInput = frame.focused.startsWith("onboarding-client-path")
    const inAliasInput = frame.focused.startsWith("onboarding-account-alias")

    if (key.name === "escape") {
      if (this.manualPathMode) {
        this.manualPathMode = false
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

    if (inClientInput) return false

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
        if (key.text === "o") {
          const step = CLOUD_STEPS[this.activeStepIdx]
          const url = step ? this.scan?.urls?.[step.urlKey] : ""
          if (url) {
            this.openedSteps.add(this.activeStepIdx)
            this.client.openExternal(url)
            this.cb.onStatus(`Opened ${step!.title} in browser`)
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
          this.cb.onRedraw()
          return true
        }
        if (key.text === "n") {
          if ((this.scan?.clients.length ?? 0) > 0) {
            this.setStage("account")
          } else {
            this.cb.onStatus("Import a client_secret_*.json first (or press [o] to create one)", true)
          }
          return true
        }
        if (key.text === "i") {
          const cand = this.scan?.downloads_candidates?.[this.selectedCandidateIdx]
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
        } else if ((this.scan?.clients.length ?? 0) > 0) {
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
      if (key.name === "char" && key.alone && key.text === "c" && this.loginCtrl.authUrl) {
        frame.copy(this.loginCtrl.authUrl)
        this.cb.onStatus("Copied Google OAuth URL to clipboard")
        return true
      }
      if (key.name === "enter") {
        if ((this.scan?.clients.length ?? 0) === 0) {
          this.cb.onStatus("No OAuth client imported yet — press [Esc] to import JSON first", true)
          return true
        }
        this.startLogin()
        return true
      }
      return false
    }

    // Stage 3: Ready + MCP Quick-Wire
    if (this.stage === "ready") {
      if (key.name === "left") {
        this.selectedMcpIdx = (this.selectedMcpIdx - 1 + MCP_SNIPPETS.length) % MCP_SNIPPETS.length
        this.cb.onRedraw()
        return true
      }
      if (key.name === "right") {
        this.selectedMcpIdx = (this.selectedMcpIdx + 1) % MCP_SNIPPETS.length
        this.cb.onRedraw()
        return true
      }
      if (key.name === "char" && key.alone) {
        if (key.text === "c") {
          const active = MCP_SNIPPETS[this.selectedMcpIdx] ?? MCP_SNIPPETS[0]!
          frame.copy(active.copyText)
          this.cb.onStatus(`Copied ${active.label} MCP config to clipboard`)
          return true
        }
        if (key.text === "a") {
          this.setStage("account")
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
