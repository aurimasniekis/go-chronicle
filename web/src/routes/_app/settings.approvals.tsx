import { createFileRoute } from '@tanstack/react-router'
import { useQuery } from '@tanstack/react-query'
import { CONFLICT_OPTIONS, HIDDEN_FIELDS, RESTRICTION_FLAGS } from '@/features/calendars/policy'
import { Row, SectionForm, SelectField, SwitchField, TextField, type Draft, type Parsed } from '@/features/settings/SectionForm'
import { SettingsPage, SettingsSection } from '@/features/settings/SettingsPage'
import { Checker, shown } from '@/features/settings/units'
import { api } from '@/lib/api/client'
import { approvalSettingsVersionedQuery } from '@/lib/api/queries'
import type { ApprovalSettings, Restrictions } from '@/lib/api/types'
import { requirePermission } from '@/lib/require'
import { useCan } from '@/lib/session'

export const Route = createFileRoute('/_app/settings/approvals')({ beforeLoad: requirePermission('settings:read'), component: Approvals })

function toDraft(s: ApprovalSettings): Draft {
  const r = s.default_restrictions
  return {
    expire_hours: shown(s.expire_hours),
    expire_past: s.expire_past,
    include_pending_in_availability: s.include_pending_in_availability,
    conflicts: r.conflicts,
    ...Object.fromEntries(RESTRICTION_FLAGS.map((f) => [f.key, r[f.key]])),
    ...Object.fromEntries(HIDDEN_FIELDS.map((f) => [`hide_${f.value}`, (r.hidden_fields ?? []).includes(f.value)])),
  }
}

function fromDraft(v: Draft, base: ApprovalSettings): Parsed<ApprovalSettings> {
  const c = new Checker()
  const restrictions: Restrictions = {
    ...base.default_restrictions,
    ...Object.fromEntries(RESTRICTION_FLAGS.map((f) => [f.key, v[f.key] === true])),
    conflicts: v.conflicts as Restrictions['conflicts'],
    hidden_fields: HIDDEN_FIELDS.filter((f) => v[`hide_${f.value}`] === true).map((f) => f.value),
  }
  const value: ApprovalSettings = {
    ...base,
    expire_hours: c.number('expire_hours', String(v.expire_hours), { whole: true, message: 'Whole hours, or empty to never expire' }),
    expire_past: v.expire_past === true,
    include_pending_in_availability: v.include_pending_in_availability === true,
    default_restrictions: restrictions,
  }
  return c.ok ? { value } : { errors: c.errors }
}

function Approvals() {
  const query = useQuery(approvalSettingsVersionedQuery)
  const manage = useCan('settings:manage')
  return (
    <SettingsPage title="Approvals" description="How proposals from MCP clients wait for a decision, and the restrictions new calendars start with.">
      <SectionForm
        noun="The approval settings"
        query={query}
        queryKey={approvalSettingsVersionedQuery.queryKey}
        invalidate={[['settings', 'approvals']]}
        toDraft={toDraft}
        fromDraft={fromDraft}
        put={(body, etag) => api.putVersioned('/settings/approvals', { body, ifMatch: etag })}
        fields={{ 'default_restrictions.conflicts': 'conflicts' }}
        readOnly={!manage}
      >
        {() => (
          <>
            <SettingsSection title="Proposals">
              <div className="flex flex-col gap-4">
                <Row cols={3}>
                  <TextField name="expire_hours" label="Expire pending proposals after" unit="hours" number="whole" placeholder="Never" />
                </Row>
                <SwitchField name="expire_past" label="Expire proposals once their time has passed" hint="A proposal for an event that would already have started is no longer offered." />
                <SwitchField
                  name="include_pending_in_availability"
                  label="Count pending proposals as busy"
                  hint="Availability answers treat times that a waiting proposal would take as taken, so two clients do not book the same slot."
                />
              </div>
            </SettingsSection>
            <SettingsSection title="Default restrictions" description="What MCP clients may change on a newly discovered calendar. Each calendar can be adjusted afterwards.">
              <div className="flex flex-col gap-5">
                <div className="grid gap-x-6 gap-y-4 sm:grid-cols-2">
                  {RESTRICTION_FLAGS.map((f) => (
                    <SwitchField key={f.key} name={f.key} label={f.label} hint={f.hint} />
                  ))}
                </div>
                <Row>
                  <SelectField name="conflicts" label="Overlapping events" options={CONFLICT_OPTIONS.map((o) => ({ value: o.value, label: `${o.label} — ${o.hint}` }))} />
                </Row>
                <fieldset>
                  <legend className="mb-2 text-meta text-secondary">Hidden from MCP clients</legend>
                  <div className="grid gap-x-6 gap-y-3 sm:grid-cols-3">
                    {HIDDEN_FIELDS.map((f) => (
                      <SwitchField key={f.value} name={`hide_${f.value}`} label={f.label} />
                    ))}
                  </div>
                </fieldset>
              </div>
            </SettingsSection>
          </>
        )}
      </SectionForm>
    </SettingsPage>
  )
}
