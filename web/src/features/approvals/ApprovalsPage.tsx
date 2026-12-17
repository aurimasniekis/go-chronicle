import * as React from 'react'
import { useQuery } from '@tanstack/react-query'
import { Inbox } from 'lucide-react'
import { PageContainer, PageHeader } from '@/components/shell/PageHeader'
import { Badge } from '@/components/ui/badge'
import { EmptyState, ErrorState, Skeleton } from '@/components/ui/feedback'
import { Sheet, SheetContent } from '@/components/ui/sheet'
import { useDisplayPrefs } from '@/features/calendar/prefs'
import { calendarsQuery } from '@/lib/api/queries'
import type { Calendar, Proposal } from '@/lib/api/types'
import { useLayoutMode } from '@/lib/platform'
import { useCan } from '@/lib/session'
import { useShortcut } from '@/lib/shortcuts'
import { cn } from '@/lib/utils'
import { useDecision, type Decision } from './actions'
import { EditApproveDialog, RejectDialog } from './DecisionDialogs'
import { ProposalDetail, editable } from './ProposalDetail'
import { ProposalList } from './ProposalList'
import { proposalCountsQuery, proposalQuery, proposalsQuery } from './queries'
import { FILTERS, type FilterId } from './status'

export interface ApprovalsSearch {
  status?: FilterId
  proposal?: string
}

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

  // On wide screens the first proposal opens by itself.
  const selectedId = search.proposal ?? (wide ? items[0]?.id : undefined)
  const fallback = items.find((p) => p.id === selectedId)
  const one = useQuery({ ...proposalQuery(selectedId ?? ''), enabled: !!selectedId })
  const selected: Proposal | undefined = one.data?.data ?? fallback
  const etag = one.data?.etag

  const [dialog, setDialog] = React.useState<'edit' | 'reject'>()
  const { decide, pending } = useDecision()
  const select = (p: Proposal | undefined, replace = false) => onSearch({ ...search, proposal: p?.id }, replace)

  const run = async (d: Decision) => {
    if (!selected || !etag) return false
    const index = items.findIndex((p) => p.id === selected.id)
    const ok = await decide(selected, etag, d)
    // Deciding moves on to the next proposal that still waits.
    if (ok && filter.id === 'pending' && d.kind !== 'retry') {
      const next = items[index + 1] ?? items[index - 1]
      select(next && next.id !== selected.id ? next : undefined, true)
    }
    return ok
  }

  const decidable = !!selected && selected.status === 'pending' && canReview && !!etag && !pending && !dialog
  const move = (n: number) => {
    const i = items.findIndex((p) => p.id === selectedId)
    const next = items[Math.min(items.length - 1, Math.max(0, i + n))]
    if (next) select(next)
  }
  useShortcut('j', () => move(1), { description: 'Next proposal', scope: 'Approvals' })
  useShortcut('k', () => move(-1), { description: 'Previous proposal', scope: 'Approvals' })
  useShortcut('a', () => void run({ kind: 'approve' }), { description: 'Approve', scope: 'Approvals' }, decidable)
  useShortcut('e', () => setDialog('edit'), { description: 'Edit and approve', scope: 'Approvals' }, decidable && !!selected && editable(selected))
  useShortcut('r', () => setDialog('reject'), { description: 'Reject', scope: 'Approvals' }, decidable)

  const total = (ids: readonly string[]) => (counts.data ? (ids.length ? ids.reduce((n, s) => n + (counts.data[s] ?? 0), 0) : Object.values(counts.data).reduce((a, b) => a + b, 0)) : undefined)
  const visibleFilters = FILTERS.filter((f) => f.id !== 'failed' || (total(f.status) ?? 0) > 0 || filter.id === 'failed')

  const detail = selected && (
    <ProposalDetail
      proposal={selected}
      calendars={byId}
      prefs={prefs}
      canReview={canReview}
      busy={pending || !etag}
      onApprove={() => void run({ kind: 'approve' })}
      onEdit={() => setDialog('edit')}
      onReject={() => setDialog('reject')}
      onRetry={() => void run({ kind: 'retry' })}
    />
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

      {selected && dialog === 'edit' && (
        <EditApproveDialog proposal={selected} prefs={prefs} onClose={() => setDialog(undefined)} onSubmit={(patch, note) => run({ kind: 'edit', patch, note })} />
      )}
      {selected && dialog === 'reject' && <RejectDialog proposal={selected} onClose={() => setDialog(undefined)} onSubmit={(reason) => run({ kind: 'reject', reason })} />}
    </PageContainer>
  )
}
