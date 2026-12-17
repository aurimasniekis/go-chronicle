import type { Calendar, Occurrence, Proposal } from '@/lib/api/types'
import { addDays, dayStart, keyAt, type DateKey } from './time'

/**
 * A change an MCP client proposed and that waits for approval. The calendar
 * draws it as a ghost: dashed and translucent, with the MCP mark. Proposals
 * come from /proposals once the server offers them.
 */
export interface Ghost {
  proposalId: string
  action: 'create' | 'update' | 'delete'
  /** The MCP client that proposed it. */
  client?: string
  /** The occurrence the proposal changes, for updates and deletions. */
  replaces?: string
}

/** CalendarItem is what the views draw: an occurrence of an event, or a ghost. */
export interface CalendarItem {
  key: string
  calendarId: string
  title: string
  location?: string
  allDay: boolean
  /** Instants. For all-day events, the start of their first and last+1 day in the display zone. */
  startAt: number
  endAt: number
  /** All-day events: the first day and the day after the last. */
  startDate?: DateKey
  endDate?: DateKey
  status: string
  /** Private or confidential; without the permission to see details the server sends it as "Busy". */
  private: boolean
  /** Shown as free time. */
  free: boolean
  recurring: boolean
  occurrence?: Occurrence
  ghost?: Ghost
}

const DAY_MS = 86_400_000

export function fromOccurrence(o: Occurrence, tz: string): CalendarItem {
  const e = o.event
  const base = {
    key: o.ref,
    calendarId: o.calendar_id,
    title: e.title || '(No title)',
    location: e.location || undefined,
    status: o.status || e.status,
    private: e.visibility === 'private' || e.visibility === 'confidential',
    free: !o.busy,
    recurring: o.recurring,
    occurrence: o,
  }
  if (o.all_day && o.start.date) {
    const startDate = o.start.date
    const endDate = o.end.date && o.end.date > startDate ? o.end.date : addDays(startDate, 1)
    return { ...base, allDay: true, startDate, endDate, startAt: dayStart(startDate, tz), endAt: dayStart(endDate, tz) }
  }
  const startAt = Date.parse(o.start_at)
  const endAt = Math.max(Date.parse(o.end_at), startAt)
  // A timed event of a day or more reads better as a bar across the days.
  if (endAt - startAt >= DAY_MS) {
    const startDate = keyAt(startAt, tz)
    const last = keyAt(endAt - 1, tz)
    return { ...base, allDay: true, startDate, endDate: addDays(last, 1), startAt, endAt }
  }
  return { ...base, allDay: false, startAt, endAt }
}

/** covers reports whether an item takes part of a day [from, to). */
export function covers(item: CalendarItem, day: DateKey, from: number, to: number): boolean {
  if (item.allDay) return item.startDate! <= day && day < item.endDate!
  return item.startAt < to && item.endAt > from
}

/** byStart orders items: all-day first, then by start, longer first. */
export function byStart(a: CalendarItem, b: CalendarItem): number {
  return Number(b.allDay) - Number(a.allDay) || a.startAt - b.startAt || b.endAt - a.endAt || a.title.localeCompare(b.title)
}

/** calendarColor is a calendar's colour, as data; undefined leaves the neutral tone. */
export const calendarColor = (c: Calendar | undefined) => c?.color || undefined

/**
 * fromProposal draws a pending proposal as a ghost at the time it would take.
 * Answers to invitations change no time, so they are not drawn.
 */
export function fromProposal(p: Proposal, tz: string): CalendarItem | undefined {
  if (!p.start_at || p.operation === 'respond') return undefined
  const startAt = Date.parse(p.start_at)
  const endAt = Math.max(p.end_at ? Date.parse(p.end_at) : startAt, startAt)
  const ghost: Ghost = { proposalId: p.id, action: p.operation === 'create' ? 'create' : p.operation === 'delete' ? 'delete' : 'update', client: p.requester.name, replaces: p.ref }
  const base = {
    key: `proposal:${p.id}`,
    calendarId: p.target_calendar_id || p.calendar_id,
    title: p.operation === 'delete' ? `Delete: ${p.title}` : p.title || '(No title)',
    status: 'confirmed',
    private: false,
    free: false,
    recurring: false,
    ghost,
  }
  if (p.all_day) {
    const startDate = p.proposed?.start.date ?? p.original?.start.date ?? keyAt(startAt, tz)
    const end = p.proposed?.end.date ?? p.original?.end.date
    const endDate = end && end > startDate ? end : addDays(startDate, 1)
    return { ...base, allDay: true, startDate, endDate, startAt: dayStart(startDate, tz), endAt: dayStart(endDate, tz) }
  }
  return { ...base, allDay: false, startAt, endAt }
}
