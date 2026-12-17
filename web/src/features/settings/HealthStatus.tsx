import { Badge } from '@/components/ui/badge'

/** Words for the states go-x health reports. */
const states: Record<string, { label: string; tone: 'success' | 'warning' | 'danger' | 'neutral' }> = {
  ready: { label: 'Healthy', tone: 'success' },
  ok: { label: 'OK', tone: 'success' },
  starting: { label: 'Starting', tone: 'neutral' },
  stopping: { label: 'Stopping', tone: 'warning' },
  degraded: { label: 'Degraded', tone: 'warning' },
  failed: { label: 'Failing', tone: 'danger' },
}

/** HealthStatus shows the state of the server or of one check. A failing check that is not required is a warning. */
export function HealthStatus({ status, required = true }: { status: string; required?: boolean }) {
  const s = states[status] ?? { label: status, tone: 'neutral' as const }
  return <Badge tone={s.tone === 'danger' && !required ? 'warning' : s.tone}>{s.label}</Badge>
}
