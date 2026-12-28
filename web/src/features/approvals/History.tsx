import { useQuery } from '@tanstack/react-query'
import { Bot, Cog, ShieldCheck, User } from 'lucide-react'
import { Skeleton } from '@/components/ui/feedback'
import { RelativeTime } from '@/components/ui/time'
import type { HistoryEntry } from '@/lib/api/types'
import { cn } from '@/lib/utils'
import { proposalHistoryQuery } from './queries'

const ACTOR_ICON = { client: Bot, user: User, system: Cog, policy: ShieldCheck }

const ACTIONS: Record<string, string> = {
  created: 'proposed it',
  approved: 'approved it',
  edited: 'edited it',
  edit_approved: 'edited and approved it',
  rejected: 'rejected it',
  applying: 'started applying it',
  waiting: 'is waiting to apply it',
  applied: 'applied it',
  failed: 'could not apply it',
  stale: 'found it stale',
  expired: 'let it expire',
  withdrawn: 'withdrew it',
  retried: 'retried it',
}

function did(e: HistoryEntry) {
  // A person only ends a change as failed by withdrawing one that may have reached the calendar.
  if (e.action === 'failed' && e.actor.kind === 'user') return 'withdrew it; it ended as failed'
  return ACTIONS[e.action] ?? e.action.replaceAll('_', ' ')
}

/** Words worth showing from an entry's details, in this order. */
const DETAILS = ['note', 'reason', 'error', 'event_id'] as const

/** History lists who did what to a proposal, oldest first. */
export function History({ id }: { id: string }) {
  const q = useQuery(proposalHistoryQuery(id))
  if (q.isPending) return <Skeleton className="h-24" />
  if (q.isError) return <p className="text-meta text-danger-fg">The history could not be loaded.</p>
  return (
    <ol className="relative flex flex-col gap-3 pl-6 before:absolute before:top-2 before:bottom-2 before:left-[9px] before:w-px before:bg-default">
      {q.data.map((e, i) => (
        <Entry key={i} e={e} />
      ))}
    </ol>
  )
}

function Entry({ e }: { e: HistoryEntry }) {
  const Icon = ACTOR_ICON[e.actor.kind] ?? Cog
  const details = e.details ?? {}
  return (
    <li className="relative">
      <span className={cn('absolute top-0 -left-6 flex size-[19px] items-center justify-center rounded-full border border-default bg-surface', e.actor.kind === 'client' ? 'text-mcp-fg' : 'text-muted')}>
        <Icon className="size-3" aria-hidden="true" />
      </span>
      <p className="text-[13px] leading-5 text-secondary">
        <span className={cn('font-medium', e.actor.kind === 'client' ? 'text-mcp-fg' : 'text-primary')}>{e.actor.name}</span> {did(e)}
        <span className="text-muted">
          {' · '}
          <RelativeTime value={e.at} />
        </span>
      </p>
      {DETAILS.filter((k) => typeof details[k] === 'string' && details[k]).map((k) => (
        <p key={k} className={cn('mt-0.5 text-meta font-normal break-words', k === 'error' ? 'text-danger-fg' : 'text-muted', k === 'event_id' && 'font-mono')}>
          {String(details[k])}
        </p>
      ))}
    </li>
  )
}
