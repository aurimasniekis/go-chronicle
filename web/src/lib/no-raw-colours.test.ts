import { readdirSync, readFileSync, statSync } from 'node:fs'
import path from 'node:path'
import { describe, expect, it } from 'vitest'

/**
 * Components never use raw hex or Tailwind palette colours, or one theme would
 * break. Colours live in src/styles/; everything else uses the utilities made
 * from them.
 */
const ROOT = 'src'
const ALLOWED_DIRS = [path.join('src', 'styles')]
const SKIP_FILES = [/\.gen\.ts$/, /\.test\.tsx?$/]

const HEX = /#[0-9a-fA-F]{3,8}\b/g
const PALETTE =
  /\b(?:bg|text|border|ring|fill|stroke|outline|divide|from|to|via|shadow|decoration|accent|caret|placeholder)-(?:slate|gray|grey|zinc|neutral|stone|red|orange|amber|yellow|lime|green|emerald|teal|cyan|sky|blue|indigo|violet|purple|fuchsia|pink|rose|black|white)(?:-\d{2,3})?\b/g

function files(dir: string): string[] {
  return readdirSync(dir).flatMap((name) => {
    const p = path.join(dir, name)
    if (statSync(p).isDirectory()) return ALLOWED_DIRS.includes(p) ? [] : files(p)
    return /\.(ts|tsx|css)$/.test(name) && !SKIP_FILES.some((r) => r.test(name)) ? [p] : []
  })
}

/** Strings like `url(#id-stroke)` and `#main` anchors are references, not colours. */
function colourHexes(src: string): string[] {
  return [...src.matchAll(HEX)]
    .filter((m) => {
      const before = src.slice(Math.max(0, m.index - 5), m.index)
      return !before.endsWith('url(') && !/href=["'{`]?$/.test(src.slice(Math.max(0, m.index - 7), m.index))
    })
    .map((m) => m[0])
    .filter((h) => /^#(?:[0-9a-fA-F]{3}|[0-9a-fA-F]{4}|[0-9a-fA-F]{6}|[0-9a-fA-F]{8})$/.test(h))
}

describe('no raw colours outside src/styles', () => {
  const all = files(ROOT)
  it('scans the source tree', () => expect(all.length).toBeGreaterThan(20))
  for (const f of all) {
    it(f, () => {
      const src = readFileSync(f, 'utf8')
      expect(colourHexes(src), 'hex colours').toEqual([])
      expect([...src.matchAll(PALETTE)].map((m) => m[0]), 'Tailwind palette classes').toEqual([])
    })
  }

  it('catches what it should', () => {
    expect(colourHexes('className="text-[#ff0000]"')).toEqual(['#ff0000'])
    expect(colourHexes('fill="url(#abc-fill)"')).toEqual([])
    expect('bg-slate-800 text-white border-rose-500'.match(PALETTE)).toEqual(['bg-slate-800', 'text-white', 'border-rose-500'])
    expect('bg-surface text-primary border-subtle'.match(PALETTE)).toBeNull()
  })
})
