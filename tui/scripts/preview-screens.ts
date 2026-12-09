import { execFileSync } from "node:child_process"
import { mkdirSync, mkdtempSync, rmSync, writeFileSync } from "node:fs"
import { tmpdir } from "node:os"
import { join } from "node:path"
import { createTestApp } from "tui"
import { createAgentDriveApp } from "../src/app.ts"
import { AgentDriveClient, resolveBinaryPath } from "../src/client.ts"

const labDir = mkdtempSync(join(tmpdir(), "agentdrive-tui-snap-"))
try {
  const bin = resolveBinaryPath()
  execFileSync(bin, ["demo", "seed", labDir, "--scenario", "hard", "--json"], { encoding: "utf8" })
  const env: NodeJS.ProcessEnv = {
    ...process.env,
    AGENTDRIVE_CONFIG_DIR: join(labDir, "config"),
    AGENTDRIVE_DATA_DIR: join(labDir, "data"),
    AGENTDRIVE_MOCK_DIR: join(labDir, "mock"),
  }
  const wsDir = join(labDir, "ws")
  mkdirSync(wsDir, { recursive: true })
  execFileSync(bin, ["workspace", "bind", "personal:/Misc/Temp", "--dir", wsDir], { env })
  execFileSync(bin, ["workspace", "pull", "--dir", wsDir, "--no-refresh"], { env })
  writeFileSync(join(wsDir, "final_v2_FINAL_draft.md"), "# Paper Abstract: Nested Policy Control\nImproved latency by 3.2x on Apple Silicon.\n")

  const client = new AgentDriveClient(bin, env)
  const { view, keys, theme, cleanup } = createAgentDriveApp(client, { workspaceDir: wsDir })
  const app = createTestApp({ columns: 118, rows: 24, view, keys, theme })

  const dump = (title: string) => {
    console.log(`\n=== ${title} ===`)
    console.log(app.screen().join("\n"))
  }

  // Wait briefly for initial async preview
  await new Promise((r) => setTimeout(r, 150))
  app.settle()
  dump("TAB 1: EXPLORER")

  app.press("2")
  dump("TAB 2: DAISYDISK STORAGE TREEMAP")

  app.press("3")
  app.press("g")
  dump("TAB 3: 1-CLICK DEDUPE & PLAN STUDIO")

  app.press("4")
  dump("TAB 4: MOUNT & WORKSPACE CONTROL CENTER")

  app.press("6")
  app.advance(120)
  dump("TAB 6: GUIDED ONBOARDING STUDIO")

  app.press("ctrl+k")
  dump("OVERLAY: CTRL+K COMMAND PALETTE")

  await cleanup()
} finally {
  rmSync(labDir, { recursive: true, force: true })
}
