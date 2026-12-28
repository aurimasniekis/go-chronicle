import * as React from 'react'
import { createFileRoute } from '@tanstack/react-router'
import { useInfiniteQuery, useMutation, useQuery } from '@tanstack/react-query'
import { ScrollText, ShieldCheck } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { Chip } from '@/components/ui/chip'
import { DataTable, type Column } from '@/components/ui/data-table'
import { EmptyState, ErrorState } from '@/components/ui/feedback'
import { NativeSelect } from '@/components/ui/input'
import { Notice } from '@/components/ui/notice'
import { Sheet, SheetContent } from '@/components/ui/sheet'
import { ActionFilter } from '@/features/audit/ActionFilter'
import { AuditDetail } from '@/features/audit/AuditDetail'
import { OutcomeBadge } from '@/features/audit/OutcomeBadge'
import { SettingsPage } from '@/features/settings/SettingsPage'
import { api, errorMessage } from '@/lib/api/client'
import { auditQuery, usersQuery } from '@/lib/api/queries'
import type { AuditEvent } from '@/lib/api/types'
import { formatCount, formatDateTime } from '@/lib/format'
import { requirePermission } from '@/lib/require'
import { useCan } from '@/lib/session'
import { actionFrom, filterName } from '@/lib/utils'

const OUTCOMES = ['success', 'failure', 'denied'] as const
const DAY = 86_400_000
const PERIODS = { day: { label: 'Last 24 hours', ms: DAY }, week: { label: 'Last 7 days', ms: 7 * DAY }, month: { label: 'Last 30 days', ms: 30 * DAY } } as const
type Period = keyof typeof PERIODS

interface AuditSearch {
  action?: string
  outcome?: (typeof OUTCOMES)[number]
  period?: Period
  /** ID of who did it. */
  actor?: string
  /** ID of what it was done to. */
  target?: string
}

const text = (v: unknown) => (typeof v === 'string' && v ? v : undefined)

export const Route = createFileRoute('/_app/settings/audit')({
  validateSearch: (s: Record<string, unknown>): AuditSearch => {
    const out: AuditSearch = {
      action: actionFrom(s.action),
      outcome: OUTCOMES.find((o) => o === s.outcome),
      period: (Object.keys(PERIODS) as Period[]).find((p) => p === s.period),
      actor: text(s.actor),
      target: text(s.target),
    }
    return Object.fromEntries(Object.entries(out).filter(([, v]) => v !== undefined))
  },
  beforeLoad: requirePermission('audit:read'),
  component: Audit,
})

function Audit() {
  const search = Route.useSearch()
  const navigate = Route.useNavigate()
  const set = (patch: AuditSearch) => void navigate({ search: (s) => ({ ...s, ...patch }), replace: true })
  // Fixed when the period is chosen, so paging does not move the start.
  const [start, setStart] = React.useState(() => ({ period: search.period, since: sinceOf(search.period) }))
  if (start.period !== search.period) setStart({ period: search.period, since: sinceOf(search.period) })
  const q = useInfiniteQuery(auditQuery({ action: search.action, outcome: search.outcome, actor_id: search.actor, target_id: search.target, since: start.since }))
  const rows = React.useMemo(() => q.data?.pages.flatMap((p) => p.items ?? []), [q.data])
  // An ID from the address is not shown itself: the chip names what the log has
  // under it, or else the account.
  const users = useQuery({ ...usersQuery, enabled: useCan('users:manage') && !!(search.actor || search.target) })
  const actor = rows?.find((e) => e.actor?.id === search.actor)?.actor
  const target = rows?.find((e) => e.target?.id === search.target)?.target
  const [selected, setSelected] = React.useState<AuditEvent>()
  const verify = useMutation({ mutationFn: () => api.post('/audit-events/verify') })
  const filtered = Object.keys(search).length > 0
  const narrow = (patch: AuditSearch) => {
    setSelected(undefined)
    set(patch)
  }

  const columns = React.useMemo<Column<AuditEvent>[]>(
    () => [
      { id: 'time', header: 'Time', width: '11rem', className: 'tabular xl:whitespace-nowrap', cell: (e) => formatDateTime(e.time) },
      {
        id: 'action',
        header: 'Action',
        cell: (e) => (
          <button type="button" onClick={() => setSelected(e)} className="rounded-xs text-left font-mono text-[12.5px] break-all text-primary hover:underline sm:break-normal xl:whitespace-nowrap">
            {/* Where the column is narrow, a name breaks after a dot, not in the middle of a word. */}
            {e.action.split(/(?<=\.)/).map((part, i) => (
              <React.Fragment key={i}>
                {i > 0 && <wbr />}
                {part}
              </React.Fragment>
            ))}
          </button>
        ),
      },
      { id: 'actor', header: 'Actor', from: 'sm', cell: (e) => e.actor?.name || e.actor?.id || '–' },
      { id: 'target', header: 'Target', from: 'xl', cell: (e) => (e.target?.kind ? `${e.target.kind} ${e.target.name || e.target.id || ''}` : '–') },
      { id: 'ip', header: 'Address', width: '9rem', from: 'xl', cell: (e) => <span className="font-mono text-[12.5px]">{e.meta?.ip ?? '–'}</span> },
      { id: 'outcome', header: 'Outcome', width: '6rem', cell: (e) => <OutcomeBadge outcome={e.outcome} /> },
    ],
    [],
  )

  return (
    <SettingsPage
      title="Audit Logs"
      description="Sign-ins and changes, newest first. Entries are chained, so a later edit or removal can be detected."
      actions={
        <Button onClick={() => verify.mutate()} disabled={verify.isPending}>
          <ShieldCheck aria-hidden="true" /> {verify.isPending ? 'Checking…' : 'Verify'}
        </Button>
      }
    >
      <div className="flex flex-col gap-3">
        {verify.isError && <Notice tone="danger">{errorMessage(verify.error)}</Notice>}
        {verify.data &&
          (verify.data.ok ? (
            <Notice tone="success">The log is intact: {formatCount(verify.data.events)} entries were checked.</Notice>
          ) : (
            <Notice tone="danger">
              The log does not verify{verify.data.broken_at ? ` from entry ${verify.data.broken_at}` : ''}: {verify.data.problem ?? 'the chain is broken'}
            </Notice>
          ))}
        <div role="search" aria-label="Filter the audit log" className="flex flex-wrap items-center gap-2">
          <ActionFilter key={search.action} value={search.action ?? ''} known={[...new Set(rows?.map((e) => e.action))].sort()} onChange={(action) => set({ action })} />
          <NativeSelect aria-label="Outcome" className="w-36 max-sm:flex-1" value={search.outcome ?? ''} onChange={(e) => set({ outcome: OUTCOMES.find((o) => o === e.target.value) })}>
            <option value="">Any outcome</option>
            <option value="success">Success</option>
            <option value="failure">Failure</option>
            <option value="denied">Denied</option>
          </NativeSelect>
          <NativeSelect aria-label="Period" className="w-36 max-sm:flex-1" value={search.period ?? ''} onChange={(e) => set({ period: (e.target.value || undefined) as Period | undefined })}>
            <option value="">Any time</option>
            {Object.entries(PERIODS).map(([k, p]) => (
              <option key={k} value={k}>
                {p.label}
              </option>
            ))}
          </NativeSelect>
          {search.actor && (
            <Chip onRemove={() => set({ actor: undefined })} removeLabel="actor filter">
              Actor {filterName(search.actor, actor, users.data)}
            </Chip>
          )}
          {search.target && (
            <Chip onRemove={() => set({ target: undefined })} removeLabel="target filter">
              Target {filterName(search.target, target, users.data)}
            </Chip>
          )}
          {filtered && (
            <Button variant="ghost" size="sm" onClick={() => void navigate({ search: {}, replace: true })}>
              Clear
            </Button>
          )}
        </div>

        {q.isError && !q.data ? (
          <ErrorState title="The audit log could not be loaded" error={q.error} onRetry={() => void q.refetch()} />
        ) : (
          <DataTable
            label="Audit log"
            columns={columns}
            rows={rows}
            rowId={(e) => String(e.seq)}
            rowHeight={32}
            selectedId={selected && String(selected.seq)}
            onRowClick={setSelected}
            empty={<EmptyState icon={ScrollText} title="No entry matches" description={filtered ? 'Change or clear the filters.' : undefined} />}
          />
        )}
        {q.hasNextPage && (
          <Button className="self-center" onClick={() => void q.fetchNextPage()} disabled={q.isFetchingNextPage}>
            {q.isFetchingNextPage ? 'Loading…' : 'Load older entries'}
          </Button>
        )}
      </div>

      <Sheet open={!!selected} onOpenChange={(o) => !o && setSelected(undefined)}>
        {selected && (
          <SheetContent
            title={<span className="font-mono text-[14px]">{selected.action}</span>}
            width={460}
            footer={
              <>
                {selected.target?.id && <Button onClick={() => narrow({ target: selected.target!.id })}>Same target</Button>}
                {selected.actor?.id && <Button onClick={() => narrow({ actor: selected.actor!.id })}>Same actor</Button>}
              </>
            }
          >
            <AuditDetail event={selected} />
          </SheetContent>
        )}
      </Sheet>
    </SettingsPage>
  )
}

const sinceOf = (p: Period | undefined) => p && new Date(Date.now() - PERIODS[p].ms).toISOString()
