import * as React from 'react'
import { Bot, Hourglass, TriangleAlert } from 'lucide-react'
import { RelativeTime } from '@/components/ui/time'
import type { DisplayPrefs } from '@/features/calendar/prefs'
import { CalendarDot } from '@/features/calendars/CalendarDot'
import type { Calendar, Proposal } from '@/lib/api/types'
import { cn } from '@/lib/utils'
import { when } from './format'
import { OperationBadge, StatusBadge } from './status'

interface Props {
  items: Proposal[]
  selected?: string
  onSelect: (p: Proposal) => void
  calendars: Map<string, Calendar>
  prefs: DisplayPrefs
  showStatus: boolean
}

/** ProposalList is the queue: one row per proposal, newest first. Up and down arrows move between rows. */
export function ProposalList({ items, selected, onSelect, calendars, prefs, showStatus }: Props) {
  const list = React.useRef<HTMLUListElement>(null)
  const onKey = (e: React.KeyboardEvent, i: number) => {
    const next = e.key === 'ArrowDown' ? i + 1 : e.key === 'ArrowUp' ? i - 1 : -1
    if (next < 0 || next >= items.length) return
    e.preventDefault()
    onSelect(items[next]!)
    list.current?.querySelectorAll<HTMLButtonElement>('button[data-row]')[next]?.focus()
  }
  return (
    <ul ref={list} aria-label="Proposals" className="divide-y divide-subtle">
      {items.map((p, i) => {
        const cal = calendars.get(p.calendar_id)
        const conflicts = p.conflicts?.length ?? 0
        const active = p.id === selected
        return (
          <li key={p.id}>
            <button
              type="button"
              data-row=""
              aria-current={active || undefined}
              onClick={() => onSelect(p)}
              onKeyDown={(e) => onKey(e, i)}
              className={cn(
                'relative flex w-full flex-col gap-1 px-4 py-3 text-left transition-colors duration-150 ease-standard hover:bg-surface-hover focus-visible:bg-surface-hover focus-visible:outline-none',
                active && 'bg-accent-soft hover:bg-accent-soft before:absolute before:inset-y-0 before:left-0 before:w-0.5 before:bg-accent',
              )}
            >
              <span className="flex min-w-0 items-center gap-2">
                <span className="shrink-0 font-mono text-micro text-muted">#{p.number}</span>
                <OperationBadge op={p.operation} />
                <span className="min-w-0 flex-1 truncate text-[13.5px] font-medium text-primary">{p.title || '(No title)'}</span>
                <span className="shrink-0 text-micro text-muted">
                  <RelativeTime value={p.created_at} />
                </span>
              </span>
              <span className="flex min-w-0 items-center gap-1.5 text-meta font-normal text-secondary">
                <CalendarDot color={cal?.color} className="size-2" />
                <span className="min-w-0 truncate font-mono text-micro">{p.calendar}</span>
                {p.start_at && (
                  <>
                    <span aria-hidden="true" className="text-muted">
                      ·
                    </span>
                    <span className="truncate tabular">{when(p, prefs)}</span>
                  </>
                )}
              </span>
              <span className="flex min-w-0 flex-wrap items-center gap-x-3 gap-y-1 text-micro">
                <span className="inline-flex items-center gap-1 text-mcp-fg">
                  <Bot className="size-3" aria-hidden="true" /> {p.requester.name}
                </span>
                {conflicts > 0 && (
                  <span className="inline-flex items-center gap-1 text-danger-fg">
                    <TriangleAlert className="size-3" aria-hidden="true" /> {conflicts} {conflicts === 1 ? 'conflict' : 'conflicts'}
                  </span>
                )}
                {p.status === 'pending' && p.expires_at && (
                  <span className="inline-flex items-center gap-1 text-warning-fg">
                    <Hourglass className="size-3" aria-hidden="true" /> <RelativeTime value={p.expires_at} />
                  </span>
                )}
                {showStatus && <StatusBadge status={p.status} />}
              </span>
            </button>
          </li>
        )
      })}
    </ul>
  )
}
