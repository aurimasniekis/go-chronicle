import * as React from 'react'
import type { Calendar } from '@/lib/api/types'
import { cn } from '@/lib/utils'
import { ItemMarks, itemClass, itemStyle } from './EventChip'
import { layoutBars, layoutDay } from './layout'
import { covers, type CalendarItem } from './model'
import { clock, clockRange, hourLabel, isWorkingDay, longDate, weekdayShort, zoneLabel, type DisplayPrefs } from './prefs'
import { DAY_MINUTES, addDays, dayStart, daysBetween, keyAt, minuteOfDay, parseKey, type DateKey } from './time'
import { useNow } from './useNow'

/** Height of an hour, and the least an event is drawn at, in pixels. */
const HOUR = 52
const MIN_BLOCK = 20
const px = (minutes: number) => (minutes / 60) * HOUR

interface Props {
  days: DateKey[]
  items: CalendarItem[]
  calendars: Map<string, Calendar>
  prefs: DisplayPrefs
  onOpen: (item: CalendarItem) => void
  selected?: string
  /** Fetching another range: the old events are shown dimmed. */
  busy?: boolean
}

/** WeekView is the time grid: all-day events in a lane on top, timed ones by the hour, side by side where they overlap. */
export function WeekView({ days, items, calendars, prefs, onOpen, selected, busy }: Props) {
  const now = useNow()
  const today = keyAt(now, prefs.timeZone)
  const scroller = React.useRef<HTMLDivElement>(null)
  const tz = prefs.timeZone
  const first = days[0]!
  const after = addDays(days.at(-1)!, 1)

  // Open at the working day, once the zone and hours are known.
  const workStart = prefs.dayStart
  React.useLayoutEffect(() => {
    if (scroller.current) scroller.current.scrollTop = Math.max(0, px(workStart - 45))
  }, [workStart])

  const bars = React.useMemo(() => {
    const all = items.filter((i) => i.allDay && i.endDate! > first && i.startDate! < after)
    const placed = all.map((i) => ({ id: i.key, start: Math.max(0, daysBetween(first, i.startDate!)), end: Math.min(days.length, daysBetween(first, i.endDate!)) }))
    const { rows, count } = layoutBars(placed)
    return { list: all.map((item, n) => ({ item, ...placed[n]!, row: rows.get(item.key)! })), count }
  }, [items, first, after, days.length])

  const columns = React.useMemo(
    () =>
      days.map((day) => {
        const from = dayStart(day, tz)
        const to = dayStart(addDays(day, 1), tz)
        const timed = items.filter((i) => !i.allDay && covers(i, day, from, to))
        const spans = timed.map((i) => ({
          id: i.key,
          start: i.startAt <= from ? 0 : minuteOfDay(i.startAt, tz),
          end: i.endAt >= to ? DAY_MINUTES : Math.max(minuteOfDay(i.endAt, tz), i.startAt <= from ? 0 : minuteOfDay(i.startAt, tz)),
        }))
        const placed = layoutDay(spans, (MIN_BLOCK / HOUR) * 60)
        const byKey = new Map(timed.map((i) => [i.key, i]))
        return { day, blocks: placed.map((p) => ({ ...p, item: byKey.get(p.id)! })) }
      }),
    [days, items, tz],
  )

  const grid = { gridTemplateColumns: `3.5rem repeat(${days.length}, minmax(0, 1fr))` }

  return (
    <div className="flex min-h-0 flex-1 flex-col overflow-x-auto rounded-lg border border-subtle bg-surface">
      <div className={cn('flex min-h-0 min-w-[44rem] flex-1 flex-col transition-opacity', busy && 'opacity-60')}>
        {/* Day headers. Every row keeps the gutter of the hours' scrollbar,
            so the columns line up with the grid below. */}
        <div className="grid shrink-0 border-b border-subtle overflow-hidden [scrollbar-gutter:stable]" style={grid}>
          <div className="flex items-end justify-end px-1.5 pb-1.5 text-[10px] text-muted" title={tz}>
            {zoneLabel(now, tz)}
          </div>
          {days.map((d) => (
            <div key={d} className={cn('border-l border-subtle px-2 pt-2 pb-1.5', !isWorkingDay(d, prefs) && 'bg-canvas/40')}>
              <div className="flex items-baseline gap-1.5" aria-label={longDate(d)}>
                <span className={cn('text-micro uppercase', d === today ? 'text-accent-fg' : 'text-muted')}>{weekdayShort(d)}</span>
                <span
                  className={cn(
                    'inline-flex h-6 min-w-6 items-center justify-center rounded-full px-1 text-[15px] font-semibold tabular',
                    d === today ? 'bg-accent-solid text-on-accent' : d < today ? 'text-secondary' : 'text-primary',
                  )}
                >
                  {parseKey(d).d}
                </span>
              </div>
            </div>
          ))}
        </div>

        {/* All-day lane */}
        <div className="grid shrink-0 border-b border-subtle overflow-hidden [scrollbar-gutter:stable]" style={grid}>
          <div className="px-1.5 py-1 text-right text-[10px] leading-5 text-muted">All day</div>
          <div className="relative grid gap-y-0.5 py-1" style={{ gridColumn: `2 / span ${days.length}`, gridTemplateColumns: `repeat(${days.length}, minmax(0, 1fr))`, gridAutoRows: '20px', minHeight: 28 }}>
            {days.map((d, i) => (
              <div key={d} aria-hidden="true" className={cn('absolute inset-y-0 border-l border-subtle', !isWorkingDay(d, prefs) && 'bg-canvas/40')} style={{ left: `${(i / days.length) * 100}%`, width: `${100 / days.length}%` }} />
            ))}
            {bars.list.map(({ item, start, end, row }) => {
              const cal = calendars.get(item.calendarId)
              return (
                <button
                  key={item.key}
                  type="button"
                  onClick={() => onOpen(item)}
                  aria-label={`${item.title}, all day, ${cal?.name ?? ''}`}
                  style={{ gridColumn: `${start + 1} / ${end + 1}`, gridRow: row + 1, ...itemStyle(item, cal) }}
                  className={cn('relative z-[1] mx-1 flex min-w-0 items-center gap-1 rounded-[4px] px-1.5 text-[11.5px] leading-5 font-medium', itemClass(item, item.key === selected))}
                >
                  <span className="truncate">{item.title}</span>
                  <ItemMarks item={item} />
                </button>
              )
            })}
          </div>
        </div>

        {/* Hours */}
        {/* A scrolling region must be reachable by keyboard (WCAG 2.1.1), so it takes focus. */}
        {/* eslint-disable-next-line jsx-a11y/no-noninteractive-tabindex */}
        <div ref={scroller} role="region" aria-label="Hours of the week" tabIndex={0} className="relative min-h-0 flex-1 overflow-y-auto overscroll-contain [scrollbar-gutter:stable] outline-none focus-visible:ring-2 focus-visible:ring-accent/40">
          <div className="grid" style={{ ...grid, height: px(DAY_MINUTES) }}>
            <div className="relative" aria-hidden="true">
              {Array.from({ length: 23 }, (_, i) => i + 1).map((h) => (
                <span key={h} className="absolute right-1.5 -translate-y-1/2 text-[10.5px] text-muted tabular" style={{ top: px(h * 60) }}>
                  {hourLabel(h, prefs)}
                </span>
              ))}
            </div>
            {columns.map(({ day, blocks }) => (
              <DayColumn key={day} day={day} blocks={blocks} calendars={calendars} prefs={prefs} today={day === today} now={now} onOpen={onOpen} selected={selected} />
            ))}
          </div>
        </div>
      </div>
    </div>
  )
}

interface Block {
  item: CalendarItem
  start: number
  end: number
  column: number
  columns: number
  span: number
}

function DayColumn({
  day,
  blocks,
  calendars,
  prefs,
  today,
  now,
  onOpen,
  selected,
}: {
  day: DateKey
  blocks: Block[]
  calendars: Map<string, Calendar>
  prefs: DisplayPrefs
  today: boolean
  now: number
  onOpen: (i: CalendarItem) => void
  selected?: string
}) {
  const working = isWorkingDay(day, prefs)
  return (
    <div
      role="group"
      aria-label={longDate(day)}
      className="relative border-l border-subtle"
      style={{ backgroundImage: 'linear-gradient(to bottom, var(--border-subtle) 1px, transparent 1px)', backgroundSize: `100% ${HOUR}px` }}
    >
      {/* Outside working hours */}
      {working ? (
        <>
          <div aria-hidden="true" className="absolute inset-x-0 top-0 bg-canvas/40" style={{ height: px(prefs.dayStart) }} />
          <div aria-hidden="true" className="absolute inset-x-0 bottom-0 bg-canvas/40" style={{ top: px(prefs.dayEnd) }} />
        </>
      ) : (
        <div aria-hidden="true" className="absolute inset-0 bg-canvas/40" />
      )}
      {blocks.map((b) => (
        <EventBlock key={b.item.key} block={b} cal={calendars.get(b.item.calendarId)} prefs={prefs} onOpen={onOpen} selected={b.item.key === selected} />
      ))}
      {today && <NowLine minute={minuteOfDay(now, prefs.timeZone)} />}
    </div>
  )
}

function EventBlock({ block: b, cal, prefs, onOpen, selected }: { block: Block; cal: Calendar | undefined; prefs: DisplayPrefs; onOpen: (i: CalendarItem) => void; selected: boolean }) {
  const { item } = b
  const height = Math.max(px(b.end - b.start), MIN_BLOCK) - 2
  const short = height < 34
  const time = clockRange(item.startAt, item.endAt, prefs)
  return (
    <button
      type="button"
      onClick={() => onOpen(item)}
      aria-label={`${item.title}, ${time}, ${cal?.name ?? ''}${item.ghost ? ', proposed' : ''}`}
      style={{
        top: px(b.start) + 1,
        height,
        left: `calc(${(b.column / b.columns) * 100}% + 2px)`,
        width: `calc(${(b.span / b.columns) * 100}% - 4px)`,
        ...itemStyle(item, cal),
      }}
      className={cn('absolute z-[1] overflow-hidden rounded-[5px] px-1.5 text-[11.5px] leading-[14px] hover:z-10 focus-visible:z-20', short ? 'py-px' : 'py-1', itemClass(item, selected), selected && 'z-10')}
    >
      {short ? (
        <span className="flex min-w-0 items-center gap-1">
          <span className="truncate font-medium">{item.title}</span>
          <span className="shrink-0 text-secondary tabular">{clock(item.startAt, prefs)}</span>
          <ItemMarks item={item} />
        </span>
      ) : (
        <>
          <span className="flex min-w-0 items-start gap-1">
            <span className="line-clamp-2 font-medium break-words">{item.title}</span>
            <ItemMarks item={item} className="mt-px" />
          </span>
          <span className="block truncate text-secondary tabular">{time}</span>
          {height > 60 && item.location && <span className="block truncate text-muted">{item.location}</span>}
          {item.ghost && height > 48 && <span className="mt-0.5 block truncate text-[10.5px] font-medium text-mcp-fg">Proposed{item.ghost.client ? ` by ${item.ghost.client}` : ''}</span>}
        </>
      )}
    </button>
  )
}

function NowLine({ minute }: { minute: number }) {
  return (
    <div aria-hidden="true" className="pointer-events-none absolute inset-x-0 z-[15] flex items-center" style={{ top: px(minute) - 1 }}>
      <span className="-ml-1 size-2 rounded-full bg-danger" />
      <span className="h-0.5 flex-1 bg-danger" />
    </div>
  )
}
