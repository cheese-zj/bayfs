import {
  type Canvas,
  type Color,
  createCanvas,
  drawCanvas,
  drawShader,
  type Frame,
  paint,
  type Rect,
  rgb,
  type StyleInput,
  text,
  truncate,
} from "tui"

// Vercel-inspired obsidian + pure-white monochrome palette with restrained functional accents.
export const PALETTE = {
  ground: "#050505" as Color,
  surface: "#0d0d0d" as Color,
  raised: "#141414" as Color,
  border: "#262626" as Color,
  borderFocus: "#ffffff" as Color,
  white: "#ffffff" as Color,
  ink: "#ededed" as Color,
  secondary: "#a1a1a1" as Color,
  muted: "#6e6e6e" as Color,
  faint: "#3f3f46" as Color,
  accent: "#52a8ff" as Color,
  good: "#3ecf8e" as Color,
  warn: "#ffb224" as Color,
  bad: "#ff6166" as Color,
} as const

const SPINNER_FRAMES = ["⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"] as const
const SHIMMER_STEPS: readonly Color[] = [
  "#52525b",
  "#71717a",
  "#a1a1aa",
  "#d4d4d8",
  "#ffffff",
  "#d4d4d8",
  "#a1a1aa",
  "#71717a",
]

/** Linearly mixes two 24-bit hex colours (`t` in [0, 1]). */
export function mixHex(from: string, to: string, t: number): Color {
  const clamp = Math.max(0, Math.min(1, t))
  const a = parseInt(from.slice(1), 16)
  const b = parseInt(to.slice(1), 16)
  const r = Math.round(((a >> 16) & 0xff) + (((b >> 16) & 0xff) - ((a >> 16) & 0xff)) * clamp)
  const g = Math.round(((a >> 8) & 0xff) + (((b >> 8) & 0xff) - ((a >> 8) & 0xff)) * clamp)
  const bl = Math.round((a & 0xff) + ((b & 0xff) - (a & 0xff)) * clamp)
  return `#${((r << 16) | (g << 8) | bl).toString(16).padStart(6, "0")}`
}

/** Returns a braille spinner glyph at the given timestamp in seconds. */
export function whiteSpinner(timeSec: number): string {
  const idx = Math.floor(timeSec * 12) % SPINNER_FRAMES.length
  return SPINNER_FRAMES[idx < 0 ? 0 : idx] ?? "⠋"
}

/**
 * Draws a monochrome white light-wave silk shader onto `rect` using Vercel `tui`'s `drawShader`.
 * Produces layered silver-to-pure-white interference ribbons on `#050505` obsidian.
 */
export function drawWhiteSilkShader(frame: Frame, rect: Rect, intensity = 1): void {
  if (rect.columns <= 0 || rect.rows <= 0) return
  const w = Math.max(1, rect.columns)
  const h = Math.max(1, rect.rows * 2)
  const scale = Math.max(0.15, Math.min(1.4, intensity))

  drawShader(frame, rect, (x, y, t) => {
    const nx = x / w
    const ny = y / h
    // Three smooth flowing interference ribbons in pure monochrome white/silver.
    const ridge1 = Math.sin(nx * 5.2 - t * 1.15 + Math.cos(ny * 3.1 + t * 0.45) * 0.9)
    const ridge2 = Math.sin(nx * 9.5 + ny * 3.8 + t * 0.85) * 0.55
    const band1 = Math.exp(-Math.pow((ny - (0.48 + ridge1 * 0.22)) * 5.8, 2))
    const band2 = Math.exp(-Math.pow((ny - (0.56 - ridge2 * 0.19)) * 7.2, 2))
    // Travelling specular white pulse sweeping left-to-right.
    const sweepPos = ((t * 0.24) % 1.4) - 0.2
    const sweep = Math.exp(-Math.pow((nx - sweepPos) * 5.5, 2)) * 0.45
    // Soft subtle horizon grid grain.
    const subtleGrid = (x % 12 === 0 || y % 6 === 0) ? 0.035 : 0
    // Gentle edge vignette so text overlaid on top stays crisp.
    const edgeFade = Math.sin(Math.min(1, Math.max(0, nx)) * Math.PI)
    const lum = Math.min(
      0.95,
      (0.035 + (band1 * 0.34 + band2 * 0.24) * (0.55 + 0.45 * edgeFade) + band1 * sweep * 0.95 + subtleGrid) * scale,
    )
    // Pure monochrome white with an almost imperceptible cool silver tint at peaks.
    return rgb(lum * 0.98, lum * 0.99, Math.min(1, lum * 1.02))
  })
}

/**
 * Draws a crisp monochrome white shimmer sweep across `label`.
 * A specular `#ffffff` crest travels across neutral silver text.
 */
export function drawShimmerText(
  frame: Frame,
  x: number,
  y: number,
  label: string,
  timeSec: number,
  opts?: { bg?: Color; bold?: boolean; speed?: number; clip?: Rect },
): number {
  const len = label.length
  if (len === 0) return x
  const speed = opts?.speed ?? 18
  const crest = ((timeSec * speed) % (len + 16)) - 8
  let cx = x
  for (let i = 0; i < len; i++) {
    const ch = label[i]!
    const dist = Math.abs(i - crest)
    let fg: Color
    let bold = Boolean(opts?.bold)
    if (dist < 1.2) {
      fg = "#ffffff"
      bold = true
    } else if (dist < 2.8) {
      fg = "#e4e4e7"
    } else if (dist < 4.8) {
      fg = "#a1a1aa"
    } else {
      fg = SHIMMER_STEPS[1] ?? "#71717a"
    }
    const style: StyleInput = opts?.bg ? { bg: opts.bg, fg, bold } : { fg, bold }
    cx = text(frame, cx, y, ch, style, opts?.clip)
  }
  return cx
}

const radarCanvas: Canvas = createCanvas("braille")

/**
 * Draws an animated monochrome white orbital radar in high-resolution braille dots.
 * Used during ~/Downloads OAuth JSON scanning and live OAuth browser callback waiting.
 */
export function drawWhiteRadar(
  frame: Frame,
  rect: Rect,
  timeSec: number,
  opts: { active: boolean; lockedCount: number; label?: string },
): void {
  if (rect.columns < 6 || rect.rows < 4) return
  paint(frame, rect, { bg: PALETTE.surface, fg: PALETTE.ink })

  const canvasRect: Rect = {
    x: rect.x,
    y: rect.y,
    columns: rect.columns,
    rows: Math.max(2, rect.rows - 1),
  }
  radarCanvas.resize(canvasRect.columns, canvasRect.rows)
  radarCanvas.clear()

  const cx = radarCanvas.width / 2
  const cy = radarCanvas.height / 2
  const maxR = Math.max(4, Math.min(cx - 2, cy - 2))

  // Concentric crisp monochrome rings.
  const ringSteps = [0.38, 0.7, 1.0]
  for (let rIdx = 0; rIdx < ringSteps.length; rIdx++) {
    const r = maxR * (ringSteps[rIdx] ?? 1)
    const ringCol = rIdx === ringSteps.length - 1 ? 0x52525b : 0x2e2e34
    const pts = Math.max(24, Math.round(r * 6))
    for (let i = 0; i < pts; i++) {
      const a = (i / pts) * Math.PI * 2
      radarCanvas.set(Math.round(cx + Math.cos(a) * r), Math.round(cy + Math.sin(a) * r), ringCol)
    }
  }

  // Subtle crosshairs.
  radarCanvas.line(Math.round(cx - maxR), Math.round(cy), Math.round(cx + maxR), Math.round(cy), 0x27272a)
  radarCanvas.line(Math.round(cx), Math.round(cy - maxR), Math.round(cx), Math.round(cy + maxR), 0x27272a)

  if (opts.active) {
    // Rotating bright white radar sweep beam + soft phosphor trail.
    const beam = (timeSec * 2.1) % (Math.PI * 2)
    for (let trail = 6; trail >= 0; trail--) {
      const a = beam - trail * 0.1
      const shade = trail === 0 ? 0xffffff : trail <= 2 ? 0xd4d4d8 : trail <= 4 ? 0x71717a : 0x3f3f46
      radarCanvas.line(
        Math.round(cx),
        Math.round(cy),
        Math.round(cx + Math.cos(a) * maxR),
        Math.round(cy + Math.sin(a) * maxR),
        shade,
      )
    }

    // Expanding white sonar pulse ring.
    const pulsePhase = (timeSec * 0.65) % 1
    const pr = Math.max(1, pulsePhase * maxR)
    const pFade = Math.round((1 - pulsePhase) * 210)
    const pCol = (pFade << 16) | (pFade << 8) | pFade
    const pPts = Math.max(20, Math.round(pr * 5))
    for (let i = 0; i < pPts; i++) {
      const a = (i / pPts) * Math.PI * 2
      radarCanvas.set(Math.round(cx + Math.cos(a) * pr), Math.round(cy + Math.sin(a) * pr), pCol)
    }
  }

  // Center white hub dot.
  radarCanvas.circle(Math.round(cx), Math.round(cy), 1.6, 0xffffff)

  // Detected OAuth JSON blips pulsing bright white/emerald.
  const blips = Math.min(4, opts.lockedCount)
  for (let i = 0; i < blips; i++) {
    const angle = 0.75 + i * 1.55
    const dist = maxR * (0.48 + (i % 2) * 0.24)
    const bx = Math.round(cx + Math.cos(angle) * dist)
    const by = Math.round(cy + Math.sin(angle) * dist)
    const flash = Math.sin(timeSec * 6 + i) > -0.2
    radarCanvas.circle(bx, by, flash ? 2.4 : 1.7, flash ? 0xffffff : 0x3ecf8e)
  }

  drawCanvas(frame, canvasRect, radarCanvas)

  const footerY = rect.y + rect.rows - 1
  const statusText =
    opts.label ??
    (opts.lockedCount > 0
      ? `● LOCKED · ${opts.lockedCount} OAuth client JSON ready`
      : opts.active
        ? `${whiteSpinner(timeSec)} SCANNING ~/Downloads FOR client_secret_*.json`
        : "○ RADAR IDLE")
  if (opts.active && opts.lockedCount === 0) {
    drawShimmerText(frame, rect.x + 1, footerY, truncate(statusText, Math.max(4, rect.columns - 2)), timeSec, {
      bg: PALETTE.surface,
      clip: rect,
    })
  } else {
    text(
      frame,
      rect.x + 1,
      footerY,
      truncate(statusText, Math.max(4, rect.columns - 2)),
      { bg: PALETTE.surface, fg: opts.lockedCount > 0 ? PALETTE.white : PALETTE.muted, bold: opts.lockedCount > 0 },
      rect,
    )
  }
}

/**
 * Draws a hairline-bordered Vercel obsidian panel and returns its inner padded content rect.
 */
export function drawHairlinePanel(
  frame: Frame,
  rect: Rect,
  opts: {
    title?: string
    badge?: string
    focused?: boolean
    bg?: Color
    titleColor?: Color
  } = {},
): Rect {
  const bg = opts.bg ?? PALETTE.surface
  const borderColor = opts.focused ? PALETTE.white : PALETTE.border
  paint(frame, rect, { bg, fg: PALETTE.ink })
  if (rect.columns < 2 || rect.rows < 2) return rect

  const horiz = "─".repeat(Math.max(0, rect.columns - 2))
  const topLine = `╭${horiz}╮`
  const botLine = `╰${horiz}╯`
  const bStyle: StyleInput = { bg, fg: borderColor }

  text(frame, rect.x, rect.y, topLine, bStyle, rect)
  text(frame, rect.x, rect.y + rect.rows - 1, botLine, bStyle, rect)
  for (let r = 1; r < rect.rows - 1; r++) {
    text(frame, rect.x, rect.y + r, "│", bStyle, rect)
    text(frame, rect.x + rect.columns - 1, rect.y + r, "│", bStyle, rect)
  }

  if (opts.title && rect.columns > 6) {
    const maxTitle = Math.max(4, rect.columns - (opts.badge ? opts.badge.length + 7 : 4))
    const cleanTitle = ` ${truncate(opts.title, maxTitle)} `
    text(
      frame,
      rect.x + 2,
      rect.y,
      cleanTitle,
      { bg, fg: opts.titleColor ?? (opts.focused ? PALETTE.white : PALETTE.ink), bold: Boolean(opts.focused || !opts.titleColor) },
      rect,
    )
  }
  if (opts.badge && rect.columns > opts.badge.length + 6) {
    const bText = ` ${opts.badge} `
    const bx = rect.x + rect.columns - bText.length - 2
    text(frame, bx, rect.y, bText, { bg, fg: opts.focused ? PALETTE.white : PALETTE.muted }, rect)
  }

  return {
    x: rect.x + 1,
    y: rect.y + 1,
    columns: Math.max(0, rect.columns - 2),
    rows: Math.max(0, rect.rows - 2),
  }
}

/** Draws a sub-cell monochrome white progress bar with a luminous leading edge. */
export function drawWhiteProgressBar(
  frame: Frame,
  rect: Rect,
  ratio: number,
  opts?: { bg?: Color; fillFg?: Color; trackFg?: Color; shimmerTime?: number },
): void {
  if (rect.columns <= 0 || rect.rows <= 0) return
  const clamped = Math.max(0, Math.min(1, ratio))
  const bg = opts?.bg ?? PALETTE.surface
  const fillFg = opts?.fillFg ?? PALETTE.white
  const trackFg = opts?.trackFg ?? "#262626"
  const exact = clamped * rect.columns
  const whole = Math.floor(exact)
  const frac = exact - whole
  const partials = ["", "▏", "▎", "▍", "▌", "▋", "▊", "▉"]
  const partialIdx = Math.min(partials.length - 1, Math.floor(frac * partials.length))

  const pulseCol =
    opts?.shimmerTime !== undefined && whole > 2 ? Math.floor((opts.shimmerTime * 22) % (whole + 4)) - 2 : -99

  for (let i = 0; i < rect.columns; i++) {
    const x = rect.x + i
    if (i < whole) {
      const isGlint = Math.abs(i - pulseCol) <= 1
      text(frame, x, rect.y, "█", { bg, fg: isGlint ? PALETTE.white : fillFg }, rect)
    } else if (i === whole && partialIdx > 0) {
      text(frame, x, rect.y, partials[partialIdx] ?? "▌", { bg, fg: fillFg }, rect)
    } else {
      text(frame, x, rect.y, "░", { bg, fg: trackFg }, rect)
    }
  }
}
