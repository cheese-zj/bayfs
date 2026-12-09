import assert from "node:assert/strict"
import { execFileSync } from "node:child_process"
import { mkdirSync, mkdtempSync, rmSync, writeFileSync } from "node:fs"
import { tmpdir } from "node:os"
import { join } from "node:path"
import test from "node:test"
import { createTestApp } from "tui"
import { createAgent } from "tui/agent"
import { createAgentDriveApp } from "../src/app.ts"
import { AgentDriveClient, resolveBinaryPath } from "../src/client.ts"

async function waitForScreen(app: ReturnType<typeof createTestApp>, pattern: RegExp, timeoutMs = 4000): Promise<string> {
  const start = Date.now()
  while (Date.now() - start < timeoutMs) {
    app.settle()
    const text = app.screen().join("\n")
    if (pattern.test(text)) return text
    await new Promise((r) => setTimeout(r, 30))
  }
  return app.screen().join("\n")
}

test("agentdrive TUI supports real file mutations, Treemap, 1-Click Dedupe/Rollback, Workspace diff/push, Search jump, and ctrl+k palette", async () => {
  const labDir = mkdtempSync(join(tmpdir(), "agentdrive-tui-v2-"))
  try {
    const bin = resolveBinaryPath()
    execFileSync(bin, ["demo", "seed", labDir, "--scenario", "hard", "--json"], { encoding: "utf8" })

    const env: NodeJS.ProcessEnv = {
      ...process.env,
      AGENTDRIVE_CONFIG_DIR: join(labDir, "config"),
      AGENTDRIVE_DATA_DIR: join(labDir, "data"),
      AGENTDRIVE_MOCK_DIR: join(labDir, "mock"),
    }

    // Bind a local workspace to personal:/Misc/Temp and edit a file so Tab 4 shows a real live unified diff!
    const wsDir = join(labDir, "ws")
    mkdirSync(wsDir, { recursive: true })
    execFileSync(bin, ["workspace", "bind", "personal:/Misc/Temp", "--dir", wsDir], { env })
    execFileSync(bin, ["workspace", "pull", "--dir", wsDir, "--no-refresh"], { env })
    writeFileSync(join(wsDir, "final_v2_FINAL_draft.md"), "# Paper Abstract: Nested Policy Control\nUpdated inside TUI test!\n")

    const client = new AgentDriveClient(bin, env)
    let exitCode: number | null = null
    const { view, keys, theme, cleanup } = createAgentDriveApp(client, {
      workspaceDir: wsDir,
      onExit: (code) => {
        exitCode = code
      },
    })
    const app = createTestApp({ columns: 124, rows: 34, mouse: true, view, keys, theme })
    const agent = createAgent(app)

    try {
      // 1. Explorer renders + real mkdir modal ('n') creates a live folder in Drive!
      let screen = app.screen().join("\n")
      assert.match(screen, /◆ agentdrive/)
      assert.match(screen, /personal/)

      app.press("n")
      screen = app.screen().join("\n")
      assert.match(screen, /New Folder/)
      app.type("TuiCreated")
      app.press("enter")
      screen = await waitForScreen(app, /Created folder personal:\/TuiCreated/)
      assert.match(screen, /TuiCreated/, "expected newly created folder to appear in Explorer")

      // 2. ctrl+k Command Palette opens and filters commands.
      app.press("ctrl+k")
      screen = app.screen().join("\n")
      assert.match(screen, /Command Palette/)
      app.type("treemap")
      app.press("enter")
      screen = app.screen().join("\n")
      assert.match(screen, /Storage Treemap/)
      assert.match(screen, /raw_demo_recording_4k/)

      // 3. Dedupe & Plan tab ('3') -> compile 1-click dedupe plan ('g'), dry-run ('d'), apply ('e'), undo ('u')!
      app.press("3")
      screen = app.screen().join("\n")
      assert.match(screen, /Drive Audit & 1-Click Dedupe/)
      assert.match(screen, /Exact Dups: 3/)

      app.press("g")
      screen = app.screen().join("\n")
      assert.match(screen, /✓ VALID/)
      assert.match(screen, /trash_duplicate/)

      app.press("d")
      screen = await waitForScreen(app, /\[dry-run\]/)
      assert.match(screen, /\[dry-run\]/)

      app.press("e")
      screen = await waitForScreen(app, /Journal saved:/)
      assert.match(screen, /Journal saved:/)
      assert.match(screen, /Exact Dups: 0/, "expected all duplicates reclaimed after apply")

      app.press("u")
      screen = await waitForScreen(app, /Rolled back/)
      assert.match(screen, /Rolled back/)
      assert.match(screen, /Exact Dups: 3/, "expected duplicates restored after 1-click rollback")

      // 4. Mount & Workspace Control Center ('4') shows Mount controls AND live unified diff, then pushes ('P')!
      app.press("4")
      screen = app.screen().join("\n")
      assert.match(screen, /WebDAV Mount Controller/)
      assert.match(screen, /Updated inside TUI test!/)

      app.press("P")
      screen = await waitForScreen(app, /Pushed 1 change/)
      assert.match(screen, /Pushed 1 change/)

      // 5. Search tab ('5'): mouse events, focused search input, Enter jump to Explorer, and ctrl+q exit!
      app.press("5")
      // Mouse click outside any interactive region routes through point() -> options.keys (regression for frame.focused crash).
      app.click(0, 0)
      assert.equal(app.focus("search-input"), true, "expected search-input to accept focus")
      assert.equal(app.focused(), "search-input/field")
      // Backspace on empty search input falls through Input.Field to options.keys; must not crash or leave Search tab.
      app.press("backspace")
      app.type("1")
      assert.match(app.screen().join("\n"), /Multi-Account Search/, "typing '1' in search-input must not switch tabs")
      app.press("backspace")

      const actRes = agent.act({
        steps: [{ ref: "Search Query", action: "type", args: ["budget"] }],
      })
      assert.equal(actRes.ok, true, `agent.act failed: ${actRes.error}`)
      assert.match(actRes.snapshot.screen.join("\n"), /budget\.csv/)

      // Tab to search results and press Enter to jump to Explorer on the highlighted hit.
      assert.equal(app.focus("search-results"), true, "expected search-results to accept focus")
      app.press("enter")
      screen = app.screen().join("\n")
      assert.match(screen, /Jumped to .*budget\.csv/)

      // 6. ctrl+q stops mount and calls onExit(0) without crashing (regression for frame.exit bug).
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
