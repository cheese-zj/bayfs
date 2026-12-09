import { type ChildProcess, execFile, execFileSync, spawn } from "node:child_process"
import { existsSync, mkdirSync, readFileSync, writeFileSync } from "node:fs"
import { homedir, tmpdir } from "node:os"
import { dirname, join, resolve } from "node:path"
import { fileURLToPath } from "node:url"
import { promisify } from "node:util"

const execFileAsync = promisify(execFile)

export interface AccountSummary {
  name: string
  email?: string
  default: boolean
  client_name: string
  mode: string
  access: "rw" | "ro"
  root_folder_id?: string
  root_folder_name?: string
  indexed_files: number
  last_sync_at?: string
  quota_limit: number
  quota_usage: number
  quota_free: number
}

export interface ListEntry {
  account: string
  id: string
  name: string
  path: string
  mime_type: string
  is_folder: boolean
  size: number
  modified_time: string
  web_view_link?: string
}

export interface TreeEntry {
  account: string
  id: string
  path: string
  name: string
  depth: number
  is_folder: boolean
  mime_type: string
  size: number
}

export interface ReadResult {
  account: string
  id: string
  name: string
  path: string
  mime_type: string
  exported_from?: string
  bytes: number
  truncated: boolean
  content: string
}

export interface DownloadResult {
  account: string
  id: string
  name: string
  local_path: string
  mime_type: string
  exported_from?: string
  bytes: number
}

export interface SearchHit {
  account: string
  id: string
  name: string
  path: string
  mime_type: string
  is_folder: boolean
  size: number
  modified_time: string
  source: "local" | "remote"
  web_view_link?: string
}

export interface AuditFileRef {
  id: string
  path: string
  name: string
  mime_type: string
  size: number
  md5?: string
  modified_time?: string
  hint?: string
}

export interface DuplicateGroup {
  md5: string
  size: number
  wasted_bytes: number
  files: AuditFileRef[]
}

export interface AuditReport {
  summary: {
    account: string
    scope_path: string
    total_files: number
    total_folders: number
    total_bytes: number
    wasted_duplicate_bytes: number
    duplicate_group_count: number
    name_collision_count: number
    root_loose_file_count: number
    clutter_file_count: number
    empty_folder_count: number
    google_native_count: number
  }
  by_category: Record<string, { count: number; bytes: number }>
  duplicate_groups?: DuplicateGroup[]
  name_collisions?: { path: string; files: AuditFileRef[] }[]
  root_loose_files?: AuditFileRef[]
  clutter_files?: AuditFileRef[]
  empty_folders?: AuditFileRef[]
  largest_files?: AuditFileRef[]
}

export interface PlanOperation {
  op: "mkdir" | "move" | "trash_duplicate" | "trash_empty_folder"
  path?: string
  file_id?: string
  to_folder?: string
  rename?: string
  keep_id?: string
  reason?: string
}

export interface PlanDoc {
  version: number
  account: string
  summary?: string
  operations: PlanOperation[]
}

export interface ValidationReport {
  valid: boolean
  account: string
  mkdirs: number
  moves: number
  renames: number
  trashed_duplicates: number
  trashed_empty_folders?: number
  bytes_reclaimed: number
  errors?: string[]
  warnings?: string[]
}

export interface ApplyResult {
  dry_run: boolean
  journal_path?: string
  validation: ValidationReport
  applied: number
  actions: string[]
}

export interface RollbackResult {
  dry_run: boolean
  reverted: number
  actions: string[]
}

export interface WorkspaceStatusEntry {
  path: string
  kind: string
  remote_id?: string
  detail?: string
}

export interface WorkspaceStatusResponse {
  workspace_root: string
  account: string
  remote_path: string
  entries: WorkspaceStatusEntry[]
}

export interface WorkspaceDiffEntry {
  path: string
  kind: string
  binary?: boolean
  unified?: string
  summary?: string
}

export interface WorkspacePullResult {
  downloaded: string[]
  exported: string[]
  skipped: string[]
  warnings?: string[]
}

export interface WorkspacePushResult {
  dry_run: boolean
  actions: { op: string; path: string; remote_id?: string; detail?: string }[]
}

export function resolveBinaryPath(): string {
  if (process.env.AGENTDRIVE_BIN && existsSync(process.env.AGENTDRIVE_BIN)) {
    return process.env.AGENTDRIVE_BIN
  }
  const here = dirname(fileURLToPath(import.meta.url))
  const localBin = resolve(here, "../../bin/agentdrive")
  if (existsSync(localBin)) {
    return localBin
  }
  return "agentdrive"
}

function cleanError(err: unknown): Error {
  const e = err as { stderr?: string; stdout?: string; message?: string }
  const msg = (e.stderr || e.message || String(err)).trim()
  const firstLine = msg.replace(/^error:\s*/i, "").split("\n")[0] ?? msg
  return new Error(firstLine)
}

export interface AuthClientEntry {
  name: string
  file_path: string
  client_id: string
  project_id: string
  imported_at: string
}

export interface AuthScanCandidate {
  path: string
  project_id: string
  client_id: string
  mod_time: string
}

export interface AuthScanResult {
  config_dir: string
  default_client: string
  clients: AuthClientEntry[]
  accounts_count: number
  downloads_candidates: AuthScanCandidate[]
  urls: {
    create_project: string
    enable_drive_api: string
    auth_overview: string
    auth_audience: string
    create_client: string
  }
}

export class AgentDriveClient {
  readonly bin: string
  env: NodeJS.ProcessEnv
  private readonly previewCache = new Map<string, ReadResult>()

  constructor(bin = resolveBinaryPath(), env: NodeJS.ProcessEnv = process.env) {
    this.bin = bin
    this.env = env
  }

  /** Switches active environment variables (used when launching an in-TUI offline demo sandbox). */
  setEnv(nextEnv: NodeJS.ProcessEnv): void {
    this.env = nextEnv
    this.previewCache.clear()
  }

  // Synchronous helper strictly for fast local SQLite reads (<10ms).
  private execLocalJSON<T>(args: string[]): T {
    try {
      const out = execFileSync(this.bin, [...args, "--json"], {
        env: this.env,
        encoding: "utf8",
        maxBuffer: 16 * 1024 * 1024,
        stdio: ["ignore", "pipe", "pipe"],
      })
      return JSON.parse(out) as T
    } catch (err) {
      throw cleanError(err)
    }
  }

  // Async non-blocking helper for network/Drive API calls so the TUI never freezes.
  private async execAsyncJSON<T>(args: string[]): Promise<T> {
    try {
      const { stdout } = await execFileAsync(this.bin, [...args, "--json"], {
        env: this.env,
        encoding: "utf8",
        maxBuffer: 16 * 1024 * 1024,
      })
      return JSON.parse(stdout) as T
    } catch (err) {
      throw cleanError(err)
    }
  }

  // --- Instant local SQLite queries ---
  accounts(): AccountSummary[] {
    return this.execLocalJSON<AccountSummary[]>(["accounts"])
  }

  ls(target: string, limit = 500): ListEntry[] {
    return this.execLocalJSON<ListEntry[]>(["ls", target, "--limit", String(limit)])
  }

  tree(target: string, limit = 5000): TreeEntry[] {
    return this.execLocalJSON<TreeEntry[]>(["tree", target, "--limit", String(limit)])
  }

  audit(target: string, maxItems = 100): AuditReport {
    return this.execLocalJSON<AuditReport>(["audit", target, "--max-items", String(maxItems)])
  }

  searchLocal(query: string, limit = 50): SearchHit[] {
    return this.execLocalJSON<SearchHit[]>(["search", query, "--all", "--local", "--limit", String(limit)])
  }

  loadPlanFile(planPath: string): PlanDoc {
    return JSON.parse(readFileSync(planPath, "utf8")) as PlanDoc
  }

  savePlanFile(planPath: string, doc: PlanDoc): void {
    mkdirSync(dirname(planPath), { recursive: true })
    writeFileSync(planPath, JSON.stringify(doc, null, 2) + "\n", "utf8")
  }

  planValidate(planPath: string): ValidationReport {
    try {
      return this.execLocalJSON<ValidationReport>(["plan", "validate", planPath])
    } catch (err: unknown) {
      const stdout = (err as { stdout?: string })?.stdout
      if (stdout && stdout.trim().startsWith("{")) {
        return JSON.parse(stdout) as ValidationReport
      }
      // Fallback: run raw to inspect stdout JSON on exit code 1.
      try {
        execFileSync(this.bin, ["plan", "validate", planPath, "--json"], {
          env: this.env,
          encoding: "utf8",
          stdio: ["ignore", "pipe", "pipe"],
        })
      } catch (rawErr) {
        const out = (rawErr as { stdout?: string })?.stdout ?? ""
        if (out.trim().startsWith("{")) {
          return JSON.parse(out) as ValidationReport
        }
      }
      throw err
    }
  }

  planJournals(): string[] {
    return this.execLocalJSON<string[]>(["plan", "journals"])
  }

  workspaceStatus(dir: string): WorkspaceStatusResponse {
    return this.execLocalJSON<WorkspaceStatusResponse>(["workspace", "status", "--dir", dir])
  }

  workspaceDiff(dir: string): WorkspaceDiffEntry[] {
    return this.execLocalJSON<WorkspaceDiffEntry[]>(["workspace", "diff", "--dir", dir]) ?? []
  }

  // --- Non-blocking async Drive operations ---
  cachedPreview(cacheKey: string): ReadResult | undefined {
    return this.previewCache.get(cacheKey)
  }

  async readAsync(target: string, cacheKey: string, maxBytes = 16384): Promise<ReadResult> {
    const hit = this.previewCache.get(cacheKey)
    if (hit) return hit
    const res = await this.execAsyncJSON<ReadResult>(["read", target, "--max-bytes", String(maxBytes)])
    if (this.previewCache.size > 120) {
      const first = this.previewCache.keys().next().value
      if (first) this.previewCache.delete(first)
    }
    this.previewCache.set(cacheKey, res)
    return res
  }

  async searchRemoteAsync(query: string, limit = 50): Promise<SearchHit[]> {
    return this.execAsyncJSON<SearchHit[]>(["search", query, "--all", "--limit", String(limit)])
  }

  async syncAsync(account: string): Promise<unknown> {
    this.previewCache.clear()
    return this.execAsyncJSON(["sync", account])
  }

  async mkdirAsync(target: string): Promise<{ account: string; path: string; id: string }> {
    return this.execAsyncJSON(["mkdir", target])
  }

  async uploadAsync(localPath: string, remoteTarget: string): Promise<{ account: string; path: string; id: string; size: number }> {
    return this.execAsyncJSON(["upload", expandHome(localPath), remoteTarget])
  }

  async downloadAsync(remoteTarget: string, localDest: string): Promise<DownloadResult> {
    const args = ["download", remoteTarget]
    if (localDest.trim()) args.push(expandHome(localDest))
    return this.execAsyncJSON<DownloadResult>(args)
  }

  async moveAsync(srcTarget: string, destFolder: string, rename?: string): Promise<{ account: string; path: string; id: string; name: string }> {
    const args = ["mv", srcTarget, destFolder]
    if (rename && rename.trim()) args.push("--rename", rename.trim())
    return this.execAsyncJSON(args)
  }

  async trashAsync(target: string): Promise<{ trashed: boolean; account: string; path: string; id: string }> {
    return this.execAsyncJSON(["rm", target])
  }

  async planApplyAsync(planPath: string, dryRun: boolean): Promise<ApplyResult> {
    const args = ["plan", "apply", planPath]
    if (dryRun) args.push("--dry-run")
    return this.execAsyncJSON<ApplyResult>(args)
  }

  async planRollbackAsync(journalPath: string, dryRun = false): Promise<RollbackResult> {
    const args = ["plan", "rollback", journalPath]
    if (dryRun) args.push("--dry-run")
    return this.execAsyncJSON<RollbackResult>(args)
  }

  async workspaceBindAsync(remoteTarget: string, dir: string): Promise<unknown> {
    return this.execAsyncJSON(["workspace", "bind", remoteTarget, "--dir", expandHome(dir)])
  }

  async workspacePullAsync(dir: string, noRefresh = false): Promise<WorkspacePullResult> {
    const args = ["workspace", "pull", "--dir", dir]
    if (noRefresh) args.push("--no-refresh")
    return this.execAsyncJSON<WorkspacePullResult>(args)
  }

  async workspacePushAsync(dir: string, dryRun: boolean): Promise<WorkspacePushResult> {
    const args = ["workspace", "push", "--dir", dir]
    if (dryRun) args.push("--dry-run")
    return this.execAsyncJSON<WorkspacePushResult>(args)
  }

  // Synchronous variants used only for deterministic headless tests when needed.
  mkdirSync(target: string): { account: string; path: string; id: string } {
    return this.execLocalJSON(["mkdir", target])
  }

  moveSync(srcTarget: string, destFolder: string, rename?: string): { account: string; path: string; id: string; name: string } {
    const args = ["mv", srcTarget, destFolder]
    if (rename && rename.trim()) args.push("--rename", rename.trim())
    return this.execLocalJSON(args)
  }

  trashSync(target: string): { trashed: boolean; account: string; path: string; id: string } {
    return this.execLocalJSON(["rm", target])
  }

  planApplySync(planPath: string, dryRun: boolean): ApplyResult {
    const args = ["plan", "apply", planPath]
    if (dryRun) args.push("--dry-run")
    return this.execLocalJSON<ApplyResult>(args)
  }

  planRollbackSync(journalPath: string, dryRun = false): RollbackResult {
    const args = ["plan", "rollback", journalPath]
    if (dryRun) args.push("--dry-run")
    return this.execLocalJSON<RollbackResult>(args)
  }

  openExternal(target: string): boolean {
    if (process.platform !== "darwin" && process.platform !== "win32" && !process.env.DISPLAY && !process.env.WAYLAND_DISPLAY) {
      return false
    }
    const cmd = process.platform === "darwin" ? "open" : process.platform === "win32" ? "cmd" : "xdg-open"
    const args = process.platform === "win32" ? ["/c", "start", "", target] : [target]
    const child = spawn(cmd, args, { detached: true, stdio: "ignore" })
    child.on("error", () => {})
    child.unref()
    return true
  }

  async openLocalFileAsync(remoteTarget: string, fallbackName: string): Promise<DownloadResult> {
    const dir = join(tmpdir(), "agentdrive-open")
    mkdirSync(dir, { recursive: true })
    const res = await this.downloadAsync(remoteTarget, dir)
    this.openExternal(res.local_path)
    return res
  }

  // --- Onboarding & OAuth helpers ---
  authScan(dir?: string): AuthScanResult {
    const args = ["auth", "scan"]
    if (dir && dir.trim()) args.push("--dir", expandHome(dir))
    return this.execLocalJSON<AuthScanResult>(args)
  }

  async authScanAsync(dir?: string): Promise<AuthScanResult> {
    const args = ["auth", "scan"]
    if (dir && dir.trim()) args.push("--dir", expandHome(dir))
    return this.execAsyncJSON<AuthScanResult>(args)
  }

  async authImportClientAsync(fromPath: string, name = "default"): Promise<AuthClientEntry> {
    return this.execAsyncJSON<AuthClientEntry>(["auth", "setup", "--from", expandHome(fromPath), "--name", name])
  }

  async seedDemoSandboxAsync(destDir: string, scenario: "hard" | "messy" = "hard"): Promise<{
    config_dir: string
    data_dir: string
    mock_dir: string
  }> {
    return this.execAsyncJSON(["demo", "seed", destDir, "--scenario", scenario])
  }
}

export type LoginState = "idle" | "running" | "success" | "error"

/**
 * Supervises `agentdrive auth login <account> --mode <mode>` asynchronously so the TUI
 * stays responsive with animated white spinners and live browser-callback logs.
 */
export class LoginController {
  private proc: ChildProcess | null = null
  private readonly bin: string
  private readonly getEnv: () => NodeJS.ProcessEnv
  private readonly onUpdate: () => void
  state: LoginState = "idle"
  accountName = ""
  mode: "agent-disk" | "readonly" | "full" = "agent-disk"
  authUrl = ""
  errorMessage = ""
  logs: string[] = []

  constructor(bin: string, getEnv: () => NodeJS.ProcessEnv, onUpdate: () => void) {
    this.bin = bin
    this.getEnv = getEnv
    this.onUpdate = onUpdate
  }

  isRunning(): boolean {
    return this.state === "running" && this.proc !== null && this.proc.exitCode === null
  }

  private pushLog(raw: string): void {
    const line = raw.replace(/\r$/, "").trim()
    if (!line) return
    const urlMatch = line.match(/https:\/\/accounts\.google\.com\/\S+/)
    if (urlMatch) {
      this.authUrl = urlMatch[0]
    }
    this.logs.push(line)
    if (this.logs.length > 80) {
      this.logs = this.logs.slice(this.logs.length - 80)
    }
    this.onUpdate()
  }

  start(accountName: string, mode: "agent-disk" | "readonly" | "full", onDone: (ok: boolean, detail: string) => void): void {
    if (this.isRunning()) return
    this.accountName = accountName
    this.mode = mode
    this.state = "running"
    this.authUrl = ""
    this.errorMessage = ""
    this.logs = [`Launching OAuth PKCE flow for "${accountName}" (${mode})...`]

    const args = ["auth", "login", accountName, "--mode", mode]
    const child = spawn(this.bin, args, { env: this.getEnv(), stdio: ["ignore", "pipe", "pipe"] })
    this.proc = child

    const consume = (chunk: Buffer) => {
      for (const l of chunk.toString("utf8").split("\n")) {
        this.pushLog(l)
      }
    }
    child.stdout?.on("data", consume)
    child.stderr?.on("data", consume)

    child.on("error", (err) => {
      this.state = "error"
      this.errorMessage = err.message
      this.proc = null
      this.pushLog(`Error: ${err.message}`)
      onDone(false, err.message)
    })

    child.on("exit", (code) => {
      this.proc = null
      if (code === 0) {
        this.state = "success"
        this.pushLog(`Connected "${accountName}" and synced SQLite index.`)
        onDone(true, `Connected "${accountName}"`)
      } else {
        this.state = "error"
        const lastErr = this.logs[this.logs.length - 1] ?? `exited with code ${code ?? -1}`
        this.errorMessage = lastErr
        onDone(false, lastErr)
      }
    })
    this.onUpdate()
  }

  cancel(): void {
    const child = this.proc
    if (child && child.exitCode === null) {
      try {
        child.kill("SIGINT")
      } catch {
        // ignore
      }
    }
    this.proc = null
    if (this.state === "running") {
      this.state = "idle"
      this.pushLog("OAuth login cancelled.")
    }
    this.onUpdate()
  }
}

export interface MountConfig {
  account: string // "" when all=true
  all: boolean
  native: boolean
  addr: string
  mountPoint: string
  readWrite: boolean
  blockStorms: boolean
}

// MountController spawns and supervises `agentdrive mount` with live log streaming & clean unmount.
export class MountController {
  private proc: ChildProcess | null = null
  private logs: string[] = []
  private readonly maxLogs = 200
  private readonly bin: string
  private getEnv: () => NodeJS.ProcessEnv
  private readonly onUpdate: () => void
  config: MountConfig = {
    account: "",
    all: true,
    native: false,
    addr: "127.0.0.1:8787",
    mountPoint: join(homedir(), "Drives", "agentdrive"),
    readWrite: false,
    blockStorms: false,
  }

  constructor(bin: string, envOrGetter: NodeJS.ProcessEnv | (() => NodeJS.ProcessEnv), onUpdate: () => void) {
    this.bin = bin
    this.getEnv = typeof envOrGetter === "function" ? envOrGetter : () => envOrGetter
    this.onUpdate = onUpdate
  }

  isRunning(): boolean {
    return this.proc !== null && this.proc.exitCode === null
  }

  lines(): readonly string[] {
    return this.logs
  }

  private pushLog(line: string) {
    const trimmed = line.replace(/\r$/, "")
    if (!trimmed) return
    this.logs.push(`[${new Date().toTimeString().slice(0, 8)}] ${trimmed}`)
    if (this.logs.length > this.maxLogs) {
      this.logs = this.logs.slice(this.logs.length - this.maxLogs)
    }
    this.onUpdate()
  }

  start(): void {
    if (this.isRunning()) return
    const args = ["mount"]
    if (this.config.all) {
      args.push("--all")
    } else if (this.config.account) {
      args.push(this.config.account)
    }
    const useNative = process.platform === "darwin" && this.config.native
    if (useNative) {
      args.push("--native")
      if (this.config.addr === "127.0.0.1:8787") {
        args.push("--addr", "127.0.0.1:8789")
      } else {
        args.push("--addr", this.config.addr)
      }
    } else {
      args.push("--addr", this.config.addr)
      if (this.config.mountPoint.trim()) {
        args.push("--mount-point", expandHome(this.config.mountPoint))
      }
    }
    if (this.config.readWrite) args.push("--read-write")
    if (this.config.blockStorms) args.push("--block-storms")

    this.pushLog(`Starting: agentdrive ${args.join(" ")}`)
    const child = spawn(this.bin, args, { env: this.getEnv(), stdio: ["ignore", "pipe", "pipe"] })
    this.proc = child

    const consume = (chunk: Buffer) => {
      for (const line of chunk.toString("utf8").split("\n")) {
        this.pushLog(line)
      }
    }
    child.stdout?.on("data", consume)
    child.stderr?.on("data", consume)
    child.on("error", (err) => {
      this.pushLog(`Mount process error: ${err.message}`)
      this.proc = null
      this.onUpdate()
    })
    child.on("exit", (code, sig) => {
      this.pushLog(`Mount stopped (code=${code ?? "-"}, signal=${sig ?? "-"})`)
      this.proc = null
      this.onUpdate()
    })
    this.onUpdate()
  }

  async stop(): Promise<void> {
    const child = this.proc
    if (!child || child.exitCode !== null) {
      this.proc = null
      return
    }
    this.pushLog("Stopping mount cleanly (sending SIGINT)...")
    await new Promise<void>((done) => {
      const timer = setTimeout(() => {
        try {
          child.kill("SIGKILL")
        } catch {
          // ignore
        }
        done()
      }, 2500)
      child.once("exit", () => {
        clearTimeout(timer)
        done()
      })
      try {
        child.kill("SIGINT")
      } catch {
        clearTimeout(timer)
        done()
      }
    })
    this.proc = null
    this.onUpdate()
  }
}

export function expandHome(raw: string): string {
  const s = raw.trim().replace(/^["']|["']$/g, "").replaceAll("\\ ", " ")
  if (s.startsWith("~/")) return join(homedir(), s.slice(2))
  return s
}

export function formatBytes(n: number): string {
  if (!Number.isFinite(n) || n < 0) return "-"
  if (n < 1024) return `${n} B`
  const units = ["KB", "MB", "GB", "TB", "PB"]
  let val = n / 1024
  let idx = 0
  while (val >= 1024 && idx < units.length - 1) {
    val /= 1024
    idx++
  }
  return `${val.toFixed(val >= 100 ? 0 : val >= 10 ? 1 : 2)} ${units[idx]}`
}
