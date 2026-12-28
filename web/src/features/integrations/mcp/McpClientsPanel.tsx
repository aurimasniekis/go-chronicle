import * as React from 'react'
import { useQuery } from '@tanstack/react-query'
import { Bot, CalendarCog, Ellipsis, KeyRound, Pencil, Plus, Trash2 } from 'lucide-react'
import { Badge } from '@/components/ui/badge'
import { Button, IconButton } from '@/components/ui/button'
import { ConfirmDialog } from '@/components/ui/confirm-dialog'
import { DataTable, type Column } from '@/components/ui/data-table'
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuSeparator, DropdownMenuTrigger } from '@/components/ui/dropdown-menu'
import { EmptyState, ErrorState } from '@/components/ui/feedback'
import { RelativeTime } from '@/components/ui/time'
import { announce } from '@/lib/announce'
import { api, errorMessage, type Versioned } from '@/lib/api/client'
import { formatCount } from '@/lib/format'
import { useAppMutation } from '@/lib/mutation'
import { useCan } from '@/lib/session'
import { ClientDialog } from './ClientDialog'
import { ClientSheet, type SheetTab } from './ClientSheet'
import { GrantChips, RequestsTable } from './parts'
import { mcpClientsQuery, type McpClient } from './queries'
import { TokenDialog } from './TokenDialog'

type Open = { kind: 'create' } | { kind: 'edit'; client: Versioned<McpClient> } | { kind: 'token'; client: McpClient; token: string } | { kind: 'delete'; client: McpClient }

export interface Selection {
  client?: string
  tab?: SheetTab
}

/** McpClientsPanel lists the MCP clients and what they asked lately; `selected` is the client whose sheet is open. */
export function McpClientsPanel({ selected, onSelect }: { selected: Selection; onSelect: (s: Selection) => void }) {
  const q = useQuery(mcpClientsQuery)
  const manage = useCan('clients:manage')
  const [open, setOpen] = React.useState<Open>()
  const close = () => setOpen(undefined)

  const remove = useAppMutation({
    mutationFn: (c: McpClient) => api.delete('/mcp-clients/{id}', { path: { id: c.id } }),
    invalidate: [['mcp-clients']],
    success: (_, c) => `${c.name} was deleted. Its tokens no longer work.`,
    onSuccess: (_, c) => c.id === selected.client && onSelect({}),
  })

  /** Loads the current version first: a change names the version it is based on. */
  const edit = async (c: McpClient) => {
    try {
      setOpen({ kind: 'edit', client: await api.getVersioned('/mcp-clients/{id}', { path: { id: c.id } }) })
    } catch (e) {
      announce(errorMessage(e), 'error')
    }
  }
  const show = (c: McpClient, tab?: SheetTab) => onSelect({ client: c.id, tab })

  const columns: Column<McpClient>[] = [
    {
      id: 'name',
      header: 'Client',
      // Takes the space the others leave, so a long name is cut off instead of pushing columns out of view.
      className: 'md:w-full md:max-w-0',
      cell: (c) => (
        <div className="min-w-0 py-1">
          <button type="button" title={c.name} onClick={() => show(c)} className="block max-w-full truncate text-left text-[13px] font-medium text-mcp-fg hover:underline">
            {c.name}
          </button>
          <span title={c.description || c.slug} className="block truncate text-micro font-normal text-muted">{c.description || c.slug}</span>
        </div>
      ),
    },
    { id: 'grants', header: 'Calendars', from: 'md', cell: (c) => <GrantChips grants={c.grants} accountGrants={c.account_grants} /> },
    {
      id: 'used',
      header: 'Last used',
      width: '8rem',
      from: 'sm',
      cell: (c) => (c.last_used_at && !c.last_used_at.startsWith('0001') ? <RelativeTime value={c.last_used_at} /> : <span className="text-muted">Never</span>),
    },
    { id: 'requests', header: 'Requests', width: '6rem', align: 'right', from: 'lg', cell: (c) => <span className="tabular">{formatCount(c.request_count)}</span> },
    { id: 'state', header: 'State', width: '6rem', cell: (c) => (c.enabled ? <Badge tone="success">Enabled</Badge> : <Badge>Disabled</Badge>) },
    {
      id: 'actions',
      header: '',
      width: '3rem',
      align: 'right',
      cell: (c) =>
        manage && (
          <DropdownMenu>
            <DropdownMenuTrigger asChild>
              <IconButton label={`Actions for ${c.name}`} icon={<Ellipsis />} size="icon-sm" tooltip={false} />
            </DropdownMenuTrigger>
            <DropdownMenuContent align="end">
              <DropdownMenuItem onSelect={() => void edit(c)}>
                <Pencil aria-hidden="true" /> Edit
              </DropdownMenuItem>
              <DropdownMenuItem onSelect={() => show(c, 'grants')}>
                <CalendarCog aria-hidden="true" /> Calendars
              </DropdownMenuItem>
              <DropdownMenuItem onSelect={() => show(c, 'tokens')}>
                <KeyRound aria-hidden="true" /> Tokens
              </DropdownMenuItem>
              <DropdownMenuSeparator />
              <DropdownMenuItem destructive onSelect={() => setOpen({ kind: 'delete', client: c })}>
                <Trash2 aria-hidden="true" /> Delete
              </DropdownMenuItem>
            </DropdownMenuContent>
          </DropdownMenu>
        ),
    },
  ]

  const current = q.data?.find((c) => c.id === selected.client)

  return (
    <div className="flex flex-col gap-8">
      <section aria-labelledby="mcp-clients" className="flex flex-col gap-4">
        <div className="flex flex-wrap items-end justify-between gap-3">
          <div>
            <h2 id="mcp-clients" className="text-section text-primary">
              Clients
            </h2>
            <p className="mt-0.5 max-w-prose text-[13px] leading-5 text-muted">
              Assistants that use your calendars over MCP. Each sees only the calendars it is granted, and never more than their policies allow.
            </p>
          </div>
          {manage && (
            <Button variant="primary" onClick={() => setOpen({ kind: 'create' })}>
              <Plus aria-hidden="true" /> New client
            </Button>
          )}
        </div>
        {q.isError ? (
          <ErrorState title="The MCP clients could not be loaded" error={q.error} onRetry={() => void q.refetch()} />
        ) : (
          <DataTable
            label="MCP clients"
            columns={columns}
            rows={q.data}
            rowId={(c) => c.id}
            rowHeight={48}
            selectedId={selected.client}
            onRowClick={(c) => show(c)}
            empty={
              <EmptyState
                icon={Bot}
                tone="accent"
                title="No MCP clients yet"
                description="Add one for each assistant, such as Claude, that should read your calendars or propose changes."
                action={
                  manage && (
                    <Button onClick={() => setOpen({ kind: 'create' })}>
                      <Plus aria-hidden="true" /> New client
                    </Button>
                  )
                }
              />
            }
          />
        )}
      </section>

      <section aria-labelledby="mcp-requests" className="flex flex-col gap-3">
        <div>
          <h2 id="mcp-requests" className="text-section text-primary">
            Recent requests
          </h2>
          <p className="mt-0.5 text-[13px] leading-5 text-muted">Tool calls of every client, newest first.</p>
        </div>
        <RequestsTable clients={q.data} />
      </section>

      {current && (
        <ClientSheet
          // Unsaved choices belong to one client: another starts anew.
          key={current.id}
          client={current}
          tab={selected.tab ?? 'details'}
          onTab={(tab) => onSelect({ client: current.id, tab: tab === 'details' ? undefined : tab })}
          onClose={() => onSelect({})}
          onEdit={(c) => void edit(c)}
          onDelete={(c) => setOpen({ kind: 'delete', client: c })}
        />
      )}
      {(open?.kind === 'create' || open?.kind === 'edit') && (
        <ClientDialog
          client={open.kind === 'edit' ? open.client : undefined}
          onClose={close}
          onCreated={(client, token) => setOpen({ kind: 'token', client, token })}
        />
      )}
      {open?.kind === 'token' && (
        <TokenDialog
          client={open.client.name}
          slug={open.client.slug}
          token={open.token}
          onClose={() => {
            // A new client sees nothing yet: its calendars come next.
            onSelect({ client: open.client.id, tab: 'grants' })
            close()
          }}
        />
      )}
      {open?.kind === 'delete' && (
        <ConfirmDialog
          open
          onOpenChange={(o) => !o && close()}
          tone="danger"
          title={`Delete ${open.client.name}?`}
          description="Its tokens stop working at once. Proposals it made stay, with their history."
          confirmLabel="Delete client"
          onConfirm={() => remove.mutateAsync(open.client)}
        />
      )}
    </div>
  )
}
