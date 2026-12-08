import assert from "node:assert/strict"
import { execFileSync } from "node:child_process"
import { mkdtempSync, rmSync, writeFileSync } from "node:fs"
import { tmpdir } from "node:os"
import { join } from "node:path"
import test from "node:test"
import { createTestApp } from "tui"
import { createAgent } from "tui/agent"
import { createAgentDriveApp } from "../src/app.ts"
import { AgentDriveClient, resolveBinaryPath } from "../src/client.ts"

test("agentdrive TUI renders Explorer, Audit, Plan/Rollback, and Search headlessly", () => {
  const labDir = mkdtempSync(join(tmpdir(), "agentdrive-tui-test-"))
  try {
    const bin = resolveBinaryPath()
    execFileSync(bin, ["demo", "seed", labDir, "--json"], { encoding: "utf8" })

    const env: NodeJS.ProcessEnv = {
      ...process.env,
      AGENTDRIVE_CONFIG_DIR: join(labDir, "config"),
      AGENTDRIVE_DATA_DIR: join(labDir, "data"),
      AGENTDRIVE_MOCK_DIR: join(labDir, "mock"),
    }
    const client = new AgentDriveClient(bin, env)

    // Create a valid plan file targeting one duplicate and one file move.
    const audit = client.audit("personal:/")
    const dupGroup = audit.duplicate_groups?.[0]
    assert.ok(dupGroup && dupGroup.files.length >= 2, "expected seeded duplicate group")
    const planPath = join(labDir, "plan.json")
    writeFileSync(
      planPath,
      JSON.stringify(
        {
          version: 1,
          account: "personal",
          summary: "Deduplicate Scan_001 and archive notes",
          operations: [
            { op: "mkdir", path: "/Finance", reason: "Store invoices" },
            {
              op: "trash_duplicate",
              file_id: dupGroup.files[1]!.id,
              keep_id: dupGroup.files[0]!.id,
              reason: "Exact MD5 duplicate",
            },
          ],
        },
        null,
        2,
      ),
    )

    const { view, keys, theme } = createAgentDriveApp(client, { planPath, tab: "explorer" })
    const app = createTestApp({ columns: 120, rows: 32, view, keys, theme })
    const agent = createAgent(app)

    // 1. Explorer renders account quota + file list + safe preview.
    const explorerScreen = app.screen().join("\n")
    assert.match(explorerScreen, /agentdrive/)
    assert.match(explorerScreen, /personal/)
    assert.match(explorerScreen, /work/)

    // 2. Switch to Audit tab ('2') -> shows duplicates & categories.
    app.press("2")
    const auditScreen = app.screen().join("\n")
    assert.match(auditScreen, /Drive Health Audit/)
    assert.match(auditScreen, /Exact Duplicates: 1/)

    // 3. Switch to Plan tab ('3') -> shows VALID plan, dry-run ('d'), apply ('a'), rollback ('u').
    app.press("3")
    let planScreen = app.screen().join("\n")
    assert.match(planScreen, /VALID/)
    assert.match(planScreen, /trash_duplicate/)

    app.press("d")
    planScreen = app.screen().join("\n")
    assert.match(planScreen, /\[dry-run\]/)

    app.press("a")
    planScreen = app.screen().join("\n")
    assert.match(planScreen, /Journal saved:/)

    app.press("u")
    planScreen = app.screen().join("\n")
    assert.match(planScreen, /Rolled back/)

    // 4. Switch to Search tab ('4') and drive Search Input via Vercel Labs tui/agent!
    app.press("4")
    const actRes = agent.act({
      steps: [{ ref: "Search Query", action: "type", args: ["budget"] }],
    })
    assert.equal(actRes.ok, true, `agent.act failed: ${actRes.error}`)
    assert.match(actRes.snapshot.screen.join("\n"), /budget\.csv/, "expected search results to show budget.csv")
  } finally {
    rmSync(labDir, { recursive: true, force: true })
  }
})
