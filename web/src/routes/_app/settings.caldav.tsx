import { createFileRoute } from '@tanstack/react-router'
import { useQuery } from '@tanstack/react-query'
import { LinesField, Row, SectionForm, SwitchField, TextField, type Parsed } from '@/features/settings/SectionForm'
import { SettingsPage, SettingsSection } from '@/features/settings/SettingsPage'
import { Checker, lines } from '@/features/settings/units'
import { api } from '@/lib/api/client'
import { caldavSettingsVersionedQuery } from '@/lib/api/queries'
import type { CalDAVSettings } from '@/lib/api/types'
import { requirePermission } from '@/lib/require'
import { useCan } from '@/lib/session'

export const Route = createFileRoute('/_app/settings/caldav')({ beforeLoad: requirePermission('settings:read'), component: CalDAV })

type Values = { allowed_networks: string; timeout_seconds: string; allow_http: boolean }

const toDraft = (s: CalDAVSettings): Values => ({ allowed_networks: (s.allowed_networks ?? []).join('\n'), timeout_seconds: String(s.timeout_seconds), allow_http: s.allow_http })

function fromDraft(v: Values, base: CalDAVSettings): Parsed<CalDAVSettings> {
  const c = new Checker()
  const value: CalDAVSettings = {
    ...base,
    allowed_networks: lines(v.allowed_networks),
    timeout_seconds: c.number('timeout_seconds', v.timeout_seconds, { whole: true, min: 1, required: true, message: 'Whole seconds, at least 1' }),
    allow_http: v.allow_http,
  }
  return c.ok ? { value } : { errors: c.errors }
}

function CalDAV() {
  const query = useQuery(caldavSettingsVersionedQuery)
  const manage = useCan('settings:manage')
  return (
    <SettingsPage title="CalDAV" description="Which CalDAV servers accounts may use. Public servers over HTTPS are always allowed.">
      <SectionForm
        noun="The CalDAV settings"
        query={query}
        queryKey={caldavSettingsVersionedQuery.queryKey}
        invalidate={[['settings', 'caldav']]}
        toDraft={toDraft}
        fromDraft={fromDraft}
        put={(body, etag) => api.putVersioned('/settings/caldav', { body, ifMatch: etag })}
        fields={{ allowed_networks: 'allowed_networks' }}
        readOnly={!manage}
      >
        {() => (
          <SettingsSection title="Servers">
            <div className="flex flex-col gap-4">
              <LinesField
                name="allowed_networks"
                label="Private networks"
                placeholder={'127.0.0.1/32\n10.0.0.0/8'}
                hint="Address ranges, one per line, where self-hosted servers such as Radicale or Nextcloud may run. Everything private is refused otherwise."
              />
              <Row cols={3}>
                <TextField name="timeout_seconds" label="Request timeout" unit="s" number="whole" />
              </Row>
              <SwitchField name="allow_http" label="Allow plain http:// addresses" hint="Passwords then travel unencrypted. Only on a network you trust." />
            </div>
          </SettingsSection>
        )}
      </SectionForm>
    </SettingsPage>
  )
}
