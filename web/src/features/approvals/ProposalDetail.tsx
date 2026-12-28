import * as React from 'react'
import { Bot, Check, Hourglass, PencilLine, RotateCcw, TriangleAlert, Undo2, X } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { Kbd } from '@/components/ui/kbd'
import { KVList } from '@/components/ui/kv-list'
import { Notice } from '@/components/ui/notice'
import { RelativeTime } from '@/components/ui/time'
import { clockRange, shortDate, type DisplayPrefs } from '@/features/calendar/prefs'
import { plainText } from '@/features/calendar/text'
import { keyAt } from '@/features/calendar/time'
import { CalendarDot } from '@/features/calendars/CalendarDot'
import type { Calendar, CalendarEvent, FieldChange, Proposal } from '@/lib/api/types'
import { cn } from '@/lib/utils'
import { ChangeList } from './ChangeList'
import { DayTimeline } from './DayTimeline'
import { eventTime, when } from './format'
import { History } from './History'
import { OPERATIONS, OperationBadge, STATUSES, StatusBadge } from './status'

interface Props {
  proposal: Proposal
  calendars: Map<string, Calendar>
  prefs: DisplayPrefs
  /** The session may decide. */
  canReview: boolean
  busy: boolean
  onApprove: () => void
  onEdit: () => void
  onReject: () => void
  onRetry: () => void
  onWithdraw: () => void
}

export const editable = (p: Proposal) => p.operation === 'create' || p.operation === 'update'

/** ProposalDetail is everything needed to decide on a proposal, with the decision at the top. */
export function ProposalDetail({ proposal: p, calendars, prefs, canReview, busy, onApprove, onEdit, onReject, onRetry, onWithdraw }: Props) {
  const cal = calendars.get(p.calendar_id)
  const target = p.target_calendar_id ? calendars.get(p.target_calendar_id) : undefined
  const justification = plainText(p.justification)
  const conflicts = p.conflicts ?? []
  const clientEdits = React.useMemo(() => (p.edited && p.client_proposed && p.proposed ? diff(p.client_proposed, p.proposed) : []), [p.edited, p.client_proposed, p.proposed])
  const op = OPERATIONS[p.operation] ?? OPERATIONS.update

  return (
    <article aria-labelledby={`proposal-${p.id}`} className="flex flex-col gap-6">
      <header className="flex flex-col gap-2">
        <div className="flex flex-wrap items-center gap-2">
          <span className="font-mono text-meta text-muted">#{p.number}</span>
          <OperationBadge op={p.operation} />
          <StatusBadge status={p.status} />
          {p.edited && <span className="text-meta text-muted">edited before approval</span>}
        </div>
        <h2 id={`proposal-${p.id}`} className="text-title text-primary break-words">
          {p.title || '(No title)'}
        </h2>
        <div className="flex flex-wrap items-center gap-x-3 gap-y-1 text-[13px] text-secondary">
          <span className="inline-flex min-w-0 max-w-full items-center gap-1.5">
            <CalendarDot color={cal?.color} />
            <span className="min-w-0 truncate">{cal?.name ?? p.calendar}</span>
            <span className="min-w-0 truncate font-mono text-micro text-muted">{p.calendar}</span>
            {target && (
              <>
                <span className="text-muted">→</span>
                <CalendarDot color={target.color} />
                <span className="min-w-0 truncate">{target.name}</span>
              </>
            )}
          </span>
          {p.start_at && <span className="tabular">{when(p, prefs)}</span>}
        </div>
        <div className="flex flex-wrap items-center gap-x-3 gap-y-1 text-meta font-normal text-muted">
          <span className="inline-flex items-center gap-1 font-medium text-mcp-fg">
            <Bot className="size-3.5" aria-hidden="true" />
            {p.requester.name}
          </span>
          <span>
            wants to {op.verb} this <RelativeTime value={p.created_at} />
          </span>
          {p.status === 'pending' && p.expires_at && (
            <span className="inline-flex items-center gap-1 text-warning-fg">
              <Hourglass className="size-3" aria-hidden="true" /> expires <RelativeTime value={p.expires_at} />
            </span>
          )}
        </div>
      </header>

      <Outcome p={p} canReview={canReview} busy={busy} onRetry={onRetry} onWithdraw={onWithdraw} />

      {p.status === 'pending' && canReview && (
        <div className="flex flex-wrap items-center gap-2">
          <Button variant="primary" onClick={onApprove} disabled={busy} aria-keyshortcuts="a">
            <Check aria-hidden="true" /> Approve <Kbd className="ml-1 opacity-70">A</Kbd>
          </Button>
          {editable(p) && (
            <Button onClick={onEdit} disabled={busy} aria-keyshortcuts="e">
              <PencilLine aria-hidden="true" /> Edit &amp; approve <Kbd className="ml-1">E</Kbd>
            </Button>
          )}
          <Button variant="danger" onClick={onReject} disabled={busy} aria-keyshortcuts="r">
            <X aria-hidden="true" /> Reject <Kbd className="ml-1">R</Kbd>
          </Button>
        </div>
      )}

      {justification && (
        <Section title="Why">
          <figure className="rounded-md border-l-2 border-mcp bg-mcp-soft px-3 py-2">
            <blockquote className="text-[13px] leading-5 break-words whitespace-pre-wrap text-primary">{justification}</blockquote>
            <figcaption className="mt-1 text-meta font-normal text-muted">
              Written by <span className="text-mcp-fg">{p.requester.name}</span>, not checked by Chronicle
            </figcaption>
          </figure>
        </Section>
      )}

      {conflicts.length > 0 && (
        <Section title={`Conflicts (${conflicts.length})`}>
          <ul className="divide-y divide-subtle overflow-hidden rounded-md border border-danger/30">
            {conflicts.map((c) => {
              const cc = calendars.get(c.calendar_id)
              const s = Date.parse(c.start_at)
              return (
                <li key={c.ref} className="flex items-center gap-2.5 bg-danger-soft px-3 py-2 text-[13px] md:flex-wrap">
                  <TriangleAlert className="size-3.5 shrink-0 text-danger-fg" aria-hidden="true" />
                  <CalendarDot color={cc?.color} />
                  {/* From md the title wraps, and the time moves to its own line before the title gets narrow. */}
                  <span className="min-w-0 flex-1 truncate text-primary md:min-w-40 md:break-words md:whitespace-normal">{c.private ? 'Busy' : c.title}</span>
                  <span className="shrink-0 text-meta text-secondary tabular md:ml-auto">
                    {shortDate(keyAt(s, prefs.timeZone))} · {clockRange(s, Date.parse(c.end_at), prefs)}
                  </span>
                </li>
              )
            })}
          </ul>
        </Section>
      )}

      <Section title={p.operation === 'create' ? 'New event' : 'Changes'}>
        {p.operation === 'delete' && p.original ? <EventCard label="Would be deleted" event={p.original} prefs={prefs} /> : <ChangeList changes={p.changes ?? []} prefs={prefs} create={p.operation === 'create'} />}
      </Section>

      {clientEdits.length > 0 && (
        <Section title="Changed before approval" description={`What ${p.requester.name} proposed, and what was approved instead.`}>
          <ChangeList changes={clientEdits} prefs={prefs} create={false} />
        </Section>
      )}

      {p.start_at && !p.all_day && (
        <Section title="That day">
          <DayTimeline proposal={p} calendars={calendars} prefs={prefs} />
        </Section>
      )}

      <Section title="Details">
        <KVList
          labelWidth="10rem"
          items={[
            { label: 'Invitations', value: p.send_updates === 'none' ? 'Nobody is e-mailed' : p.send_updates === 'all' ? 'All attendees are e-mailed' : 'Attendees outside your domain are e-mailed' },
            !!p.scope && { label: 'Recurring series', value: { this_occurrence: 'This occurrence only', this_and_future: 'This and following occurrences', entire_series: 'The whole series' }[p.scope] },
            { label: "Client's access", value: p.effective_access.replaceAll('_', ' ') },
            !!p.decided_at && { label: 'Decided', value: <RelativeTime value={p.decided_at} /> },
            !!p.decided_by && { label: 'Decided by', value: p.decided_by },
            !!p.result_event_id && { label: 'Event', value: p.result_event_id, mono: true },
          ]}
        />
      </Section>

      <Section title="History">
        <History id={p.id} />
      </Section>
    </article>
  )
}

function Outcome({ p, canReview, busy, onRetry, onWithdraw }: { p: Proposal; canReview: boolean; busy: boolean; onRetry: () => void; onWithdraw: () => void }) {
  const s = STATUSES[p.status]
  // Why it waits for a person.
  if (p.status === 'pending') return p.decision_reason ? <Notice tone="neutral" className="break-words">{p.decision_reason}</Notice> : null
  // An applied change with a message is one that needs a look.
  const tone = p.status === 'applied' && !p.last_error ? 'success' : p.status === 'failed' ? 'danger' : p.status === 'stale' || p.status === 'applied' ? 'warning' : 'neutral'
  return (
    <Notice tone={tone} className="flex flex-wrap items-start justify-between gap-3">
      <div className="min-w-0">
        <p className="font-medium">{p.waiting ? 'Approved; waits before it is written.' : (s?.description ?? p.status)}</p>
        {p.decision_reason && <p className="break-words opacity-90">{p.decision_reason}</p>}
        {p.last_error && <p className="break-words opacity-90">{p.last_error}</p>}
      </div>
      {p.status === 'failed' && canReview && (
        <Button size="sm" onClick={onRetry} disabled={busy}>
          <RotateCcw aria-hidden="true" /> Retry
        </Button>
      )}
      {p.waiting && canReview && (
        <Button size="sm" onClick={onWithdraw} disabled={busy}>
          <Undo2 aria-hidden="true" /> Withdraw
        </Button>
      )}
    </Notice>
  )
}

function Section({ title, description, children }: { title: string; description?: string; children: React.ReactNode }) {
  const id = React.useId()
  return (
    <section aria-labelledby={id}>
      <h3 id={id} className="mb-2 text-section text-primary">
        {title}
      </h3>
      {description && <p className="-mt-1.5 mb-2 text-meta font-normal text-muted">{description}</p>}
      {children}
    </section>
  )
}

function EventCard({ label, event, prefs }: { label: string; event: CalendarEvent; prefs: DisplayPrefs }) {
  return (
    <div className={cn('rounded-md border border-subtle bg-canvas px-3 py-2.5 text-[13px]')}>
      <p className="text-micro text-muted uppercase">{label}</p>
      <p className="mt-1 font-medium text-primary line-through decoration-danger-fg/60">{event.title || '(No title)'}</p>
      <p className="text-secondary">
        {eventTime(event.start, prefs)} – {eventTime(event.end, prefs)}
      </p>
      {event.location && <p className="text-muted">{event.location}</p>}
    </div>
  )
}

const COMPARED = ['title', 'start', 'end', 'location', 'description', 'visibility', 'transparency'] as const

/** diff lists the fields in which two versions of an event differ. */
function diff(a: CalendarEvent, b: CalendarEvent): FieldChange[] {
  return COMPARED.filter((f) => JSON.stringify(a[f] ?? '') !== JSON.stringify(b[f] ?? '')).map((f) => ({ field: f, before: a[f], after: b[f] }))
}
