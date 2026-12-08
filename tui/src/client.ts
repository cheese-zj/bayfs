import { execFileSync } from "node:child_process"
import { existsSync, readFileSync } from "node:fs"
import { dirname, resolve } from "node:path"
import { fileURLToPath } from "node:url"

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

export class AgentDriveClient {
  readonly bin: string
  readonly env: NodeJS.ProcessEnv

  constructor(bin = resolveBinaryPath(), env: NodeJS.ProcessEnv = process.env) {
    this.bin = bin
    this.env = env
  }

  private execJSON<T>(args: string[]): T {
    const out = execFileSync(this.bin, [...args, "--json"], {
      env: this.env,
      encoding: "utf8",
      maxBuffer: 16 * 1024 * 1024,
      stdio: ["ignore", "pipe", "pipe"],
    })
    return JSON.parse(out) as T
  }

  accounts(): AccountSummary[] {
    return this.execJSON<AccountSummary[]>(["accounts"])
  }

  ls(target: string, limit = 200): ListEntry[] {
    return this.execJSON<ListEntry[]>(["ls", target, "--limit", String(limit)])
  }

  read(target: string, maxBytes = 16384): ReadResult {
    return this.execJSON<ReadResult>(["read", target, "--max-bytes", String(maxBytes)])
  }

  search(query: string, opts: { all?: boolean; local?: boolean; account?: string; limit?: number } = {}): SearchHit[] {
    const args = ["search", query]
    if (opts.all) args.push("--all")
    if (opts.local) args.push("--local")
    if (opts.account) args.push("--account", opts.account)
    if (opts.limit) args.push("--limit", String(opts.limit))
    return this.execJSON<SearchHit[]>(args)
  }

  audit(target: string, maxItems = 50): AuditReport {
    return this.execJSON<AuditReport>(["audit", target, "--max-items", String(maxItems)])
  }

  sync(account: string): unknown {
    return this.execJSON(["sync", account])
  }

  loadPlanFile(planPath: string): PlanDoc {
    return JSON.parse(readFileSync(planPath, "utf8")) as PlanDoc
  }

  planValidate(planPath: string): ValidationReport {
    try {
      return this.execJSON<ValidationReport>(["plan", "validate", planPath])
    } catch (err: unknown) {
      // `plan validate` exits 1 while still printing the JSON validation report to stdout.
      const stdout = (err as { stdout?: string })?.stdout
      if (stdout && stdout.trim().startsWith("{")) {
        return JSON.parse(stdout) as ValidationReport
      }
      throw err
    }
  }

  planApply(planPath: string, dryRun: boolean): ApplyResult {
    const args = ["plan", "apply", planPath]
    if (dryRun) args.push("--dry-run")
    return this.execJSON<ApplyResult>(args)
  }

  planRollback(journalPath: string, dryRun = false): RollbackResult {
    const args = ["plan", "rollback", journalPath]
    if (dryRun) args.push("--dry-run")
    return this.execJSON<RollbackResult>(args)
  }

  planJournals(): string[] {
    return this.execJSON<string[]>(["plan", "journals"])
  }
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
  return `${val.toFixed(2)} ${units[idx]}`
}
