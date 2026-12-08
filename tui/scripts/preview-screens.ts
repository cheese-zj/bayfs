import { execFileSync } from "node:child_process"
import { mkdtempSync, rmSync, writeFileSync } from "node:fs"
import { tmpdir } from "node:os"
import { join } from "node:path"
import { createTestApp } from "tui"
import { createAgent } from "tui/agent"
import { createAgentDriveApp } from "../src/app.ts"
import { AgentDriveClient, resolveBinaryPath } from "../src/client.ts"

const labDir = mkdtempSync(join(tmpdir(), "agentdrive-tui-snap-"))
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
  const audit = client.audit("personal:/")
  const dup = audit.duplicate_groups?.[0]
  const planPath = join(labDir, "plan.json")
  writeFileSync(
    planPath,
    JSON.stringify({
      version: 1,
      account: "personal",
      summary: "Organise messy Drive & reclaim exact duplicates",
      operations: [
        { op: "mkdir", path: "/Finance/2026", reason: "Group invoices" },
        ...(dup && dup.files.length >= 2
          ? [
              {
                op: "trash_duplicate",
                file_id: dup.files[1]!.id,
                keep_id: dup.files[0]!.id,
                reason: "Exact MD5 duplicate of Scan_001.pdf",
              },
            ]
          : []),
      ],
    }),
  )

  const { view, keys, theme } = createAgentDriveApp(client, { planPath })
  const app = createTestApp({ columns: 112, rows: 24, view, keys, theme })
  const agent = createAgent(app)

  const dump = (title: string) => {
    console.log(`\n=== ${title} ===`)
    console.log(app.screen().join("\n"))
  }

  // Navigate to Untitled document to see live Markdown export preview!
  app.focus("files")
  for (let i = 0; i < 12; i++) {
    if (app.screen().join("\n").includes("AgentDrive 2026 Product Roadmap")) break
    app.press("down")
  }
  dump("TAB 1: EXPLORER (Google Doc Markdown Preview)")

  app.press("2")
  dump("TAB 2: AUDIT & DEDUPE")

  app.press("3")
  app.press("d")
  dump("TAB 3: PLAN REVIEW & DRY-RUN")

  app.press("4")
  agent.act({ steps: [{ ref: "Search Query", action: "type", args: ["budget"] }] })
  dump("TAB 4: MULTI-ACCOUNT SEARCH")
} finally {
  rmSync(labDir, { recursive: true, force: true })
}
