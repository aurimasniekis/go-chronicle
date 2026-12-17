import { readFileSync } from 'node:fs'
import { beforeAll, describe, expect, it } from 'vitest'

// Reads the real token file so the test cannot drift from what ships.
const css = readFileSync('src/styles/tokens.css', 'utf8')

const split = css.indexOf(":root[data-theme='light']")
const themes = { dark: css.slice(0, split), light: css.slice(split) }

let block = ''
function token(name: string): string {
  const m = new RegExp(`--${name}:\\s*([^;]+);`).exec(block)
  if (!m) throw new Error(`--${name} missing from the theme`)
  return m[1]!.trim()
}

type RGBA = [number, number, number, number]

function parse(v: string): RGBA {
  const hex = /^#([0-9a-f]{6})$/i.exec(v)
  if (hex) {
    const n = parseInt(hex[1]!, 16)
    return [(n >> 16) & 255, (n >> 8) & 255, n & 255, 1]
  }
  const rgba = /^rgba?\(\s*([\d.]+)\s*,\s*([\d.]+)\s*,\s*([\d.]+)\s*(?:,\s*([\d.]+))?\s*\)$/.exec(v)
  if (rgba) return [Number(rgba[1]), Number(rgba[2]), Number(rgba[3]), rgba[4] === undefined ? 1 : Number(rgba[4])]
  throw new Error(`cannot parse colour ${v}`)
}

/** over composites a (possibly translucent) colour over an opaque one. */
function over(fg: RGBA, bg: RGBA): RGBA {
  const a = fg[3]
  return [fg[0] * a + bg[0] * (1 - a), fg[1] * a + bg[1] * (1 - a), fg[2] * a + bg[2] * (1 - a), 1]
}

function luminance([r, g, b]: RGBA) {
  const lin = (c: number) => {
    const s = c / 255
    return s <= 0.04045 ? s / 12.92 : ((s + 0.055) / 1.055) ** 2.4
  }
  return 0.2126 * lin(r) + 0.7152 * lin(g) + 0.0722 * lin(b)
}

export function contrast(a: RGBA, b: RGBA) {
  const [x, y] = [luminance(a), luminance(b)].sort((p, q) => q - p) as [number, number]
  return (x + 0.05) / (y + 0.05)
}

const surfaces = ['bg-canvas', 'bg-sidebar', 'bg-surface', 'bg-surface-hover', 'bg-elevated'] as const
const text = ['text-primary', 'text-secondary', 'text-muted'] as const
const accentText = ['accent-primary-fg', 'accent-warning-fg', 'accent-success-fg', 'accent-danger-fg', 'accent-mcp-fg'] as const
const accents = ['primary', 'warning', 'success', 'danger', 'mcp'] as const
const code = ['syntax-keyword', 'syntax-string', 'syntax-number', 'syntax-property', 'syntax-comment', 'syntax-link'] as const

describe.each(Object.entries(themes))('the %s theme meets WCAG AA', (_, source) => {
  beforeAll(() => {
    block = source
  })

  for (const fg of text) {
    for (const bg of surfaces) {
      it(`${fg} on ${bg} ≥ 4.5:1`, () => {
        expect(contrast(parse(token(fg)), parse(token(bg)))).toBeGreaterThanOrEqual(4.5)
      })
    }
  }

  for (const fg of accentText) {
    for (const bg of surfaces) {
      it(`${fg} on ${bg} ≥ 4.5:1`, () => {
        expect(contrast(parse(token(fg)), parse(token(bg)))).toBeGreaterThanOrEqual(4.5)
      })
    }
  }

  // Chips: lightened accent text on the soft wash, over each surface a chip can sit on.
  for (const a of accents) {
    for (const bg of ['bg-canvas', 'bg-surface', 'bg-elevated'] as const) {
      it(`chip ${a} text on its soft background over ${bg} ≥ 4.5:1`, () => {
        const wash = over(parse(token(`accent-${a}-bg`)), parse(token(bg)))
        expect(contrast(parse(token(`accent-${a}-fg`)), wash)).toBeGreaterThanOrEqual(4.5)
      })
    }
  }

  // Tints (values without a colour): text on the wash, and the dot against the surfaces.
  for (const t of [1, 2, 3, 4, 5, 6]) {
    it(`tint ${t} chip text on its wash over every chip surface ≥ 4.5:1, dot ≥ 3:1`, () => {
      for (const bg of ['bg-canvas', 'bg-surface', 'bg-elevated'] as const) {
        const wash = over(parse(token(`tint-${t}-bg`)), parse(token(bg)))
        expect(contrast(parse(token(`tint-${t}-fg`)), wash)).toBeGreaterThanOrEqual(4.5)
        expect(contrast(parse(token(`tint-${t}`)), parse(token(bg)))).toBeGreaterThanOrEqual(3)
      }
    })
  }

  it.each(code)('%s in an editor and on changed lines ≥ 4.5:1', (fg) => {
    for (const bg of ['bg-canvas', 'bg-surface'] as const) expect(contrast(parse(token(fg)), parse(token(bg)))).toBeGreaterThanOrEqual(4.5)
  })

  it('text and marks are readable on added and removed lines', () => {
    for (const kind of ['add', 'del']) {
      for (const bg of ['bg-canvas', 'bg-surface'] as const) {
        const line = over(parse(token(`diff-${kind}`)), parse(token(bg)))
        for (const fg of ['text-primary', 'text-muted', `diff-${kind}-mark`]) expect(contrast(parse(token(fg)), line)).toBeGreaterThanOrEqual(4.5)
      }
    }
  })

  it('primary and secondary text stay readable on hovered menu rows', () => {
    for (const fg of ['text-primary', 'text-secondary'] as const) {
      expect(contrast(parse(token(fg)), parse(token('bg-elevated-hover')))).toBeGreaterThanOrEqual(4.5)
    }
  })

  it('faint (non-text) marks are visible: ≥ 3:1 on the canvas and sidebar', () => {
    for (const bg of ['bg-canvas', 'bg-sidebar'] as const) {
      expect(contrast(parse(token('text-faint')), parse(token(bg)))).toBeGreaterThanOrEqual(3)
    }
  })

  it('white text on solid accent fills passes AA, at rest and on hover', () => {
    for (const bg of ['accent-primary-solid', 'accent-primary-solid-hover'] as const) {
      expect(contrast(parse(token('text-on-accent')), parse(token(bg)))).toBeGreaterThanOrEqual(4.5)
    }
  })

  it('the focus ring (accent) is visible against the canvas: ≥ 3:1', () => {
    expect(contrast(parse(token('accent-primary')), parse(token('bg-canvas')))).toBeGreaterThanOrEqual(3)
  })
})
