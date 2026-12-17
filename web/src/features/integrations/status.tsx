import { Badge } from '@/components/ui/badge'

const DELIVERY: Record<string, { label: string; tone: 'neutral' | 'success' | 'warning' | 'danger' }> = {
  pending: { label: 'Pending', tone: 'neutral' },
  succeeded: { label: 'Delivered', tone: 'success' },
  failed: { label: 'Retrying', tone: 'warning' },
  dead: { label: 'Given up', tone: 'danger' },
}

/** DeliveryStatus is the state of one webhook delivery, or the last one of a webhook. */
export function DeliveryStatus({ status }: { status: string }) {
  if (!status) return <span className="text-muted">–</span>
  const s = DELIVERY[status] ?? { label: status, tone: 'neutral' as const }
  return <Badge tone={s.tone}>{s.label}</Badge>
}

/** privacyLabel names a privacy level. */
export const privacyLabel = (p: string) => ({ busy: 'Busy only', basic: 'Basic', full: 'Full' })[p] ?? p
