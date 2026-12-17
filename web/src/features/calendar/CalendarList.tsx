import { Link } from '@tanstack/react-router'
import { Check, Settings2 } from 'lucide-react'
import { Checkbox as C } from 'radix-ui'
import { Skeleton } from '@/components/ui/feedback'
import type { Calendar } from '@/lib/api/types'
import { cn } from '@/lib/utils'
import { setCalendarShown, setCalendarsShown } from './store'

interface Props {
  calendars: Calendar[] | undefined
  hidden: string[]
}

/** CalendarList shows the calendars by account, each with a box to show or hide it here. */
export function CalendarList({ calendars, hidden }: Props) {
  if (!calendars)
    return (
      <div className="flex flex-col gap-2 px-1.5" aria-hidden="true">
        <Skeleton className="h-3 w-24" />
        <Skeleton className="h-4 w-36" />
        <Skeleton className="h-4 w-32" />
      </div>
    )
  const accounts = new Map<string, { name: string; items: Calendar[] }>()
  for (const c of calendars) {
    const a = accounts.get(c.account_id) ?? { name: c.account_name, items: [] }
    a.items.push(c)
    accounts.set(c.account_id, a)
  }
  if (accounts.size === 0)
    return (
      <p className="px-1.5 text-meta font-normal text-muted">
        No calendars yet. <Link to="/calendars">Connect an account</Link>
      </p>
    )
  return (
    <div className="flex flex-col gap-4">
      {[...accounts.entries()].map(([id, a]) => {
        const ids = a.items.map((c) => c.id)
        const allShown = ids.every((x) => !hidden.includes(x))
        return (
          <section key={id} aria-label={a.name}>
            <div className="mb-1 flex items-center justify-between gap-2 px-1.5">
              <h3 className="truncate text-micro text-muted uppercase">{a.name}</h3>
              <button type="button" onClick={() => setCalendarsShown(ids, !allShown)} className="shrink-0 rounded-xs text-micro text-muted hover:text-primary">
                {allShown ? 'Hide all' : 'Show all'}
              </button>
            </div>
            <ul className="flex flex-col">
              {a.items.map((c) => (
                <CalendarRow key={c.id} cal={c} shown={!hidden.includes(c.id)} />
              ))}
            </ul>
          </section>
        )
      })}
      <Link to="/calendars" className="inline-flex items-center gap-1.5 px-1.5 text-meta text-muted hover:text-primary">
        <Settings2 className="size-3.5" aria-hidden="true" /> Manage calendars
      </Link>
    </div>
  )
}

function CalendarRow({ cal, shown }: { cal: Calendar; shown: boolean }) {
  const id = `cal-${cal.id}`
  const off = !cal.sync_enabled || cal.sync.status === 'disabled'
  return (
    <li className="group flex h-8 items-center gap-2.5 rounded-md px-1.5 hover:bg-surface-hover">
      {/* The box takes the calendar's colour, which is data. */}
      <C.Root
        id={id}
        checked={shown}
        onCheckedChange={(v) => setCalendarShown(cal.id, v === true)}
        className="peer relative flex size-4 shrink-0 items-center justify-center rounded-xs border-2 border-secondary text-on-accent transition-colors duration-150 ease-standard pointer-coarse:before:absolute pointer-coarse:before:-inset-3.5 pointer-coarse:before:content-['']"
        style={cal.color ? { borderColor: cal.color, backgroundColor: shown ? cal.color : 'transparent' } : undefined}
      >
        <C.Indicator>
          <Check className="size-3" strokeWidth={3} aria-hidden="true" />
        </C.Indicator>
      </C.Root>
      <label htmlFor={id} className={cn('min-w-0 flex-1 cursor-pointer truncate text-[13px]', shown ? 'text-primary' : 'text-muted')}>
        {cal.name}
      </label>
      {off && <span className="shrink-0 text-micro text-muted">not synced</span>}
      {!off && cal.sync.status === 'error' && <span role="img" aria-label={`Synchronization failed: ${cal.sync.last_error || 'unknown error'}`} title={cal.sync.last_error || 'Synchronization failed'} className="size-1.5 shrink-0 rounded-full bg-danger" />}
    </li>
  )
}
