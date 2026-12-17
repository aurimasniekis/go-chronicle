import { Link, createFileRoute } from '@tanstack/react-router'
import { useQuery } from '@tanstack/react-query'
import { LinesField, SectionForm, SwitchField, type Parsed } from '@/features/settings/SectionForm'
import { SettingsPage, SettingsSection } from '@/features/settings/SettingsPage'
import { lines } from '@/features/settings/units'
import { api } from '@/lib/api/client'
import { webhookSettingsVersionedQuery } from '@/lib/api/queries'
import type { WebhookSettings } from '@/lib/api/types'
import { requirePermission } from '@/lib/require'
import { useCan } from '@/lib/session'

export const Route = createFileRoute('/_app/settings/webhooks')({ beforeLoad: requirePermission('settings:read'), component: Webhooks })

type Values = { allowed_networks: string; allow_http: boolean }

const toDraft = (s: WebhookSettings): Values => ({ allowed_networks: (s.allowed_networks ?? []).join('\n'), allow_http: s.allow_http })

const fromDraft = (v: Values, base: WebhookSettings): Parsed<WebhookSettings> => ({ value: { ...base, allowed_networks: lines(v.allowed_networks), allow_http: v.allow_http } })

function Webhooks() {
  const query = useQuery(webhookSettingsVersionedQuery)
  const manage = useCan('settings:manage')
  return (
    <SettingsPage
      title="Webhooks"
      description={
        <>
          Where webhooks may deliver. The webhooks themselves are in <Link to="/integrations">MCP &amp; Events</Link>.
        </>
      }
    >
      <SectionForm
        noun="The webhook settings"
        query={query}
        queryKey={webhookSettingsVersionedQuery.queryKey}
        invalidate={[['settings', 'webhooks']]}
        toDraft={toDraft}
        fromDraft={fromDraft}
        put={(body, etag) => api.putVersioned('/settings/webhooks', { body, ifMatch: etag })}
        readOnly={!manage}
      >
        {() => (
          <SettingsSection title="Destinations">
            <div className="flex flex-col gap-4">
              <LinesField
                name="allowed_networks"
                label="Private networks"
                placeholder={'10.0.0.0/8\n192.168.1.0/24'}
                hint="Address ranges, one per line, that webhooks may call. Public HTTPS addresses are always allowed; private ones only when listed here."
              />
              <SwitchField name="allow_http" label="Allow plain http:// addresses" hint="Deliveries are signed, but their content travels unencrypted." />
            </div>
          </SettingsSection>
        )}
      </SectionForm>
    </SettingsPage>
  )
}
