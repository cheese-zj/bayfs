import { type ChildProcess, execFile, execFileSync, spawn } from "node:child_process"
import { existsSync, mkdirSync, readFileSync, writeFileSync } from "node:fs"
import { homedir, tmpdir } from "node:os"
import { basename, dirname, join, resolve } from "node:path"
import { fileURLToPath } from "node:url"

// Non-blocking execFile Promise wrapper.
// Avoids util.promisify(execFile), which blocks synchronously in scriptc 0.5.2.
function execFileAsync(
  file: string,
  args: readonly string[],
  options: { env?: NodeJS.ProcessEnv; maxBuffer?: number },
): Promise<{ stdout: string; stderr: string }> {
  return new Promise((resolvePromise, rejectPromise) => {
    execFile(
      file,
      [...args],
      {
        env: options.env,
        encoding: "utf8",
        maxBuffer: options.maxBuffer ?? 32 * 1024 * 1024,
      },
      (err, stdout, stderr) => {
        if (err) {
          const enriched = err as Error & { stdout?: string; stderr?: string }
          if (typeof stdout === "string") enriched.stdout = stdout
          if (typeof stderr === "string") enriched.stderr = stderr
          rejectPromise(enriched)
          return
        }
        resolvePromise({
          stdout: typeof stdout === "string" ? stdout : String(stdout ?? ""),
          stderr: typeof stderr === "string" ? stderr : String(stderr ?? ""),
        })
      },
    )
  })
}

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
  quota_drive_usage?: number
  quota_trash_usage?: number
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
  parent_id?: string
  path: string
  name: string
  depth: number
  is_folder: boolean
  mime_type: string
  size: number
}

export interface StatResult {
  account: string
  id: string
  name: string
  path: string
  mime_type: string
  is_folder: boolean
  size: number
  md5?: string
  modified_time?: string
  web_view_link?: string
  shared?: boolean
  owned_by_me?: boolean
  trashed?: boolean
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
  shared?: boolean
  owned_by_me?: boolean
  hint?: string
}

export interface CrossAccountFileRef extends AuditFileRef {
  account: string
}

export interface DuplicateGroup {
  md5: string
  size: number
  wasted_bytes: number
  files: AuditFileRef[]
}

export interface CrossAccountDuplicateGroup {
  md5: string
  size: number
  wasted_bytes: number
  accounts: string[]
  files: CrossAccountFileRef[]
}

export interface AgeBucket {
  label: string
  count: number
  bytes: number
}

export interface CategoryStat {
  count: number
  bytes: number
}

export interface AuditSummary {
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
  quota_limit?: number
  quota_usage?: number
  quota_drive_usage?: number
  quota_trash_usage?: number
  quota_other_usage?: number
  last_sync_at?: string
  stale_6m_count?: number
  stale_6m_bytes?: number
  stale_1y_count?: number
  stale_1y_bytes?: number
  stale_2y_count?: number
  stale_2y_bytes?: number
  shared_file_count?: number
  shared_file_bytes?: number
  owned_by_me_count?: number
  owned_by_me_bytes?: number
  shared_with_me_count?: number
  shared_with_me_bytes?: number
  orphan_file_count?: number
  health_score?: number
  health_grade?: string
  health_notes?: string[]
}

export interface AuditReport {
  summary: AuditSummary
  by_category: Record<string, CategoryStat>
  age_buckets?: AgeBucket[]
  duplicate_groups?: DuplicateGroup[]
  name_collisions?: { path: string; files: AuditFileRef[] }[]
  root_loose_files?: AuditFileRef[]
  clutter_files?: AuditFileRef[]
  empty_folders?: AuditFileRef[]
  largest_files?: AuditFileRef[]
  stale_largest?: AuditFileRef[]
  shared_largest?: AuditFileRef[]
}

export interface PooledAuditReport {
  total_accounts: number
  total_files: number
  total_folders: number
  total_bytes: number
  total_quota_limit: number
  total_quota_usage: number
  total_quota_drive_usage: number
  total_quota_trash_usage: number
  total_quota_other_usage: number
  total_quota_free: number
  total_wasted_duplicate_bytes: number
  within_account_duplicate_groups: number
  cross_account_duplicate_groups: number
  combined_health_score: number
  combined_health_grade: string
  health_notes?: string[]
  accounts: AuditSummary[]
  by_category: Record<string, CategoryStat>
  age_buckets: AgeBucket[]
  cross_account_duplicates?: CrossAccountDuplicateGroup[]
  largest_files?: CrossAccountFileRef[]
  stale_largest?: CrossAccountFileRef[]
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

export interface WebDAVMountInfo {
  mount_point: string
  source: string
  fs_type: string
}

export interface NativeFPDomain {
  id: string
  display_name: string
  user_enabled?: boolean
  is_disconnected?: boolean
  url?: string
}

export interface NativeFPStatus {
  supported: boolean
  installed: boolean
  app_path?: string
  cloud_storage_dir?: string
  domains: NativeFPDomain[]
  error?: string
}

export interface MountStatusResponse {
  os: string
  webdav_mounts: WebDAVMountInfo[]
  native_file_provider: NativeFPStatus
}

export interface DoctorCheck {
  item: string
  status: "ok" | "warn" | "error" | string
  detail: string
}

export interface AuthDoctorReport {
  cli_version: string
  binary_path: string
  on_path: boolean
  native_fp_installed: boolean
  config_dir: string
  index_db: string
  mock_mode: boolean
  verified: boolean
  checks: DoctorCheck[]
}

export interface AccountDefaultResult {
  account: string
  default_account: string
}

export interface AccountAccessResult {
  account: string
  mode: string
  access: "rw" | "ro"
}

export interface AccountRemoveResult {
  removed: boolean
  account: string
  default_account?: string
  purged_files: number
}

export interface MCPProbeResult {
  ok: boolean
  serverName?: string
  serverVersion?: string
  toolCount: number
  error?: string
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

export function resolveBinaryPath(): string {
  if (process.env.AGENTDRIVE_BIN && existsSync(process.env.AGENTDRIVE_BIN)) {
    return process.env.AGENTDRIVE_BIN
  }
  // When running as compiled native `agentdrive-tui`, prefer sibling `agentdrive` beside `process.execPath`.
  if (process.execPath) {
    const siblingBin = join(dirname(process.execPath), "agentdrive")
    if (existsSync(siblingBin)) {
      return siblingBin
    }
  }
  try {
    const here = dirname(fileURLToPath(import.meta.url))
    const localBin = resolve(here, "../../bin/agentdrive")
    if (existsSync(localBin)) {
      return localBin
    }
  } catch {
    // ignore when import.meta.url is not a file URL
  }
  return "agentdrive"
}

function cleanError(err: unknown): Error {
  const e = err as { stderr?: string; stdout?: string; message?: string }
  const msg = (e.stderr || e.message || String(err)).trim()
  const firstLine = msg.replace(/^error:\s*/i, "").split("\n")[0] ?? msg
  return new Error(firstLine)
}

function parseJSONSafe<T>(raw: string): T {
  return JSON.parse(raw) as T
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

  // Synchronous helper strictly for fast local SQLite reads or deterministic headless test boot.
  private execLocalJSON<T>(args: string[]): T {
    try {
      const out = execFileSync(this.bin, [...args, "--json"], {
        env: this.env,
        encoding: "utf8",
        maxBuffer: 32 * 1024 * 1024,
        stdio: ["ignore", "pipe", "pipe"],
      })
      return parseJSONSafe<T>(out)
    } catch (err) {
      throw cleanError(err)
    }
  }

  // Async non-blocking helper so the TUI frame loop and input never freeze.
  private async execAsyncJSON<T>(args: string[]): Promise<T> {
    try {
      const { stdout } = await execFileAsync(this.bin, [...args, "--json"], {
        env: this.env,
        maxBuffer: 32 * 1024 * 1024,
      })
      return parseJSONSafe<T>(stdout)
    } catch (err) {
      throw cleanError(err)
    }
  }

  // --- Synchronous local SQLite helpers (fast boot & deterministic tests) ---
  accounts(): AccountSummary[] {
    const res = this.execLocalJSON<AccountSummary[] | null>(["accounts"])
    return res ?? []
  }

  ls(target: string, limit = 500): ListEntry[] {
    const res = this.execLocalJSON<ListEntry[] | null>(["ls", target, "--limit", String(limit)])
    return res ?? []
  }

  tree(target: string, limit = 0): TreeEntry[] {
    const res = this.execLocalJSON<TreeEntry[] | null>(["tree", target, "--limit", String(limit)])
    return res ?? []
  }

  audit(target: string, maxItems = 200): AuditReport {
    return this.execLocalJSON<AuditReport>(["audit", target, "--max-items", String(maxItems)])
  }

  auditAll(maxItems = 200): PooledAuditReport {
    return this.execLocalJSON<PooledAuditReport>(["audit", "--all", "--max-items", String(maxItems)])
  }

  searchLocal(query: string, limit = 100): SearchHit[] {
    const res = this.execLocalJSON<SearchHit[] | null>(["search", query, "--all", "--local", "--limit", String(limit)])
    return res ?? []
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
      const out = execFileSync(this.bin, ["plan", "validate", planPath, "--json"], {
        env: this.env,
        encoding: "utf8",
        maxBuffer: 16 * 1024 * 1024,
        stdio: ["ignore", "pipe", "pipe"],
      })
      return parseJSONSafe<ValidationReport>(out)
    } catch (err: unknown) {
      const stdout = (err as { stdout?: string })?.stdout ?? ""
      if (stdout.trim().startsWith("{")) {
        return parseJSONSafe<ValidationReport>(stdout)
      }
      throw cleanError(err)
    }
  }

  planJournals(): string[] {
    const res = this.execLocalJSON<string[] | null>(["plan", "journals"])
    return res ?? []
  }

  workspaceStatus(dir: string): WorkspaceStatusResponse {
    return this.execLocalJSON<WorkspaceStatusResponse>(["workspace", "status", "--dir", dir])
  }

  workspaceDiff(dir: string): WorkspaceDiffEntry[] {
    const res = this.execLocalJSON<WorkspaceDiffEntry[] | null>(["workspace", "diff", "--dir", dir])
    return res ?? []
  }

  // --- Non-blocking async queries & operations ---
  async accountsAsync(): Promise<AccountSummary[]> {
    const res = await this.execAsyncJSON<AccountSummary[] | null>(["accounts"])
    return res ?? []
  }

  async treeAsync(target: string, limit = 0): Promise<TreeEntry[]> {
    const res = await this.execAsyncJSON<TreeEntry[] | null>(["tree", target, "--limit", String(limit)])
    return res ?? []
  }

  async auditAsync(target: string, maxItems = 200, refresh = false): Promise<AuditReport> {
    const args = ["audit", target, "--max-items", String(maxItems)]
    if (refresh) args.push("--refresh")
    return this.execAsyncJSON<AuditReport>(args)
  }

  async auditAllAsync(maxItems = 200, refresh = false): Promise<PooledAuditReport> {
    const args = ["audit", "--all", "--max-items", String(maxItems)]
    if (refresh) args.push("--refresh")
    return this.execAsyncJSON<PooledAuditReport>(args)
  }

  async statAsync(target: string): Promise<StatResult> {
    interface RawStatEnvelope {
      account?: string
      path?: string
      file?: {
        id: string
        name: string
        mime_type: string
        size?: number
        md5?: string
        modified_time?: string
        web_view_link?: string
        shared?: boolean
        owned_by_me?: boolean
        trashed?: boolean
      }
      id?: string
      name?: string
      mime_type?: string
      is_folder?: boolean
      size?: number
      md5?: string
      modified_time?: string
      web_view_link?: string
      shared?: boolean
      owned_by_me?: boolean
      trashed?: boolean
    }
    const raw = await this.execAsyncJSON<RawStatEnvelope>(["stat", target])
    const f = raw.file
    const mimeType = f?.mime_type ?? raw.mime_type ?? ""
    return {
      account: raw.account ?? "",
      id: f?.id ?? raw.id ?? "",
      name: f?.name ?? raw.name ?? "",
      path: raw.path ?? "",
      mime_type: mimeType,
      is_folder: raw.is_folder ?? mimeType === "application/vnd.google-apps.folder",
      size: f?.size ?? raw.size ?? 0,
      md5: f?.md5 ?? raw.md5,
      modified_time: f?.modified_time ?? raw.modified_time,
      web_view_link: f?.web_view_link ?? raw.web_view_link,
      shared: f?.shared ?? raw.shared,
      owned_by_me: f?.owned_by_me ?? raw.owned_by_me,
      trashed: f?.trashed ?? raw.trashed,
    }
  }

  async searchLocalAsync(query: string, limit = 100): Promise<SearchHit[]> {
    const res = await this.execAsyncJSON<SearchHit[] | null>(["search", query, "--all", "--local", "--limit", String(limit)])
    return res ?? []
  }

  async searchRemoteAsync(query: string, limit = 50): Promise<SearchHit[]> {
    const res = await this.execAsyncJSON<SearchHit[] | null>(["search", query, "--all", "--limit", String(limit)])
    return res ?? []
  }

  async planValidateAsync(planPath: string): Promise<ValidationReport> {
    try {
      const { stdout } = await execFileAsync(this.bin, ["plan", "validate", planPath, "--json"], {
        env: this.env,
        maxBuffer: 16 * 1024 * 1024,
      })
      return parseJSONSafe<ValidationReport>(stdout)
    } catch (err: unknown) {
      const stdout = (err as { stdout?: string })?.stdout ?? ""
      if (stdout.trim().startsWith("{")) {
        return parseJSONSafe<ValidationReport>(stdout)
      }
      throw cleanError(err)
    }
  }

  async planJournalsAsync(): Promise<string[]> {
    const res = await this.execAsyncJSON<string[] | null>(["plan", "journals"])
    return res ?? []
  }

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

  async syncAsync(account: string, full = false): Promise<unknown> {
    this.previewCache.clear()
    const args = ["sync", account]
    if (full) args.push("--full")
    return this.execAsyncJSON(args)
  }

  async syncAllAsync(full = false): Promise<unknown> {
    this.previewCache.clear()
    const args = ["sync", "--all"]
    if (full) args.push("--full")
    return this.execAsyncJSON(args)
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

  // --- Mount status, Health/Doctor, Account Management & MCP Probe ---
  async mountStatusAsync(): Promise<MountStatusResponse> {
    return this.execAsyncJSON<MountStatusResponse>(["mount", "status"])
  }

  async nativeRemoveAsync(account?: string): Promise<{ removed: string[]; app_path?: string }> {
    const args = ["mount", "native-remove"]
    if (account && account.trim()) {
      args.push(account.trim())
    } else {
      args.push("--all")
    }
    return this.execAsyncJSON<{ removed: string[]; app_path?: string }>(args)
  }

  async authDoctorAsync(verify = false): Promise<AuthDoctorReport> {
    const args = ["auth", "doctor"]
    if (verify) args.push("--verify")
    return this.execAsyncJSON<AuthDoctorReport>(args)
  }

  async setDefaultAccountAsync(account: string): Promise<AccountDefaultResult> {
    return this.execAsyncJSON<AccountDefaultResult>(["account", "set-default", account])
  }

  async setAccountAccessAsync(account: string, access: "rw" | "ro"): Promise<AccountAccessResult> {
    return this.execAsyncJSON<AccountAccessResult>(["account", "set-access", account, access])
  }

  async removeAccountAsync(account: string): Promise<AccountRemoveResult> {
    return this.execAsyncJSON<AccountRemoveResult>(["account", "remove", account])
  }

  async probeMCPAsync(): Promise<MCPProbeResult> {
    return new Promise<MCPProbeResult>((resolveProbe) => {
      const child = spawn(this.bin, ["mcp"], {
        env: this.env,
        stdio: ["pipe", "pipe", "pipe"],
      })
      let stdout = ""
      let stderr = ""
      let settled = false

      const finish = (res: MCPProbeResult) => {
        if (settled) return
        settled = true
        clearTimeout(timer)
        try {
          child.kill("SIGTERM")
        } catch {
          // ignore
        }
        resolveProbe(res)
      }

      const timer = setTimeout(() => {
        finish({ ok: false, toolCount: 0, error: "MCP server probe timed out (4s)" })
      }, 4000)

      let serverName: string | undefined
      let serverVersion: string | undefined

      const handleLine = (line: string) => {
        const trimmed = line.trim()
        if (!trimmed.startsWith("{")) return
        try {
          const msg = JSON.parse(trimmed) as {
            id?: number
            result?: {
              serverInfo?: { name?: string; version?: string }
              tools?: unknown[]
            }
            error?: { message?: string }
          }
          if (msg.id === 1 && msg.result) {
            serverName = msg.result.serverInfo?.name
            serverVersion = msg.result.serverInfo?.version
          } else if (msg.id === 2 && msg.result) {
            const tools = Array.isArray(msg.result.tools) ? msg.result.tools.length : 0
            finish({ ok: true, serverName, serverVersion, toolCount: tools })
          } else if (msg.error) {
            finish({ ok: false, toolCount: 0, error: msg.error.message ?? "MCP error" })
          }
        } catch {
          // ignore non-JSON log lines
        }
      }

      child.stdout?.on("data", (chunk: Buffer) => {
        stdout += chunk.toString("utf8")
        const lines = stdout.split("\n")
        stdout = lines.pop() ?? ""
        for (const l of lines) handleLine(l)
      })

      child.stderr?.on("data", (chunk: Buffer) => {
        stderr += chunk.toString("utf8")
      })

      child.on("error", (err) => {
        finish({ ok: false, toolCount: 0, error: err.message })
      })

      child.on("exit", (code) => {
        if (!settled) {
          finish({
            ok: false,
            toolCount: 0,
            error: stderr.trim().split("\n")[0] || `MCP exited with code ${code ?? -1}`,
          })
        }
      })

      const initReq = JSON.stringify({
        jsonrpc: "2.0",
        id: 1,
        method: "initialize",
        params: {
          protocolVersion: "2024-11-05",
          capabilities: {},
          clientInfo: { name: "agentdrive-tui-probe", version: "0.2.0" },
        },
      })
      const listReq = JSON.stringify({
        jsonrpc: "2.0",
        id: 2,
        method: "tools/list",
        params: {},
      })
      child.stdin?.write(`${initReq}\n${listReq}\n`)
      child.stdin?.end()
    })
  }

  // Synchronous variants kept for deterministic tests when needed.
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

  /**
   * Resolves a remote account + path to an existing local mounted path (macOS File Provider or WebDAV)
   * if mounted, or returns null when not currently mounted.
   */
  resolveMountedPath(account: string, remotePath: string, status: MountStatusResponse | null): string | null {
    if (!status) return null
    const rel = remotePath.replace(/^\/+/, "")
    // 1. Prefer macOS native File Provider domain URL when available.
    const domain = status.native_file_provider.domains.find(
      (d) => d.id === account || d.display_name === account,
    )
    if (domain?.url) {
      const candidate = rel ? join(domain.url, rel) : domain.url
      if (existsSync(candidate)) return candidate
      if (existsSync(domain.url)) return domain.url
    }
    // 2. Fallback to active WebDAV mount points (single-account or multi-account `<mountPoint>/<account>/<rel>`).
    for (const m of status.webdav_mounts) {
      const multi = rel ? join(m.mount_point, account, rel) : join(m.mount_point, account)
      if (existsSync(multi)) return multi
      const single = rel ? join(m.mount_point, rel) : m.mount_point
      if (existsSync(single)) return single
    }
    return null
  }

  async openLocalFileAsync(remoteTarget: string, fallbackName: string): Promise<DownloadResult> {
    const safeTag = `${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 6)}`
    const dir = join(tmpdir(), "agentdrive-open", safeTag)
    mkdirSync(dir, { recursive: true })
    const dest = fallbackName.trim() ? join(dir, basename(fallbackName.trim())) : dir
    const res = await this.downloadAsync(remoteTarget, dest)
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

export interface LoginOptions {
  rootFolder?: string
  clientName?: string
  noBrowser?: boolean
}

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

  start(
    accountName: string,
    mode: "agent-disk" | "readonly" | "full",
    onDone: (ok: boolean, detail: string) => void,
    options: LoginOptions = {},
  ): void {
    if (this.isRunning()) return
    this.accountName = accountName
    this.mode = mode
    this.state = "running"
    this.authUrl = ""
    this.errorMessage = ""
    this.logs = [`Launching OAuth PKCE flow for "${accountName}" (${mode})...`]

    const args = ["auth", "login", accountName, "--mode", mode]
    if (mode === "agent-disk" && options.rootFolder && options.rootFolder.trim()) {
      args.push("--root-folder", options.rootFolder.trim())
    }
    if (options.clientName && options.clientName.trim()) {
      args.push("--client", options.clientName.trim())
    }
    if (options.noBrowser) {
      args.push("--no-browser")
    }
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
  account: string
  all: boolean
  native: boolean
  addr: string
  mountPoint: string
  readWrite: boolean
  blockStorms: boolean
}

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
