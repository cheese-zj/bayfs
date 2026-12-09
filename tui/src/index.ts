import { runApp } from "tui"
import { agentServer } from "tui/agent"
import { createAgentDriveApp, type InitialTuiOptions } from "./app.ts"
import { AgentDriveClient } from "./client.ts"

interface ParsedCliOptions {
  tuiOpts: InitialTuiOptions
  enableAgent: boolean
}

function isTruthyEnv(val: string | undefined): boolean {
  if (!val) return false
  const clean = val.trim().toLowerCase()
  return clean === "1" || clean === "true" || clean === "yes" || clean === "on"
}

function parseArgs(argv: string[]): ParsedCliOptions {
  const tuiOpts: InitialTuiOptions = {}
  let enableAgent = isTruthyEnv(process.env.AGENTDRIVE_TUI_AGENT)

  for (let i = 0; i < argv.length; i++) {
    const arg = argv[i]
    const next = argv[i + 1]
    if (arg === "--account" && next) {
      tuiOpts.account = next
      i++
    } else if (arg === "--plan" && next) {
      tuiOpts.planPath = next
      tuiOpts.tab = tuiOpts.tab ?? "hygiene"
      i++
    } else if (arg === "--workspace" && next) {
      tuiOpts.workspaceDir = next
      i++
    } else if (arg === "--setup") {
      tuiOpts.tab = "setup"
    } else if (arg === "--agent") {
      enableAgent = true
    } else if (arg === "--tab" && next) {
      const normalized = next.trim().toLowerCase()
      switch (normalized) {
        case "overview":
          tuiOpts.tab = "overview"
          break
        case "treemap":
          tuiOpts.tab = "treemap"
          break
        case "hygiene":
          tuiOpts.tab = "hygiene"
          break
        case "setup":
          tuiOpts.tab = "setup"
          break
        // Legacy tab aliases preserved cleanly for backwards compatibility.
        case "explorer":
          tuiOpts.tab = "overview"
          break
        case "dedupe":
          tuiOpts.tab = "hygiene"
          break
        case "mount":
          tuiOpts.tab = "setup"
          tuiOpts.setupSubView = "mounts"
          break
        case "search":
          tuiOpts.tab = "overview"
          tuiOpts.openFilter = true
          break
      }
      i++
    }
  }
  return { tuiOpts, enableAgent }
}

const { tuiOpts, enableAgent } = parseArgs(process.argv.slice(2))
const client = new AgentDriveClient()
let exitApp: (code?: number) => void = (code = 0) => process.exit(code)
const { view, keys, theme, cleanup } = createAgentDriveApp(client, {
  ...tuiOpts,
  onExit: (code) => exitApp(code),
})

const app = runApp({
  view,
  keys,
  theme,
  mouse: true,
  onSignal: () => cleanup(),
  ...(enableAgent
    ? {
        agent: agentServer({
          name: "agentdrive-tui",
          allow: () => true,
        }),
      }
    : {}),
})
exitApp = (code = 0) => app.exit(code)
void app.done().then(async (code) => {
  await cleanup()
  process.exit(code)
})
