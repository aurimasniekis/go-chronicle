import * as React from 'react'
import { createFileRoute } from '@tanstack/react-router'
import { useQuery } from '@tanstack/react-query'
import { RefreshCw } from 'lucide-react'
import { ConnectionDot } from '@/components/shell/UserMenu'
import { Button } from '@/components/ui/button'
import { DataTable, type Column } from '@/components/ui/data-table'
import { ErrorState } from '@/components/ui/feedback'
import { KVList } from '@/components/ui/kv-list'
import { RelativeTime } from '@/components/ui/time'
import { HealthStatus } from '@/features/settings/HealthStatus'
import { SettingsPage, SettingsSection } from '@/features/settings/SettingsPage'
import { healthQuery } from '@/lib/api/queries'
import type { HealthCheck } from '@/lib/api/types'
import { useConnection } from '@/lib/connection'
import { requirePermission } from '@/lib/require'

export const Route = createFileRoute('/_app/settings/health')({ beforeLoad: requirePermission('settings:read'), component: Health })

const columns: Column<HealthCheck>[] = [
  { id: 'name', header: 'Check', width: '10rem', cell: (c) => <span className="font-medium text-primary">{c.name}</span> },
  { id: 'status', header: 'Status', width: '7rem', cell: (c) => <HealthStatus status={c.status} required={c.required} /> },
  { id: 'detail', header: 'Detail', className: 'break-words', cell: (c) => c.detail || c.code || (c.required ? '–' : 'Not required to serve requests') },
  { id: 'took', header: 'Took', align: 'right', width: '6rem', from: 'sm', className: 'tabular', cell: (c) => (c.duration_ms === undefined ? '–' : `${c.duration_ms < 10 ? c.duration_ms.toFixed(1) : Math.round(c.duration_ms)} ms`) },
]

function Health() {
  const q = useQuery(healthQuery)
  const conn = useConnection()
  const [busy, setBusy] = React.useState(false)
  const refresh = async () => {
    setBusy(true)
    await q.refetch()
    setBusy(false)
  }
  return (
    <SettingsPage
      title="System Health"
      description="What the server checks about itself. The page updates every 15 seconds."
      actions={
        <Button onClick={() => void refresh()} disabled={busy}>
          <RefreshCw aria-hidden="true" /> Refresh
        </Button>
      }
    >
      {q.isError && !q.data ? (
        <ErrorState title="The checks could not be loaded" error={q.error} onRetry={() => void refresh()} />
      ) : (
        <>
          <SettingsSection title="Overview">
            <KVList
              items={[
                { label: 'Server', value: q.data ? <HealthStatus status={q.data.status} /> : '…' },
                { label: 'Last checked', value: <RelativeTime value={q.data?.checked_at} /> },
                {
                  label: 'Live updates',
                  value: (
                    <span className="inline-flex items-center gap-2">
                      <ConnectionDot state={conn.state} /> {conn.label}
                    </span>
                  ),
                },
              ]}
            />
          </SettingsSection>
          <SettingsSection title="Checks" bare>
            <DataTable label="Checks" columns={columns} rows={q.data ? (q.data.checks ?? []) : undefined} rowId={(c) => c.name} />
          </SettingsSection>
        </>
      )}
    </SettingsPage>
  )
}
