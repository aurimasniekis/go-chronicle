import { createFileRoute } from '@tanstack/react-router'
import { useQuery } from '@tanstack/react-query'
import { Row, SectionForm, TextField, type Parsed } from '@/features/settings/SectionForm'
import { SettingsPage, SettingsSection } from '@/features/settings/SettingsPage'
import { Checker, shown } from '@/features/settings/units'
import { api } from '@/lib/api/client'
import { retentionSettingsVersionedQuery } from '@/lib/api/queries'
import type { RetentionSettings } from '@/lib/api/types'
import { requirePermission } from '@/lib/require'
import { useCan } from '@/lib/session'

export const Route = createFileRoute('/_app/settings/retention')({ beforeLoad: requirePermission('settings:read'), component: Retention })

type Values = Record<'proposals_days' | 'deliveries_days' | 'requests_days' | 'audit_days' | 'deleted_events_days', string>

const toDraft = (r: RetentionSettings): Values => ({
  proposals_days: shown(r.proposals_days),
  deliveries_days: shown(r.deliveries_days),
  requests_days: shown(r.requests_days),
  audit_days: shown(r.audit_days),
  deleted_events_days: shown(r.deleted_events_days),
})

const DAYS = { whole: true, message: 'A whole number of days, or empty to keep forever' }

function fromDraft(v: Values, base: RetentionSettings): Parsed<RetentionSettings> {
  const c = new Checker()
  const value: RetentionSettings = {
    ...base,
    proposals_days: c.number('proposals_days', v.proposals_days, DAYS),
    deliveries_days: c.number('deliveries_days', v.deliveries_days, DAYS),
    requests_days: c.number('requests_days', v.requests_days, DAYS),
    audit_days: c.number('audit_days', v.audit_days, DAYS),
    deleted_events_days: c.number('deleted_events_days', v.deleted_events_days, { whole: true, min: 1, required: true, message: 'A whole number of days, at least 1' }),
  }
  return c.ok ? { value } : { errors: c.errors }
}

function Retention() {
  const query = useQuery(retentionSettingsVersionedQuery)
  const manage = useCan('settings:manage')
  return (
    <SettingsPage title="Retention" description="How long Chronicle keeps its records. Leave a field empty to keep them forever.">
      <SectionForm
        noun="The retention"
        query={query}
        queryKey={retentionSettingsVersionedQuery.queryKey}
        invalidate={[['settings', 'retention']]}
        toDraft={toDraft}
        fromDraft={fromDraft}
        put={(body, etag) => api.putVersioned('/settings/retention', { body, ifMatch: etag })}
        readOnly={!manage}
      >
        {() => (
          <>
            <SettingsSection title="MCP activity" description="Proposals once decided, and the log of what MCP clients asked.">
              <Row>
                <TextField name="proposals_days" label="Decided proposals" unit="days" number="whole" placeholder="Forever" />
                <TextField name="requests_days" label="MCP request log" unit="days" number="whole" placeholder="Forever" />
              </Row>
            </SettingsSection>
            <SettingsSection title="Publishing" description="Published events and the webhook deliveries made for them.">
              <Row>
                <TextField name="deliveries_days" label="Published events and deliveries" unit="days" number="whole" placeholder="Forever" />
              </Row>
            </SettingsSection>
            <SettingsSection title="System">
              <Row>
                <TextField name="audit_days" label="Audit log" unit="days" number="whole" placeholder="Forever" hint="The chain stays verifiable from the oldest kept entry." />
                <TextField
                  name="deleted_events_days"
                  label="Events of removed calendars"
                  unit="days"
                  number="whole"
                  hint="Kept this long after a calendar stops being synchronized, so turning it back on is quick."
                />
              </Row>
            </SettingsSection>
          </>
        )}
      </SectionForm>
    </SettingsPage>
  )
}
