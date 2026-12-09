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

const COLS = 124
const ROWS = 34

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

async function waitForMatch(app: ReturnType<typeof createTestApp>, re: RegExp, timeoutMs = 4000): Promise<void> {
  const start = Date.now()
  while (Date.now() - start < timeoutMs) {
    app.settle()
    if (re.test(app.screen().join("\n"))) return
    await new Promise((r) => setTimeout(r, 25))
  }
}

const here = dirname(fileURLToPath(import.meta.url))
const outPath = process.argv[2] ? resolve(process.argv[2]) : resolve(here, "../../.showcase-frames.json")
const bin = resolveBinaryPath()

const frames: CapturedFrame[] = []

// --- PART 1: Onboarding Studio (White Silk Light-Wave Shader + Live ~/Downloads OAuth Radar) ---
const onboardDir = mkdtempSync(join(tmpdir(), "agentdrive-rec-onboard-"))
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
    // 1A: Animated White Silk Welcome Hero (36 frames @ 15fps = 2.4s)
    for (let i = 0; i < 36; i++) {
      app.advance(66)
      frames.push(
        snapFrame(
          app,
          "onboarding-welcome",
          "01 · Guided Onboarding Studio",
          "Monochrome light-wave welcome · Private BYO OAuth or instant offline sandbox",
          i === 18 ? "screenshot-onboarding-welcome" : undefined,
        ),
      )
    }

    // 1B: Live ~/Downloads White Braille Radar (45 frames @ 15fps = 3.0s)
    app.press("enter")
    await waitForMatch(app, /client_secret_my_agentdrive\.json/)
    for (let i = 0; i < 45; i++) {
      app.advance(66)
      frames.push(
        snapFrame(
          app,
          "onboarding-radar",
          "02 · Live ~/Downloads OAuth Radar",
          "Auto-detects Desktop App client_secret_*.json · Zero CASA audit, unlimited accounts",
          i === 20 ? "screenshot-onboarding" : undefined,
        ),
      )
    }

    // 1C: Import JSON -> Spring into Step 3 (Connect Drive & drive.file Isolation) (28 frames)
    app.press("enter")
    await waitForMatch(app, /◆ 03 Connect Drive/)
    for (let i = 0; i < 28; i++) {
      app.advance(66)
      frames.push(
        snapFrame(
          app,
          "onboarding-connect",
          "03 · Isolated by Default (drive.file)",
          "Agents access AgentDrive/ only · Personal Drive stays untouched unless opted in",
        ),
      )
    }
  } finally {
    await cleanup()
  }
} finally {
  rmSync(onboardDir, { recursive: true, force: true })
}

// --- PART 2: Full Multi-Account Workspace (Explorer, Treemap, 1-Click Dedupe/Rollback, Mount, Ctrl+K) ---
const demoDir = mkdtempSync(join(tmpdir(), "agentdrive-rec-demo-"))
try {
  execFileSync(bin, ["demo", "seed", demoDir, "--scenario", "hard", "--json"], { encoding: "utf8" })
  const env: NodeJS.ProcessEnv = {
    ...process.env,
    AGENTDRIVE_CONFIG_DIR: join(demoDir, "config"),
    AGENTDRIVE_DATA_DIR: join(demoDir, "data"),
    AGENTDRIVE_MOCK_DIR: join(demoDir, "mock"),
  }
  const wsDir = join(demoDir, "ws")
  mkdirSync(wsDir, { recursive: true })
  execFileSync(bin, ["workspace", "bind", "personal:/Misc/Temp", "--dir", wsDir], { env })
  execFileSync(bin, ["workspace", "pull", "--dir", wsDir, "--no-refresh"], { env })
  writeFileSync(
    join(wsDir, "final_v2_FINAL_draft.md"),
    "# Paper Abstract: Nested Policy Control\nImproved tail latency by 3.2x on Apple Silicon.\n",
  )

  const client = new AgentDriveClient(bin, env)
  const { view, keys, theme, cleanup } = createAgentDriveApp(client, { workspaceDir: wsDir })
  const app = createTestApp({ columns: COLS, rows: ROWS, mouse: true, view, keys, theme })

  try {
    // 2A: Tab 1 — Multi-Account Explorer with live Google Doc Markdown preview (36 frames)
    await new Promise((r) => setTimeout(r, 180))
    app.settle()
    app.focus("files")
    for (let i = 0; i < 12; i++) {
      app.advance(66)
      frames.push(
        snapFrame(
          app,
          "explorer",
          "04 · Instant SQLite Multi-Account Explorer",
          "Zero-API local directory tree · Live Google Doc Markdown preview · 5 TB quota meter",
        ),
      )
    }
    // Step down onto notes.md for a rich Markdown preview!
    for (let k = 0; k < 8; k++) app.press("down")
    await new Promise((r) => setTimeout(r, 200))
    app.settle()
    for (let i = 0; i < 24; i++) {
      app.advance(66)
      frames.push(
        snapFrame(
          app,
          "explorer",
          "04 · Instant SQLite Multi-Account Explorer",
          "Zero-API local directory tree · Live Google Doc Markdown preview · 5 TB quota meter",
          i === 12 ? "screenshot-explorer" : undefined,
        ),
      )
    }

    // 2B: Tab 2 — DaisyDisk Storage Treemap (40 frames)
    app.press("2")
    for (let i = 0; i < 18; i++) {
      app.advance(66)
      frames.push(
        snapFrame(
          app,
          "treemap",
          "05 · DaisyDisk-Style Storage Treemap",
          "Squarified size map over instant SQLite · Exact MD5 duplicates flagged in amber",
        ),
      )
    }
    app.focus("treemap-list")
    app.press("down")
    for (let i = 0; i < 22; i++) {
      app.advance(66)
      frames.push(
        snapFrame(
          app,
          "treemap",
          "05 · DaisyDisk-Style Storage Treemap",
          "Inspect 420 MB video duplicates without downloading a single byte",
          i === 10 ? "screenshot-treemap" : undefined,
        ),
      )
    }

    // 2C: Tab 3 — 1-Click Dedupe Plan Compile, Apply & Atomic Rollback (54 frames)
    app.press("3")
    for (let i = 0; i < 14; i++) {
      app.advance(66)
      frames.push(
        snapFrame(
          app,
          "dedupe",
          "06 · Declarative Dedupe & Atomic Rollback",
          "Instant audit detects 3 exact MD5 duplicates (420 MB wasted) + empty folders",
        ),
      )
    }
    app.press("g")
    for (let i = 0; i < 16; i++) {
      app.advance(66)
      frames.push(
        snapFrame(
          app,
          "dedupe",
          "06 · Strict Validated Cleanup Plan",
          "DisallowUnknownFields schema · Dry-run preview · Trash-only deletes",
          i === 8 ? "screenshot-dedupe" : undefined,
        ),
      )
    }
    app.press("e")
    await waitForMatch(app, /Journal saved:/)
    for (let i = 0; i < 14; i++) {
      app.advance(66)
      frames.push(
        snapFrame(
          app,
          "dedupe",
          "06 · Applied + Rollback Journal Saved",
          "420 MB reclaimed · Exact Dups: 0 · Press [u] anytime for 1-click undo",
        ),
      )
    }
    app.press("u")
    await waitForMatch(app, /Rolled back/)
    for (let i = 0; i < 12; i++) {
      app.advance(66)
      frames.push(
        snapFrame(
          app,
          "dedupe",
          "06 · 1-Click Atomic Rollback Complete",
          "Every file restored cleanly to its exact original Drive location",
        ),
      )
    }

    // 2D: Tab 4 — Native macOS File Provider + WebDAV Mount & Live Workspace Diff (32 frames)
    app.press("4")
    for (let i = 0; i < 14; i++) {
      app.advance(66)
      frames.push(
        snapFrame(
          app,
          "mount",
          "07 · Kext-Free Mount & Git-Like Workspace Diff",
          "Inspect unified local diffs before pushing · Toggle Native macOS File Provider (--native)",
        ),
      )
    }
    app.press("N")
    for (let i = 0; i < 18; i++) {
      app.advance(66)
      frames.push(
        snapFrame(
          app,
          "mount",
          "07 · Native macOS File Provider (--native)",
          "Mounts directly in Finder Locations (~/Library/CloudStorage) · Zero kernel extensions",
          i === 10 ? "screenshot-mount" : undefined,
        ),
      )
    }

    // 2E: Fuzzy Ctrl+K Command Palette (24 frames)
    app.press("ctrl+k")
    for (let i = 0; i < 6; i++) {
      app.advance(66)
      frames.push(
        snapFrame(
          app,
          "palette",
          "08 · Fuzzy Command Palette (Ctrl+K)",
          "Every file action, sync, mount backend, and MCP config one shortcut away",
        ),
      )
    }
    for (const ch of "dedupe") {
      app.type(ch)
      app.advance(66)
      frames.push(
        snapFrame(
          app,
          "palette",
          "08 · Fuzzy Command Palette (Ctrl+K)",
          "Instant fuzzy match highlighting across all commands",
        ),
      )
    }
    for (let i = 0; i < 14; i++) {
      app.advance(66)
      frames.push(
        snapFrame(
          app,
          "palette",
          "08 · Fuzzy Command Palette (Ctrl+K)",
          "Instant fuzzy match highlighting across all commands",
        ),
      )
    }
  } finally {
    await cleanup()
  }
} finally {
  rmSync(demoDir, { recursive: true, force: true })
}

writeFileSync(outPath, JSON.stringify({ cols: COLS, rows: ROWS, fps: 15, frames }), "utf8")
console.log(`Captured ${frames.length} real TUI frames -> ${outPath}`)
