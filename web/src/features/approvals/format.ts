import type { EventTime, Proposal } from '@/lib/api/types'
import { addDays } from '@/features/calendar/time'
import { clock, clockRange, shortDate, type DisplayPrefs } from '@/features/calendar/prefs'
import { keyAt } from '@/features/calendar/time'

export const FIELD_LABELS: Record<string, string> = {
  title: 'Title',
  start: 'Start',
  end: 'End',
  location: 'Location',
  description: 'Description',
  attendees: 'Attendees',
  status: 'Status',
  visibility: 'Visibility',
  transparency: 'Show as',
  recurrence: 'Repeats',
  reminders: 'Reminders',
  calendar: 'Calendar',
  response: 'Response',
  conference: 'Conference',
}

export const fieldLabel = (f: string) => FIELD_LABELS[f] ?? f.charAt(0).toUpperCase() + f.slice(1).replaceAll('_', ' ')

const isEventTime = (v: unknown): v is EventTime => !!v && typeof v === 'object' && ('date_time' in v || 'date' in v)

/** eventTime writes a start or end: "Thu, 18 Dec, 13:00", or the day of an all-day event. */
export function eventTime(t: EventTime, p: DisplayPrefs): string {
  if (t.date) return shortDate(t.date)
  if (!t.date_time) return '–'
  const ms = Date.parse(t.date_time)
  return `${shortDate(keyAt(ms, p.timeZone))}, ${clock(ms, p)}`
}

/** value writes a value of a field change as text; event text stays text. */
export function value(v: unknown, p: DisplayPrefs): string {
  if (v === undefined || v === null || v === '') return ''
  if (isEventTime(v)) return eventTime(v, p)
  if (typeof v === 'string') return v
  if (typeof v === 'number' || typeof v === 'boolean') return String(v)
  if (Array.isArray(v)) return v.map((x) => (typeof x === 'string' ? x : x && typeof x === 'object' && 'email' in x ? String((x as { email: unknown }).email) : JSON.stringify(x))).join(', ')
  return JSON.stringify(v)
}

/** when writes the time of a proposal's event: "Thu, 18 Dec · 13:00 – 13:30", or its days when all-day. */
export function when(pr: Proposal, p: DisplayPrefs): string {
  if (!pr.start_at) return ''
  if (pr.all_day) {
    const first = pr.proposed?.start.date ?? pr.original?.start.date ?? keyAt(Date.parse(pr.start_at), p.timeZone)
    const end = pr.proposed?.end.date ?? pr.original?.end.date
    const last = end && end > first ? addDays(end, -1) : first
    return last === first ? `${shortDate(first)} · all day` : `${shortDate(first)} – ${shortDate(last)} · all day`
  }
  const s = Date.parse(pr.start_at)
  const e = pr.end_at ? Date.parse(pr.end_at) : s
  return `${shortDate(keyAt(s, p.timeZone))} · ${clockRange(s, e, p)}`
}
