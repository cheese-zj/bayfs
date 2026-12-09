import type { Frame, Key, Rect } from "tui"
import type { AccountSummary, AgentDriveClient, MountStatusResponse } from "../client.ts"

export type TabKey = "overview" | "treemap" | "hygiene" | "setup"

export type SetupSubView = "wizard" | "health" | "mounts" | "agents"

export interface SetupHealthCallbacks {
  getAccounts: () => readonly AccountSummary[]
  getActiveAccount: () => string
  getMountStatus: () => MountStatusResponse | null
  setStatus: (msg: string, isError?: boolean) => void
  onAccountsChanged: (preferredAccount?: string) => Promise<void> | void
  onMountStatusChanged: (status: MountStatusResponse) => void
  onLaunchDemo: () => Promise<void> | void
  onOpenOverview: () => void
  onCopy: (label: string, content: string) => void
  scanDir?: string
}

export interface SetupHealthController {
  setActive(active: boolean): void
  isEditing(): boolean
  hasRunningWork(): boolean
  openSubView(view: SetupSubView): void
  openLoginFor(accountName?: string): void
  refresh(): void
  draw(frame: Frame, area: Rect): void
  handleKey(key: Key, frame: Frame): boolean
  cleanup(): void
}

export type SetupHealthFactory = (
  client: AgentDriveClient,
  callbacks: SetupHealthCallbacks,
) => SetupHealthController
