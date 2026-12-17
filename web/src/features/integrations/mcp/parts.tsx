import { Badge } from '@/components/ui/badge'
import { Chip, type ChipTone } from '@/components/ui/chip'
import { DataTable, type Column } from '@/components/ui/data-table'
import { EmptyState, ErrorState } from '@/components/ui/feedback'
import { RelativeTime } from '@/components/ui/time'
import { useQuery } from '@tanstack/react-query'
import { Activity } from 'lucide-react'
import { policyInfo, type Policy } from '@/features/calendars/policy'
import { formatDateTime, formatDuration } from '@/lib/format'
import { mcpRequestsQuery, type McpAccountGrant, type McpClient, type McpGrant, type McpRequest } from './queries'

const CHIP_TONE: Record<string, ChipTone> = { neutral: 'neutral', warning: 'warning', accent: 'primary', mcp: 'mcp', success: 'success' }

/** EffectiveBadge names what a client may do with a calendar, in the colours of the calendar policies. */
export function EffectiveBadge({ access }: { access: Policy }) {
  const p = policyInfo(access)
  return <Badge tone={p.tone}>{access === 'hidden' ? 'No access' : p.label}</Badge>
}

/** GrantChips shows a client's grants: each calendar by its alias, in the colour of what the client may do there. */
export function GrantChips({ grants, accountGrants, max = 4 }: { grants: McpGrant[] | null; accountGrants?: McpAccountGrant[] | null; max?: number }) {
  const accounts = accountGrants ?? []
  const list = (grants ?? []).filter((g) => g.access !== 'none')
  if (list.length === 0 && accounts.length === 0) return <span className="text-muted">No calendars</span>
  const shown = Math.max(0, max - accounts.length)
  return (
    <span className="flex flex-wrap gap-1">
      {accounts.map((g) => (
        <Chip key={g.account_id} tone="tag" title={`Every calendar of ${g.account}: granted ${g.access}`}>
          <span className="font-mono">{g.account}/*</span>
          <span className="sr-only">: every calendar, {g.access}</span>
        </Chip>
      ))}
      {list.slice(0, shown).map((g) => {
        const p = policyInfo(g.effective)
        return (
          <Chip key={g.calendar_id} tone={CHIP_TONE[p.tone ?? 'neutral'] ?? 'neutral'} dot title={`${g.calendar}: granted ${g.access}, effective ${p.label.toLowerCase()}`}>
            <span className="font-mono">{g.calendar}</span>
            <span className="sr-only">: {g.effective === 'hidden' ? 'no access' : p.label}</span>
          </Chip>
        )
      })}
      {list.length > shown && <Chip tone="tag">+{list.length - shown}</Chip>}
    </span>
  )
}

/** OutcomeBadge is how a request ended: fine, refused by the client's limits, or failed. */
export function OutcomeBadge({ r }: { r: McpRequest }) {
  const tone = r.outcome === 'ok' ? 'success' : r.status >= 500 ? 'danger' : 'warning'
  return (
    <Badge tone={tone}>
      {r.outcome.replaceAll('_', ' ')}
      {r.status && r.outcome !== 'ok' ? <span className="font-mono tabular"> {r.status}</span> : null}
    </Badge>
  )
}

/** RequestsTable is the recent requests of one client, or of every client with a column naming it. */
export function RequestsTable({ client, clients, limit = 50 }: { client?: string; clients?: McpClient[]; limit?: number }) {
  const q = useQuery(mcpRequestsQuery(client, limit))
  const names = new Map((clients ?? []).map((c) => [c.id, c.name]))
  const columns: Column<McpRequest>[] = [
    { id: 'at', header: 'Time', width: '7.5rem', cell: (r) => <RelativeTime value={r.at} className="text-secondary" /> },
    ...(client ? [] : [{ id: 'client', header: 'Client', width: '11rem', cell: (r: McpRequest) => <span className="block truncate text-mcp-fg">{names.get(r.client_id) ?? r.client_id}</span> }]),
    { id: 'tool', header: 'Tool', cell: (r) => <span className="font-mono text-[12.5px] text-primary">{r.tool || '–'}</span> },
    { id: 'outcome', header: 'Outcome', width: '9rem', cell: (r) => <OutcomeBadge r={r} /> },
    { id: 'duration', header: 'Took', width: '5rem', align: 'right', from: 'sm', cell: (r) => <span className="tabular">{formatDuration(r.duration_ms)}</span> },
    {
      id: 'request',
      header: 'Request',
      width: '8rem',
      from: 'lg',
      cell: (r) => (
        <span className="block truncate font-mono text-micro text-muted" title={`${r.request_id} · ${formatDateTime(r.at)}`}>
          {r.request_id}
        </span>
      ),
    },
  ]
  if (q.isError) return <ErrorState title="The requests could not be loaded" error={q.error} onRetry={() => void q.refetch()} className="py-8" />
  return (
    <DataTable
      label={client ? 'Requests of the client' : 'Requests of MCP clients'}
      columns={columns}
      rows={q.data}
      rowId={(r) => r.request_id || `${r.at}-${r.tool}`}
      empty={<EmptyState icon={Activity} title="No requests yet" description="Calls of MCP tools are listed here as clients make them." className="py-10" />}
    />
  )
}
