import { runApp } from "tui"
import { agentServer } from "tui/agent"
import { createAgentDriveApp, type InitialTuiOptions, type TabKey } from "./app.ts"
import { AgentDriveClient } from "./client.ts"

function parseArgs(argv: string[]): InitialTuiOptions {
  const opts: InitialTuiOptions = {}
  for (let i = 0; i < argv.length; i++) {
    const arg = argv[i]
    const next = argv[i + 1]
    if (arg === "--account" && next) {
      opts.account = next
      i++
    } else if (arg === "--plan" && next) {
      opts.planPath = next
      opts.tab = opts.tab ?? "plan"
      i++
    } else if (arg === "--tab" && next) {
      if (next === "explorer" || next === "audit" || next === "plan" || next === "search") {
        opts.tab = next as TabKey
      }
      i++
    }
  }
  return opts
}

const opts = parseArgs(process.argv.slice(2))
const client = new AgentDriveClient()
const { view, keys, theme } = createAgentDriveApp(client, opts)

runApp({
  view,
  keys,
  theme,
  mouse: true,
  agent: agentServer({
    name: "agentdrive-tui",
    allow: () => true,
  }),
})
