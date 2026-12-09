import { type Color, type Frame, paint, type Rect, type StyleInput, text, truncate, widthOf } from "tui"
import { formatBytes, type TreeEntry } from "./client.ts"

export interface SizeNode {
  id: string
  path: string
  name: string
  isFolder: boolean
  mimeType: string
  size: number // recursive total for folders, byte size for files
  files: number // recursive file count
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

const GROUND = "#050505"
const FOLDER_TONES: readonly Color[] = ["#151b24", "#1b232e", "#12171f", "#202a38"]
const FILE_TONES: readonly Color[] = ["#17171a", "#1f1f24", "#131316", "#26262c"]
const DUP_TONE: Color = "#422a08"
const CHOSEN_TONE: Color = "#ffffff"

/** Builds an aggregated recursive size tree from flat `agentdrive tree --json` entries. */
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
    parent: null,
    children: [],
  }
  const byID = new Map<string, SizeNode>([[root.id, root]])
  const byPath = new Map<string, SizeNode>([["/", root]])

  // Create nodes preserving flat order (parents always precede children in DFS `tree` output).
  for (const item of flat) {
    const parentPath = parentOf(item.path)
    const parent = byPath.get(parentPath) ?? root
    const node: SizeNode = {
      id: item.id,
      path: item.path,
      name: item.name,
      isFolder: item.is_folder,
      mimeType: item.mime_type,
      size: item.is_folder ? 0 : Math.max(0, item.size),
      files: item.is_folder ? 0 : 1,
      parent,
      children: [],
    }
    parent.children.push(node)
    byID.set(node.id, node)
    // Only index folders (and first file) in byPath so duplicate filenames don't clobber parent lookups.
    if (node.isFolder || !byPath.has(node.path)) {
      byPath.set(node.path, node)
    }
  }

  // Bottom-up size aggregation.
  function rollUp(node: SizeNode): { bytes: number; files: number } {
    if (!node.isFolder) {
      return { bytes: node.size, files: 1 }
    }
    let bytes = 0
    let files = 0
    for (const ch of node.children) {
      const sub = rollUp(ch)
      bytes += sub.bytes
      files += sub.files
    }
    node.size = bytes
    node.files = files
    return { bytes, files }
  }
  rollUp(root)
  sortTree(root, true)
  return { root, byID, byPath }
}

export function sortTree(node: SizeNode, bySize: boolean): void {
  if (!node.isFolder) return
  node.children.sort((a, b) => {
    if (bySize) {
      return b.size - a.size || Number(b.isFolder) - Number(a.isFolder) || a.name.localeCompare(b.name)
    }
    return Number(b.isFolder) - Number(a.isFolder) || a.name.localeCompare(b.name)
  })
  for (const ch of node.children) {
    sortTree(ch, bySize)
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
function squarify(list: readonly SizeNode[], total: number, area: Rect, depth: number, out: TreemapTile[]): void {
  let x = area.x
  let y = area.y * 2
  let width = area.columns
  let height = area.rows * 2
  if (total <= 0 || width <= 0 || height <= 0) return

  const scale = (width * height) / total
  let from = 0
  while (from < list.length && width > 0 && height > 0) {
    const head = list[from]
    if (!head || head.size <= 0) {
      from++
      continue
    }
    const short = Math.min(width, height)
    let sum = 0
    let worst = Number.POSITIVE_INFINITY
    let to = from
    while (to < list.length) {
      const next = (list[to]?.size ?? 0) * scale
      if (next <= 0) break
      const strip = sum + next
      const thick = strip / short
      const largest = (list[from]?.size ?? 0) * scale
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
      const length = (node.size * scale) / thick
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

function nestTile(tile: TreemapTile, out: TreemapTile[]): void {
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
  const from = out.length
  squarify(tile.node.children, tile.node.size, inner, tile.depth + 1, out)
  tile.open = out.length > from
  const to = out.length
  for (let i = from; i < to; i++) {
    const ch = out[i]
    if (ch) nestTile(ch, out)
  }
}

export function layoutTreemap(scope: SizeNode, area: Rect): TreemapTile[] {
  const tiles: TreemapTile[] = []
  // Ensure every non-empty item gets at least a tiny visual weight when everything is small/zero.
  const positiveTotal = scope.children.reduce((acc, n) => acc + n.size, 0)
  if (positiveTotal > 0) {
    squarify(scope.children, positiveTotal, area, 0, tiles)
    const outer = tiles.length
    for (let i = 0; i < outer; i++) {
      const t = tiles[i]
      if (t) nestTile(t, tiles)
    }
  } else if (scope.children.length > 0) {
    // Fallback equal-weight layout for folders with only 0-byte Google Docs!
    const synthetic = scope.children.map((n) => ({ ...n, size: 1 }))
    squarify(synthetic, synthetic.length, area, 0, tiles)
    for (let i = 0; i < tiles.length; i++) {
      const orig = scope.children[i]
      if (orig && tiles[i]) tiles[i]!.node = orig
    }
  }
  return tiles
}

export function drawTreemap(
  frame: Frame,
  area: Rect,
  scope: SizeNode,
  highlightedID: string,
  duplicateIDs: ReadonlySet<string>,
): { tiles: TreemapTile[]; hovered: TreemapTile | null } {
  const tiles = layoutTreemap(scope, area)
  if (tiles.length === 0) {
    text(frame, area.x + 1, area.y + 1, "Folder is empty — no storage used.", { fg: "#8b949e" }, area)
    return { tiles, hovered: null }
  }

  let hovered: TreemapTile | null = null
  const ptr = frame.pointer
  for (const t of tiles) {
    if (ptr.x >= t.x && ptr.x < t.x + t.columns && ptr.y >= t.y && ptr.y < t.y + t.rows) {
      hovered = t
    }
  }

  let shade = 0
  for (const t of tiles) {
    const isPicked = t.node.id === highlightedID
    const isDup = duplicateIDs.has(t.node.id)
    const tones = t.node.isFolder ? FOLDER_TONES : FILE_TONES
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
      const fg: Color = isPicked ? "#050505" : isDup ? "#ffb224" : t.depth > 0 ? "#a1a1aa" : "#ededed"
      const prefix = t.node.isFolder ? "▸ " : isDup ? "◆ " : ""
      const label = truncate(prefix + t.node.name, room)
      text(frame, t.x + 1, y, label, { bg, fg, bold: isPicked || t === hovered }, rect)

      if (t.depth === 0) {
        const pct = scope.size > 0 ? ` (${Math.round((t.node.size / scope.size) * 100)}%)` : ""
        const sizeLabel = formatBytes(t.node.size) + pct
        if (!t.open && t.y + t.rows - y >= 2) {
          text(frame, t.x + 1, y + 1, truncate(sizeLabel, room), { bg, fg: isPicked ? "#27272a" : fg, dim: !isPicked }, rect)
        } else {
          const endX = t.x + t.columns - 1 - widthOf(sizeLabel)
          if (endX > t.x + 1 + widthOf(label) + 1) {
            text(frame, endX, y, sizeLabel, { bg, fg: isPicked ? "#27272a" : fg, dim: !isPicked }, rect)
          }
        }
      }
    }
    shade++
  }

  return { tiles, hovered }
}
