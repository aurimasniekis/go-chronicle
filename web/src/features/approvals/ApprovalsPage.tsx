import * as React from 'react'
import { useQuery } from '@tanstack/react-query'
import { Inbox } from 'lucide-react'
import { PageContainer, PageHeader } from '@/components/shell/PageHeader'
import { Badge } from '@/components/ui/badge'
import { EmptyState, ErrorState, Skeleton } from '@/components/ui/feedback'
import { Notice } from '@/components/ui/notice'
import { Sheet, SheetContent } from '@/components/ui/sheet'
import { useDisplayPrefs } from '@/features/calendar/prefs'
import { calendarsQuery } from '@/lib/api/queries'
import type { Calendar, Proposal } from '@/lib/api/types'
import { useLayoutMode } from '@/lib/platform'
import { useCan } from '@/lib/session'
import { useShortcut } from '@/lib/shortcuts'
import { cn } from '@/lib/utils'
import { useDecision, useSentDecisions, type Decision } from './actions'
import { EditApproveDialog, RejectDialog } from './DecisionDialogs'
import { ProposalDetail, editable } from './ProposalDetail'
import { ProposalList } from './ProposalList'
import { proposalCountsQuery, proposalQuery, proposalsQuery } from './queries'
import { FILTERS, type FilterId } from './status'

export interface ApprovalsSearch {
  status?: FilterId
  proposal?: string
}

/** How long after a decision moved on the next proposal cannot be decided, so a second click or key press does nothing. */
const SETTLE_MS = 600

interface Props {
  search: ApprovalsSearch
  onSearch: (s: ApprovalsSearch, replace?: boolean) => void
}

/** ApprovalsPage is the queue of changes MCP clients proposed, with the one selected beside it. */
export function ApprovalsPage({ search, onSearch }: Props) {
  const layout = useLayoutMode()
  const wide = layout === 'desktop'
  const { prefs } = useDisplayPrefs()
  const canReview = useCan('proposals:review')
  const filter = FILTERS.find((f) => f.id === (search.status ?? 'pending')) ?? FILTERS[0]
  const list = useQuery(proposalsQuery(filter.status))
  const counts = useQuery(proposalCountsQuery)
  const calendars = useQuery(calendarsQuery)
  const byId = React.useMemo(() => new Map<string, Calendar>((calendars.data ?? []).map((c) => [c.id, c])), [calendars.data])
  const items = list.data ?? []

  // On wide screens the first proposal opens by itself, and stays: one that
  // arrives later never takes its place under the pointer.
  const [opened, setOpened] = React.useState<{ filter: FilterId; id: string }>()
  if (wide && !search.proposal && items[0] && opened?.filter !== filter.id) setOpened({ filter: filter.id, id: items[0].id })
  const selectedId = search.proposal ?? (wide && opened?.filter === filter.id ? opened.id : undefined)
  const fallback = items.find((p) => p.id === selectedId)
  const one = useQuery({ ...proposalQuery(selectedId ?? ''), enabled: !!selectedId })
  const selected: Proposal | undefined = one.data?.data ?? fallback
  const etag = one.data?.etag

  // A dialog keeps the proposal and the version it was opened with.
  const [dialog, setDialog] = React.useState<{ kind: 'edit' | 'reject'; proposal: Proposal; etag: string }>()
  const latest = useQuery({ ...proposalQuery(dialog?.proposal.id ?? ''), enabled: !!dialog }).data
  const changed = !!dialog && !!latest && latest.etag !== dialog.etag
  const open = (kind: 'edit' | 'reject') => selected && etag && setDialog({ kind, proposal: selected, etag })
  const { decide, pending } = useDecision()
  const [settling, setSettling] = React.useState(false)
  React.useEffect(() => {
    if (!settling) return
    const t = setTimeout(() => setSettling(false), SETTLE_MS)
    return () => clearTimeout(t)
  }, [settling])
  // The proposal shown while it waited, to say so when someone else ends the wait.
  const [waiting, setWaiting] = React.useState<string>()
  if (selected?.status === 'pending' && waiting !== selected.id) setWaiting(selected.id)
  // A decision this person sent, also before leaving the page and coming back.
  const sentHere = useSentDecisions().filter((s) => s.id === selectedId)
  const deciding = sentHere.some((s) => s.status === 'pending')
  const decidedHere = sentHere.some((s) => s.status !== 'error')
  const decidedElsewhere = !!selected && selected.status !== 'pending' && waiting === selected.id && !pending && !decidedHere
  const select = (p: Proposal | undefined, replace = false) => onSearch({ ...search, proposal: p?.id }, replace)

  // What the page shows now, for a decision that is answered later; nothing once it is left.
  const view = React.useRef<{ filter: FilterId; address: string | undefined; selected: string | undefined }>(undefined)
  React.useLayoutEffect(() => {
    view.current = { filter: filter.id, address: search.proposal, selected: selectedId }
    return () => {
      view.current = undefined
    }
  })

  const settle = async (d: Decision, on: { proposal: Proposal; etag: string }) => {
    const { proposal } = on
    const index = items.findIndex((p) => p.id === proposal.id)
    const url = window.location.href
    const ok = await decide(proposal, on.etag, d)
    if (!ok) return false
    setWaiting((w) => (w === proposal.id ? undefined : w))
    // Deciding moves on to the next proposal that still waits, unless the person has moved since.
    const now = view.current
    const stayed = now?.selected === proposal.id && now.filter === filter.id && now.address === search.proposal && window.location.href === url
    if (stayed && filter.id === 'pending' && d.kind !== 'retry' && d.kind !== 'withdraw') {
      const next = items[index + 1] ?? items[index - 1]
      setOpened(undefined)
      setSettling(true)
      select(next && next.id !== proposal.id ? next : undefined, true)
    }
    return true
  }

  // A second press before the page renders again joins the decision on its way.
  const sending = React.useRef<Promise<boolean>>(undefined)
  const run = (d: Decision, on = selected && etag ? { proposal: selected, etag } : undefined) => {
    if (!on) return Promise.resolve(false)
    sending.current ??= settle(d, on).finally(() => {
      sending.current = undefined
    })
    return sending.current
  }

  const busy = pending || deciding || settling || !etag
  const decidable = !!selected && selected.status === 'pending' && canReview && !busy && !dialog
  const move = (n: number) => {
    const i = items.findIndex((p) => p.id === selectedId)
    const next = items[Math.min(items.length - 1, Math.max(0, i + n))]
    if (next) select(next)
  }
  useShortcut('j', () => move(1), { description: 'Next proposal', scope: 'Approvals' })
  useShortcut('k', () => move(-1), { description: 'Previous proposal', scope: 'Approvals' })
  useShortcut('a', () => void run({ kind: 'approve' }), { description: 'Approve', scope: 'Approvals' }, decidable)
  useShortcut('e', () => open('edit'), { description: 'Edit and approve', scope: 'Approvals' }, decidable && !!selected && editable(selected))
  useShortcut('r', () => open('reject'), { description: 'Reject', scope: 'Approvals' }, decidable)

  const total = (ids: readonly string[]) => (counts.data ? (ids.length ? ids.reduce((n, s) => n + (counts.data[s] ?? 0), 0) : Object.values(counts.data).reduce((a, b) => a + b, 0)) : undefined)
  const visibleFilters = FILTERS.filter((f) => f.id !== 'failed' || (total(f.status) ?? 0) > 0 || filter.id === 'failed')

  const detail = selected && (
    <>
      {/* Always there, so that screen readers announce what appears in it. */}
      <div role="status">
        {decidedElsewhere && (
          <Notice tone="warning" className="mx-5 mb-4 lg:mx-0">
            #{selected.number} no longer waits for a decision: it changed elsewhere while it was shown here.
          </Notice>
        )}
      </div>
      <ProposalDetail
        proposal={selected}
        calendars={byId}
        prefs={prefs}
        canReview={canReview}
        busy={busy}
        onApprove={() => void run({ kind: 'approve' })}
        onEdit={() => open('edit')}
        onReject={() => open('reject')}
        onRetry={() => void run({ kind: 'retry' })}
        onWithdraw={() => void run({ kind: 'withdraw' })}
      />
    </>
  )

  return (
    <PageContainer wide>
      <PageHeader title="Approvals" icon={Inbox} description="Changes MCP clients proposed on calendars that need your approval." />
      <nav aria-label="Filter proposals" className="no-scrollbar mb-4 flex gap-1 overflow-x-auto overflow-y-hidden border-b border-subtle">
        {visibleFilters.map((f) => {
          const n = total(f.status)
          const active = f.id === filter.id
          return (
            <button
              key={f.id}
              type="button"
              aria-current={active ? 'page' : undefined}
              onClick={() => onSearch({ status: f.id === 'pending' ? undefined : f.id })}
              className={cn(
                '-mb-px inline-flex h-9 items-center gap-2 border-b-2 border-transparent px-2 text-[13px] font-medium whitespace-nowrap text-muted transition-colors hover:text-primary',
                active && 'border-accent text-primary',
              )}
            >
              {f.label}
              {n !== undefined && n > 0 && (
                <Badge shape="count" tone={f.id === 'pending' ? 'mcp' : f.id === 'failed' ? 'danger' : 'neutral'}>
                  {n}
                </Badge>
              )}
            </button>
          )
        })}
      </nav>

      {list.isError ? (
        <ErrorState title="Proposals could not be loaded" error={list.error} onRetry={() => void list.refetch()} />
      ) : (
        <div className={cn('flex gap-6', !wide && 'flex-col')}>
          <div className={cn('overflow-hidden rounded-lg border border-subtle bg-surface', wide ? 'sticky top-6 max-h-[calc(100dvh-12rem)] w-[26rem] shrink-0 self-start overflow-y-auto' : 'w-full')}>
            {list.isPending ? (
              <div className="flex flex-col gap-3 p-4">
                {Array.from({ length: 4 }, (_, i) => (
                  <Skeleton key={i} className="h-14" />
                ))}
              </div>
            ) : items.length === 0 ? (
              <EmptyState
                icon={Inbox}
                tone={filter.id === 'pending' ? 'accent' : 'neutral'}
                title={filter.id === 'pending' ? 'Nothing waits for you' : 'No proposals here'}
                description={filter.id === 'pending' ? 'Changes MCP clients propose on calendars that require approval appear here.' : undefined}
              />
            ) : (
              <ProposalList items={items} selected={selectedId} onSelect={(p) => select(p)} calendars={byId} prefs={prefs} showStatus={filter.id !== 'pending'} />
            )}
          </div>
          {wide && (
            <div className="min-w-0 flex-1 pb-8">
              {detail ??
                (selectedId && one.isPending ? (
                  <Skeleton className="h-64" />
                ) : selectedId && one.isError ? (
                  <ErrorState title="The proposal could not be loaded" error={one.error} onRetry={() => void one.refetch()} />
                ) : items.length > 0 ? (
                  <p className="pt-16 text-center text-[13px] text-muted">Choose a proposal.</p>
                ) : null)}
            </div>
          )}
        </div>
      )}

      {!wide && (
        <Sheet open={!!selectedId} onOpenChange={(o) => !o && select(undefined)}>
          <SheetContent title={selected ? `#${selected.number} ${selected.title}` : 'Proposal'} width={560} bare>
            <div className="pt-5">{detail ?? <Skeleton className="h-64" />}</div>
          </SheetContent>
        </Sheet>
      )}

      {dialog?.kind === 'edit' && (
        <EditApproveDialog proposal={dialog.proposal} changed={changed} prefs={prefs} onClose={() => setDialog(undefined)} onSubmit={(patch, note) => run({ kind: 'edit', patch, note }, dialog)} />
      )}
      {dialog?.kind === 'reject' && <RejectDialog proposal={dialog.proposal} changed={changed} onClose={() => setDialog(undefined)} onSubmit={(reason) => run({ kind: 'reject', reason }, dialog)} />}
    </PageContainer>
  )
}
