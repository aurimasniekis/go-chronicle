/** How values are written everywhere in the interface. Missing values are an en dash. */

const NONE = '–'

const dateFmt = new Intl.DateTimeFormat('en-GB', { day: 'numeric', month: 'short', year: 'numeric' })
const dateTimeFmt = new Intl.DateTimeFormat('en-GB', { day: 'numeric', month: 'short', year: 'numeric', hour: '2-digit', minute: '2-digit', second: '2-digit' })
const timeFmt = new Intl.DateTimeFormat('en-GB', { hour: '2-digit', minute: '2-digit', second: '2-digit' })

type Time = string | number | Date | null | undefined

function parse(v: Time): Date | undefined {
  if (v === null || v === undefined || v === '') return undefined
  const d = new Date(v)
  // Go's zero time means "not set".
  return Number.isNaN(d.getTime()) || d.getUTCFullYear() <= 1 ? undefined : d
}

const formatter = (f: Intl.DateTimeFormat) => (v: Time) => {
  const d = parse(v)
  return d ? f.format(d) : NONE
}

/** 15 Nov 2026 */
export const formatDate = formatter(dateFmt)
/** 15 Nov 2026, 09:30:05 */
export const formatDateTime = formatter(dateTimeFmt)
/** 09:30:05 */
export const formatTime = formatter(timeFmt)

/** "just now", "3 min ago", "in 2 h". */
export function relativeTime(v: Time, now = Date.now()): string {
  const d = parse(v)
  if (!d) return NONE
  const s = (now - d.getTime()) / 1000
  const abs = Math.abs(s)
  if (abs < 5) return 'just now'
  const text = abs < 60 ? `${Math.floor(abs)} s` : abs < 3600 ? `${Math.floor(abs / 60)} min` : abs < 86_400 ? `${Math.floor(abs / 3600)} h` : `${Math.floor(abs / 86_400)} d`
  return s >= 0 ? `${text} ago` : `in ${text}`
}

/** Two units at most: 850 ms, 42 s, 3m 05s, 2h 10m, 4d 3h. */
export function formatDuration(ms: number | null | undefined): string {
  if (ms === null || ms === undefined || !Number.isFinite(ms) || ms < 0) return NONE
  if (ms < 1000) return `${Math.round(ms)} ms`
  if (ms < 10_000) return `${(Math.floor(ms / 100) / 10).toFixed(1)} s`
  const s = Math.floor(ms / 1000)
  const two = (n: number) => String(n).padStart(2, '0')
  if (s < 60) return `${s} s`
  if (s < 3600) return `${Math.floor(s / 60)}m ${two(s % 60)}s`
  if (s < 86_400) return `${Math.floor(s / 3600)}h ${two(Math.floor((s % 3600) / 60))}m`
  return `${Math.floor(s / 86_400)}d ${Math.floor((s % 86_400) / 3600)}h`
}

/** Binary units: 0 B, 1.5 KiB, 20 MiB. */
export function formatBytes(n: number | null | undefined): string {
  if (n === null || n === undefined || !Number.isFinite(n) || n < 0) return NONE
  const units = ['B', 'KiB', 'MiB', 'GiB', 'TiB']
  let i = 0
  while (n >= 1024 && i < units.length - 1) {
    n /= 1024
    i++
  }
  // 1023.96 KiB would be written as 1024 KiB.
  if (i > 0 && i < units.length - 1 && Math.round(n) >= 1024) {
    n /= 1024
    i++
  }
  return `${i === 0 || n >= 100 ? Math.round(n) : (Math.round(n * 10) / 10).toString()} ${units[i]}`
}

/** 1,234,567 */
export function formatCount(n: number | null | undefined): string {
  return n === null || n === undefined || !Number.isFinite(n) ? NONE : n.toLocaleString('en-US')
}

/** Tokens in short: 950, 12.3k, 1.25M. Show formatCount in the tooltip. */
export function formatTokens(n: number | null | undefined): string {
  if (n === null || n === undefined || !Number.isFinite(n)) return NONE
  if (n < 1000) return String(Math.round(n))
  if (n < 999_950) return `${trim((n / 1000).toFixed(1))}k`
  return `${trim((n / 1_000_000).toFixed(2))}M`
}

const trim = (s: string) => s.replace(/\.?0+$/, '')

/**
 * Money from the exact decimal string the API sends, never through a float:
 * $12.35, $1,204.00; small amounts keep two significant digits ($0.0042).
 */
export function formatMoney(v: string | null | undefined, currency = '$'): string {
  const m = /^(-?)(\d+)(?:\.(\d+))?$/.exec(v ?? '')
  if (!m) return NONE
  const [, sign, int, frac = ''] = m
  const firstDigit = frac.search(/[1-9]/)
  const digits = BigInt(int!) > 0n || firstDigit < 0 || firstDigit < 2 ? 2 : firstDigit + 2
  // Round half up on the integer of 10^-digits units.
  const scaled = BigInt(int! + frac.padEnd(digits + 1, '0').slice(0, digits + 1))
  const units = (scaled + 5n) / 10n
  const s = units.toString().padStart(digits + 1, '0')
  return `${sign}${currency}${BigInt(s.slice(0, -digits)).toLocaleString('en-US')}.${s.slice(-digits)}`
}

/** A client's name from its user agent: "Safari on iPhone", "Chrome on macOS". */
export function clientName(ua?: string): string {
  if (!ua) return 'Unknown client'
  const browser = /Edg\//.test(ua) ? 'Edge' : /Firefox\//.test(ua) ? 'Firefox' : /Chrome\//.test(ua) ? 'Chrome' : /Safari\//.test(ua) ? 'Safari' : /curl|Go-http|python|terraform/i.test(ua) ? 'Script' : 'Browser'
  const os = /iPhone/.test(ua) ? 'iPhone' : /iPad/.test(ua) ? 'iPad' : /Android/.test(ua) ? 'Android' : /Mac OS X/.test(ua) ? 'macOS' : /Windows/.test(ua) ? 'Windows' : /Linux/.test(ua) ? 'Linux' : ''
  return os ? `${browser} on ${os}` : browser
}
