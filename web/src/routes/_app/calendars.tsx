import * as React from 'react'
import { createFileRoute, useNavigate } from '@tanstack/react-router'
import { useQuery } from '@tanstack/react-query'
import { CalendarCog, RefreshCw } from 'lucide-react'
import { PageContainer, PageHeader } from '@/components/shell/PageHeader'
import { Button } from '@/components/ui/button'
import { EmptyState, ErrorState } from '@/components/ui/feedback'
import { AccountCard, AccountCardSkeleton } from '@/features/calendars/AccountCard'
import { CalendarSheet } from '@/features/calendars/CalendarSheet'
import { ConnectAccount, reportGoogle } from '@/features/calendars/ConnectAccount'
import { api } from '@/lib/api/client'
import { accountsQuery, calendarsQuery } from '@/lib/api/queries'
import type { Calendar } from '@/lib/api/types'
import { calendarIdFrom } from '@/lib/utils'
import { useAppMutation } from '@/lib/mutation'
import { requirePermission } from '@/lib/require'
import { useCan } from '@/lib/session'

interface Search {
  /** The calendar whose sheet is open. */
  calendar?: string
  /** Set by Google's redirect back: the slug of the connected account, or what went wrong. */
  connected?: string
  google_error?: string
}

const text = (v: unknown) => (typeof v === 'string' && v ? v : undefined)

export const Route = createFileRoute('/_app/calendars')({
  beforeLoad: requirePermission('calendars:read'),
  validateSearch: (s: Record<string, unknown>): Search => ({ calendar: calendarIdFrom(s.calendar), connected: text(s.connected), google_error: text(s.google_error) }),
  component: CalendarsPage,
})

function CalendarsPage() {
  const search = Route.useSearch()
  const navigate = useNavigate({ from: '/calendars' })
  const accounts = useQuery(accountsQuery)
  const calendars = useQuery(calendarsQuery)
  const manageAccounts = useCan('accounts:manage')
  const manageCalendars = useCan('calendars:manage')

  // Google sends the browser back here; say how it went once, then tidy the address.
  React.useEffect(() => {
    if (!search.connected && !search.google_error) return
    reportGoogle(search.connected, search.google_error)
    void navigate({ search: (s) => ({ ...s, connected: undefined, google_error: undefined }), replace: true })
  }, [search.connected, search.google_error, navigate])

  const syncAll = useAppMutation({
    mutationFn: () => api.post('/calendars/sync'),
    invalidate: [['calendars'], ['accounts']],
    success: 'Every calendar is being synchronized.',
  })

  const open = React.useCallback((c: Calendar) => void navigate({ search: (s) => ({ ...s, calendar: c.id }) }), [navigate])
  const close = () => void navigate({ search: (s) => ({ ...s, calendar: undefined }) })

  const byAccount = React.useMemo(() => {
    const m = new Map<string, Calendar[]>()
    for (const c of calendars.data ?? []) m.set(c.account_id, [...(m.get(c.account_id) ?? []), c])
    for (const list of m.values()) list.sort((a, b) => Number(b.primary) - Number(a.primary) || Number(a.removed) - Number(b.removed) || a.name.localeCompare(b.name))
    return m
  }, [calendars.data])

  const list = [...(accounts.data ?? [])].sort((a, b) => a.name.localeCompare(b.name))
  const failed = accounts.error ?? calendars.error

  return (
    <PageContainer wide>
      <PageHeader
        title="Calendars"
        icon={CalendarCog}
        description="Connected accounts, their calendars, and what MCP clients may do with each."
        actions={
          <>
            {manageCalendars && list.length > 0 && (
              <Button disabled={syncAll.isPending} onClick={() => syncAll.mutate()}>
                <RefreshCw className={syncAll.isPending ? 'animate-spin' : undefined} aria-hidden="true" />
                Sync all
              </Button>
            )}
            {manageAccounts && <ConnectAccount />}
          </>
        }
      />
      <div className="flex flex-col gap-5">
        {(accounts.isPending || calendars.isPending) && !failed && (
          <>
            <AccountCardSkeleton />
            <AccountCardSkeleton />
          </>
        )}
        {failed && !(accounts.data && calendars.data) && (
          <ErrorState
            title="Calendars could not be loaded"
            error={failed}
            onRetry={() => {
              void accounts.refetch()
              void calendars.refetch()
            }}
          />
        )}
        {accounts.data && calendars.data && list.length === 0 && (
          <EmptyState
            icon={CalendarCog}
            tone="accent"
            title="No accounts connected yet"
            description="Connect a Google or CalDAV account. Chronicle synchronizes its calendars, and you decide what MCP clients may do with each."
            action={manageAccounts ? <ConnectAccount label="Connect your first account" /> : undefined}
          />
        )}
        {accounts.data &&
          calendars.data &&
          list.map((a) => <AccountCard key={a.id} account={a} calendars={byAccount.get(a.id) ?? []} selectedId={search.calendar} onOpen={open} />)}
      </div>
      {search.calendar && <CalendarSheet key={search.calendar} id={search.calendar} onClose={close} />}
    </PageContainer>
  )
}
