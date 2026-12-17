/**
 * Calendar dates and times in a named time zone, without a date library.
 *
 * A day is a civil date written as a key, `2026-12-17`; arithmetic on keys is
 * done in UTC, where every day has 24 hours. Instants are milliseconds since
 * the epoch. The zone decides where a day starts and what time of day an
 * instant is.
 */

export type DateKey = string

export type WeekStart = 'monday' | 'sunday' | 'saturday'

export const MINUTE = 60_000
export const DAY_MINUTES = 24 * 60

const pad = (n: number, w = 2) => String(n).padStart(w, '0')

export function dateKey(y: number, m: number, d: number): DateKey {
  return `${pad(y, 4)}-${pad(m)}-${pad(d)}`
}

export function parseKey(k: DateKey): { y: number; m: number; d: number } {
  const [y, m, d] = k.split('-').map(Number)
  return { y: y!, m: m!, d: d! }
}

export const isDateKey = (s: unknown): s is DateKey => typeof s === 'string' && /^\d{4}-\d{2}-\d{2}$/.test(s) && !Number.isNaN(Date.parse(`${s}T00:00:00Z`))

const utcOf = (k: DateKey) => {
  const { y, m, d } = parseKey(k)
  return Date.UTC(y, m - 1, d)
}

const keyOfUTC = (ms: number) => {
  const t = new Date(ms)
  return dateKey(t.getUTCFullYear(), t.getUTCMonth() + 1, t.getUTCDate())
}

export const addDays = (k: DateKey, n: number): DateKey => keyOfUTC(utcOf(k) + n * 86_400_000)

/** Whole days from a to b. */
export const daysBetween = (a: DateKey, b: DateKey) => Math.round((utcOf(b) - utcOf(a)) / 86_400_000)

/** weekday is 0 for Sunday to 6 for Saturday. */
export const weekday = (k: DateKey) => new Date(utcOf(k)).getUTCDay()

const WEEK_START: Record<WeekStart, number> = { sunday: 0, monday: 1, saturday: 6 }

export function startOfWeek(k: DateKey, start: WeekStart): DateKey {
  return addDays(k, -((weekday(k) - WEEK_START[start] + 7) % 7))
}

export function startOfMonth(k: DateKey): DateKey {
  const { y, m } = parseKey(k)
  return dateKey(y, m, 1)
}

export function addMonths(k: DateKey, n: number): DateKey {
  const { y, m, d } = parseKey(k)
  const t = new Date(Date.UTC(y, m - 1 + n, 1))
  const last = new Date(Date.UTC(t.getUTCFullYear(), t.getUTCMonth() + 1, 0)).getUTCDate()
  return dateKey(t.getUTCFullYear(), t.getUTCMonth() + 1, Math.min(d, last))
}

// ---- Zones ----------------------------------------------------------------------

const partFormats = new Map<string, Intl.DateTimeFormat>()

function partFormat(tz: string): Intl.DateTimeFormat {
  let f = partFormats.get(tz)
  if (!f) {
    f = new Intl.DateTimeFormat('en-US', { timeZone: tz, hourCycle: 'h23', year: 'numeric', month: 'numeric', day: 'numeric', hour: 'numeric', minute: 'numeric', second: 'numeric' })
    partFormats.set(tz, f)
  }
  return f
}

export interface ZonedParts {
  y: number
  m: number
  d: number
  h: number
  min: number
  s: number
}

/** zoned is the wall-clock date and time of an instant in a zone. */
export function zoned(ms: number, tz: string): ZonedParts {
  const p: Record<string, number> = {}
  for (const x of partFormat(tz).formatToParts(new Date(ms))) if (x.type !== 'literal') p[x.type] = Number(x.value)
  return { y: p.year!, m: p.month!, d: p.day!, h: p.hour! % 24, min: p.minute!, s: p.second! }
}

/** offset is how far the zone's wall clock is ahead of UTC at an instant. */
function offset(ms: number, tz: string): number {
  const p = zoned(ms, tz)
  return Date.UTC(p.y, p.m - 1, p.d, p.h, p.min, p.s) - Math.floor(ms / 1000) * 1000
}

/**
 * instantOf is the instant a wall-clock time in a zone names. A time skipped
 * by a change to summer time moves forward; a repeated one takes the first.
 */
export function instantOf(k: DateKey, minutes: number, tz: string): number {
  const { y, m, d } = parseKey(k)
  const wall = Date.UTC(y, m - 1, d) + minutes * MINUTE
  const first = wall - offset(wall, tz)
  const second = wall - offset(first, tz)
  if (first === second) return first
  // Around a change the two guesses differ: take the one that reads back as the wall time, else the later.
  const back = (t: number) => {
    const p = zoned(t, tz)
    return Date.UTC(p.y, p.m - 1, p.d, p.h, p.min) === wall
  }
  if (back(Math.min(first, second))) return Math.min(first, second)
  if (back(Math.max(first, second))) return Math.max(first, second)
  return Math.max(first, second)
}

/** dayStart is the instant a day begins in a zone. */
export const dayStart = (k: DateKey, tz: string) => instantOf(k, 0, tz)

/** keyAt is the day an instant falls on in a zone. */
export function keyAt(ms: number, tz: string): DateKey {
  const p = zoned(ms, tz)
  return dateKey(p.y, p.m, p.d)
}

/** minuteOfDay is the wall-clock time of an instant, in minutes after midnight. */
export function minuteOfDay(ms: number, tz: string): number {
  const p = zoned(ms, tz)
  return p.h * 60 + p.min + p.s / 60
}

/** parseHHMM reads "09:30" as minutes after midnight. */
export function parseHHMM(s: string | undefined, fallback: number): number {
  const m = /^(\d{1,2}):(\d{2})$/.exec(s ?? '')
  if (!m) return fallback
  const v = Number(m[1]) * 60 + Number(m[2])
  return v >= 0 && v <= DAY_MINUTES ? v : fallback
}

/** browserZone is the zone of this browser, the default when the owner's is not known. */
export function browserZone(): string {
  try {
    return Intl.DateTimeFormat().resolvedOptions().timeZone || 'UTC'
  } catch {
    return 'UTC'
  }
}

/** validZone reports whether this browser knows a zone. */
export function validZone(tz: string): boolean {
  try {
    partFormat(tz)
    return true
  } catch {
    return false
  }
}
