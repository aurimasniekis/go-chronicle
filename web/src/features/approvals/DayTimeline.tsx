import * as React from 'react'
import { useQuery } from '@tanstack/react-query'
import { Skeleton } from '@/components/ui/feedback'
import { ItemMarks, itemClass, itemStyle } from '@/features/calendar/EventChip'
import { layoutDay } from '@/features/calendar/layout'
import { fromOccurrence, type CalendarItem } from '@/features/calendar/model'
import { clock, hourLabel, shortDate, type DisplayPrefs } from '@/features/calendar/prefs'
import { DAY_MINUTES, addDays, dayStart, keyAt, minuteOfDay } from '@/features/calendar/time'
import { occurrencesQuery } from '@/lib/api/queries'
import type { Calendar, Proposal } from '@/lib/api/types'
import { cn } from '@/lib/utils'

const HOUR = 30

/**
 * DayTimeline is the day of a proposal across every calendar: what is there
 * already, the proposed event as a dashed ghost, and conflicts outlined.
 */
export function DayTimeline({ proposal, calendars, prefs }: { proposal: Proposal; calendars: Map<string, Calendar>; prefs: DisplayPrefs }) {
  const tz = prefs.timeZone
  const start = proposal.start_at ? Date.parse(proposal.start_at) : undefined
  const day = start !== undefined ? keyAt(start, tz) : undefined
  const from = day ? dayStart(day, tz) : 0
  const to = day ? dayStart(addDays(day, 1), tz) : 0
  const q = useQuery({ ...occurrencesQuery(new Date(from).toISOString(), new Date(to).toISOString()), enabled: !!day })

  const conflicts = React.useMemo(() => new Set((proposal.conflicts ?? []).map((c) => c.ref)), [proposal.conflicts])
  const items = React.useMemo(() => {
    const list = (q.data ?? []).map((o) => fromOccurrence(o, tz)).filter((i) => !i.allDay)
    const undecided = proposal.status === 'pending' || proposal.status === 'approved' || proposal.status === 'applying'
    if (undecided && start !== undefined && !proposal.all_day && proposal.operation !== 'delete' && proposal.operation !== 'respond') {
      const ghost: CalendarItem = {
        key: `ghost:${proposal.id}`,
        calendarId: proposal.target_calendar_id || proposal.calendar_id,
        title: proposal.title,
        allDay: false,
        startAt: start,
        endAt: proposal.end_at ? Date.parse(proposal.end_at) : start,
        status: 'confirmed',
        private: false,
        free: false,
        recurring: false,
        ghost: { proposalId: proposal.id, action: proposal.operation === 'create' ? 'create' : 'update', client: proposal.requester.name, replaces: proposal.ref },
      }
      list.push(ghost)
    }
    return list
  }, [q.data, tz, start, proposal])

  if (!day) return null
  if (q.isPending) return <Skeleton className="h-48" />

  const spans = items.map((i) => ({ id: i.key, start: i.startAt <= from ? 0 : minuteOfDay(i.startAt, tz), end: i.endAt >= to ? DAY_MINUTES : minuteOfDay(i.endAt, tz) }))
  const placed = layoutDay(spans, 20)
  const byKey = new Map(items.map((i) => [i.key, i]))
  // Show the working day, widened to what the proposal and its conflicts need.
  const focus = spans.filter((s) => s.id.startsWith('ghost:') || conflicts.has(s.id) || s.id === proposal.ref)
  const lo = Math.max(0, Math.floor((Math.min(prefs.dayStart, ...focus.map((s) => s.start)) - 60) / 60) * 60)
  const hi = Math.min(DAY_MINUTES, Math.ceil((Math.max(prefs.dayEnd, ...focus.map((s) => s.end)) + 60) / 60) * 60)
  const px = (m: number) => ((m - lo) / 60) * HOUR
  const hours = Array.from({ length: (hi - lo) / 60 }, (_, i) => lo / 60 + i)

  return (
    <figure className="overflow-hidden rounded-md border border-subtle bg-canvas">
      <figcaption className="border-b border-subtle px-3 py-1.5 text-meta text-muted">{shortDate(day)} across your calendars</figcaption>
      <div className="relative ml-12 border-l border-subtle" style={{ height: px(hi) }}>
        {hours.map((h) => (
          <div key={h} aria-hidden="true" className="absolute inset-x-0 border-t border-subtle" style={{ top: px(h * 60) }}>
            <span className="absolute -left-12 w-10 -translate-y-1/2 text-right text-[10px] text-muted tabular">{h * 60 > lo ? hourLabel(h, prefs) : ''}</span>
          </div>
        ))}
        {placed
          .filter((b) => b.end > lo && b.start < hi)
          .map((b) => {
            const item = byKey.get(b.id)!
            const cal = calendars.get(item.calendarId)
            const conflict = conflicts.has(item.key)
            const replaced = item.key === proposal.ref && proposal.operation !== 'respond' && (proposal.status === 'pending' || proposal.status === 'approved' || proposal.status === 'applying')
            return (
              <div
                key={item.key}
                style={{
                  top: px(Math.max(b.start, lo)) + 1,
                  height: Math.max(px(Math.min(b.end, hi)) - px(Math.max(b.start, lo)), 18) - 2,
                  left: `calc(${(b.column / b.columns) * 100}% + 2px)`,
                  width: `calc(${(b.span / b.columns) * 100}% - 4px)`,
                  ...itemStyle(item, cal),
                }}
                className={cn(
                  'absolute overflow-hidden rounded-[4px] px-1.5 py-px text-[11px] leading-[14px] hover:brightness-100',
                  itemClass(item, false),
                  conflict && 'ring-2 ring-danger',
                  replaced && 'opacity-50 line-through',
                  item.ghost && 'z-[2]',
                )}
              >
                <span className="flex min-w-0 items-center gap-1">
                  <span className="truncate font-medium">{item.title}</span>
                  <span className="shrink-0 text-secondary tabular">{clock(item.startAt, prefs)}</span>
                  <ItemMarks item={item} />
                </span>
                {conflict && <span className="sr-only">, conflicts with the proposal</span>}
              </div>
            )
          })}
      </div>
    </figure>
  )
}
