// Draws public/favicon.svg and the PWA icons from the logo (the layered
// calendar pages with clock hands of src/components/brand/Logo.tsx) in the colours of
// src/styles/tokens.css. Run `pnpm run gen:icons`; the PNGs are committed.
import { mkdirSync, readFileSync, writeFileSync } from 'node:fs'
import path from 'node:path'
import { fileURLToPath } from 'node:url'
import { Resvg } from '@resvg/resvg-js'

const root = path.join(path.dirname(fileURLToPath(import.meta.url)), '..')
const tokens = readFileSync(path.join(root, 'src/styles/tokens.css'), 'utf8')
function token(name) {
  // The dark theme comes first in tokens.css.
  const m = new RegExp(`--${name}:\\s*(#[0-9a-fA-F]{6})`).exec(tokens)
  if (!m) throw new Error(`token --${name} not found in tokens.css`)
  return m[1]
}
const front = token('accent-primary-fg')
const back = token('accent-primary')
const bg = token('bg-sidebar')

// The mark in its own coordinates: a 26 × 26 box starting at (3, 3). Keep in
// step with src/components/brand/Logo.tsx.
const MARK = { x: 3, y: 3, w: 26, h: 26 }
const line = 'stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round" fill="none"'
const markBody = [
  // The page behind: the calendars gathered into one.
  `<path d="M10.5 7.5A3.5 3.5 0 0 1 14 4h10.5A3.5 3.5 0 0 1 28 7.5V18a3.5 3.5 0 0 1-3.5 3.5" stroke="${back}" ${line}/>`,
  // The page in front, its header, and the hands of a clock.
  `<rect x="4" y="10" width="18" height="18" rx="3.5" stroke="${front}" ${line}/>`,
  `<path d="M4 15h18" stroke="${front}" ${line}/>`,
  `<path d="M13 18.5v3.5h3" stroke="${front}" ${line}/>`,
].join('')

/** iconSvg centres the mark on a square of `size` px; scale is the share of the width it takes. */
function iconSvg({ size, scale, radius, background = true }) {
  const k = (size * scale) / MARK.w
  const x = (size - MARK.w * k) / 2 - MARK.x * k
  const y = (size - MARK.h * k) / 2 - MARK.y * k
  const r = size * radius
  return [
    `<svg xmlns="http://www.w3.org/2000/svg" width="${size}" height="${size}" viewBox="0 0 ${size} ${size}">`,
    background ? `<rect width="${size}" height="${size}" rx="${r}" ry="${r}" fill="${bg}"/>` : '',
    `<g transform="translate(${x} ${y}) scale(${k})">${markBody}</g>`,
    `</svg>`,
  ].join('')
}

const outputs = [
  // "any" icons: a rounded square in the sidebar colour.
  { file: 'icons/icon-192.png', size: 192, scale: 0.62, radius: 0.22 },
  { file: 'icons/icon-512.png', size: 512, scale: 0.62, radius: 0.22 },
  // Maskable: full bleed, the mark inside the 80 % safe circle.
  { file: 'icons/maskable-512.png', size: 512, scale: 0.5, radius: 0 },
  // iOS rounds the corners itself and ignores transparency.
  { file: 'icons/apple-touch-icon.png', size: 180, scale: 0.6, radius: 0 },
  { file: 'icons/favicon-32.png', size: 32, scale: 0.8, radius: 0.22 },
]
mkdirSync(path.join(root, 'public/icons'), { recursive: true })
writeFileSync(path.join(root, 'public/favicon.svg'), iconSvg({ size: 32, scale: 0.8, radius: 0.22 }) + '\n')
console.log('wrote public/favicon.svg')
for (const o of outputs) {
  const png = new Resvg(iconSvg(o), { fitTo: { mode: 'width', value: o.size } }).render().asPng()
  writeFileSync(path.join(root, 'public', o.file), png)
  console.log(`wrote public/${o.file}`)
}
