import {
  type Frame,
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
import { drawHairlinePanel, PALETTE, whiteSpinner } from "../anim.ts"
import { formatBytes } from "../client.ts"
import {
  drawTreemap,
  hitTestTreemap,
  isGoogleNativeMime,
  nodeWeight,
  type SizeNode,
  sortTree,
  type TreemapMode,
  type TreemapTile,
} from "../treemap.ts"

export interface TreemapTreeBundle {
  account: string
  generation: number
  root: SizeNode
  byID: Map<string, SizeNode>
  byPath: Map<string, SizeNode>
}

export interface TreemapViewData {
  account: string
  isAutoFromAll: boolean
  bundle: TreemapTreeBundle | null
  duplicateIDs: ReadonlySet<string>
  loading: boolean
  hasAccounts: boolean
}

export interface TreemapItemRef {
  account: string
  id: string
  name: string
  path: string
  mime_type: string
  size: number
  is_folder: boolean
}

export interface TreemapViewCallbacks {
  getData: () => TreemapViewData
  onInspect: (item: TreemapItemRef) => void
  onRevealInMount: (account: string, path: string) => void
  onOpenInDriveWeb: (account: string, id: string, name: string) => void
  onTrash: (account: string, id: string, name: string) => void
  onOpenSetup: () => void
  setStatus: (msg: string, isError?: boolean) => void
}

export interface TreemapViewController {
  draw(frame: Frame, area: Rect): void
  handleKey(key: Key, frame: Frame): boolean
  toggleMode(): void
  toggleSort(): void
  getMode(): TreemapMode
  getSortBySize(): boolean
  jumpToPath(account: string, folderPath: string, selectID?: string): void
  getHighlightedItem(): TreemapItemRef | null
  resetAccount(): void
}

function isFocused(frame: Frame, id: string): boolean {
  return frame.focused === id || frame.focused.startsWith(`${id}/`)
}

export function createTreemapView(callbacks: TreemapViewCallbacks): TreemapViewController {
  let activeAccountKey = ""
  let activeGeneration = -1
  let scopeID = "__root__"
  let scopePath = "/"
  let highlightedID = ""
  let sortBySize = true
  let mode: TreemapMode = "bytes"
  let renderedTiles: TreemapTile[] = []
  let pendingJump: { account: string; folderPath: string; selectID?: string } | null = null

  function syncScope(bundle: TreemapTreeBundle): SizeNode {
    const changed = bundle.account !== activeAccountKey || bundle.generation !== activeGeneration
    if (changed) {
      activeAccountKey = bundle.account
      activeGeneration = bundle.generation
      sortTree(bundle.root, sortBySize, mode)
    }

    if (pendingJump && pendingJump.account === bundle.account) {
      const target = bundle.byPath.get(pendingJump.folderPath) ?? bundle.root
      const resolvedScope = target.isFolder ? target : (target.parent ?? bundle.root)
      scopeID = resolvedScope.id
      scopePath = resolvedScope.path
      if (pendingJump.selectID && resolvedScope.children.some((c) => c.id === pendingJump!.selectID)) {
        highlightedID = pendingJump.selectID
      } else {
        highlightedID = resolvedScope.children[0]?.id ?? ""
      }
      pendingJump = null
      return resolvedScope
    }

    let scope = bundle.byID.get(scopeID) ?? bundle.byPath.get(scopePath) ?? bundle.root
    if (!scope.isFolder) scope = scope.parent ?? bundle.root
    scopeID = scope.id
    scopePath = scope.path

    if (scope.children.length === 0) {
      highlightedID = ""
    } else if (!scope.children.some((c) => c.id === highlightedID)) {
      highlightedID = scope.children[0]?.id ?? ""
    }
    return scope
  }

  function toItemRef(account: string, node: SizeNode): TreemapItemRef {
    return {
      account,
      id: node.id,
      name: node.name,
      path: node.path,
      mime_type: node.mimeType,
      size: node.size,
      is_folder: node.isFolder,
    }
  }

  function getHighlightedItem(): TreemapItemRef | null {
    const data = callbacks.getData()
    if (!data.bundle || !highlightedID) return null
    const node = data.bundle.byID.get(highlightedID)
    if (!node || node.id === "__root__") return null
    return toItemRef(data.bundle.account, node)
  }

  function toggleMode(): void {
    mode = mode === "bytes" ? "items" : "bytes"
    const data = callbacks.getData()
    if (data.bundle) {
      sortTree(data.bundle.root, sortBySize, mode)
    }
    callbacks.setStatus(
      mode === "items"
        ? "Treemap mode: Item Count (0-byte Google Docs & folder density visible)"
        : "Treemap mode: Byte Size",
    )
  }

  function toggleSort(): void {
    sortBySize = !sortBySize
    const data = callbacks.getData()
    if (data.bundle) {
      sortTree(data.bundle.root, sortBySize, mode)
    }
    callbacks.setStatus(
      `Treemap sorted by ${sortBySize ? (mode === "items" ? "item count" : "size") : "name"}`,
    )
  }

  function jumpToPath(account: string, folderPath: string, selectID?: string): void {
    pendingJump = { account, folderPath: folderPath || "/", selectID }
    const data = callbacks.getData()
    if (data.bundle && data.bundle.account === account) {
      syncScope(data.bundle)
    }
  }

  function resetAccount(): void {
    scopeID = "__root__"
    scopePath = "/"
    highlightedID = ""
    renderedTiles = []
  }

  function draw(frame: Frame, area: Rect): void {
    const data = callbacks.getData()
    paint(frame, area, { bg: PALETTE.ground, fg: PALETTE.ink })

    if (!data.hasAccounts) {
      const inner = drawHairlinePanel(frame, area, { title: "Treemap — No Google Drive Connected" })
      text(frame, inner.x + 2, inner.y + 1, "Press [4] Setup & Health to connect a Google Drive or start the offline demo.", { bg: PALETTE.surface, fg: PALETTE.muted }, inner)
      return
    }

    if (!data.bundle) {
      const inner = drawHairlinePanel(frame, area, { title: `Storage Treemap · ${data.account || "(loading)"}` })
      const spin = whiteSpinner(frame.time / 1000)
      text(
        frame,
        inner.x + 2,
        inner.y + 1,
        data.loading ? `${spin} Loading full uncapped folder tree for "${data.account}"...` : "No indexed files for treemap. Press [r] on Overview to sync.",
        { bg: PALETTE.surface, fg: PALETTE.white },
        inner,
      )
      return
    }

    const bundle = data.bundle
    const scope = syncScope(bundle)
    const leftW = Math.min(48, Math.max(32, Math.floor(area.columns * 0.4)))
    const [leftPane, rightPane] = split(area, "columns", [leftW, -1])

    const acctBadge = data.isAutoFromAll ? `${bundle.account} (auto · [a])` : bundle.account
    const sortLabel = sortBySize ? (mode === "items" ? "by items" : "by size") : "by name"
    const listInner = drawHairlinePanel(frame, leftPane, {
      title: `${acctBadge}:${scope.path}`,
      badge: sortLabel,
      focused: isFocused(frame, "treemap-list"),
    })

    const scopeWeightTotal =
      mode === "items"
        ? scope.children.reduce((acc, n) => acc + nodeWeight(n, "items"), 0)
        : scope.size

    const rows: TableRow[] = scope.children.map((n) => {
      const isNative = isGoogleNativeMime(n.mimeType, n.isFolder)
      const tag = data.duplicateIDs.has(n.id) ? "DUP" : n.isFolder ? "dir" : isNative ? "doc" : "file"
      const metric =
        mode === "items"
          ? n.isFolder
            ? `${n.files}f`
            : isNative
              ? "doc"
              : "1f"
          : scopeWeightTotal > 0
            ? `${Math.round((n.size / scopeWeightTotal) * 100)}%`
            : "0%"
      return {
        value: n.id,
        cells: [tag, n.name, isNative && n.size === 0 ? "0 B*" : formatBytes(n.size), metric],
      }
    })

    const columns: TableColumn[] = [
      { label: "Kind", width: 5 },
      { label: "Name" },
      { label: "Size", width: 9, align: "right" },
      { label: mode === "items" ? "Cnt" : "%", width: 5, align: "right" },
    ]

    if (rows.length === 0) {
      text(frame, listInner.x + 1, listInner.y + 1, "Empty folder. Press [Backspace] to go up.", { bg: PALETTE.surface, fg: PALETTE.muted }, listInner)
    } else {
      Table.Root(
        frame,
        {
          id: "treemap-list",
          label: "Folder Contents",
          typeahead: false,
          columns,
          rows,
          highlighted: highlightedID,
          onHighlight: (id) => (highlightedID = id),
          onValueChange: (id) => {
            const picked = bundle.byID.get(id)
            if (!picked) return
            if (picked.isFolder) {
              scopeID = picked.id
              scopePath = picked.path
              highlightedID = picked.children[0]?.id ?? ""
            } else {
              callbacks.onInspect(toItemRef(bundle.account, picked))
            }
          },
        },
        (root) => Table.Content(root, listInner),
      )
    }

    const mapInner = drawHairlinePanel(frame, rightPane, {
      title: `Storage Treemap · ${formatBytes(scope.size)} across ${scope.files} file(s)`,
      badge: `mode:${mode === "items" ? "ITEMS" : "BYTES"}`,
    })
    const [subHeader, mapArea, footerStrip] = split(mapInner, "rows", [1, -1, 1])

    const res = drawTreemap(frame, mapArea, scope, highlightedID, data.duplicateIDs, { mode })
    renderedTiles = res.tiles

    const inspected = res.hovered?.node ?? bundle.byID.get(highlightedID) ?? scope
    const isDup = data.duplicateIDs.has(inspected.id)
    const isNative = isGoogleNativeMime(inspected.mimeType, inspected.isFolder)
    const crumb = `${bundle.account}:${inspected.path}`
    const infoLine = `${crumb} · ${formatBytes(inspected.size)} · ${inspected.files} file(s)${
      isDup ? " · ◆ EXACT DUPLICATE" : isNative ? " · ◈ Google Native Doc (0 B quota)" : ""
    }`
    text(
      frame,
      subHeader.x + 1,
      subHeader.y,
      truncate(infoLine, Math.max(8, subHeader.columns - 2)),
      { bg: PALETTE.surface, fg: isDup ? PALETTE.warn : isNative ? PALETTE.accent : PALETTE.secondary },
      subHeader,
    )

    // Footer strip: explicit 0-byte Google Docs visibility indicator + key hints.
    let footMsg: string
    let footColor = PALETTE.muted
    if (mode === "bytes" && (res.zeroByteDocsInScope > 0 || scope.googleNativeCount > 0)) {
      footMsg = `◈ ${res.zeroByteDocsInScope} Google Doc(s) in folder (${scope.googleNativeCount} in subtree) are 0 B — press [m] for Item Count mode`
      footColor = PALETTE.accent
    } else if (mode === "items") {
      footMsg = `◈ Item Count mode active (${scope.googleNativeCount} Google Doc(s) visible) · press [m] for Byte Size mode`
      footColor = PALETTE.good
    } else {
      footMsg = "[Enter] drill/preview · [Backspace] up · [s] sort · [m] bytes/items · [v] preview · [f] mount · [O] web · [x] trash"
    }
    text(
      frame,
      footerStrip.x + 1,
      footerStrip.y,
      truncate(footMsg, Math.max(8, footerStrip.columns - 2)),
      { bg: PALETTE.surface, fg: footColor },
      footerStrip,
    )
  }

  function handleKey(key: Key, _frame: Frame): boolean {
    const data = callbacks.getData()
    if (!data.hasAccounts) {
      if (key.name === "enter") {
        callbacks.onOpenSetup()
        return true
      }
      return false
    }

    const bundle = data.bundle
    if (!bundle) return false
    const scope = syncScope(bundle)

    // Mouse click on Treemap tile syncs cleanly to top-level scopeChild (or drills on second click).
    if (key.name === "mouse" && key.mouse?.action === "press" && key.mouse.button === "left") {
      const hit = hitTestTreemap(renderedTiles, scope, key.mouse.x, key.mouse.y)
      if (hit.tile && hit.scopeChild) {
        const sc = hit.scopeChild
        if (sc.id === highlightedID) {
          if (hit.tile.node.isFolder) {
            scopeID = hit.tile.node.id
            scopePath = hit.tile.node.path
            highlightedID = hit.tile.node.children[0]?.id ?? ""
          } else if (sc.isFolder) {
            scopeID = sc.id
            scopePath = sc.path
            highlightedID = hit.tile.node.parent === sc ? hit.tile.node.id : (sc.children[0]?.id ?? "")
          }
        } else {
          highlightedID = sc.id
        }
        return true
      }
    }

    if (key.name === "backspace" || key.name === "left") {
      if (scope.parent) {
        const prevID = scope.id
        scopeID = scope.parent.id
        scopePath = scope.parent.path
        highlightedID = prevID
        return true
      }
    }

    if (key.name === "char" && key.alone) {
      if (key.text === "s") {
        toggleSort()
        return true
      }
      if (key.text === "m") {
        toggleMode()
        return true
      }
      if (key.text === "v") {
        const item = getHighlightedItem()
        if (item) {
          callbacks.onInspect(item)
        } else {
          callbacks.setStatus("Select a file or folder to inspect", true)
        }
        return true
      }
      if (key.text === "f") {
        const item = getHighlightedItem()
        if (item) {
          callbacks.onRevealInMount(item.account, item.path)
        } else {
          callbacks.onRevealInMount(bundle.account, scope.path)
        }
        return true
      }
      if (key.text === "O") {
        const item = getHighlightedItem()
        if (item) {
          callbacks.onOpenInDriveWeb(item.account, item.id, item.name)
        } else {
          callbacks.setStatus("Select a file or folder to open in Google Drive Web", true)
        }
        return true
      }
      if (key.text === "x") {
        const item = getHighlightedItem()
        if (item) {
          callbacks.onTrash(item.account, item.id, item.name)
          return true
        }
      }
    }

    return false
  }

  return {
    draw,
    handleKey,
    toggleMode,
    toggleSort,
    getMode: () => mode,
    getSortBySize: () => sortBySize,
    jumpToPath,
    getHighlightedItem,
    resetAccount,
  }
}
