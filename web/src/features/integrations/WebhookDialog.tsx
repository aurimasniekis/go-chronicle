import * as React from 'react'
import { useForm } from '@tanstack/react-form'
import { useQuery } from '@tanstack/react-query'
import { Plus } from 'lucide-react'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import { Chip } from '@/components/ui/chip'
import { Dialog, DialogContent, DialogFooter } from '@/components/ui/dialog'
import { Skeleton } from '@/components/ui/feedback'
import { Field } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { Notice } from '@/components/ui/notice'
import { Switch } from '@/components/ui/switch'
import { CalendarDot } from '@/features/calendars/CalendarDot'
import { PRIVACY_LEVELS } from '@/features/calendars/policy'
import { ApiError, api, type Versioned } from '@/lib/api/client'
import { calendarsQuery, eventTypesQuery } from '@/lib/api/queries'
import type { Calendar, Webhook, WebhookInput } from '@/lib/api/types'
import { firstError, submitTo } from '@/lib/form'
import { useAppMutation } from '@/lib/mutation'
import { cn } from '@/lib/utils'

interface Values {
  name: string
  url: string
  calendars: string[]
  event_types: string[]
  privacy: WebhookInput['privacy']
  enabled: boolean
  timeout_s: string
  max_attempts: string
}

const FIELDS = ['name', 'url', 'calendars', 'event_types', 'privacy', 'timeout_s', 'max_attempts', 'slug'] as const

function initial(w?: Webhook): Values {
  return {
    name: w?.name ?? '',
    url: w?.url ?? '',
    calendars: w?.calendars ?? [],
    event_types: w?.event_types ?? [],
    privacy: w?.privacy ?? 'basic',
    enabled: w?.enabled ?? true,
    timeout_s: w?.timeout_s ? String(w.timeout_s) : '',
    max_attempts: w?.max_attempts ? String(w.max_attempts) : '',
  }
}

const whole = (s: string) => (s.trim() === '' ? undefined : Number(s))

function toInput(v: Values): WebhookInput {
  return {
    name: v.name.trim(),
    url: v.url.trim(),
    calendars: v.calendars,
    event_types: v.event_types,
    privacy: v.privacy,
    enabled: v.enabled,
    timeout_s: whole(v.timeout_s),
    max_attempts: whole(v.max_attempts),
  }
}

const positive = (s: string, max: number) => (s.trim() === '' || (/^\d+$/.test(s.trim()) && Number(s) >= 1 && Number(s) <= max) ? undefined : `A whole number from 1 to ${max}`)

/** WebhookDialog creates a webhook, or edits the version it was given. A new webhook's secret goes to `onCreated`, to be shown once. */
export function WebhookDialog({ webhook, onClose, onCreated }: { webhook?: Versioned<Webhook>; onClose: () => void; onCreated: (w: Webhook, secret: string) => void }) {
  const editing = !!webhook
  const save = useAppMutation({
    mutationFn: async (v: Values) => {
      if (webhook) return { webhook: await api.put('/webhooks/{id}', { path: { id: webhook.data.id }, body: toInput(v), ifMatch: webhook.etag }), secret: '' }
      return api.post('/webhooks', { body: toInput(v) })
    },
    invalidate: [['webhook']],
    silentErrors: true,
    forget: true,
    success: (r) => (editing ? `${r.webhook.name} was saved.` : `${r.webhook.name} was created.`),
    onSuccess: (r) => (editing ? onClose() : onCreated(r.webhook, r.secret)),
  })
  const form = useForm({
    defaultValues: initial(webhook?.data),
    canSubmitWhenInvalid: true,
    validators: { onSubmitAsync: ({ value }) => submitTo(() => save.mutateAsync(value), FIELDS) },
  })
  const conflict = save.error instanceof ApiError && save.error.status === 412

  return (
    <Dialog open onOpenChange={(o) => !o && onClose()}>
      <DialogContent title={editing ? `Edit ${webhook.data.name}` : 'New webhook'} description="Chronicle sends a signed POST to the address for every published event that matches." size="xl">
        <form
          noValidate
          className="flex flex-col gap-5"
          onSubmit={(e) => {
            e.preventDefault()
            void form.handleSubmit()
          }}
        >
          {conflict ? (
            <Notice tone="danger">Someone else changed this webhook after you opened it. Close the dialog and open it again to see their version.</Notice>
          ) : (
            <form.Subscribe selector={(s) => firstError(s.errors)}>{(error) => error && <Notice tone="danger">{error}</Notice>}</form.Subscribe>
          )}
          <div className="grid gap-4 sm:grid-cols-[1fr_2fr]">
            <form.Field name="name" validators={{ onSubmit: ({ value }) => (value.trim() ? undefined : 'Enter a name') }}>
              {(f) => (
                <Field label="Name" required error={firstError(f.state.meta.errors)}>
                  {(p) => <Input {...p} autoComplete="off" placeholder="Home Assistant" value={f.state.value} onBlur={f.handleBlur} onChange={(e) => f.handleChange(e.target.value)} />}
                </Field>
              )}
            </form.Field>
            <form.Field name="url" validators={{ onSubmit: ({ value }) => (/^https?:\/\/\S+$/.test(value.trim()) ? undefined : 'An address such as https://example.com/hooks/chronicle') }}>
              {(f) => (
                <Field label="Address" required error={firstError(f.state.meta.errors)}>
                  {(p) => (
                    <Input
                      {...p}
                      type="url"
                      inputMode="url"
                      autoComplete="off"
                      spellCheck={false}
                      className="font-mono text-[13px]"
                      placeholder="https://example.com/hooks/chronicle"
                      value={f.state.value}
                      onBlur={f.handleBlur}
                      onChange={(e) => f.handleChange(e.target.value)}
                    />
                  )}
                </Field>
              )}
            </form.Field>
          </div>

          <form.Field name="calendars">
            {(f) => <CalendarPicker value={f.state.value} onChange={f.handleChange} error={firstError(f.state.meta.errors)} />}
          </form.Field>

          <form.Field name="event_types">
            {(f) => <EventTypePicker value={f.state.value} onChange={f.handleChange} error={firstError(f.state.meta.errors)} />}
          </form.Field>

          <form.Field name="privacy">
            {(f) => (
              <fieldset>
                <legend className="mb-1.5 text-meta text-secondary">Most a delivery reveals</legend>
                <div className="grid gap-2 sm:grid-cols-3">
                  {PRIVACY_LEVELS.map((l) => (
                    <label
                      key={l.value}
                      className={cn(
                        'flex cursor-pointer flex-col gap-0.5 rounded-md border px-3 py-2 transition-colors duration-150 ease-standard has-[:focus-visible]:ring-[3px] has-[:focus-visible]:ring-accent/25',
                        f.state.value === l.value ? 'border-accent bg-accent-soft' : 'border-default hover:border-strong',
                      )}
                    >
                      <span className="flex items-center gap-2 text-[13px] font-medium text-primary">
                        <input type="radio" name="privacy" value={l.value} checked={f.state.value === l.value} onChange={() => f.handleChange(l.value)} className="accent-[var(--accent-primary)]" />
                        {l.label}
                      </span>
                      <span className="text-meta font-normal text-muted">{l.description}</span>
                    </label>
                  ))}
                </div>
                <p className="mt-1.5 text-meta font-normal text-muted">A calendar&apos;s own publishing level still applies; the lower of the two wins.</p>
              </fieldset>
            )}
          </form.Field>

          <div className="grid gap-4 sm:grid-cols-3">
            <form.Field name="timeout_s" validators={{ onSubmit: ({ value }) => positive(value, 60) }}>
              {(f) => (
                <Field label="Timeout" hint="Seconds; 10 by default." error={firstError(f.state.meta.errors)}>
                  {(p) => <Input {...p} inputMode="numeric" className="tabular" placeholder="10" value={f.state.value} onBlur={f.handleBlur} onChange={(e) => f.handleChange(e.target.value)} />}
                </Field>
              )}
            </form.Field>
            <form.Field name="max_attempts" validators={{ onSubmit: ({ value }) => positive(value, 50) }}>
              {(f) => (
                <Field label="Attempts" hint="Before giving up; 8 by default." error={firstError(f.state.meta.errors)}>
                  {(p) => <Input {...p} inputMode="numeric" className="tabular" placeholder="8" value={f.state.value} onBlur={f.handleBlur} onChange={(e) => f.handleChange(e.target.value)} />}
                </Field>
              )}
            </form.Field>
            <form.Field name="enabled">
              {(f) => (
                <div className="flex items-center gap-3 sm:pt-6">
                  <Switch id="webhook-enabled" checked={f.state.value} onCheckedChange={f.handleChange} />
                  <label htmlFor="webhook-enabled" className="text-[13px] font-medium text-primary">
                    Enabled
                  </label>
                </div>
              )}
            </form.Field>
          </div>

          <DialogFooter className="mt-1">
            <Button onClick={onClose}>Cancel</Button>
            <form.Subscribe selector={(s) => s.isSubmitting}>
              {(busy) => (
                <Button type="submit" variant="primary" disabled={busy || conflict}>
                  {busy ? 'Saving…' : editing ? 'Save' : 'Create webhook'}
                </Button>
              )}
            </form.Subscribe>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  )
}

function CalendarPicker({ value, onChange, error }: { value: string[]; onChange: (v: string[]) => void; error?: string }) {
  const calendars = useQuery(calendarsQuery)
  const groups = React.useMemo(() => {
    const m = new Map<string, Calendar[]>()
    for (const c of calendars.data ?? []) if (!c.removed) m.set(c.account_name, [...(m.get(c.account_name) ?? []), c])
    return [...m.entries()]
  }, [calendars.data])
  const toggle = (id: string, on: boolean) => onChange(on ? [...value, id] : value.filter((x) => x !== id))
  return (
    <fieldset>
      <div className="mb-1.5 flex items-baseline justify-between gap-3">
        <legend className="text-meta text-secondary">Calendars</legend>
        {value.length > 0 && (
          <Button variant="link" size="sm" className="h-auto text-meta" onClick={() => onChange([])}>
            Use all
          </Button>
        )}
      </div>
      <div className="max-h-48 overflow-y-auto rounded-md border border-default px-3 py-1.5">
        {calendars.isPending && <Skeleton className="my-1.5 h-16" />}
        {calendars.isError && <p className="py-1.5 text-meta text-danger-fg">The calendars could not be loaded.</p>}
        {calendars.data?.length === 0 && <p className="py-1.5 text-meta font-normal text-muted">No calendars are connected yet.</p>}
        {groups.map(([account, cals]) => (
          <div key={account} className="py-1">
            <p className="py-1 text-micro text-muted">{account}</p>
            <ul aria-label={account}>
              {cals.map((c) => (
                <li key={c.id} className="flex items-center gap-2.5 py-1">
                  <Checkbox id={`wh-cal-${c.id}`} checked={value.includes(c.id)} onCheckedChange={(on) => toggle(c.id, on === true)} />
                  <label htmlFor={`wh-cal-${c.id}`} className="flex min-w-0 flex-1 items-center gap-2 text-[13px] text-primary">
                    <CalendarDot color={c.color} />
                    <span className="truncate">{c.name}</span>
                    {c.alias && <span className="font-mono text-micro font-normal text-muted">{c.alias}</span>}
                  </label>
                  {!c.publishing.enabled && <Badge>Not publishing</Badge>}
                </li>
              ))}
            </ul>
          </div>
        ))}
      </div>
      <p className={`mt-1.5 text-meta font-normal ${error ? 'text-danger-fg' : 'text-muted'}`}>
        {error ?? (value.length === 0 ? 'None chosen: every calendar that publishes.' : 'Only calendars that publish send events; turn publishing on in Calendars.')}
      </p>
    </fieldset>
  )
}

function EventTypePicker({ value, onChange, error }: { value: string[]; onChange: (v: string[]) => void; error?: string }) {
  const types = useQuery(eventTypesQuery)
  const [pattern, setPattern] = React.useState('')
  const names = (types.data ?? []).map((t) => t.name)
  const custom = value.filter((v) => !names.includes(v))
  const groups = React.useMemo(() => {
    const m = new Map<string, string[]>()
    for (const t of types.data ?? []) {
      const g = t.name.split('.')[0] ?? t.name
      m.set(g, [...(m.get(g) ?? []), t.name])
    }
    return [...m.entries()]
  }, [types.data])
  const add = () => {
    const p = pattern.trim()
    if (p && !value.includes(p)) onChange([...value, p])
    setPattern('')
  }
  return (
    <fieldset>
      <div className="mb-1.5 flex items-baseline justify-between gap-3">
        <legend className="text-meta text-secondary">Events</legend>
        {value.length > 0 && (
          <Button variant="link" size="sm" className="h-auto text-meta" onClick={() => onChange([])}>
            Send all
          </Button>
        )}
      </div>
      <div className="rounded-md border border-default px-3 py-2">
        {types.isPending && <Skeleton className="h-16" />}
        {groups.map(([group, list]) => (
          <div key={group} className="py-1">
            <p className="py-0.5 text-micro text-muted capitalize">{group}</p>
            <ul aria-label={group} className="grid gap-x-4 sm:grid-cols-4">
              {list.map((n) => (
                <li key={n} className="flex items-center gap-2 py-0.5">
                  <Checkbox id={`wh-type-${n}`} checked={value.includes(n)} onCheckedChange={(on) => onChange(on === true ? [...value, n] : value.filter((x) => x !== n))} />
                  <label htmlFor={`wh-type-${n}`} className="truncate font-mono text-[12.5px] text-primary">
                    {n.slice(group.length + 1)}
                  </label>
                </li>
              ))}
            </ul>
          </div>
        ))}
        <div className="mt-1.5 flex flex-wrap items-center gap-1.5 border-t border-subtle pt-2">
          {custom.map((c) => (
            <Chip key={c} tone="primary" removeLabel={c} onRemove={() => onChange(value.filter((x) => x !== c))}>
              <span className="font-mono">{c}</span>
            </Chip>
          ))}
          <div className="flex min-w-48 flex-1 items-center gap-1.5">
            <Input
              aria-label="Pattern"
              className="h-7 font-mono text-[12.5px]"
              placeholder="Pattern, such as event.* or proposal.applied"
              spellCheck={false}
              value={pattern}
              onChange={(e) => setPattern(e.target.value)}
              onKeyDown={(e) => {
                if (e.key === 'Enter') {
                  e.preventDefault()
                  add()
                }
              }}
            />
            <Button size="sm" onClick={add} disabled={!pattern.trim()}>
              <Plus aria-hidden="true" /> Add
            </Button>
          </div>
        </div>
      </div>
      <p className={`mt-1.5 text-meta font-normal ${error ? 'text-danger-fg' : 'text-muted'}`}>{error ?? (value.length === 0 ? 'None chosen: every event.' : `${value.length} chosen.`)}</p>
    </fieldset>
  )
}
