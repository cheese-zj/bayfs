import { type Color, type Frame, paint, type Rect, type StyleInput, text, truncate, widthOf } from "tui"
import { formatBytes, type TreeEntry } from "./client.ts"

export type TreemapMode = "bytes" | "items"

export interface SizeNode {
  id: string
  parentId?: string
  path: string
  name: string
  isFolder: boolean
  mimeType: string
  size: number // recursive total for folders, byte size for files
  files: number // recursive file count
  googleNativeCount: number // recursive count of 0-byte Google Docs/Sheets/Slides
  parent: SizeNode | null
  children: SizeNode[]
}

export interface TreemapTile {
  node: SizeNode
  x: number
  y: number
  columns: number
  rows: number
  depth: number
  open: boolean
}

export interface DrawTreemapResult {
  tiles: TreemapTile[]
  hovered: TreemapTile | null
  scopeChild: SizeNode | null
  zeroByteDocsInScope: number
}

const GROUND: Color = "#050505"
const FOLDER_TONES: readonly Color[] = ["#151b24", "#1b232e", "#12171f", "#202a38"]
const FILE_TONES: readonly Color[] = ["#17171a", "#1f1f24", "#131316", "#26262c"]
const DOC_TONES: readonly Color[] = ["#141c24", "#17222d", "#111820", "#1b2836"]
const DUP_TONE: Color = "#422a08"
const CHOSEN_TONE: Color = "#ffffff"

export function isGoogleNativeMime(mimeType: string, isFolder: boolean): boolean {
  return !isFolder && mimeType.startsWith("application/vnd.google-apps.")
}

export function nodeWeight(node: SizeNode, mode: TreemapMode): number {
  if (mode === "items") {
    return node.isFolder ? Math.max(1, node.files) : 1
  }
  return node.size
}

function wouldCreateCycle(node: SizeNode, candidateParent: SizeNode): boolean {
  let cur: SizeNode | null = candidateParent
  while (cur) {
    if (cur === node) return true
    cur = cur.parent
  }
  return false
}

/**
 * Builds an aggregated recursive size tree from flat `agentdrive tree --limit 0 --json` entries.
 * Links parent-child relationships by Drive `id` / `parent_id` first so duplicate sibling folders
 * sharing identical paths never collide; falls back to `parentOf(path)` only if `parent_id` is absent.
 */
export function buildSizeTree(account: string, flat: readonly TreeEntry[]): {
  root: SizeNode
  byID: Map<string, SizeNode>
  byPath: Map<string, SizeNode>
} {
  const root: SizeNode = {
    id: "__root__",
    path: "/",
    name: `${account}:/`,
    isFolder: true,
    mimeType: "application/vnd.google-apps.folder",
    size: 0,
    files: 0,
    googleNativeCount: 0,
    parent: null,
    children: [],
  }
  const byID = new Map<string, SizeNode>([[root.id, root]])
  const byPath = new Map<string, SizeNode>([["/", root]])
  const ordered: { item: TreeEntry; node: SizeNode }[] = []

  // Pass 1: create all nodes and index by Drive ID first.
  for (const item of flat) {
    if (byID.has(item.id)) continue
    const isNative = isGoogleNativeMime(item.mime_type, item.is_folder)
    const node: SizeNode = {
      id: item.id,
      parentId: item.parent_id,
      path: item.path,
      name: item.name,
      isFolder: item.is_folder,
      mimeType: item.mime_type,
      size: item.is_folder ? 0 : Math.max(0, item.size),
      files: item.is_folder ? 0 : 1,
      googleNativeCount: isNative ? 1 : 0,
      parent: null,
      children: [],
    }
    byID.set(node.id, node)
    if (node.isFolder || !byPath.has(node.path)) {
      byPath.set(node.path, node)
    }
    ordered.push({ item, node })
  }

  // Pass 2: link each node via `parent_id` (falling back to `parentOf(path)` only when absent/unknown).
  for (const { item, node } of ordered) {
    let parent: SizeNode | undefined
    if (item.parent_id && item.parent_id !== node.id) {
      parent = byID.get(item.parent_id)
    }
    if (!parent) {
      const pPath = parentOf(item.path)
      parent = pPath === "/" ? root : (byPath.get(pPath) ?? root)
    }
    if (!parent || wouldCreateCycle(node, parent)) {
      parent = root
    }
    node.parent = parent
    parent.children.push(node)
  }

  // Pass 3: bottom-up aggregation of bytes, file counts, and Google native Docs counts.
  function rollUp(node: SizeNode): { bytes: number; files: number; nativeDocs: number } {
    if (!node.isFolder) {
      return { bytes: node.size, files: 1, nativeDocs: node.googleNativeCount }
    }
    let bytes = 0
    let files = 0
    let nativeDocs = 0
    for (const ch of node.children) {
      const sub = rollUp(ch)
      bytes += sub.bytes
      files += sub.files
      nativeDocs += sub.nativeDocs
    }
    node.size = bytes
    node.files = files
    node.googleNativeCount = nativeDocs
    return { bytes, files, nativeDocs }
  }
  rollUp(root)
  sortTree(root, true, "bytes")
  return { root, byID, byPath }
}

export function sortTree(node: SizeNode, bySize: boolean, mode: TreemapMode = "bytes"): void {
  if (!node.isFolder) return
  node.children.sort((a, b) => {
    if (bySize) {
      if (mode === "items") {
        return (
          nodeWeight(b, "items") - nodeWeight(a, "items") ||
          b.size - a.size ||
          Number(b.isFolder) - Number(a.isFolder) ||
          a.name.localeCompare(b.name)
        )
      }
      return (
        b.size - a.size ||
        b.files - a.files ||
        Number(b.isFolder) - Number(a.isFolder) ||
        a.name.localeCompare(b.name)
      )
    }
    return Number(b.isFolder) - Number(a.isFolder) || a.name.localeCompare(b.name)
  })
  for (const ch of node.children) {
    sortTree(ch, bySize, mode)
  }
}

/**
 * Walks `node.parent` upwards until `parent === scope` so clicking or hovering a nested tile
 * maps cleanly back to the matching top-level child row in the current scope.
 */
export function topScopeChild(node: SizeNode, scope: SizeNode): SizeNode | null {
  if (node === scope) return null
  let cur: SizeNode | null = node
  while (cur && cur.parent && cur.parent !== scope) {
    cur = cur.parent
  }
  return cur && cur.parent === scope ? cur : null
}

/** Resolves pointer coordinates `(x, y)` to the deepest rendered tile and its top-level `scopeChild`. */
export function hitTestTreemap(
  tiles: readonly TreemapTile[],
  scope: SizeNode,
  x: number,
  y: number,
): { tile: TreemapTile | null; scopeChild: SizeNode | null } {
  let hit: TreemapTile | null = null
  for (const t of tiles) {
    if (x >= t.x && x < t.x + t.columns && y >= t.y && y < t.y + t.rows) {
      hit = t
    }
  }
  return {
    tile: hit,
    scopeChild: hit ? topScopeChild(hit.node, scope) : null,
  }
}

function parentOf(p: string): string {
  const clean = p.replace(/\/+$/, "")
  const idx = clean.lastIndexOf("/")
  return idx <= 0 ? "/" : clean.slice(0, idx)
}

/**
 * Aspect-ratio-aware squarified treemap layout (1 terminal cell ≈ 1×2 aspect ratio).
 */
function squarify(
  list: readonly SizeNode[],
  total: number,
  area: Rect,
  depth: number,
  out: TreemapTile[],
  getWeight: (node: SizeNode) => number,
): void {
  let x = area.x
  let y = area.y * 2
  let width = area.columns
  let height = area.rows * 2
  if (total <= 0 || width <= 0 || height <= 0) return

  const scale = (width * height) / total
  let from = 0
  while (from < list.length && width > 0 && height > 0) {
    const head = list[from]
    if (!head || getWeight(head) <= 0) {
      from++
      continue
    }
    const short = Math.min(width, height)
    let sum = 0
    let worst = Number.POSITIVE_INFINITY
    let to = from
    while (to < list.length) {
      const nextNode = list[to]
      const next = (nextNode ? getWeight(nextNode) : 0) * scale
      if (next <= 0) break
      const strip = sum + next
      const thick = strip / short
      const largest = getWeight(head) * scale
      const ratio = Math.max(thick / (next / thick), largest / (thick * thick))
      if (to > from && ratio > worst) break
      worst = Math.max(ratio, 1 / ratio)
      sum = strip
      to++
    }
    if (to === from) break

    const thick = sum / short
    let along = 0
    for (let i = from; i < to; i++) {
      const node = list[i]
      if (!node) continue
      const w = getWeight(node)
      const length = (w * scale) / thick
      const wide = width >= height
      const left = wide ? x : x + along
      const top = wide ? y + along : y
      const right = wide ? x + thick : x + along + length
      const bottom = wide ? y + along + length : y + thick
      const col = Math.round(left)
      const row = Math.round(top / 2)
      const cols = Math.round(right) - col
      const rows = Math.round(bottom / 2) - row
      if (cols > 0 && rows > 0) {
        out.push({ node, x: col, y: row, columns: cols, rows, depth, open: false })
      }
      along += length
    }
    if (width >= height) {
      x += thick
      width -= thick
    } else {
      y += thick
      height -= thick
    }
    from = to
  }
}

function nestTile(tile: TreemapTile, out: TreemapTile[], mode: TreemapMode, getWeight: (n: SizeNode) => number): void {
  const head = tile.depth === 0 ? 2 : 1
  if (!tile.node.isFolder || tile.depth >= 2 || tile.columns < 12 || tile.rows < head + 2) {
    return
  }
  const inner: Rect = {
    x: tile.x + 1,
    y: tile.y + head,
    columns: tile.columns - 1,
    rows: tile.rows - head,
  }
  const weighted = tile.node.children
    .filter((c) => getWeight(c) > 0)
    .sort((a, b) => getWeight(b) - getWeight(a))
  const subTotal = weighted.reduce((acc, c) => acc + getWeight(c), 0)
  if (subTotal <= 0) return
  const from = out.length
  squarify(weighted, subTotal, inner, tile.depth + 1, out, getWeight)
  tile.open = out.length > from
  const to = out.length
  for (let i = from; i < to; i++) {
    const ch = out[i]
    if (ch) nestTile(ch, out, mode, getWeight)
  }
}

export function layoutTreemap(scope: SizeNode, area: Rect, mode: TreemapMode = "bytes"): TreemapTile[] {
  const tiles: TreemapTile[] = []
  if (scope.children.length === 0) return tiles

  if (mode === "items") {
    const getWeight = (n: SizeNode) => nodeWeight(n, "items")
    const ordered = [...scope.children].sort((a, b) => getWeight(b) - getWeight(a))
    const total = ordered.reduce((acc, n) => acc + getWeight(n), 0)
    if (total > 0) {
      squarify(ordered, total, area, 0, tiles, getWeight)
      const outer = tiles.length
      for (let i = 0; i < outer; i++) {
        const t = tiles[i]
        if (t) nestTile(t, tiles, mode, getWeight)
      }
    }
    return tiles
  }

  // Default "bytes" mode: weight by byte size, falling back to equal weight if all items are 0-byte Google Docs.
  const positiveTotal = scope.children.reduce((acc, n) => acc + n.size, 0)
  if (positiveTotal > 0) {
    const getWeight = (n: SizeNode) => n.size
    const positiveChildren = scope.children.filter((n) => n.size > 0).sort((a, b) => b.size - a.size)
    squarify(positiveChildren, positiveTotal, area, 0, tiles, getWeight)
    const outer = tiles.length
    for (let i = 0; i < outer; i++) {
      const t = tiles[i]
      if (t) nestTile(t, tiles, mode, getWeight)
    }
  } else {
    // Fallback equal-weight layout when a folder contains only 0-byte Google Docs or empty folders.
    squarify(scope.children, scope.children.length, area, 0, tiles, () => 1)
  }
  return tiles
}

export function drawTreemap(
  frame: Frame,
  area: Rect,
  scope: SizeNode,
  highlightedID: string,
  duplicateIDs: ReadonlySet<string>,
  opts?: { mode?: TreemapMode },
): DrawTreemapResult {
  const mode: TreemapMode = opts?.mode ?? "bytes"
  const zeroByteDocsInScope = scope.children.filter(
    (c) => !c.isFolder && c.size === 0 && isGoogleNativeMime(c.mimeType, false),
  ).length

  const tiles = layoutTreemap(scope, area, mode)
  if (tiles.length === 0) {
    text(frame, area.x + 1, area.y + 1, "Folder is empty — no storage used.", { fg: "#8b949e" }, area)
    return { tiles, hovered: null, scopeChild: null, zeroByteDocsInScope }
  }

  const ptr = frame.pointer
  const hit = hitTestTreemap(tiles, scope, ptr.x, ptr.y)
  const hovered = hit.tile
  const scopeChild = hit.scopeChild

  const scopeWeightTotal =
    mode === "items"
      ? scope.children.reduce((acc, n) => acc + nodeWeight(n, "items"), 0)
      : scope.size

  let shade = 0
  for (const t of tiles) {
    const isPicked = t.node.id === highlightedID
    const isDup = duplicateIDs.has(t.node.id)
    const isNativeDoc = isGoogleNativeMime(t.node.mimeType, t.node.isFolder)
    const tones = t.node.isFolder ? FOLDER_TONES : isNativeDoc ? DOC_TONES : FILE_TONES
    const bg: Color = isPicked ? CHOSEN_TONE : isDup ? DUP_TONE : (tones[(shade + t.depth) % tones.length] ?? GROUND)
    const borderStyle: StyleInput = { bg, fg: GROUND }
    const rect: Rect = { x: t.x, y: t.y, columns: t.columns, rows: t.rows }
    paint(frame, rect, borderStyle)

    for (let r = 0; r < t.rows; r++) {
      text(frame, t.x, t.y + r, "▏", borderStyle, rect)
    }
    const lined = t.depth === 0 && t.rows >= 3
    if (lined) {
      text(frame, t.x, t.y, "▔".repeat(t.columns), borderStyle, rect)
    }

    const room = t.columns - 2
    if (room >= 3) {
      const y = t.y + (lined ? 1 : 0)
      const fg: Color = isPicked
        ? "#050505"
        : isDup
          ? "#ffb224"
          : isNativeDoc
            ? "#93c5fd"
            : t.depth > 0
              ? "#a1a1aa"
              : "#ededed"
      const prefix = t.node.isFolder ? "▸ " : isDup ? "◆ " : isNativeDoc ? "◈ " : ""
      const label = truncate(prefix + t.node.name, room)
      text(frame, t.x + 1, y, label, { bg, fg, bold: isPicked || t === hovered }, rect)

      if (t.depth === 0) {
        let metricLabel: string
        if (mode === "items") {
          const w = nodeWeight(t.node, "items")
          const pct = scopeWeightTotal > 0 ? ` (${Math.round((w / scopeWeightTotal) * 100)}%)` : ""
          metricLabel = t.node.isFolder
            ? `${t.node.files} file${t.node.files === 1 ? "" : "s"}${pct}`
            : isNativeDoc
              ? `Google Doc${pct}`
              : `${formatBytes(t.node.size)}${pct}`
        } else {
          const pct = scopeWeightTotal > 0 ? ` (${Math.round((t.node.size / scopeWeightTotal) * 100)}%)` : ""
          metricLabel = isNativeDoc && t.node.size === 0 ? "Google Doc (0 B)" : formatBytes(t.node.size) + pct
        }

        if (!t.open && t.y + t.rows - y >= 2) {
          text(frame, t.x + 1, y + 1, truncate(metricLabel, room), { bg, fg: isPicked ? "#27272a" : fg, dim: !isPicked }, rect)
        } else {
          const endX = t.x + t.columns - 1 - widthOf(metricLabel)
          if (endX > t.x + 1 + widthOf(label) + 1) {
            text(frame, endX, y, metricLabel, { bg, fg: isPicked ? "#27272a" : fg, dim: !isPicked }, rect)
          }
        }
      }
    }
    shade++
  }

  return { tiles, hovered, scopeChild, zeroByteDocsInScope }
}
