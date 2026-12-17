import { createFileRoute } from '@tanstack/react-router'
import { useQuery } from '@tanstack/react-query'
import { Row, SectionForm, SwitchField, TextField, type Parsed } from '@/features/settings/SectionForm'
import { SettingsPage, SettingsSection } from '@/features/settings/SettingsPage'
import { Checker } from '@/features/settings/units'
import { api } from '@/lib/api/client'
import { syncSettingsVersionedQuery } from '@/lib/api/queries'
import type { SyncSettings } from '@/lib/api/types'
import { requirePermission } from '@/lib/require'
import { useCan } from '@/lib/session'

export const Route = createFileRoute('/_app/settings/sync')({ beforeLoad: requirePermission('settings:read'), component: Sync })

type NumberKey = 'interval_minutes' | 'reconcile_hours' | 'history_days' | 'future_days' | 'concurrency' | 'max_backoff_minutes' | 'stale_minutes'
type Values = Record<NumberKey, string> & { publish_initial_history: boolean }

const NUMBERS: NumberKey[] = ['interval_minutes', 'reconcile_hours', 'history_days', 'future_days', 'concurrency', 'max_backoff_minutes', 'stale_minutes']

const toDraft = (s: SyncSettings): Values => ({
  ...(Object.fromEntries(NUMBERS.map((k) => [k, String(s[k])])) as Record<NumberKey, string>),
  publish_initial_history: s.publish_initial_history,
})

function fromDraft(v: Values, base: SyncSettings): Parsed<SyncSettings> {
  const c = new Checker()
  const value: SyncSettings = { ...base, publish_initial_history: v.publish_initial_history }
  for (const k of NUMBERS) value[k] = c.number(k, v[k], { whole: true, min: 1, required: true, message: 'A whole number, at least 1' })
  return c.ok ? { value } : { errors: c.errors }
}

function Sync() {
  const query = useQuery(syncSettingsVersionedQuery)
  const manage = useCan('settings:manage')
  return (
    <SettingsPage title="Synchronization" description="How Chronicle keeps its copy of your calendars current. Changes apply from the next round.">
      <SectionForm
        noun="The synchronization settings"
        query={query}
        queryKey={syncSettingsVersionedQuery.queryKey}
        invalidate={[['settings', 'sync']]}
        toDraft={toDraft}
        fromDraft={fromDraft}
        put={(body, etag) => api.putVersioned('/settings/sync', { body, ifMatch: etag })}
        readOnly={!manage}
      >
        {() => (
          <>
            <SettingsSection title="Schedule">
              <div className="flex flex-col gap-4">
                <Row cols={3}>
                  <TextField name="interval_minutes" label="Synchronize every" unit="min" number="whole" hint="Each calendar, for changes since the last round." />
                  <TextField name="reconcile_hours" label="Full check every" unit="hours" number="whole" hint="Reads everything again to find missed changes." />
                  <TextField name="concurrency" label="Calendars at once" number="whole" />
                </Row>
                <Row cols={3}>
                  <TextField name="max_backoff_minutes" label="Longest retry wait" unit="min" number="whole" hint="For a calendar that keeps failing." />
                  <TextField name="stale_minutes" label="Stale after" unit="min" number="whole" hint="Without a successful sync, data is marked stale." />
                </Row>
              </div>
            </SettingsSection>
            <SettingsSection title="Range" description="Which events are kept and how far recurring series are expanded.">
              <div className="flex flex-col gap-4">
                <Row cols={3}>
                  <TextField name="history_days" label="Keep the past" unit="days" number="whole" />
                  <TextField name="future_days" label="Expand recurring events" unit="days" number="whole" hint="How far ahead." />
                </Row>
                <SwitchField
                  name="publish_initial_history"
                  label="Publish events found by a first synchronization"
                  hint="Normally a newly connected calendar only takes a baseline; with this on, every event it holds is published as created."
                />
              </div>
            </SettingsSection>
          </>
        )}
      </SectionForm>
    </SettingsPage>
  )
}
