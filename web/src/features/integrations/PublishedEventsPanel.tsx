import { useQuery } from '@tanstack/react-query'
import { History } from 'lucide-react'
import { Badge } from '@/components/ui/badge'
import { DataTable, type Column } from '@/components/ui/data-table'
import { EmptyState, ErrorState } from '@/components/ui/feedback'
import { RelativeTime } from '@/components/ui/time'
import { CalendarDot } from '@/features/calendars/CalendarDot'
import { calendarsQuery, publishedEventsQuery } from '@/lib/api/queries'
import type { Calendar, PublishedEvent } from '@/lib/api/types'

/** PublishedEventsPanel is the log of the latest events Chronicle published, to Pulse and to webhooks. */
export function PublishedEventsPanel() {
  const q = useQuery(publishedEventsQuery)
  const calendars = useQuery(calendarsQuery)
  const byId = new Map<string, Calendar>((calendars.data ?? []).map((c) => [c.id, c]))
  const columns: Column<PublishedEvent>[] = [
    { id: 'time', header: 'Time', width: '7.5rem', cell: (e) => <RelativeTime value={e.created_at} className="text-meta font-normal tabular text-muted" /> },
    { id: 'type', header: 'Type', width: '11rem', cell: (e) => <span className="font-mono text-[12px] text-primary">{e.type}</span> },
    {
      id: 'summary',
      header: 'Summary',
      cell: (e) => (
        <div className="min-w-0 py-1">
          <span className="block truncate text-primary">{e.summary || '–'}</span>
          <span className="block truncate font-mono text-micro font-normal text-muted">{e.subject}</span>
        </div>
      ),
    },
    {
      id: 'calendar',
      header: 'Calendar',
      width: '12rem',
      from: 'md',
      cell: (e) => {
        const c = byId.get(e.calendar_id)
        if (!e.calendar_id) return <span className="text-muted">–</span>
        return (
          <span className="flex min-w-0 items-center gap-2">
            <CalendarDot color={c?.color} />
            <span className="truncate">{c?.name ?? 'Removed calendar'}</span>
          </span>
        )
      },
    },
    { id: 'pulse', header: 'Pulse', width: '6rem', from: 'sm', cell: (e) => (e.pulse === 'queued' ? <Badge tone="accent">Queued</Badge> : <Badge>Skipped</Badge>) },
    { id: 'webhooks', header: 'Webhooks', width: '6rem', align: 'right', from: 'sm', cell: (e) => <span className="font-mono text-[12px] tabular">{e.webhooks}</span> },
  ]
  if (q.isError) return <ErrorState title="The published events could not be loaded" error={q.error} onRetry={() => void q.refetch()} />
  return (
    <div className="flex flex-col gap-4">
      <p className="max-w-prose text-[13px] leading-5 text-muted">The latest 100 events, newest first. What each calendar publishes is set in its Publishing settings under Calendars.</p>
      <DataTable
        label="Published events"
        columns={columns}
        rows={q.data}
        rowId={(e) => e.id}
        rowHeight={44}
        empty={<EmptyState icon={History} title="Nothing published yet" description="Events appear here once a calendar with publishing on changes, or an event starts or ends." />}
      />
    </div>
  )
}
