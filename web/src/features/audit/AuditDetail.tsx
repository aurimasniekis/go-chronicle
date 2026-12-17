import { CodeBlock } from '@/components/ui/code-block'
import { KVList } from '@/components/ui/kv-list'
import type { AuditEvent } from '@/lib/api/types'
import { clientName, formatDateTime } from '@/lib/format'
import { OutcomeBadge } from './OutcomeBadge'

/** AuditDetail shows everything the log holds about one event. */
export function AuditDetail({ event: e }: { event: AuditEvent }) {
  const details = e.details && Object.keys(e.details).length > 0 ? JSON.stringify(e.details, null, 2) : undefined
  return (
    <div className="flex flex-col gap-5">
      <KVList
        labelWidth="7rem"
        items={[
          { label: 'Outcome', value: <OutcomeBadge outcome={e.outcome} /> },
          e.reason && { label: 'Reason', value: e.reason },
          { label: 'Time', value: formatDateTime(e.time) },
          { label: 'Actor', value: e.actor?.name || e.actor?.id || 'Unknown' },
          e.actor?.id && e.actor.id !== e.actor.name && { label: 'Actor ID', value: e.actor.id, mono: true },
          e.actor?.kind && { label: 'Actor kind', value: e.actor.kind },
          e.actor?.run && { label: 'Run', value: e.actor.run, mono: true },
          e.target?.kind && { label: 'Target', value: [e.target.kind, e.target.name].filter(Boolean).join(' ') },
          e.target?.id && { label: 'Target ID', value: e.target.id, mono: true },
          e.meta?.ip && { label: 'Address', value: e.meta.ip, mono: true },
          e.meta?.user_agent && { label: 'Client', value: <span title={e.meta.user_agent}>{clientName(e.meta.user_agent)}</span> },
          e.meta?.request_id && { label: 'Request', value: e.meta.request_id, mono: true },
          { label: 'Number', value: e.seq, mono: true },
        ]}
      />
      {details && <CodeBlock caption="Details" code={details} />}
    </div>
  )
}
