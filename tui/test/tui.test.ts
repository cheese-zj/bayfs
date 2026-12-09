import assert from "node:assert/strict"
import { execFileSync } from "node:child_process"
import { mkdirSync, mkdtempSync, rmSync, utimesSync, writeFileSync } from "node:fs"
import { tmpdir } from "node:os"
import { dirname, join } from "node:path"
import test from "node:test"
import { createTestApp } from "tui"
import { createAgentDriveApp } from "../src/app.ts"
import { AgentDriveClient, resolveBinaryPath } from "../src/client.ts"

async function waitForScreen(app: ReturnType<typeof createTestApp>, pattern: RegExp, timeoutMs = 6000): Promise<string> {
  const start = Date.now()
  while (Date.now() - start < timeoutMs) {
    app.settle()
    const text = app.screen().join("\n")
    if (pattern.test(text)) return text
    await new Promise((r) => setTimeout(r, 25))
  }
  app.settle()
  return app.screen().join("\n")
}

async function waitForIdle(app: ReturnType<typeof createTestApp>, timeoutMs = 4000): Promise<void> {
  const start = Date.now()
  while (Date.now() - start < timeoutMs) {
    app.advance(50)
    app.settle()
    if (!app.frame.animating) return
    await new Promise((r) => setTimeout(r, 20))
  }
}

test("Analytics & Navigation Suite: Overview, Treemap, Hygiene & Plans, Filter Modal, Palette, Preview, Idle & Ctrl+Q", async () => {
  const labDir = mkdtempSync(join(tmpdir(), "agentdrive-tui-analytics-"))
  try {
    const bin = resolveBinaryPath()
    execFileSync(bin, ["demo", "seed", labDir, "--scenario", "hard", "--json"], { encoding: "utf8" })

    const env: NodeJS.ProcessEnv = {
      ...process.env,
      AGENTDRIVE_CONFIG_DIR: join(labDir, "config"),
      AGENTDRIVE_DATA_DIR: join(labDir, "data"),
      AGENTDRIVE_MOCK_DIR: join(labDir, "mock"),
    }

    const client = new AgentDriveClient(bin, env)
    let exitCode: number | null = null
    const { view, keys, theme, cleanup } = createAgentDriveApp(client, {
      onExit: (code) => {
        exitCode = code
      },
    })
    const app = createTestApp({ columns: 140, rows: 36, mouse: true, view, keys, theme })

    try {
      // --- 1. Tab 1 (Overview): Pooled All Accounts + Health + Quota + Category + Age + Spotlight + Idle ---
      let screen = await waitForScreen(app, /Pooled Quota \(2 Accounts\)/)
      assert.match(screen, /◆ agentdrive/)
      assert.match(screen, /All Accounts \(2\)/)
      assert.match(screen, /Drive Health & Agent-Readiness/)
      assert.match(screen, /GRADE [A-F]\s+\d+\/100/)
      assert.match(screen, /■ Drive/)
      assert.match(screen, /■ Trash/)
      assert.match(screen, /■ Gmail\/Photos/)
      assert.match(screen, /Storage by Category/)
      assert.match(screen, /Video/)
      assert.match(screen, /Documents/)
      assert.match(screen, /File Age & Staleness/)
      assert.match(screen, /<30d/)
      assert.match(screen, /Stale >1y:/)
      assert.match(screen, /Account Pool/)
      assert.match(screen, /personal\*/)
      assert.match(screen, /work/)

      // Verify idle frame check: zero animation once async audit & springs settle on Overview.
      await waitForIdle(app)
      assert.equal(app.frame.animating, false, "expected !animating when settled on Overview")

      // Spotlight toggle ('c'): Largest Files -> Stale >1y Giants -> Shared Giants -> Largest Files.
      assert.match(screen, /Highlights · Largest Files/)
      app.press("c")
      screen = app.screen().join("\n")
      assert.match(screen, /Highlights · Stale >1y Giants/)
      app.press("c")
      screen = app.screen().join("\n")
      assert.match(screen, /Highlights · Shared Giants/)
      app.press("c")
      screen = app.screen().join("\n")
      assert.match(screen, /Highlights · Largest Files/)

      // Switch account scope ('a'): All Accounts -> personal -> work -> All Accounts.
      app.press("a")
      screen = await waitForScreen(app, /Storage Quota · personal/)
      assert.match(screen, /personal \(agent-disk · rw\)/)
      assert.match(screen, /Account & Owner/)
      assert.match(screen, /Owned:/)
      assert.match(screen, /Clutter:/)

      app.press("a")
      screen = await waitForScreen(app, /Storage Quota · work/)
      assert.match(screen, /work \(readonly · ro\)/)

      app.press("a")
      screen = await waitForScreen(app, /Pooled Quota \(2 Accounts\)/)
      assert.match(screen, /All Accounts \(2\)/)

      // --- 2. Tab 2 (Treemap): Uncapped treemap, Bytes vs Items toggle ('m'), drill Enter & Backspace ---
      app.press("2")
      screen = await waitForScreen(app, /Storage Treemap · .* across 17 file\(s\)/)
      assert.match(screen, /mode:BYTES/)
      assert.match(screen, /raw_demo_recording_4k/)
      assert.match(screen, /Google Doc\(s\) in folder .* press \[m\] for Item Count mode/)

      // Toggle Bytes -> Items ('m') so 0-byte Google Docs become first-class tiles/items.
      app.press("m")
      screen = app.screen().join("\n")
      assert.match(screen, /mode:ITEMS/)
      assert.match(screen, /Item Count mode active \(2 Google Doc\(s\) visible\)/)
      assert.match(screen, /Untitled document|Untitled spreadsheet/)
      assert.match(screen, /0 B\*/)

      // Switch back to Bytes mode ('m') where /Misc (420 MiB + 165 B) is the largest top-level folder.
      app.press("m")
      screen = app.screen().join("\n")
      assert.match(screen, /mode:BYTES/)

      // Drill into /Misc with Enter, then zoom back out to / with Backspace.
      assert.equal(app.focus("treemap-list"), true, "expected treemap-list to accept focus")
      app.press("enter")
      screen = await waitForScreen(app, /:\/Misc/)
      assert.match(screen, /Copy of raw_demo_recording_4k\.mov/)
      assert.match(screen, /Temp/)

      app.press("backspace")
      screen = await waitForScreen(app, /:\/[^M]/)
      assert.match(screen, /personal \(auto · \[a\]\):\/ /)

      // --- 3. Tab 3 (Hygiene & Plans): Victim + Keeper paths, category cycling, compile/dry/apply/rollback ---
      app.press("3")
      screen = await waitForScreen(app, /Hygiene & Plan Studio/)
      assert.match(screen, /3 dup groups/)
      assert.match(screen, /Victim Path/)
      assert.match(screen, /Keeper/)
      // Verify BOTH victim path AND keeper path are rendered visibly (including untruncated detail strip).
      assert.match(screen, /\/Misc\/Copy of raw_demo_recording_4k\.mov/)
      assert.match(screen, /keep: \/raw_demo_recording_4k\.mov/)

      // Cycle through all 6 hygiene categories: Clutter -> Collisions -> Root Loose -> Empty Dirs -> Stale >1y -> Duplicates.
      app.press("c")
      screen = app.screen().join("\n")
      assert.match(screen, /Clutter \(\[v\] preview/)
      assert.match(screen, /Scan_001|Screenshot|final_v2_FINAL_draft/)

      app.press("c")
      screen = app.screen().join("\n")
      assert.match(screen, /Collisions \(\[v\] preview/)
      assert.match(screen, /budget\.csv/)
      assert.match(screen, /2x dup/)

      app.press("c")
      screen = app.screen().join("\n")
      assert.match(screen, /Root Loose \(\[v\] preview/)
      assert.match(screen, /Root Loose Path/)

      app.press("c")
      screen = app.screen().join("\n")
      assert.match(screen, /Empty Dirs \(\[Space\] select/)
      assert.match(screen, /Empty Folder Path/)
      assert.match(screen, /EMPTY/)

      app.press("c")
      screen = app.screen().join("\n")
      assert.match(screen, /Stale >1y \(\[v\] preview/)
      assert.match(screen, /Zero issues found in Stale >1y/)

      app.press("c")
      screen = app.screen().join("\n")
      assert.match(screen, /Duplicates \(\[Space\] select/)

      // Compile 1-click dedupe plan ('g'), validate, dry-run ('d'), apply live ('e').
      app.press("g")
      screen = await waitForScreen(app, /✓ VALID/)
      assert.match(screen, /trash_duplicate/)

      app.press("d")
      screen = await waitForScreen(app, /\[dry-run\]/)
      assert.match(screen, /\[dry-run\]/)
      assert.match(screen, /Dry-run previewed/)

      app.press("e")
      screen = await waitForScreen(app, /Rollback Journals \(1\)/)
      assert.match(screen, /Journal saved:/)
      assert.match(screen, /0 dup groups/, "expected all duplicates reclaimed after live apply")
      assert.match(screen, /▸ Selected \[1\/1\]:/)

      // Select journal (']') and run rollback dry-run ('U'), then live rollback ('u').
      app.press("]")
      app.press("U")
      screen = await waitForScreen(app, /\[dry-run\] Rollback/)
      assert.match(screen, /\[dry-run\] Rollback/)
      // Wait for post-action journal refresh to repopulate before triggering live rollback.
      await waitForScreen(app, /▸ Selected \[1\/1\]:/)

      app.press("u")
      screen = await waitForScreen(app, /3 dup groups/)
      assert.match(screen, /Rollback \(/)
      assert.match(screen, /3 dup groups/, "expected duplicates restored after live rollback")

      // --- 4. Ctrl+F Analytical Filter Modal: pills, debounced async search, jump to Treemap ('t') ---
      app.press("ctrl+f")
      screen = app.screen().join("\n")
      assert.match(screen, /Analytical Filter & Search/)
      assert.equal(app.focused(), "filter-input/field", "expected filter-input to receive focus on Ctrl+F")

      // Cycle filter pills via Alt+2 (Docs), Alt+4 (Large >10MB), Tab, and back to Alt+1 (All).
      app.press("alt+2")
      screen = app.screen().join("\n")
      assert.match(screen, /Docs/)
      app.press("alt+4")
      screen = app.screen().join("\n")
      assert.match(screen, /raw_demo_recording_4k\.mov/)
      app.press("alt+1")

      // Type query -> triggers 110ms debounced async local SQLite search across accounts.
      app.type("final_v2")
      screen = await waitForScreen(app, /final_v2_FINAL_draft\.md/)
      assert.match(screen, /\/Misc\/Temp\/final_v2_FINAL_draft\.md/)

      // Enter focuses results table; 't' jumps straight to /Misc/Temp in Treemap!
      app.press("enter")
      assert.equal(app.focused().startsWith("filter-results"), true, "expected Enter to focus filter-results")
      app.press("t")
      screen = await waitForScreen(app, /final_v2_FINAL_draft\.md/)
      assert.match(screen, /Jumped to personal:\/Misc\/Temp in Treemap/)
      assert.match(screen, /personal:\/Misc\/Temp/)
      assert.match(screen, /final_v2_FINAL_draft\.md/)

      // --- 5. On-Demand Inspect / Preview Modal ('v') + Ctrl+K Command Palette ---
      app.press("v")
      screen = await waitForScreen(app, /Paper Abstract: Nested Policy Control/)
      screen = await waitForScreen(app, /MD5:/)
      assert.match(screen, /Inspect · personal:\/Misc\/Temp\/final_v2_FINAL_draft\.md/)
      assert.match(screen, /MD5:/)
      assert.match(screen, /Owned by me/)
      assert.match(screen, /Drive Web:/)
      assert.match(screen, /Paper Abstract: Nested Policy Control/)
      app.press("y")
      assert.ok(app.copied().some((c) => c.startsWith("personal:id:")), "expected Inspect [y] to copy file ID ref")
      app.press("escape")
      screen = app.screen().join("\n")
      assert.doesNotMatch(screen, /Inspect · personal:/)

      // Ctrl+K Command Palette: filter and execute jump back to Overview.
      app.press("ctrl+k")
      screen = app.screen().join("\n")
      assert.match(screen, /Command Palette/)
      app.type("overview")
      app.press("enter")
      screen = await waitForScreen(app, /Drive Health & Agent-Readiness/)
      assert.match(screen, /Storage by Category/)

      // --- 6. Clean Ctrl+Q shutdown ---
      app.press("ctrl+q")
      await new Promise((r) => setTimeout(r, 30))
      assert.equal(exitCode, 0, "expected ctrl+q to invoke onExit(0)")
    } finally {
      await cleanup()
    }
  } finally {
    rmSync(labDir, { recursive: true, force: true })
  }
})

test("Hygiene & Plans renders invalid plan validation errors cleanly and blocks live apply", async () => {
  const labDir = mkdtempSync(join(tmpdir(), "agentdrive-tui-badplan-"))
  try {
    const bin = resolveBinaryPath()
    execFileSync(bin, ["demo", "seed", labDir, "--scenario", "hard", "--json"], { encoding: "utf8" })

    const env: NodeJS.ProcessEnv = {
      ...process.env,
      AGENTDRIVE_CONFIG_DIR: join(labDir, "config"),
      AGENTDRIVE_DATA_DIR: join(labDir, "data"),
      AGENTDRIVE_MOCK_DIR: join(labDir, "mock"),
    }

    const badPlanPath = join(labDir, "invalid-plan.json")
    writeFileSync(
      badPlanPath,
      JSON.stringify(
        {
          version: 1,
          account: "personal",
          summary: "Deliberately invalid test plan",
          operations: [
            {
              op: "trash_duplicate",
              file_id: "missing_file_999",
              keep_id: "missing_keep_999",
              reason: "Should fail validation cleanly",
            },
          ],
        },
        null,
        2,
      ),
      "utf8",
    )

    const client = new AgentDriveClient(bin, env)
    const { view, keys, theme, cleanup } = createAgentDriveApp(client, {
      tab: "hygiene",
      planPath: badPlanPath,
    })
    const app = createTestApp({ columns: 140, rows: 36, mouse: true, view, keys, theme })

    try {
      let screen = await waitForScreen(app, /✗ INVALID/)
      assert.match(screen, /✗ INVALID/)
      assert.match(screen, /✗ ERR:/)
      assert.match(screen, /missing_file_999/)

      // Attempting live apply ('e') on an invalid plan must be blocked with a clear error message.
      app.press("e")
      screen = app.screen().join("\n")
      assert.match(screen, /Cannot apply invalid plan/)
    } finally {
      await cleanup()
    }
  } finally {
    rmSync(labDir, { recursive: true, force: true })
  }
})

test("Onboarding, Setup & Health Suite: auto-launch, multi-candidate OAuth scan/import, sub-views, live MCP probe, snippet copy, and offline demo", async () => {
  const labDir = mkdtempSync(join(tmpdir(), "agentdrive-tui-onboard-"))
  let demoParentDir: string | null = null
  try {
    const bin = resolveBinaryPath()
    const cfgDir = join(labDir, "config")
    const dataDir = join(labDir, "data")
    const dlDir = join(labDir, "downloads")
    mkdirSync(cfgDir, { recursive: true })
    mkdirSync(dataDir, { recursive: true })
    mkdirSync(dlDir, { recursive: true })

    // Place TWO valid Desktop App OAuth JSON fixtures in scanDir with distinct mtimes (obvious test secrets).
    const alphaPath = join(dlDir, "client_secret_alpha.json")
    const betaPath = join(dlDir, "client_secret_beta.json")
    writeFileSync(
      alphaPath,
      JSON.stringify({
        installed: {
          client_id: "1111111111-alpha.apps.googleusercontent.com",
          project_id: "agentdrive-proj-alpha",
          auth_uri: "https://accounts.google.com/o/oauth2/auth",
          token_uri: "https://oauth2.googleapis.com/token",
          client_secret: "test-secret-alpha-fixture",
          redirect_uris: ["http://localhost"],
        },
      }),
      "utf8",
    )
    writeFileSync(
      betaPath,
      JSON.stringify({
        installed: {
          client_id: "2222222222-beta.apps.googleusercontent.com",
          project_id: "agentdrive-proj-beta",
          auth_uri: "https://accounts.google.com/o/oauth2/auth",
          token_uri: "https://oauth2.googleapis.com/token",
          client_secret: "test-secret-beta-fixture",
          redirect_uris: ["http://localhost"],
        },
      }),
      "utf8",
    )
    const older = new Date(Date.now() - 3600_000)
    utimesSync(alphaPath, older, older)

    const env: NodeJS.ProcessEnv = {
      ...process.env,
      AGENTDRIVE_CONFIG_DIR: cfgDir,
      AGENTDRIVE_DATA_DIR: dataDir,
    }
    const client = new AgentDriveClient(bin, env)
    const { view, keys, theme, cleanup } = createAgentDriveApp(client, { scanDir: dlDir })
    const app = createTestApp({ columns: 136, rows: 36, mouse: true, view, keys, theme })

    try {
      // 1. Auto-launches into Tab 4 (Setup & Health) -> OnboardingStudio Welcome screen.
      app.advance(120)
      let screen = app.screen().join("\n")
      assert.match(screen, /F1 Wizard/)
      assert.match(screen, /F2 Health & Accounts/)
      assert.match(screen, /F3 Mounts/)
      assert.match(screen, /F4 Agents & MCP/)
      assert.match(screen, /A G E N T D R I V E/)
      assert.match(screen, /01 Welcome/)
      assert.match(screen, /Connect Google Drive/)

      // 2. Press Enter -> Stage 2 (02 OAuth Client) detects BOTH mock client_secret_*.json candidates.
      app.press("enter")
      app.advance(120)
      screen = await waitForScreen(app, /Detected \(1\/2/)
      assert.match(screen, /02 OAuth Client/)
      assert.match(screen, /LOCKED · 2 Desktop OAuth JSON file\(s\) detected/)
      assert.match(screen, /client_secret_beta\.json/)
      assert.match(screen, /client_secret_alpha\.json/)

      // Select the second candidate ('s') -> alpha, then import ('enter').
      app.press("s")
      screen = await waitForScreen(app, /Detected \(2\/2/)
      assert.match(screen, /Selected OAuth JSON: client_secret_alpha\.json/)

      app.press("enter")
      screen = await waitForScreen(app, /◆ 03 Connect Drive/)
      assert.match(screen, /agent-disk\s+\(Recommended\)/)
      assert.match(screen, /drive\.file/)

      const scanAfterImport = client.authScan(dlDir)
      assert.equal(scanAfterImport.clients.length, 1, "expected 1 imported OAuth client")
      assert.equal(scanAfterImport.clients[0]?.project_id, "agentdrive-proj-alpha")

      // 3. Navigate Tab 4 sub-views: Health & Accounts (F2), Mounts (F3), Agents & MCP (F4).
      app.press("f2")
      screen = await waitForScreen(app, /CLI /)
      assert.match(screen, /Health Diagnostics/)
      assert.match(screen, /Account Manager/)
      assert.match(screen, /0 connected/)

      app.press("f3")
      screen = await waitForScreen(app, /Live OS Mount Status/)
      assert.match(screen, /Mount Commands/)
      assert.match(screen, /Active WebDAV Mounts/)
      app.press("c")
      assert.ok(app.copied().some((c) => c.includes("agentdrive mount")), "expected Mount command snippet copied")

      app.press("f4")
      screen = await waitForScreen(app, /✓ READY — agentdrive · 18 stdio tools/)
      assert.match(screen, /MCP & Skills Readiness/)
      assert.match(screen, /18 stdio tools/)
      assert.match(screen, /MCP Config Snippets/)
      // Copy Claude Code snippet ('c'), switch to Cursor ('down') and copy JSON snippet ('c'), copy skills ('s').
      app.press("c")
      assert.ok(app.copied().some((c) => c.includes("claude mcp add agentdrive")), "expected Claude Code MCP snippet copied")
      app.press("down")
      app.press("c")
      assert.ok(app.copied().some((c) => c.includes('"mcpServers"')), "expected Cursor JSON MCP snippet copied")
      app.press("s")
      assert.ok(app.copied().some((c) => c.includes("npx skills add cheese-zj/agentdrive")), "expected Agent Skills command copied")

      // 4. Return to Wizard Welcome (F1 -> Esc -> Esc) and launch 10s offline demo sandbox ('d').
      app.press("f1")
      app.press("escape")
      app.press("escape")
      screen = await waitForScreen(app, /01 Welcome/)
      app.press("d")
      screen = await waitForScreen(app, /All Accounts \(2\)/, 8000)
      assert.match(screen, /Offline demo ready/)
      await waitForScreen(app, /Drive Health & Agent-Readiness/, 6000)
      if (client.env.AGENTDRIVE_CONFIG_DIR && client.env.AGENTDRIVE_CONFIG_DIR !== cfgDir) {
        demoParentDir = dirname(client.env.AGENTDRIVE_CONFIG_DIR)
      }
    } finally {
      await cleanup()
    }
  } finally {
    rmSync(labDir, { recursive: true, force: true })
    if (demoParentDir) {
      rmSync(demoParentDir, { recursive: true, force: true })
    }
  }
})

test("Setup & Health Account Manager supports set-default ('d') and set-access toggle ('t') on seeded sandbox", async () => {
  const labDir = mkdtempSync(join(tmpdir(), "agentdrive-tui-acctmgr-"))
  try {
    const bin = resolveBinaryPath()
    execFileSync(bin, ["demo", "seed", labDir, "--scenario", "hard", "--json"], { encoding: "utf8" })

    const env: NodeJS.ProcessEnv = {
      ...process.env,
      AGENTDRIVE_CONFIG_DIR: join(labDir, "config"),
      AGENTDRIVE_DATA_DIR: join(labDir, "data"),
      AGENTDRIVE_MOCK_DIR: join(labDir, "mock"),
    }

    const client = new AgentDriveClient(bin, env)
    const { view, keys, theme, cleanup } = createAgentDriveApp(client, {
      tab: "setup",
      setupSubView: "health",
    })
    const app = createTestApp({ columns: 136, rows: 36, mouse: true, view, keys, theme })

    try {
      let screen = await waitForScreen(app, /2 connected/)
      assert.match(screen, /Health Diagnostics/)
      assert.match(screen, /Account Manager/)
      assert.match(screen, /◆ personal \(DEFAULT\)/)

      // Toggle 'personal' (agent-disk) access rw -> ro ('t'), then back ro -> rw ('t').
      app.press("t")
      screen = await waitForScreen(app, /Account "personal" access set to ro/)
      assert.match(screen, /access=ro/)
      let accounts = client.accounts()
      assert.equal(accounts.find((a) => a.name === "personal")?.access, "ro", "expected personal access to become ro")

      app.press("t")
      screen = await waitForScreen(app, /Account "personal" access set to rw/)
      assert.match(screen, /access=rw/)
      accounts = client.accounts()
      assert.equal(accounts.find((a) => a.name === "personal")?.access, "rw", "expected personal access to return to rw")

      // Move highlight to 'work' (readonly) and make it default ('d').
      app.press("down")
      screen = await waitForScreen(app, /◆ work \(secondary\)/)
      app.press("d")
      screen = await waitForScreen(app, /Default account set to "work"/)
      assert.match(screen, /◆ work \(DEFAULT\)/)

      accounts = client.accounts()
      assert.equal(accounts.find((a) => a.name === "work")?.default, true, "expected work to be default account")
      assert.equal(accounts.find((a) => a.name === "personal")?.default, false)

      // Attempting to toggle 'work' (authenticated with --mode readonly) to rw must be safely blocked.
      app.press("t")
      screen = await waitForScreen(app, /cannot set rw/)
      assert.match(screen, /access=ro/)
      accounts = client.accounts()
      assert.equal(accounts.find((a) => a.name === "work")?.access, "ro", "readonly account must remain ro")
    } finally {
      await cleanup()
    }
  } finally {
    rmSync(labDir, { recursive: true, force: true })
  }
})
