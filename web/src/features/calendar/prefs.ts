import { useQuery } from '@tanstack/react-query'
import { generalSettingsQuery } from '@/lib/api/queries'
import type { GeneralSettings } from '@/lib/api/types'
import { useCan } from '@/lib/session'
import { addDays, browserZone, parseHHMM, parseKey, validZone, weekday, type DateKey, type WeekStart } from './time'

/** How the calendar shows dates and times: the owner's general settings, or this browser's habits when they cannot be read. */
export interface DisplayPrefs {
  timeZone: string
  hour12: boolean
  dateFormat: GeneralSettings['date_format']
  weekStart: WeekStart
  defaultView: GeneralSettings['default_view']
  /** Working hours, in minutes after midnight. */
  dayStart: number
  dayEnd: number
  /** Weekdays worked, 0 for Sunday. */
  workingDays: Set<number>
}

const DAY_INDEX: Record<string, number> = { sunday: 0, monday: 1, tuesday: 2, wednesday: 3, thursday: 4, friday: 5, saturday: 6 }

export function prefsOf(g: GeneralSettings | undefined): DisplayPrefs {
  const tz = g?.timezone && validZone(g.timezone) ? g.timezone : browserZone()
  const days = (g?.working_days ?? ['monday', 'tuesday', 'wednesday', 'thursday', 'friday']).map((d) => DAY_INDEX[d]).filter((d) => d !== undefined)
  return {
    timeZone: tz,
    hour12: g?.time_format === '12h',
    dateFormat: g?.date_format ?? 'iso',
    weekStart: g?.week_start ?? 'monday',
    defaultView: g?.default_view ?? 'week',
    dayStart: parseHHMM(g?.workday_start, 9 * 60),
    dayEnd: parseHHMM(g?.workday_end, 17 * 60),
    workingDays: new Set(days),
  }
}

/** useDisplayPrefs reads the general settings when the session may; until they arrive, `ready` is false. */
export function useDisplayPrefs(): { prefs: DisplayPrefs; ready: boolean } {
  const may = useCan('settings:read')
  const q = useQuery({ ...generalSettingsQuery, enabled: may, staleTime: 60_000 })
  return { prefs: prefsOf(q.data), ready: !may || !q.isPending }
}

// ---- Formatting ---------------------------------------------------------------------

const formats = new Map<string, Intl.DateTimeFormat>()

function fmt(tz: string, o: Intl.DateTimeFormatOptions): Intl.DateTimeFormat {
  const key = tz + JSON.stringify(o)
  let f = formats.get(key)
  if (!f) {
    f = new Intl.DateTimeFormat('en-GB', { timeZone: tz, ...o })
    formats.set(key, f)
  }
  return f
}

/** A civil date shown through UTC, where its key and its instant agree. */
const civil = (k: DateKey) => {
  const { y, m, d } = parseKey(k)
  return new Date(Date.UTC(y, m - 1, d, 12))
}

/** clock is the time of day of an instant: 14:30, or 2:30 pm. */
export function clock(ms: number, p: DisplayPrefs): string {
  const s = fmt(p.timeZone, { hour: p.hour12 ? 'numeric' : '2-digit', minute: '2-digit', hourCycle: p.hour12 ? 'h12' : 'h23' }).format(new Date(ms))
  return p.hour12 ? s.replace(/\s?([ap])\.?m\.?$/i, (_, x: string) => ` ${x.toLowerCase()}m`) : s
}

/** hourLabel names an hour of the grid: 14:00, or 2 pm. */
export function hourLabel(h: number, p: DisplayPrefs): string {
  if (!p.hour12) return `${String(h).padStart(2, '0')}:00`
  if (h === 0) return '12 am'
  if (h === 12) return '12 pm'
  return h < 12 ? `${h} am` : `${h - 12} pm`
}

/** clockRange is "09:30 – 10:00". */
export const clockRange = (start: number, end: number, p: DisplayPrefs) => `${clock(start, p)} – ${clock(end, p)}`

/** numericDate writes a date in the chosen format: 2026-12-17, 17/12/2026 or 12/17/2026. */
export function numericDate(k: DateKey, p: DisplayPrefs): string {
  const { y, m, d } = parseKey(k)
  const two = (n: number) => String(n).padStart(2, '0')
  if (p.dateFormat === 'eu') return `${two(d)}/${two(m)}/${y}`
  if (p.dateFormat === 'us') return `${two(m)}/${two(d)}/${y}`
  return k
}

/** Thu */
export const weekdayShort = (k: DateKey) => fmt('UTC', { weekday: 'short' }).format(civil(k))
/** Thursday, 17 December 2026 */
export const longDate = (k: DateKey) => fmt('UTC', { weekday: 'long', day: 'numeric', month: 'long', year: 'numeric' }).format(civil(k))
/** Thu, 17 Dec */
export const shortDate = (k: DateKey) => fmt('UTC', { weekday: 'short', day: 'numeric', month: 'short' }).format(civil(k))
/** December 2026 */
export const monthTitle = (k: DateKey) => fmt('UTC', { month: 'long', year: 'numeric' }).format(civil(k))

/** rangeTitle names a span of days: "14 – 20 Dec 2026", "28 Dec 2026 – 3 Jan 2027". */
export function rangeTitle(first: DateKey, last: DateKey): string {
  const a = parseKey(first)
  const b = parseKey(last)
  const dm = fmt('UTC', { day: 'numeric', month: 'short' })
  const dmy = fmt('UTC', { day: 'numeric', month: 'short', year: 'numeric' })
  if (a.y !== b.y) return `${dmy.format(civil(first))} – ${dmy.format(civil(last))}`
  if (a.m !== b.m) return `${dm.format(civil(first))} – ${dmy.format(civil(last))}`
  return `${a.d} – ${dmy.format(civil(last))}`
}

/** isWorkingDay reports whether a day is in the working week. */
export const isWorkingDay = (k: DateKey, p: DisplayPrefs) => p.workingDays.has(weekday(k))

/** days lists n days from the first. */
export const days = (first: DateKey, n: number) => Array.from({ length: n }, (_, i) => addDays(first, i))

/** zoneLabel is the short name of a zone at an instant, such as EET or GMT+2. */
export function zoneLabel(ms: number, tz: string): string {
  return fmt(tz, { timeZoneName: 'short' }).formatToParts(new Date(ms)).find((x) => x.type === 'timeZoneName')?.value ?? tz
}
