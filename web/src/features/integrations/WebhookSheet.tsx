import { useQuery } from '@tanstack/react-query'
import { Inbox, RotateCcw, Send } from 'lucide-react'
import { Button, IconButton } from '@/components/ui/button'
import { EmptyState, ErrorState, Skeleton } from '@/components/ui/feedback'
import { KVList } from '@/components/ui/kv-list'
import { Sheet, SheetContent } from '@/components/ui/sheet'
import { RelativeTime } from '@/components/ui/time'
import { CalendarDot } from '@/features/calendars/CalendarDot'
import { api } from '@/lib/api/client'
import { calendarsQuery } from '@/lib/api/queries'
import type { Delivery, Webhook } from '@/lib/api/types'
import { formatDateTime, formatDuration } from '@/lib/format'
import { useAppMutation } from '@/lib/mutation'
import { useCan } from '@/lib/session'
import { creatorLabel } from './creator'
import { webhookDeliveriesQuery } from './queries'
import { DeliveryStatus, privacyLabel } from './status'

/** WebhookSheet shows a webhook and its recent deliveries, which can be sent again. */
export function WebhookSheet({ webhook, onClose, onTest }: { webhook: Webhook; onClose: () => void; onTest: (w: Webhook) => void }) {
  const manage = useCan('publishing:manage')
  const calendars = useQuery(calendarsQuery)
  const deliveries = useQuery(webhookDeliveriesQuery(webhook.id))
  const chosen = (calendars.data ?? []).filter((c) => (webhook.calendars ?? []).includes(c.id))
  return (
    <Sheet open onOpenChange={(o) => !o && onClose()}>
      <SheetContent
        width={560}
        title={webhook.name}
        description={<span className="font-mono text-[12.5px] break-all">{webhook.url}</span>}
        actions={
          manage && (
            <Button size="sm" onClick={() => onTest(webhook)}>
              <Send aria-hidden="true" /> Send test
            </Button>
          )
        }
      >
        <div className="flex flex-col gap-6">
          <KVList
            labelWidth="8rem"
            items={[
              { label: 'State', value: webhook.enabled ? 'Enabled' : 'Disabled' },
              {
                label: 'Calendars',
                value:
                  (webhook.calendars ?? []).length === 0 ? (
                    'Every calendar that publishes'
                  ) : (
                    <ul className="flex flex-col gap-1">
                      {chosen.map((c) => (
                        <li key={c.id} className="flex items-center gap-2">
                          <CalendarDot color={c.color} /> {c.name}
                        </li>
                      ))}
                      {(webhook.calendars ?? []).length > chosen.length && <li className="text-muted">{(webhook.calendars ?? []).length - chosen.length} no longer connected</li>}
                    </ul>
                  ),
              },
              { label: 'Events', value: (webhook.event_types ?? []).length ? (webhook.event_types ?? []).join(', ') : 'All', mono: (webhook.event_types ?? []).length > 0 },
              { label: 'Privacy', value: privacyLabel(webhook.privacy) },
              { label: 'Timeout', value: `${webhook.timeout_s} s` },
              { label: 'Attempts', value: webhook.max_attempts },
              { label: 'Secret', value: webhook.secret_hint || '–', mono: true },
              { label: 'Created', value: formatDateTime(webhook.created_at) },
              { label: 'Created by', value: creatorLabel(webhook) },
            ]}
          />
          <section aria-labelledby="deliveries-title">
            <h3 id="deliveries-title" className="mb-2 text-section text-primary">
              Recent deliveries
            </h3>
            {deliveries.isPending && <Skeleton className="h-32" />}
            {deliveries.isError && <ErrorState title="The deliveries could not be loaded" error={deliveries.error} onRetry={() => void deliveries.refetch()} className="py-6" />}
            {deliveries.data?.length === 0 && <EmptyState icon={Inbox} title="Nothing delivered yet" description="Deliveries appear here when a matching event is published, or after a test." className="py-8" />}
            {!!deliveries.data?.length && (
              <ul className="divide-y divide-subtle overflow-hidden rounded-lg border border-subtle bg-canvas">
                {deliveries.data.map((d) => (
                  <DeliveryRow key={d.id} delivery={d} manage={manage} />
                ))}
              </ul>
            )}
          </section>
        </div>
      </SheetContent>
    </Sheet>
  )
}

function DeliveryRow({ delivery: d, manage }: { delivery: Delivery; manage: boolean }) {
  const redeliver = useAppMutation({
    mutationFn: () => api.post('/webhook-deliveries/{id}/redeliver', { path: { id: d.id } }),
    invalidate: [['webhook']],
    success: 'The delivery was queued again.',
  })
  return (
    <li className="flex flex-col gap-1 px-3 py-2.5">
      <div className="flex items-center gap-2">
        <DeliveryStatus status={d.status} />
        <span className="min-w-0 flex-1 truncate font-mono text-[12.5px] text-primary">{d.event_type}</span>
        {manage && (d.status === 'dead' || d.status === 'failed' || d.status === 'succeeded') && (
          <IconButton label="Deliver again" icon={<RotateCcw />} size="icon-sm" disabled={redeliver.isPending} onClick={() => redeliver.mutate()} />
        )}
      </div>
      <p className="flex flex-wrap gap-x-3 text-meta font-normal text-muted">
        <RelativeTime value={d.delivered_at && !d.delivered_at.startsWith('0001') ? d.delivered_at : d.created_at} />
        {d.response_status > 0 && <span className="tabular">HTTP {d.response_status}</span>}
        <span className="tabular">
          {d.attempts} {d.attempts === 1 ? 'attempt' : 'attempts'}
        </span>
        {d.duration_ms > 0 && <span className="tabular">{formatDuration(d.duration_ms)}</span>}
        {d.status === 'failed' && d.next_attempt_at && (
          <span>
            next <RelativeTime value={d.next_attempt_at} />
          </span>
        )}
      </p>
      {d.last_error && <p className="text-meta font-normal break-words text-danger-fg">{d.last_error}</p>}
    </li>
  )
}
