import { useQuery, useQueryClient } from '@tanstack/react-query'
import { PlugZap } from 'lucide-react'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { ErrorState, Skeleton } from '@/components/ui/feedback'
import { Notice } from '@/components/ui/notice'
import { RelativeTime } from '@/components/ui/time'
import { LinesField, Row, SectionForm, SwitchField, TextField, useSectionForm, type Parsed } from '@/features/settings/SectionForm'
import { SettingsSection } from '@/features/settings/SettingsPage'
import { announce } from '@/lib/announce'
import { api } from '@/lib/api/client'
import { pulseSettingsVersionedQuery, pulseStatusQuery } from '@/lib/api/queries'
import type { PulseSettings, PulseStatus } from '@/lib/api/types'
import { formatCount } from '@/lib/format'
import { useAppMutation } from '@/lib/mutation'
import { useCan } from '@/lib/session'
import { cn } from '@/lib/utils'

const STATES: Record<PulseStatus['state'], { label: string; dot: string; tone: 'success' | 'warning' | 'danger' | 'neutral' }> = {
  connected: { label: 'Connected', dot: 'bg-success', tone: 'success' },
  connecting: { label: 'Connecting', dot: 'bg-warning', tone: 'warning' },
  error: { label: 'Error', dot: 'bg-danger', tone: 'danger' },
  disabled: { label: 'Off', dot: 'bg-faint', tone: 'neutral' },
}

/** PulsePanel shows the connection to Pulse, the event bus events are published to, and its settings. */
export function PulsePanel() {
  return (
    <div className="flex flex-col gap-8">
      <PulseStatusCard />
      <PulseSettingsForm />
    </div>
  )
}

function PulseStatusCard() {
  const status = useQuery(pulseStatusQuery)
  const manage = useCan('publishing:manage')
  const qc = useQueryClient()
  const test = useAppMutation({
    mutationFn: () => api.post('/publishing/pulse/test'),
    onSuccess: (s) => {
      qc.setQueryData(pulseStatusQuery.queryKey, s)
      if (s.state === 'connected') announce('Pulse answered. Events can be published.', 'success')
      else announce(s.error || s.last_error ? `Pulse did not answer: ${s.error || s.last_error}` : `Pulse is ${STATES[s.state].label.toLowerCase()}.`, s.state === 'disabled' ? 'info' : 'error')
    },
  })
  const s = status.data
  const state = s ? STATES[s.state] : undefined
  return (
    <SettingsSection
      title="Connection"
      description="Chronicle publishes calendar events to Pulse as CloudEvents, through an outbox that survives restarts."
      actions={
        manage && (
          <Button size="sm" onClick={() => test.mutate()} disabled={test.isPending || !s}>
            <PlugZap aria-hidden="true" />
            {test.isPending ? 'Testing…' : 'Test connection'}
          </Button>
        )
      }
    >
      {status.isPending && <Skeleton className="h-20" />}
      {status.isError && <ErrorState title="The state of Pulse could not be loaded" error={status.error} onRetry={() => void status.refetch()} className="py-4" />}
      {s && state && (
        <div className="flex flex-col gap-4">
          <div className="flex flex-wrap items-center gap-x-3 gap-y-1.5">
            <span className="flex items-center gap-2" role="status">
              <span aria-hidden="true" className={cn('size-2 rounded-full', state.dot, s.state === 'connecting' && 'animate-pulse')} />
              <span className="text-item text-primary">{state.label}</span>
            </span>
            {s.url && <span className="truncate font-mono text-[12.5px] text-secondary">{s.url}</span>}
            {s.client_id && <Badge>client {s.client_id}</Badge>}
            {s.since && (
              <span className="text-meta font-normal text-muted">
                since <RelativeTime value={s.since} />
              </span>
            )}
          </div>
          <dl className="grid grid-cols-3 gap-3 sm:max-w-md">
            <Counter label="Waiting" value={s.pending} hint="In the outbox" />
            <Counter label="Published" value={s.published} />
            <Counter label="Given up" value={s.dead} tone={s.dead > 0 ? 'danger' : undefined} hint="After repeated failures" />
          </dl>
          {s.error && <Notice tone="danger">{s.error}</Notice>}
          {s.last_error && s.last_error !== s.error && (
            <Notice tone="warning">
              <span className="font-medium">Last failed publish:</span> {s.last_error}
            </Notice>
          )}
        </div>
      )}
    </SettingsSection>
  )
}

function Counter({ label, value, hint, tone }: { label: string; value: number; hint?: string; tone?: 'danger' }) {
  return (
    <div className="rounded-md border border-subtle bg-canvas px-3 py-2">
      <dt className="text-micro text-muted">{label}</dt>
      <dd className={cn('mt-0.5 font-mono text-[18px] leading-6 tabular text-primary', tone === 'danger' && 'text-danger-fg')}>{formatCount(value)}</dd>
      {hint && <dd className="text-micro font-normal text-muted">{hint}</dd>}
    </div>
  )
}

type Values = { enabled: boolean; url: string; prefix: string; proposal_events: boolean; system_events: boolean; ca: string; credentials: string; clear_credentials: boolean }

const toDraft = (p: PulseSettings): Values => ({
  enabled: p.enabled,
  url: p.url,
  prefix: p.prefix,
  proposal_events: p.proposal_events,
  system_events: p.system_events,
  ca: p.ca ?? '',
  credentials: '',
  clear_credentials: false,
})

function fromDraft(v: Values, base: PulseSettings): Parsed<PulseSettings> {
  const errors: Record<string, string> = {}
  const url = v.url.trim()
  if (v.enabled && !url) errors.url = 'Enter the address of Pulse'
  else if (url && !/^(nats|tls|wss?):\/\/\S+$/.test(url)) errors.url = 'An address such as tls://pulse.example.com:4222'
  if (!v.prefix.trim()) errors.prefix = 'Enter a subject prefix'
  const creds = v.credentials.trim()
  if (creds && !creds.includes('-----BEGIN NATS USER JWT-----')) errors.credentials = 'Paste the whole .creds file, with its JWT and seed'
  if (Object.keys(errors).length) return { errors }
  return {
    value: {
      ...base,
      enabled: v.enabled,
      url,
      prefix: v.prefix.trim(),
      proposal_events: v.proposal_events,
      system_events: v.system_events,
      ca: v.ca.trim(),
      credentials: creds ? `${creds}\n` : undefined,
      clear_credentials: !creds && v.clear_credentials,
    },
  }
}

function PulseSettingsForm() {
  const query = useQuery(pulseSettingsVersionedQuery)
  const manage = useCan('publishing:manage')
  return (
    <SectionForm
      noun="The Pulse settings"
      query={query}
      queryKey={pulseSettingsVersionedQuery.queryKey}
      invalidate={[['settings', 'pulse'], ['published_event']]}
      toDraft={toDraft}
      fromDraft={fromDraft}
      put={(body, etag) => api.putVersioned('/settings/pulse', { body, ifMatch: etag })}
      readOnly={!manage}
    >
      {() => (
        <>
          <SettingsSection title="Settings">
            <div className="flex flex-col gap-4">
              <SwitchField name="enabled" label="Publish to Pulse" hint="Calendars choose what they publish on their own Publishing settings." />
              <Row>
                <TextField name="url" label="Address" mono placeholder="tls://pulse.example.com:4222" hint="NATS address of Pulse." />
                <TextField name="prefix" label="Subject prefix" mono placeholder="evt.chronicle" hint="Events go to <prefix>.event.created.<calendar> and so on." />
              </Row>
              <div className="grid gap-4 sm:grid-cols-2">
                <SwitchField name="proposal_events" label="Proposal events" hint="When a client proposes a change, and when it is decided and applied." />
                <SwitchField name="system_events" label="System events" hint="Health of accounts and calendars, and policy changes." />
              </div>
            </div>
          </SettingsSection>
          <SettingsSection title="Security" description="Chronicle signs in to Pulse with a NATS credentials file of its own.">
            <div className="flex flex-col gap-4">
              <Credentials has={!!query.data?.data.has_credentials} />
              <LinesField name="ca" label="Certificate authority" minRows={3} placeholder="-----BEGIN CERTIFICATE-----" hint="PEM certificate of the CA that signed Pulse's certificate, when it is not publicly trusted." />
            </div>
          </SettingsSection>
        </>
      )}
    </SectionForm>
  )
}

function Credentials({ has }: { has: boolean }) {
  const { draft, readOnly } = useSectionForm()
  return (
    <div className="flex flex-col gap-3">
      <LinesField
        name="credentials"
        label="Credentials (.creds)"
        minRows={3}
        placeholder={has ? 'Stored. Paste a new .creds file to replace it.' : '-----BEGIN NATS USER JWT-----'}
        hint={
          has ? (
            <span className="inline-flex items-center gap-1.5">
              <Badge tone="success">Stored</Badge> Never shown again. Leave empty to keep them.
            </span>
          ) : (
            'Paste the content of the .creds file Pulse issued for Chronicle.'
          )
        }
      />
      {has && !readOnly && !draft.credentials && <SwitchField name="clear_credentials" label="Remove the stored credentials" hint="Chronicle then connects without signing in." />}
    </div>
  )
}
