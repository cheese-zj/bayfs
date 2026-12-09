import { execFileSync } from "node:child_process"
import { mkdirSync, mkdtempSync, rmSync, writeFileSync } from "node:fs"
import { tmpdir } from "node:os"
import { dirname, join, resolve } from "node:path"
import { fileURLToPath } from "node:url"
import { createTestApp, type TestCell } from "tui"
import { createAgentDriveApp } from "../src/app.ts"
import { AgentDriveClient, resolveBinaryPath } from "../src/client.ts"

interface CapturedCell {
  t: string
  fg: string
  bg: string
  b?: 1
  d?: 1
  u?: 1
}

interface CapturedFrame {
  scene: string
  caption: string
  subcaption: string
  stillName?: string
  rows: CapturedCell[][]
}

const COLS = 132
const ROWS = 36

function normalizeColor(c: TestCell["fg"], fallback: string): string {
  if (typeof c === "string" && c.startsWith("#")) return c
  return fallback
}

function snapFrame(
  app: ReturnType<typeof createTestApp>,
  scene: string,
  caption: string,
  subcaption: string,
  stillName?: string,
): CapturedFrame {
  app.settle()
  const rows: CapturedCell[][] = []
  for (let y = 0; y < ROWS; y++) {
    const row: CapturedCell[] = []
    for (let x = 0; x < COLS; x++) {
      const cell = app.cell(x, y)
      const item: CapturedCell = {
        t: cell.text || " ",
        fg: normalizeColor(cell.fg, "#ededed"),
        bg: normalizeColor(cell.bg, "#050505"),
      }
      if (cell.bold) item.b = 1
      if (cell.dim) item.d = 1
      if (cell.underline) item.u = 1
      row.push(item)
    }
    rows.push(row)
  }
  return { scene, caption, subcaption, stillName, rows }
}

async function waitForMatch(app: ReturnType<typeof createTestApp>, re: RegExp, timeoutMs = 5000): Promise<void> {
  const start = Date.now()
  while (Date.now() - start < timeoutMs) {
    app.settle()
    if (re.test(app.screen().join("\n"))) return
    await new Promise((r) => setTimeout(r, 30))
  }
  console.warn(`waitForMatch timed out after ${timeoutMs}ms waiting for ${re}`)
}

const here = dirname(fileURLToPath(import.meta.url))
const repoRoot = resolve(here, "../..")
const outPath = process.argv[2] ? resolve(process.argv[2]) : resolve(repoRoot, ".showcase-frames.json")
const bin = resolveBinaryPath()

const frames: CapturedFrame[] = []

// --- PART 1: Realistic 9 TB Multi-Account Showcase (Overview, Treemap, Hygiene & Plans, Filter) ---
const demoDir = mkdtempSync(join(tmpdir(), "agentdrive-9tb-"))
try {
  execFileSync(process.execPath, [join(repoRoot, "scripts", "seed-showcase.mjs"), demoDir], {
    env: { ...process.env, AGENTDRIVE_BIN: bin },
    encoding: "utf8",
  })

  const env: NodeJS.ProcessEnv = {
    ...process.env,
    AGENTDRIVE_CONFIG_DIR: join(demoDir, "config"),
    AGENTDRIVE_DATA_DIR: join(demoDir, "data"),
    AGENTDRIVE_MOCK_DIR: join(demoDir, "mock"),
  }

  const client = new AgentDriveClient(bin, env)
  const { view, keys, theme, cleanup } = createAgentDriveApp(client, { tab: "overview" })
  const app = createTestApp({ columns: COLS, rows: ROWS, mouse: true, view, keys, theme })

  try {
    // 1A: Tab 1 — Pooled Multi-Account Overview (5.09 TB / 9.00 TB, Health Grade C, Categories, Staleness, Spotlight)
    await waitForMatch(app, /Drive Health & Agent-Readiness/)
    await waitForMatch(app, /Storage by Category/)
    for (let i = 0; i < 28; i++) {
      app.advance(66)
      frames.push(
        snapFrame(
          app,
          "overview",
          "01 · Pooled Multi-Account Overview",
          "5.09 TB / 9.00 TB across 3 accounts · Health grade, categories, and staleness",
          i === 16 ? "screenshot-overview" : undefined,
        ),
      )
    }

    // 1B: Tab 2 — Multi-Level DaisyDisk Storage Treemap (1.42 TB personal Drive!)
    app.press("2")
    await waitForMatch(app, /Video_Projects/)
    for (let i = 0; i < 26; i++) {
      app.advance(66)
      frames.push(
        snapFrame(
          app,
          "treemap",
          "02 · Multi-Level Storage Treemap",
          "1.42 TB mapped from local SQLite · Nested folders & exact duplicates in amber",
          i === 16 ? "screenshot-treemap" : undefined,
        ),
      )
    }

    // Step down onto Backups (contains 92 GB duplicate MacBookPro_M3_2025 (1).dmg!) and then drill into Video_Projects
    app.focus("treemap-list")
    app.press("down")
    app.press("down")
    app.press("down")
    for (let i = 0; i < 16; i++) {
      app.advance(66)
      frames.push(
        snapFrame(
          app,
          "treemap-select",
          "02 · Highlight Duplicates Instantly",
          "92 GB MacBook backup duplicate & 44 GB video copy flagged without downloading a byte",
        ),
      )
    }
    // Drill into Video_Projects
    app.press("up")
    app.press("up")
    app.press("up")
    app.press("enter")
    await waitForMatch(app, /2026_Launch_Film/)
    for (let i = 0; i < 22; i++) {
      app.advance(66)
      frames.push(
        snapFrame(
          app,
          "treemap-drill",
          "02 · Drill Into Any Folder",
          "Explore 542 GB of 4K ProRes & podcast footage interactively with keyboard or mouse",
          i === 14 ? "screenshot-treemap-drill" : undefined,
        ),
      )
    }

    // 1C: Tab 3 — Hygiene & Plans (370 GB duplicate waste, 1-click plan compile, apply & rollback!)
    app.press("3")
    await waitForMatch(app, /MacBookPro_M3_2025/)
    for (let i = 0; i < 18; i++) {
      app.advance(66)
      frames.push(
        snapFrame(
          app,
          "hygiene",
          "03 · Hygiene & Declarative Cleanup Plans",
          "370 GB wasted in intra-account & cross-account duplicates + clutter & empty folders",
        ),
      )
    }

    // Press 'g' to compile a validated cleanup plan and wait strictly for ✓ VALID!
    app.press("g")
    await waitForMatch(app, /✓ VALID/, 8000)
    for (let i = 0; i < 24; i++) {
      app.advance(66)
      frames.push(
        snapFrame(
          app,
          "hygiene-plan",
          "03 · Validated Plan & 1-Click Undo",
          "136 GB duplicate cleanup validated offline · Dry-run, apply, or roll back anytime",
          i === 14 ? "screenshot-dedupe" : undefined,
        ),
      )
    }

    // Apply ('e') and Rollback ('u') live — wait for exact completion strings!
    app.press("e")
    await waitForMatch(app, /Journal saved:/, 8000)
    for (let i = 0; i < 16; i++) {
      app.advance(66)
      frames.push(
        snapFrame(
          app,
          "hygiene-applied",
          "03 · Applied With Atomic Rollback Journal",
          "136 GB moved safely to Trash · Press [u] anytime to restore every file cleanly",
        ),
      )
    }
    app.press("u")
    await waitForMatch(app, /Rolled back/, 8000)
    for (let i = 0; i < 16; i++) {
      app.advance(66)
      frames.push(
        snapFrame(
          app,
          "hygiene-undo",
          "03 · 1-Click Rollback Complete",
          "Every trashed duplicate restored cleanly to its exact original Drive location",
        ),
      )
    }

    // 1D: Instant Filter Modal (Ctrl+F) across all 3 accounts (personal, studio-5tb, work)!
    app.press("1")
    await waitForMatch(app, /Drive Health & Agent-Readiness/)
    app.press("ctrl+f")
    for (const ch of "2026") {
      app.type(ch)
      app.advance(66)
    }
    await waitForMatch(app, /Acme_2026_Campaign_Masters/, 8000)
    for (let i = 0; i < 22; i++) {
      app.advance(66)
      frames.push(
        snapFrame(
          app,
          "filter-modal",
          "04 · Instant Multi-Account Filter (Ctrl+F)",
          "Search across 9 TB of pooled Google Drives in milliseconds from local SQLite",
          i === 12 ? "screenshot-filter" : undefined,
        ),
      )
    }
    app.press("escape")
  } finally {
    await cleanup()
  }
} finally {
  rmSync(demoDir, { recursive: true, force: true })
}

// --- PART 2: Guided Setup Studio (Live White Braille OAuth Radar) ---
const onboardDir = mkdtempSync(join(tmpdir(), "agentdrive-onboard-"))
try {
  const cfgDir = join(onboardDir, "config")
  const dataDir = join(onboardDir, "data")
  const dlDir = join(onboardDir, "downloads")
  mkdirSync(cfgDir, { recursive: true })
  mkdirSync(dataDir, { recursive: true })
  mkdirSync(dlDir, { recursive: true })

  writeFileSync(
    join(dlDir, "client_secret_my_agentdrive.json"),
    JSON.stringify({
      installed: {
        client_id: "1234567890-agentdrive.apps.googleusercontent.com",
        project_id: "my-agentdrive-2tb",
        auth_uri: "https://accounts.google.com/o/oauth2/auth",
        token_uri: "https://oauth2.googleapis.com/token",
        client_secret: "GOCSPX-demo-showcase-secret",
        redirect_uris: ["http://localhost"],
      },
    }),
    "utf8",
  )

  const env: NodeJS.ProcessEnv = {
    ...process.env,
    AGENTDRIVE_CONFIG_DIR: cfgDir,
    AGENTDRIVE_DATA_DIR: dataDir,
  }
  const client = new AgentDriveClient(bin, env)
  const { view, keys, theme, cleanup } = createAgentDriveApp(client, { scanDir: dlDir })
  const app = createTestApp({ columns: COLS, rows: ROWS, mouse: true, view, keys, theme })

  try {
    // Welcome white light-wave
    for (let i = 0; i < 24; i++) {
      app.advance(66)
      frames.push(
        snapFrame(
          app,
          "setup-welcome",
          "05 · Guided Google Drive Setup",
          "One private OAuth client connects every personal, studio, and work Drive",
        ),
      )
    }
    // Live ~/Downloads white braille radar
    app.press("enter")
    await waitForMatch(app, /client_secret_my_agentdrive\.json/)
    for (let i = 0; i < 36; i++) {
      app.advance(66)
      frames.push(
        snapFrame(
          app,
          "setup-radar",
          "05 · Live ~/Downloads OAuth Radar",
          "Auto-detects Desktop App client_secret_*.json with zero CASA audit",
          i === 18 ? "screenshot-onboarding" : undefined,
        ),
      )
    }
  } finally {
    await cleanup()
  }
} finally {
  rmSync(onboardDir, { recursive: true, force: true })
}

writeFileSync(outPath, JSON.stringify({ cols: COLS, rows: ROWS, fps: 15, frames }), "utf8")
console.log(`Captured ${frames.length} real 4-tab TUI showcase frames -> ${outPath}`)
