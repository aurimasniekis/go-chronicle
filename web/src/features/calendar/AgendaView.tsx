import * as React from 'react'
import { CalendarX2 } from 'lucide-react'
import { Badge } from '@/components/ui/badge'
import { EmptyState } from '@/components/ui/feedback'
import type { Calendar } from '@/lib/api/types'
import { cn } from '@/lib/utils'
import { ItemMarks } from './EventChip'
import { byStart, covers, type CalendarItem } from './model'
import { clock, clockRange, shortDate, type DisplayPrefs } from './prefs'
import { addDays, dayStart, keyAt, type DateKey } from './time'
import { useNow } from './useNow'

interface Props {
  days: DateKey[]
  items: CalendarItem[]
  calendars: Map<string, Calendar>
  prefs: DisplayPrefs
  onOpen: (item: CalendarItem) => void
  selected?: string
  busy?: boolean
}

/** AgendaView lists the coming days with what happens on each; days without events are left out. */
export function AgendaView({ days, items, calendars, prefs, onOpen, selected, busy }: Props) {
  const now = useNow()
  const today = keyAt(now, prefs.timeZone)
  const groups = React.useMemo(
    () =>
      days
        .map((day) => {
          const from = dayStart(day, prefs.timeZone)
          const to = dayStart(addDays(day, 1), prefs.timeZone)
          return { day, from, to, items: items.filter((i) => covers(i, day, from, to)).sort(byStart) }
        })
        .filter((g) => g.items.length > 0),
    [days, items, prefs.timeZone],
  )

  if (groups.length === 0)
    return (
      <div className="rounded-lg border border-subtle bg-surface">
        <EmptyState icon={CalendarX2} title="Nothing planned" description="No events in these days on the calendars you show." />
      </div>
    )

  return (
    <div className={cn('overflow-hidden rounded-lg border border-subtle bg-surface transition-opacity', busy && 'opacity-60')}>
      {groups.map((g) => (
        <section key={g.day} aria-label={shortDate(g.day)} className="border-b border-subtle last:border-b-0">
          <h2 className="sticky top-0 z-[1] flex items-center gap-2 border-b border-subtle bg-surface/95 px-4 py-2 text-section text-primary backdrop-blur">
            <span className={cn(g.day === today && 'text-accent-fg')}>{shortDate(g.day)}</span>
            {g.day === today && <Badge tone="accent">Today</Badge>}
            {g.day === addDays(today, 1) && <span className="text-meta font-normal text-muted">Tomorrow</span>}
          </h2>
          <ul>
            {g.items.map((item) => {
              const cal = calendars.get(item.calendarId)
              const time = item.allDay
                ? 'All day'
                : item.startAt < g.from && item.endAt > g.to
                  ? 'All day'
                  : item.startAt < g.from
                    ? `Until ${clock(item.endAt, prefs)}`
                    : item.endAt > g.to
                      ? `From ${clock(item.startAt, prefs)}`
                      : clockRange(item.startAt, item.endAt, prefs)
              const past = item.endAt <= now
              return (
                <li key={item.key}>
                  <button
                    type="button"
                    onClick={() => onOpen(item)}
                    className={cn(
                      'flex w-full items-stretch gap-3 px-4 py-2 text-left transition-colors duration-150 ease-standard hover:bg-surface-hover focus-visible:bg-surface-hover focus-visible:outline-none',
                      item.key === selected && 'bg-accent-soft hover:bg-accent-soft',
                      past && 'opacity-60',
                    )}
                  >
                    <span className="w-28 shrink-0 pt-px text-[12.5px] text-secondary tabular sm:w-32">{time}</span>
                    <span
                      aria-hidden="true"
                      className={cn('w-[3px] shrink-0 rounded-full bg-secondary', item.ghost && 'border border-dashed border-mcp bg-transparent')}
                      style={!item.ghost && cal?.color ? { backgroundColor: cal.color } : undefined}
                    />
                    <span className="min-w-0 flex-1">
                      <span className={cn('flex min-w-0 items-center gap-1.5 text-[13.5px] font-medium text-primary', item.status === 'cancelled' && 'text-muted line-through')}>
                        <span className="truncate">{item.title}</span>
                        <ItemMarks item={item} />
                        {item.ghost && <Badge tone="mcp">Proposed</Badge>}
                        {item.status === 'tentative' && <Badge>Tentative</Badge>}
                        {item.status === 'cancelled' && <Badge tone="danger">Cancelled</Badge>}
                      </span>
                      <span className="mt-0.5 block truncate text-meta font-normal text-muted">{[item.location, cal?.name].filter(Boolean).join(' · ')}</span>
                    </span>
                  </button>
                </li>
              )
            })}
          </ul>
        </section>
      ))}
    </div>
  )
}
