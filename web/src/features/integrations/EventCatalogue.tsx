import { useQuery } from '@tanstack/react-query'
import { BookOpen } from 'lucide-react'
import { EmptyState, ErrorState, Skeleton } from '@/components/ui/feedback'
import { eventTypesQuery } from '@/lib/api/queries'

/** EventCatalogue lists every kind of event Chronicle publishes, with its CloudEvents type and subject. */
export function EventCatalogue() {
  const q = useQuery(eventTypesQuery)
  if (q.isPending) return <Skeleton className="h-64" />
  if (q.isError) return <ErrorState title="The event types could not be loaded" error={q.error} onRetry={() => void q.refetch()} />
  if (q.data.length === 0) return <EmptyState icon={BookOpen} title="No event types" />
  return (
    <div className="flex flex-col gap-4">
      <p className="max-w-prose text-[13px] leading-5 text-muted">
        On Pulse, <code className="font-mono text-[12.5px] text-secondary">&lt;prefix&gt;</code> is the subject prefix in the Pulse settings and{' '}
        <code className="font-mono text-[12.5px] text-secondary">&lt;calendar&gt;</code> the calendar&apos;s alias. Webhooks filter on the short name.
      </p>
      <ul aria-label="Event types" className="divide-y divide-subtle overflow-hidden rounded-lg border border-subtle bg-surface">
        {q.data.map((t) => (
          <li key={t.type} className="grid gap-x-6 gap-y-1 px-4 py-3 md:grid-cols-[13rem_1fr]">
            <div className="min-w-0">
              <p className="font-mono text-[13px] font-medium text-primary">{t.name}</p>
              <p className="truncate font-mono text-micro font-normal text-muted">{t.type}</p>
            </div>
            <div className="min-w-0">
              <p className="text-[13px] leading-5 text-secondary">{t.description}</p>
              <p className="mt-0.5 font-mono text-[12px] break-all text-muted">{t.subject}</p>
            </div>
          </li>
        ))}
      </ul>
    </div>
  )
}
