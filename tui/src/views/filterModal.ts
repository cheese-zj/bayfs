import {
  center,
  Dialog,
  type Frame,
  Input,
  type Key,
  paint,
  type Rect,
  split,
  Table,
  type TableColumn,
  type TableRow,
  text,
  truncate,
} from "tui"
import { PALETTE, whiteSpinner } from "../anim.ts"
import {
  type AgentDriveClient,
  type AuditFileRef,
  type AuditReport,
  type CrossAccountFileRef,
  formatBytes,
  type PooledAuditReport,
  type SearchHit,
} from "../client.ts"

export type FilterPill = "all" | "docs" | "media" | "large" | "shared" | "issues"

export interface FilterResultItem {
  account: string
  id: string
  name: string
  path: string
  mime_type: string
  is_folder: boolean
  size: number
  modified_time: string
  web_view_link?: string
  tags: string[]
}

export interface FilterModalCallbacks {
  getCachedAudits: () => ReadonlyMap<string, AuditReport>
  getPooledAudit: () => PooledAuditReport | null
  onInspect: (item: FilterResultItem) => void
  onRevealInMount: (account: string, path: string) => void
  onOpenInDriveWeb: (account: string, id: string, name: string, webLink?: string) => void
  onJumpToTreemap: (account: string, folderPath: string, fileID?: string) => void
  setStatus: (msg: string, isError?: boolean) => void
  triggerRedraw: () => void
}

export interface FilterModalController {
  isOpen(): boolean
  isSearching(): boolean
  open(initialPill?: FilterPill): void
  close(): void
  draw(frame: Frame): void
  cleanup(): void
}

const PILLS: readonly { id: FilterPill; label: string; keyHint: string }[] = [
  { id: "all", label: "All", keyHint: "Alt+1" },
  { id: "docs", label: "Docs", keyHint: "Alt+2" },
  { id: "media", label: "Media", keyHint: "Alt+3" },
  { id: "large", label: "Large >10MB", keyHint: "Alt+4" },
  { id: "shared", label: "Shared", keyHint: "Alt+5" },
  { id: "issues", label: "Dups/Clutter", keyHint: "Alt+6" },
]

const LARGE_THRESHOLD = 10 * 1024 * 1024

interface PillHitbox {
  id: FilterPill
  x1: number
  x2: number
  y: number
}

function isFocused(frame: Frame, id: string): boolean {
  return frame.focused === id || frame.focused.startsWith(`${id}/`)
}

function parentPath(p: string): string {
  const clean = p.replace(/\/+$/, "")
  if (!clean || clean === "/") return "/"
  const idx = clean.lastIndexOf("/")
  return idx <= 0 ? "/" : clean.slice(0, idx)
}

function shortDate(iso: string | undefined): string {
  if (!iso || iso.startsWith("0001-")) return "-"
  return iso.slice(0, 10)
}

function isDocLike(mime: string, name: string): boolean {
  if (mime.startsWith("application/vnd.google-apps.") && mime !== "application/vnd.google-apps.folder") return true
  if (mime === "application/pdf" || mime.startsWith("text/")) return true
  const lower = name.toLowerCase()
  return [".pdf", ".doc", ".docx", ".md", ".txt", ".csv", ".xls", ".xlsx", ".ppt", ".pptx", ".rtf"].some((e) =>
    lower.endsWith(e),
  )
}

function isMediaLike(mime: string, name: string): boolean {
  if (mime.startsWith("image/") || mime.startsWith("video/") || mime.startsWith("audio/")) return true
  const lower = name.toLowerCase()
  return [".png", ".jpg", ".jpeg", ".gif", ".webp", ".heic", ".mp4", ".mov", ".mkv", ".avi", ".mp3", ".wav", ".m4a"].some(
    (e) => lower.endsWith(e),
  )
}

export function createFilterModal(client: AgentDriveClient, callbacks: FilterModalCallbacks): FilterModalController {
  let openState = false
  let query = ""
  let remoteMode = false
  let activePill: FilterPill = "all"
  let searching = false
  let rawHits: SearchHit[] = []
  let lastRemoteQuery = ""
  let highlightedKey = ""
  let searchSeq = 0
  let debounceTimer: ReturnType<typeof setTimeout> | null = null
  let pillHitboxes: PillHitbox[] = []
  let displayedItems: FilterResultItem[] = []
  let focusTarget: "input" | "results" | null = null

  function clearDebounce(): void {
    if (debounceTimer) {
      clearTimeout(debounceTimer)
      debounceTimer = null
    }
  }

  function buildAuditLookups(): {
    dupIDs: Set<string>
    clutterMap: Map<string, string>
    sharedIDs: Set<string>
  } {
    const dupIDs = new Set<string>()
    const clutterMap = new Map<string, string>()
    const sharedIDs = new Set<string>()

    for (const [acct, rep] of callbacks.getCachedAudits().entries()) {
      for (const g of rep.duplicate_groups ?? []) {
        for (const f of g.files) dupIDs.add(`${acct}:${f.id}`)
      }
      for (const f of rep.clutter_files ?? []) {
        clutterMap.set(`${acct}:${f.id}`, f.hint || "clutter")
      }
      for (const f of rep.shared_largest ?? []) {
        sharedIDs.add(`${acct}:${f.id}`)
      }
      for (const f of [...(rep.largest_files ?? []), ...(rep.stale_largest ?? [])]) {
        if (f.shared) sharedIDs.add(`${acct}:${f.id}`)
      }
    }
    const pooled = callbacks.getPooledAudit()
    if (pooled) {
      for (const g of pooled.cross_account_duplicates ?? []) {
        for (const f of g.files) dupIDs.add(`${f.account}:${f.id}`)
      }
      for (const f of [...(pooled.largest_files ?? []), ...(pooled.stale_largest ?? [])]) {
        if (f.shared) sharedIDs.add(`${f.account}:${f.id}`)
      }
    }
    return { dupIDs, clutterMap, sharedIDs }
  }

  function enrichItem(
    base: Omit<FilterResultItem, "tags">,
    lookups: { dupIDs: Set<string>; clutterMap: Map<string, string>; sharedIDs: Set<string> },
    explicitShared?: boolean,
  ): FilterResultItem {
    const key = `${base.account}:${base.id}`
    const tags: string[] = []
    if (lookups.dupIDs.has(key)) tags.push("DUP")
    if (lookups.clutterMap.has(key)) tags.push("CLUTTER")
    if (explicitShared || lookups.sharedIDs.has(key)) tags.push("SHARED")
    if (base.size >= LARGE_THRESHOLD) tags.push("LARGE")
    if (!base.is_folder && base.mime_type.startsWith("application/vnd.google-apps.")) tags.push("DOC")
    else if (isMediaLike(base.mime_type, base.name)) tags.push("MEDIA")
    return { ...base, tags }
  }

  function matchesPill(item: FilterResultItem, pill: FilterPill): boolean {
    switch (pill) {
      case "all":
        return true
      case "docs":
        return !item.is_folder && isDocLike(item.mime_type, item.name)
      case "media":
        return !item.is_folder && isMediaLike(item.mime_type, item.name)
      case "large":
        return !item.is_folder && item.size >= LARGE_THRESHOLD
      case "shared":
        return item.tags.includes("SHARED")
      case "issues":
        return item.tags.includes("DUP") || item.tags.includes("CLUTTER")
    }
  }

  function collectCachedBrowseItems(): FilterResultItem[] {
    const lookups = buildAuditLookups()
    const seen = new Set<string>()
    const out: FilterResultItem[] = []

    const pushRef = (account: string, f: AuditFileRef) => {
      const key = `${account}:${f.id}`
      if (seen.has(key)) return
      seen.add(key)
      const item = enrichItem(
        {
          account,
          id: f.id,
          name: f.name,
          path: f.path,
          mime_type: f.mime_type,
          is_folder: f.mime_type === "application/vnd.google-apps.folder",
          size: f.size,
          modified_time: f.modified_time ?? "",
        },
        lookups,
        f.shared,
      )
      out.push(item)
    }

    const pushCrossRef = (f: CrossAccountFileRef) => {
      const key = `${f.account}:${f.id}`
      if (seen.has(key)) return
      seen.add(key)
      const item = enrichItem(
        {
          account: f.account,
          id: f.id,
          name: f.name,
          path: f.path,
          mime_type: f.mime_type,
          is_folder: f.mime_type === "application/vnd.google-apps.folder",
          size: f.size,
          modified_time: f.modified_time ?? "",
        },
        lookups,
        f.shared,
      )
      out.push(item)
    }

    for (const [acct, rep] of callbacks.getCachedAudits().entries()) {
      for (const f of rep.largest_files ?? []) pushRef(acct, f)
      for (const f of rep.shared_largest ?? []) pushRef(acct, f)
      for (const f of rep.stale_largest ?? []) pushRef(acct, f)
      for (const g of rep.duplicate_groups ?? []) {
        for (const f of g.files) pushRef(acct, f)
      }
      for (const f of rep.clutter_files ?? []) pushRef(acct, f)
    }
    const pooled = callbacks.getPooledAudit()
    if (pooled) {
      for (const f of pooled.largest_files ?? []) pushCrossRef(f)
      for (const f of pooled.stale_largest ?? []) pushCrossRef(f)
      for (const g of pooled.cross_account_duplicates ?? []) {
        for (const f of g.files) pushCrossRef(f)
      }
    }

    out.sort((a, b) => b.size - a.size || a.path.localeCompare(b.path))
    return out.filter((item) => matchesPill(item, activePill))
  }

  function computeDisplayed(): FilterResultItem[] {
    if (!query.trim()) {
      return collectCachedBrowseItems()
    }
    const lookups = buildAuditLookups()
    return rawHits
      .map((h) =>
        enrichItem(
          {
            account: h.account,
            id: h.id,
            name: h.name,
            path: h.path,
            mime_type: h.mime_type,
            is_folder: h.is_folder,
            size: h.size,
            modified_time: h.modified_time,
            web_view_link: h.web_view_link,
          },
          lookups,
        ),
      )
      .filter((item) => matchesPill(item, activePill))
  }

  function triggerSearch(immediate = false): void {
    clearDebounce()
    const trimmed = query.trim()
    if (!trimmed) {
      rawHits = []
      searching = false
      callbacks.triggerRedraw()
      return
    }
    const seq = ++searchSeq
    const run = () => {
      searching = true
      callbacks.triggerRedraw()
      const req = remoteMode
        ? client.searchRemoteAsync(trimmed, 60)
        : client.searchLocalAsync(trimmed, 100)
      if (remoteMode) lastRemoteQuery = trimmed
      req
        .then((hits) => {
          if (seq !== searchSeq) return
          searching = false
          rawHits = hits
          const nextItems = computeDisplayed()
          highlightedKey = nextItems[0] ? `${nextItems[0].account}:${nextItems[0].id}` : ""
          callbacks.triggerRedraw()
        })
        .catch((err) => {
          if (seq !== searchSeq) return
          searching = false
          callbacks.setStatus(`Filter search failed: ${(err as Error).message}`, true)
          callbacks.triggerRedraw()
        })
    }

    if (immediate) {
      run()
    } else {
      debounceTimer = setTimeout(run, 110)
    }
  }

  function setPill(next: FilterPill): void {
    activePill = next
    const items = computeDisplayed()
    if (items.length > 0 && !items.some((i) => `${i.account}:${i.id}` === highlightedKey)) {
      highlightedKey = `${items[0]!.account}:${items[0]!.id}`
    }
    callbacks.triggerRedraw()
  }

  function cyclePill(delta = 1): void {
    const idx = PILLS.findIndex((p) => p.id === activePill)
    const next = PILLS[(idx + delta + PILLS.length) % PILLS.length]!
    setPill(next.id)
  }

  function selectedItem(): FilterResultItem | null {
    if (displayedItems.length === 0) return null
    return displayedItems.find((i) => `${i.account}:${i.id}` === highlightedKey) ?? displayedItems[0] ?? null
  }

  function open(initialPill?: FilterPill): void {
    openState = true
    if (initialPill) activePill = initialPill
    focusTarget = "input"
    if (query.trim()) {
      triggerSearch(true)
    }
    callbacks.triggerRedraw()
  }

  function close(): void {
    openState = false
    clearDebounce()
    searchSeq++
    searching = false
    callbacks.triggerRedraw()
  }

  function draw(frame: Frame): void {
    if (!openState) return

    displayedItems = computeDisplayed()
    if (displayedItems.length > 0 && !displayedItems.some((i) => `${i.account}:${i.id}` === highlightedKey)) {
      highlightedKey = `${displayedItems[0]!.account}:${displayedItems[0]!.id}`
    } else if (displayedItems.length === 0) {
      highlightedKey = ""
    }

    const w = Math.min(106, Math.max(64, frame.rect.columns - 6))
    const h = Math.min(26, Math.max(14, frame.rect.rows - 4))
    const rect = center(frame.rect, w, h)
    const modeTag = remoteMode ? "REMOTE FULL-TEXT" : "LOCAL SQLITE · INSTANT"
    const spin = searching ? `${whiteSpinner(frame.time / 1000)} ` : ""

    Dialog.Root(
      frame,
      {
        id: "filter-modal",
        label: "Analytical Filter & Search",
        open: true,
        title: `${spin}Analytical Filter & Search [${modeTag}]  (Ctrl+T mode · Esc close)`,
        onOpenChange: (isOpen) => {
          if (!isOpen) close()
        },
        keys: (key) => {
          if (key.ctrl && key.name === "char" && key.text === "t") {
            remoteMode = !remoteMode
            if (query.trim()) triggerSearch(true)
            else callbacks.triggerRedraw()
            return true
          }
          if (key.alt && key.name === "char" && key.text >= "1" && key.text <= "6") {
            const p = PILLS[Number(key.text) - 1]
            if (p) setPill(p.id)
            return true
          }
          if (key.name === "tab") {
            cyclePill(key.shift ? -1 : 1)
            return true
          }
          if (key.name === "mouse" && key.mouse?.action === "press" && key.mouse.button === "left") {
            for (const box of pillHitboxes) {
              if (key.mouse.y === box.y && key.mouse.x >= box.x1 && key.mouse.x < box.x2) {
                setPill(box.id)
                return true
              }
            }
          }
          // Smooth Up/Down result navigation even while typing in the search input!
          if (isFocused(frame, "filter-input") && (key.name === "down" || key.name === "up")) {
            if (displayedItems.length > 0) {
              const idx = Math.max(0, displayedItems.findIndex((i) => `${i.account}:${i.id}` === highlightedKey))
              const nextIdx =
                key.name === "down"
                  ? (idx + 1) % displayedItems.length
                  : (idx - 1 + displayedItems.length) % displayedItems.length
              const nextItem = displayedItems[nextIdx]!
              highlightedKey = `${nextItem.account}:${nextItem.id}`
              return true
            }
          }

          // Result action keys when results table is focused (or via Alt shortcuts from input)
          const onResults = isFocused(frame, "filter-results")
          if (onResults && key.name === "char" && key.alone) {
            const item = selectedItem()
            if (key.text === "/") {
              focusTarget = "input"
              return true
            }
            if (key.text === "v" && item) {
              callbacks.onInspect(item)
              return true
            }
            if (key.text === "f" && item) {
              callbacks.onRevealInMount(item.account, item.path)
              return true
            }
            if (key.text === "O" && item) {
              callbacks.onOpenInDriveWeb(item.account, item.id, item.name, item.web_view_link)
              return true
            }
            if (key.text === "t" && item) {
              const targetDir = item.is_folder ? item.path : parentPath(item.path)
              close()
              callbacks.onJumpToTreemap(item.account, targetDir, item.is_folder ? undefined : item.id)
              return true
            }
          }
          if (!onResults && key.alt && key.name === "char") {
            const item = selectedItem()
            if (key.text === "v" && item) {
              callbacks.onInspect(item)
              return true
            }
            if (key.text === "f" && item) {
              callbacks.onRevealInMount(item.account, item.path)
              return true
            }
            if (key.text === "t" && item) {
              const targetDir = item.is_folder ? item.path : parentPath(item.path)
              close()
              callbacks.onJumpToTreemap(item.account, targetDir, item.is_folder ? undefined : item.id)
              return true
            }
          }
          return false
        },
      },
      (root) =>
        Dialog.Content(root, rect, (part) => {
          paint(frame, part.rect, { bg: PALETTE.surface, fg: PALETTE.ink })
          const [inputRow, pillRow, tableArea, hintRow] = split(part.rect, "rows", [2, 1, -1, 1])

          Input.Root(
            frame,
            {
              id: "filter-input",
              label: "Filter Query",
              placeholder: remoteMode
                ? "Type remote full-text query & press Enter..."
                : "Type filename/path to filter instantaneously (or leave blank & pick a pill)...",
              value: query,
              onValueChange: (val) => {
                query = val
                if (!remoteMode) {
                  triggerSearch(false)
                }
              },
              onSubmit: () => {
                if (remoteMode && query.trim() && query.trim() !== lastRemoteQuery) {
                  triggerSearch(true)
                } else if (displayedItems.length > 0) {
                  focusTarget = "results"
                }
              },
            },
            (ir) =>
              Input.Field(ir, {
                x: inputRow.x + 1,
                y: inputRow.y,
                columns: Math.max(4, inputRow.columns - 2),
                rows: 1,
              }),
          )

          // Filter pills row
          pillHitboxes = []
          let px = pillRow.x + 1
          const maxX = pillRow.x + pillRow.columns - 1
          for (const p of PILLS) {
            const isActive = p.id === activePill
            const label = ` ${p.label} `
            if (px + label.length > maxX) break
            const nx = text(
              frame,
              px,
              pillRow.y,
              label,
              isActive
                ? { bg: PALETTE.white, fg: "#050505", bold: true }
                : { bg: "#18181b", fg: PALETTE.secondary },
              pillRow,
            )
            pillHitboxes.push({ id: p.id, x1: px, x2: nx, y: pillRow.y })
            px = nx + 1
          }
          const countBadge = `${displayedItems.length} hit${displayedItems.length === 1 ? "" : "s"}`
          if (px + countBadge.length + 1 < maxX) {
            text(frame, maxX - countBadge.length, pillRow.y, countBadge, { bg: PALETTE.surface, fg: PALETTE.muted }, pillRow)
          }

          // Results Table
          const columns: TableColumn[] = [
            { label: "Account", width: 10 },
            { label: "Path" },
            { label: "Size", width: 9, align: "right" },
            { label: "Modified", width: 10 },
            { label: "Tag", width: 11 },
          ]
          const rows: TableRow[] = displayedItems.map((h) => ({
            value: `${h.account}:${h.id}`,
            cells: [
              h.account,
              h.path,
              h.is_folder ? "<dir>" : formatBytes(h.size),
              shortDate(h.modified_time),
              h.tags.slice(0, 2).join("·") || "-",
            ],
          }))

          if (rows.length === 0) {
            const msg = searching
              ? `${spin}Searching...`
              : remoteMode && query.trim() && query.trim() !== lastRemoteQuery
                ? "Press [Enter] to run remote full-text Google Drive search."
                : "No matching files for current query & filter pill."
            text(frame, tableArea.x + 1, tableArea.y + 1, msg, { bg: PALETTE.surface, fg: PALETTE.muted }, tableArea)
          } else {
            Table.Root(
              frame,
              {
                id: "filter-results",
                label: "Filter Results",
                typeahead: false,
                columns,
                rows,
                highlighted: highlightedKey,
                onHighlight: (v) => (highlightedKey = v),
                onValueChange: (v) => {
                  const picked = displayedItems.find((i) => `${i.account}:${i.id}` === v)
                  if (picked) callbacks.onInspect(picked)
                },
              },
              (tr) => Table.Content(tr, tableArea),
            )
          }

          // Hint strip
          const hint = isFocused(frame, "filter-results")
            ? "[v/Enter] preview · [f] mount · [O] Drive Web · [t] Treemap · [/] edit query · [Tab] pill · [Esc] close"
            : "[Tab/Alt+1-6] filter pill · [Ctrl+T] local/remote · [↑↓] pick · [Enter] focus results · [Esc] close"
          text(
            frame,
            hintRow.x + 1,
            hintRow.y,
            truncate(hint, Math.max(8, hintRow.columns - 2)),
            { bg: PALETTE.surface, fg: PALETTE.accent },
            hintRow,
          )
        }),
    )

    if (focusTarget === "input") {
      focusTarget = null
      frame.focus("filter-input")
    } else if (focusTarget === "results") {
      focusTarget = null
      frame.focus("filter-results")
    }
  }

  return {
    isOpen: () => openState,
    isSearching: () => searching,
    open,
    close,
    draw,
    cleanup: () => {
      clearDebounce()
      searchSeq++
    },
  }
}
