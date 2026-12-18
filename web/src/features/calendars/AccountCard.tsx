import * as React from 'react'
import { Bot, CalendarDays, Ellipsis, Eye, EyeOff, ListRestart, Pencil, PlugZap, RefreshCw, Trash2 } from 'lucide-react'
import { Badge } from '@/components/ui/badge'
import { Button, IconButton } from '@/components/ui/button'
import { Card } from '@/components/ui/card'
import { ConfirmDialog } from '@/components/ui/confirm-dialog'
import { DataTable, type Column } from '@/components/ui/data-table'
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuSeparator, DropdownMenuTrigger } from '@/components/ui/dropdown-menu'
import { EmptyState, Skeleton } from '@/components/ui/feedback'
import { Notice } from '@/components/ui/notice'
import { RelativeTime } from '@/components/ui/time'
import { Tooltip } from '@/components/ui/tooltip'
import { announce } from '@/lib/announce'
import { api, errorMessage, type Versioned } from '@/lib/api/client'
import type { Account, Calendar } from '@/lib/api/types'
import { formatCount } from '@/lib/format'
import { useAppMutation } from '@/lib/mutation'
import { useCan } from '@/lib/session'
import { cn } from '@/lib/utils'
import { AccountDialog } from './AccountDialog'
import { startGoogle, useGoogleClients } from './googleClients'
import { AccountPolicySheet } from './AccountPolicySheet'
import { CalendarDot } from './CalendarDot'
import { PRIVACY_LEVELS } from './policy'
import { AccountStatusBadge, PROVIDER_LABEL, PolicyBadge, ProviderIcon, SyncStatus } from './status'

/** AccountCard is one connected account with the calendars it holds. */
export function AccountCard({ account: a, calendars, selectedId, onOpen }: { account: Account; calendars: Calendar[]; selectedId?: string; onOpen: (c: Calendar) => void }) {
  const manageAccounts = useCan('accounts:manage')
  const manageCalendars = useCan('calendars:manage')
  const [editing, setEditing] = React.useState<Versioned<Account>>()
  const [removing, setRemoving] = React.useState(false)
  const [policy, setPolicy] = React.useState(false)
  const syncable = calendars.filter((c) => c.sync_enabled && !c.removed)

  const test = useAppMutation({
    mutationFn: () => api.post('/accounts/{id}/test', { path: { id: a.id } }),
    invalidate: [['accounts']],
    success: `${a.name}: the credentials work.`,
  })
  const refresh = useAppMutation({
    mutationFn: () => api.post('/accounts/{id}/refresh', { path: { id: a.id } }),
    invalidate: [['accounts'], ['calendars']],
    success: (r) => `${a.name} has ${r.items?.length ?? 0} calendars.`,
  })
  // Google asks to sign in again: the same consent flow updates this account
  // (Chronicle matches it by the Google identity).
  const googleClients = useGoogleClients()
  const reconnect = useAppMutation({
    mutationFn: (client?: string) => startGoogle(client),
    onSuccess: ({ url }) => window.location.assign(url),
  })
  const sync = useAppMutation({
    mutationFn: () => api.post('/accounts/{id}/sync', { path: { id: a.id } }),
    invalidate: [['calendars'], ['accounts']],
    success: `${a.name} is being synchronized.`,
  })
  const remove = useAppMutation({
    mutationFn: () => api.delete('/accounts/{id}', { path: { id: a.id } }),
    invalidate: [['accounts'], ['calendars'], ['events']],
    success: `${a.name} was removed.`,
  })

  const edit = async () => {
    try {
      setEditing(await api.getVersioned('/accounts/{id}', { path: { id: a.id } }))
    } catch (e) {
      announce(errorMessage(e), 'error')
    }
  }

  const problem = a.enabled && (a.status === 'error' || a.status === 'needs_reauth') ? a.last_error || (a.status === 'needs_reauth' ? 'The provider wants you to sign in again.' : 'The account failed.') : ''

  const columns = React.useMemo<Column<Calendar>[]>(
    () => [
      {
        id: 'name',
        header: 'Calendar',
        cell: (c) => (
          <div className="flex min-w-0 items-center gap-2.5">
            <CalendarDot color={c.color} />
            <button type="button" onClick={() => onOpen(c)} className={cn('min-w-0 truncate rounded-xs text-left font-medium text-primary hover:underline', c.removed && 'text-muted line-through')}>
              {c.name}
            </button>
            {c.alias && <span className="hidden shrink-0 font-mono text-[11.5px] text-muted sm:inline">{c.alias}</span>}
            {c.primary && <Badge>Primary</Badge>}
            {c.removed && <Badge tone="warning">Removed</Badge>}
          </div>
        ),
      },
      {
        id: 'policy',
        header: 'MCP policy',
        width: '11rem',
        cell: (c) => (
          <span className="flex items-center gap-1.5">
            <PolicyBadge policy={c.policy} />
            {c.policy_source === 'calendar' && (
              <Tooltip content="Set for this calendar; the account’s policy does not apply">
                <span className="text-micro text-muted">own</span>
              </Tooltip>
            )}
          </span>
        ),
      },
      { id: 'sync', header: 'Sync', width: '11rem', from: 'md', cell: (c) => <SyncStatus calendar={c} /> },
      { id: 'events', header: 'Events', width: '5rem', align: 'right', from: 'lg', cell: (c) => <span className="tabular text-muted">{formatCount(c.sync.events)}</span> },
      {
        id: 'publishing',
        header: 'Publishing',
        width: '8rem',
        from: 'sm',
        cell: (c) =>
          c.publishing.enabled ? (
            <Badge tone="success">{PRIVACY_LEVELS.find((p) => p.value === c.publishing.privacy)?.label ?? 'On'}</Badge>
          ) : (
            <span className="text-[12.5px] text-muted">Off</span>
          ),
      },
      {
        id: 'visible',
        header: '',
        width: '2.5rem',
        align: 'right',
        from: 'sm',
        cell: (c) => (
          <Tooltip content={c.visible ? 'Shown in the calendar views' : 'Hidden from the calendar views'}>
            <span role="img" aria-label={c.visible ? 'Shown' : 'Hidden'} className="inline-flex text-muted">
              {c.visible ? <Eye className="size-3.5" aria-hidden="true" /> : <EyeOff className="size-3.5" aria-hidden="true" />}
            </span>
          </Tooltip>
        ),
      },
    ],
    [onOpen],
  )

  return (
    <Card className="overflow-hidden">
      <div className="flex flex-wrap items-start gap-3 px-4 py-3.5">
        <ProviderIcon provider={a.provider} />
        <div className="min-w-0 flex-1">
          <div className="flex flex-wrap items-center gap-2">
            <h2 className="truncate text-item text-primary">{a.name}</h2>
            <AccountStatusBadge account={a} />
          </div>
          <p className="mt-0.5 flex flex-wrap items-center gap-x-1.5 text-meta font-normal text-muted">
            <span>{PROVIDER_LABEL[a.provider]}</span>
            {a.provider === 'google' && a.google_client && googleClients.multiple && (
              <>
                <span aria-hidden="true">·</span>
                <span className="truncate" title="The Google OAuth client this account is connected through">
                  {googleClients.labelOf(a.google_client)}
                </span>
              </>
            )}
            {a.identity && (
              <>
                <span aria-hidden="true">·</span>
                <span className="truncate">{a.identity}</span>
              </>
            )}
            <span aria-hidden="true">·</span>
            <span>
              {a.calendars} {a.calendars === 1 ? 'calendar' : 'calendars'}
            </span>
            <span aria-hidden="true">·</span>
            <span>
              synchronized <RelativeTime value={a.last_sync_at} />
            </span>
          </p>
          <button
            type="button"
            onClick={() => setPolicy(true)}
            className="mt-1.5 flex items-center gap-1.5 rounded-xs text-meta font-normal text-muted hover:text-primary"
            aria-label={`MCP policy of ${a.name}: ${a.policy}`}
          >
            MCP policy <PolicyBadge policy={a.policy} />
            <span className="hidden sm:inline">for calendars that do not set their own</span>
          </button>
        </div>
        <div className="flex shrink-0 items-center gap-1.5">
          {manageCalendars && syncable.length > 0 && (
            <Button size="sm" disabled={sync.isPending || !a.enabled} onClick={() => sync.mutate()}>
              <RefreshCw className={sync.isPending ? 'animate-spin' : undefined} aria-hidden="true" />
              Sync now
            </Button>
          )}
          {(manageAccounts || manageCalendars) && (
            <DropdownMenu>
              <DropdownMenuTrigger asChild>
                <IconButton label={`Actions for ${a.name}`} icon={<Ellipsis />} size="icon-sm" />
              </DropdownMenuTrigger>
              <DropdownMenuContent align="end">
                {manageCalendars && (
                  <DropdownMenuItem onSelect={() => setPolicy(true)}>
                    <Bot aria-hidden="true" /> MCP policy
                  </DropdownMenuItem>
                )}
                {manageAccounts && (
                  <>
                    <DropdownMenuItem disabled={test.isPending} onSelect={() => test.mutate()}>
                      <PlugZap aria-hidden="true" /> Test connection
                    </DropdownMenuItem>
                    <DropdownMenuItem disabled={refresh.isPending} onSelect={() => refresh.mutate()}>
                      <ListRestart aria-hidden="true" /> Look for new calendars
                    </DropdownMenuItem>
                    <DropdownMenuItem onSelect={() => void edit()}>
                      <Pencil aria-hidden="true" /> Edit account
                    </DropdownMenuItem>
                    <DropdownMenuSeparator />
                    <DropdownMenuItem destructive onSelect={() => setRemoving(true)}>
                      <Trash2 aria-hidden="true" /> Remove account
                    </DropdownMenuItem>
                  </>
                )}
              </DropdownMenuContent>
            </DropdownMenu>
          )}
        </div>
      </div>
      {problem && (
        <div className="px-4 pb-3.5">
          <Notice tone={a.status === 'needs_reauth' ? 'warning' : 'danger'} className="flex flex-wrap items-center justify-between gap-2">
            <span>{problem}</span>
            {a.status === 'needs_reauth' && a.provider === 'google' && manageAccounts && (
              <ReconnectGoogle account={a} clients={googleClients} pending={reconnect.isPending} onPick={(c) => reconnect.mutate(c)} />
            )}
          </Notice>
        </div>
      )}
      <DataTable
        label={`Calendars of ${a.name}`}
        columns={columns}
        rows={calendars}
        rowId={(c) => c.id}
        onRowClick={onOpen}
        selectedId={selectedId}
        className="rounded-none border-x-0 border-b-0"
        empty={<EmptyState icon={CalendarDays} title="No calendars found" description="The account lists none yet. Look for new calendars once some exist." className="py-8" />}
      />
      {editing && <AccountDialog account={editing} onClose={() => setEditing(undefined)} />}
      {policy && <AccountPolicySheet account={a} calendars={calendars} readOnly={!manageCalendars} onClose={() => setPolicy(false)} />}
      <ConfirmDialog
        open={removing}
        onOpenChange={setRemoving}
        tone="danger"
        title={`Remove ${a.name}?`}
        description={`Its ${a.calendars === 1 ? 'calendar' : `${a.calendars} calendars`}, their events and pending proposals are deleted from Chronicle${a.provider === 'google' ? ', and Google’s authorization is revoked' : ''}. Nothing is deleted at the provider.`}
        confirmLabel="Remove account"
        onConfirm={() => remove.mutateAsync()}
      />
    </Card>
  )
}

/** ReconnectGoogle signs in again through the account's own client; where that client is gone or not set up, it offers the usable ones. */
function ReconnectGoogle({ account: a, clients, pending, onPick }: { account: Account; clients: ReturnType<typeof useGoogleClients>; pending: boolean; onPick: (client?: string) => void }) {
  const own = a.google_client || 'default'
  const ownReady = !clients.clients || clients.ready.some((c) => c.name === own)
  if (ownReady || clients.ready.length === 0) {
    return (
      <Button size="sm" onClick={() => onPick(own)} disabled={pending}>
        Sign in with Google again
      </Button>
    )
  }
  return (
    <DropdownMenu>
      <DropdownMenuTrigger asChild>
        <Button size="sm" disabled={pending}>
          Sign in with Google again
        </Button>
      </DropdownMenuTrigger>
      <DropdownMenuContent align="end">
        {clients.ready.map((c) => (
          <DropdownMenuItem key={c.name} onSelect={() => onPick(c.name)}>
            {c.label || c.name}
          </DropdownMenuItem>
        ))}
      </DropdownMenuContent>
    </DropdownMenu>
  )
}

/** AccountCardSkeleton holds the place of a card while accounts load. */
export function AccountCardSkeleton() {
  return (
    <Card className="overflow-hidden">
      <div className="flex items-center gap-3 px-4 py-3.5">
        <Skeleton className="size-8 rounded-md" />
        <div className="flex flex-1 flex-col gap-1.5">
          <Skeleton className="h-3.5 w-40" />
          <Skeleton className="h-3 w-64" />
        </div>
      </div>
      <DataTable label="Loading calendars" columns={[{ id: 'a', header: 'Calendar', cell: () => null }, { id: 'b', header: 'MCP policy', width: '10rem', cell: () => null }]} rows={undefined} rowId={() => ''} className="rounded-none border-x-0 border-b-0" />
    </Card>
  )
}
