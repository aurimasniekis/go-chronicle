import { createFileRoute } from '@tanstack/react-router'
import { useQuery } from '@tanstack/react-query'
import { CodeBlock } from '@/components/ui/code-block'
import { Notice } from '@/components/ui/notice'
import { GoogleClients } from '@/features/settings/GoogleClients'
import { SectionForm, SwitchField, TextField, useSectionForm, type Parsed } from '@/features/settings/SectionForm'
import { SettingsPage, SettingsSection } from '@/features/settings/SettingsPage'
import { API_PREFIX, api } from '@/lib/api/client'
import { googleSettingsVersionedQuery } from '@/lib/api/queries'
import type { GoogleSettings } from '@/lib/api/types'
import { requirePermission } from '@/lib/require'
import { useCan } from '@/lib/session'

export const Route = createFileRoute('/_app/settings/google')({ beforeLoad: requirePermission('settings:read'), component: Google })

type Values = { client_id: string; client_secret: string; clear_client_secret: boolean; write: boolean; push: boolean }

const toDraft = (s: GoogleSettings): Values => ({ client_id: s.client_id, client_secret: '', clear_client_secret: false, write: s.write, push: s.push })

function fromDraft(v: Values, base: GoogleSettings): Parsed<GoogleSettings> {
  const secret = v.client_secret.trim()
  const value: GoogleSettings = { ...base, client_id: v.client_id.trim(), write: v.write, push: v.push, client_secret: secret || undefined, clear_client_secret: !secret && v.clear_client_secret }
  return { value }
}

function Google() {
  const query = useQuery(googleSettingsVersionedQuery)
  const manage = useCan('settings:manage')
  const managed = query.data?.data.managed_fields ?? []
  const callback = `${location.origin}${API_PREFIX}/accounts/google/callback`
  return (
    <SettingsPage title="Google" description="The OAuth client Chronicle uses to connect Google accounts. Create one in the Google Cloud console, of the type “Web application”.">
      <SettingsSection title="Redirect address" description="Add this as an authorized redirect URI of the OAuth client.">
        <CodeBlock caption="Authorized redirect URI" code={callback} copyLabel="Copy address" />
      </SettingsSection>
      <SectionForm
        noun="The Google settings"
        query={query}
        queryKey={googleSettingsVersionedQuery.queryKey}
        invalidate={[['settings', 'google']]}
        toDraft={toDraft}
        fromDraft={fromDraft}
        put={(body, etag) => api.putVersioned('/settings/google', { body, ifMatch: etag })}
        readOnly={!manage}
      >
        {() => (
          <SettingsSection title="Default OAuth client">
            <div className="flex flex-col gap-4">
              {managed.length > 0 && (
                <Notice tone="neutral">
                  {managed.map((f) => (f === 'client_id' ? 'The client ID' : 'The client secret')).join(' and ')} {managed.length > 1 ? 'are' : 'is'} managed by the server’s configuration
                  and cannot be changed here.
                </Notice>
              )}
              <TextField
                name="client_id"
                label="Client ID"
                mono
                placeholder="1234567890-abc.apps.googleusercontent.com"
                readOnly={managed.includes('client_id')}
                hint={managed.includes('client_id') ? 'Managed by configuration (google.client_id, CHRONICLE_GOOGLE_CLIENT_ID).' : undefined}
              />
              <Secret has={!!query.data?.data.has_client_secret} managed={managed.includes('client_secret')} />
              <SwitchField
                name="write"
                label="Ask for permission to change events"
                hint="Needed for approved proposals to be applied. Off asks for read-only access; accounts connected before a change have to be connected again."
              />
              <SwitchField
                name="push"
                label="Push notifications"
                hint="Google tells Chronicle when a calendar changes, so changes arrive within seconds instead of at the next poll. Polling continues as a safety net."
              />
              {location.protocol !== 'https:' && (
                <Notice tone="neutral">Google delivers notifications only to an https address with a valid certificate. Until Chronicle’s public URL is https, calendars are polled.</Notice>
              )}
            </div>
          </SettingsSection>
        )}
      </SectionForm>
      <GoogleClients />
    </SettingsPage>
  )
}

function Secret({ has, managed }: { has: boolean; managed: boolean }) {
  const { draft, readOnly } = useSectionForm()
  if (managed) {
    return <TextField name="client_secret" label="Client secret" mono readOnly placeholder="•••••••• managed by configuration" hint="Managed by configuration (google.client_secret, CHRONICLE_GOOGLE_CLIENT_SECRET or CHRONICLE_GOOGLE_CLIENT_SECRET_FILE), and never shown." />
  }
  return (
    <div className="flex flex-col gap-3">
      <TextField
        name="client_secret"
        label="Client secret"
        mono
        placeholder={has ? '•••••••• stored — type to replace' : 'GOCSPX-…'}
        hint={has ? 'Stored, and never shown again. Leave empty to keep it.' : 'Not set yet.'}
      />
      {has && !readOnly && !draft.client_secret && <SwitchField name="clear_client_secret" label="Remove the stored secret" hint="Google accounts stop synchronizing until a new one is set." />}
      {!has && <Notice tone="warning">Without a client ID and secret, Google accounts cannot be connected.</Notice>}
    </div>
  )
}
