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
      opts.tab = opts.tab ?? "dedupe"
      i++
    } else if (arg === "--workspace" && next) {
      opts.workspaceDir = next
      i++
    } else if (arg === "--setup") {
      opts.tab = "setup"
    } else if (arg === "--tab" && next) {
      if (
        next === "explorer" ||
        next === "treemap" ||
        next === "dedupe" ||
        next === "mount" ||
        next === "search" ||
        next === "setup"
      ) {
        opts.tab = next as TabKey
      }
      i++
    }
  }
  return opts
}

const opts = parseArgs(process.argv.slice(2))
const client = new AgentDriveClient()
let exitApp: (code?: number) => void = (code = 0) => process.exit(code)
const { view, keys, theme, cleanup } = createAgentDriveApp(client, {
  ...opts,
  onExit: (code) => exitApp(code),
})

const app = runApp({
  view,
  keys,
  theme,
  mouse: true,
  onSignal: () => cleanup(),
  agent: agentServer({
    name: "agentdrive-tui",
    allow: () => true,
  }),
})
exitApp = (code = 0) => app.exit(code)
void app.done().then(async (code) => {
  await cleanup()
  process.exit(code)
})
