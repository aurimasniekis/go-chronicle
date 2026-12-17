import * as React from 'react'
import { ChevronLeft, ChevronRight } from 'lucide-react'
import { IconButton } from '@/components/ui/button'
import { cn } from '@/lib/utils'
import { days, longDate, monthTitle, weekdayShort } from './prefs'
import { addDays, addMonths, parseKey, startOfMonth, startOfWeek, type DateKey, type WeekStart } from './time'

interface Props {
  /** The day picked; its month is shown until the arrows move it. */
  value: DateKey
  today: DateKey
  weekStart: WeekStart
  /** Days of the main view, marked in the month. */
  range: [DateKey, DateKey]
  onPick: (day: DateKey) => void
}

/** MiniMonth is a small month to jump to a day. Arrow keys move between days; one day at a time is in the tab order. */
export function MiniMonth({ value, today, weekStart, range, onPick }: Props) {
  const [month, setMonth] = React.useState(() => startOfMonth(value))
  const [focus, setFocus] = React.useState(value)
  const grid = React.useRef<HTMLDivElement>(null)
  const moved = React.useRef(false)

  // Follow the main view when it moves to another month.
  React.useEffect(() => {
    setMonth(startOfMonth(value))
    setFocus(value)
  }, [value])

  React.useEffect(() => {
    if (!moved.current) return
    moved.current = false
    grid.current?.querySelector<HTMLButtonElement>(`[data-day="${focus}"]`)?.focus()
  }, [focus])

  const first = startOfWeek(month, weekStart)
  const cells = days(first, 42)
  const { m } = parseKey(month)
  const go = (day: DateKey) => {
    moved.current = true
    setFocus(day)
    if (startOfMonth(day) !== month) setMonth(startOfMonth(day))
  }
  const onKey = (e: React.KeyboardEvent) => {
    const step = { ArrowLeft: -1, ArrowRight: 1, ArrowUp: -7, ArrowDown: 7 }[e.key]
    if (step) {
      e.preventDefault()
      go(addDays(focus, step))
    } else if (e.key === 'PageUp' || e.key === 'PageDown') {
      e.preventDefault()
      go(addMonths(focus, e.key === 'PageUp' ? -1 : 1))
    }
  }

  return (
    <div className="select-none">
      <div className="mb-1 flex items-center justify-between pl-1.5">
        <span className="text-[13px] font-semibold text-primary" aria-live="polite">
          {monthTitle(month)}
        </span>
        <div className="flex">
          <IconButton label="Previous month" icon={<ChevronLeft />} size="icon-sm" onClick={() => setMonth(addMonths(month, -1))} />
          <IconButton label="Next month" icon={<ChevronRight />} size="icon-sm" onClick={() => setMonth(addMonths(month, 1))} />
        </div>
      </div>
      <div className="grid grid-cols-7 text-center" aria-hidden="true">
        {cells.slice(0, 7).map((d) => (
          <span key={d} className="py-1 text-[10px] font-medium text-muted">
            {weekdayShort(d).slice(0, 2)}
          </span>
        ))}
      </div>
      <div ref={grid} role="group" aria-label={`Days of ${monthTitle(month)}`} className="grid grid-cols-7 gap-y-0.5">
        {cells.map((d) => {
          const inMonth = parseKey(d).m === m
          const inRange = d >= range[0] && d <= range[1]
          const tabbable = cells.includes(focus) ? d === focus : d === startOfMonth(month)
          return (
            <button
              key={d}
              type="button"
              data-day={d}
              tabIndex={tabbable ? 0 : -1}
              aria-label={longDate(d)}
              aria-current={d === today ? 'date' : undefined}
              aria-pressed={d === value}
              onClick={() => onPick(d)}
              onFocus={() => setFocus(d)}
              onKeyDown={onKey}
              className={cn(
                'mx-auto flex size-7 items-center justify-center rounded-md text-[12px] tabular transition-colors duration-150 ease-standard hover:bg-surface-hover',
                inMonth ? 'text-secondary' : 'text-muted/60',
                inRange && 'bg-surface-hover text-primary',
                d === today && 'font-semibold text-accent-fg',
                d === value && 'bg-accent-solid text-on-accent hover:bg-accent-solid-hover',
              )}
            >
              {parseKey(d).d}
            </button>
          )
        })}
      </div>
    </div>
  )
}
