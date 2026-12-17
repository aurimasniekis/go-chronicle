import { useForm } from '@tanstack/react-form'
import { useQuery } from '@tanstack/react-query'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import { Dialog, DialogContent, DialogFooter } from '@/components/ui/dialog'
import { Skeleton } from '@/components/ui/feedback'
import { Field } from '@/components/ui/field'
import { Input, Textarea } from '@/components/ui/input'
import { Notice } from '@/components/ui/notice'
import { Segmented } from '@/components/ui/segmented'
import { Switch } from '@/components/ui/switch'
import { ApiError, api, type Versioned } from '@/lib/api/client'
import { firstError, submitTo } from '@/lib/form'
import { useAppMutation } from '@/lib/mutation'
import { changesCalendars, toolLabel } from './access'
import { mcpToolsQuery, type McpClient, type McpClientInput } from './queries'

interface Values {
  name: string
  description: string
  enabled: boolean
  rate: string
  expires: string
  allTools: 'all' | 'some'
  tools: string[]
}

const FIELDS = ['name', 'description', 'rate_per_minute', 'expires_at', 'tools', 'slug'] as const

/** The date part of a stored instant, for a date field. */
const dateOf = (s?: string) => (s && !s.startsWith('0001') ? s.slice(0, 10) : '')

function initial(c?: McpClient): Values {
  const tools = c?.tools ?? []
  return {
    name: c?.name ?? '',
    description: c?.description ?? '',
    enabled: c?.enabled ?? true,
    rate: c ? String(c.rate_per_minute) : '',
    expires: dateOf(c?.expires_at),
    allTools: tools.length ? 'some' : 'all',
    tools,
  }
}

function toInput(v: Values): McpClientInput {
  return {
    name: v.name.trim(),
    description: v.description.trim(),
    enabled: v.enabled,
    // Left out: the server's default.
    rate_per_minute: v.rate.trim() ? Number(v.rate) : undefined,
    // The end of the chosen day, in this browser's zone.
    expires_at: v.expires ? new Date(`${v.expires}T23:59:59`).toISOString() : undefined,
    tools: v.allTools === 'all' ? [] : v.tools,
  }
}

/** ClientDialog adds an MCP client, or edits the version it was given. A new client's token goes to `onCreated`, to be shown once. */
export function ClientDialog({ client, onClose, onCreated }: { client?: Versioned<McpClient>; onClose: () => void; onCreated: (c: McpClient, token: string) => void }) {
  const editing = !!client
  const save = useAppMutation({
    mutationFn: async (v: Values) => {
      if (client) return { client: await api.put('/mcp-clients/{id}', { path: { id: client.data.id }, body: toInput(v), ifMatch: client.etag }), token: '' }
      return api.post('/mcp-clients', { body: toInput(v) })
    },
    invalidate: [['mcp-clients']],
    silentErrors: true,
    forget: true,
    success: (r) => (editing ? `${r.client.name} was saved.` : `${r.client.name} was added.`),
    onSuccess: (r) => (editing ? onClose() : onCreated(r.client, r.token)),
  })
  const form = useForm({
    defaultValues: initial(client?.data),
    canSubmitWhenInvalid: true,
    validators: { onSubmitAsync: ({ value }) => submitTo(() => save.mutateAsync(value), FIELDS) },
  })
  const conflict = save.error instanceof ApiError && save.error.status === 412

  return (
    <Dialog open onOpenChange={(o) => !o && onClose()}>
      <DialogContent
        title={editing ? `Edit ${client.data.name}` : 'New MCP client'}
        description={editing ? undefined : 'An assistant that reads your calendars and proposes changes over MCP. It gets a token now, and sees only the calendars you grant it afterwards.'}
        size="lg"
      >
        <form
          noValidate
          className="flex flex-col gap-5"
          onSubmit={(e) => {
            e.preventDefault()
            void form.handleSubmit()
          }}
        >
          {conflict ? (
            <Notice tone="danger">Someone else changed this client after you opened it. Close the dialog and open it again to see their version.</Notice>
          ) : (
            <form.Subscribe selector={(s) => firstError(s.errors)}>{(error) => error && <Notice tone="danger">{error}</Notice>}</form.Subscribe>
          )}
          <form.Field name="name" validators={{ onSubmit: ({ value }) => (value.trim() ? undefined : 'Enter a name') }}>
            {(f) => (
              <Field label="Name" required error={firstError(f.state.meta.errors)}>
                {(p) => <Input {...p} autoComplete="off" placeholder="Claude on my laptop" value={f.state.value} onBlur={f.handleBlur} onChange={(e) => f.handleChange(e.target.value)} />}
              </Field>
            )}
          </form.Field>
          <form.Field name="description">
            {(f) => (
              <Field label="Description" hint="For you: what the client is and who runs it." error={firstError(f.state.meta.errors)}>
                {(p) => <Textarea {...p} minRows={2} maxRows={6} value={f.state.value} onBlur={f.handleBlur} onChange={(e) => f.handleChange(e.target.value)} />}
              </Field>
            )}
          </form.Field>
          <div className="grid gap-4 sm:grid-cols-2">
            <form.Field name="rate" validators={{ onSubmit: ({ value }) => (value.trim() === '' || (/^\d+$/.test(value.trim()) && Number(value) <= 10000) ? undefined : 'A whole number from 0 to 10,000') }}>
              {(f) => (
                <Field label="Requests per minute" hint="Empty for the default, 120; 0 for no limit." error={firstError(f.state.meta.errors)}>
                  {(p) => <Input {...p} type="number" inputMode="numeric" min={0} max={10000} className="tabular" placeholder="120" value={f.state.value} onBlur={f.handleBlur} onChange={(e) => f.handleChange(e.target.value)} />}
                </Field>
              )}
            </form.Field>
            <form.Field name="expires">
              {(f) => (
                <Field label="Stops working after" hint="Empty: never." error={firstError(f.state.meta.errors)}>
                  {(p) => <Input {...p} type="date" value={f.state.value} onBlur={f.handleBlur} onChange={(e) => f.handleChange(e.target.value)} />}
                </Field>
              )}
            </form.Field>
          </div>
          <form.Field name="enabled">
            {(f) => (
              <div className="flex items-start gap-3">
                <Switch id="mcp-enabled" checked={f.state.value} onCheckedChange={f.handleChange} className="mt-0.5" />
                <label htmlFor="mcp-enabled" className="text-[13px] font-medium text-primary">
                  Enabled
                  <span className="block text-meta font-normal text-muted">A disabled client is refused, whatever its tokens.</span>
                </label>
              </div>
            )}
          </form.Field>
          <form.Field name="allTools">
            {(f) => (
              <div className="flex flex-col items-start gap-1.5">
                <span className="text-meta text-secondary">Tools</span>
                <Segmented
                  label="Tools"
                  value={f.state.value}
                  onValueChange={f.handleChange}
                  options={[
                    { value: 'all', label: 'All tools' },
                    { value: 'some', label: 'Only selected' },
                  ]}
                />
              </div>
            )}
          </form.Field>
          <form.Subscribe selector={(s) => s.values.allTools}>
            {(all) =>
              all === 'some' && (
                <form.Field name="tools" validators={{ onSubmit: ({ value }) => (value.length ? undefined : 'Select at least one tool, or allow all') }}>
                  {(f) => <ToolPicker value={f.state.value} onChange={f.handleChange} error={firstError(f.state.meta.errors)} />}
                </form.Field>
              )
            }
          </form.Subscribe>
          <DialogFooter className="mt-2">
            <Button onClick={onClose}>Cancel</Button>
            <form.Subscribe selector={(s) => s.isSubmitting}>
              {(busy) => (
                <Button type="submit" variant="primary" disabled={busy}>
                  {busy ? 'Saving…' : editing ? 'Save' : 'Add client'}
                </Button>
              )}
            </form.Subscribe>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  )
}

/** ToolPicker chooses the tools a client may call, those that read apart from those that change. */
function ToolPicker({ value, onChange, error }: { value: string[]; onChange: (v: string[]) => void; error?: string }) {
  const tools = useQuery(mcpToolsQuery)
  if (tools.isPending) return <Skeleton className="h-32" />
  const all = tools.data ?? []
  // Tools stored earlier that the server no longer offers stay visible, so they can be removed.
  const known = [...all, ...value.filter((t) => !all.includes(t))]
  const groups = [
    { label: 'Read', items: known.filter((t) => !changesCalendars(t)) },
    { label: 'Change', items: known.filter(changesCalendars) },
  ]
  return (
    <div>
      <div className="grid gap-4 rounded-md border border-default p-3 sm:grid-cols-2">
        {groups.map((g) => (
          <fieldset key={g.label}>
            <legend className="mb-1.5 flex w-full items-center justify-between text-micro text-muted">
              {g.label}
              <button
                type="button"
                className="rounded-xs text-micro text-muted hover:text-primary"
                onClick={() => {
                  const every = g.items.every((t) => value.includes(t))
                  onChange(every ? value.filter((t) => !g.items.includes(t)) : [...new Set([...value, ...g.items])])
                }}
              >
                {g.items.every((t) => value.includes(t)) ? 'None' : 'All'}
              </button>
            </legend>
            <ul className="flex flex-col gap-1.5">
              {g.items.map((t) => (
                <li key={t} className="flex items-center gap-2.5">
                  <Checkbox id={`tool-${t}`} checked={value.includes(t)} onCheckedChange={(on) => onChange(on === true ? [...value, t] : value.filter((x) => x !== t))} />
                  <label htmlFor={`tool-${t}`} className="min-w-0 text-[13px] text-primary">
                    {toolLabel(t)} <span className="font-mono text-micro font-normal text-muted">{t}</span>
                  </label>
                </li>
              ))}
            </ul>
          </fieldset>
        ))}
      </div>
      {error && (
        <p role="alert" className="mt-1.5 text-meta font-normal text-danger-fg">
          {error}
        </p>
      )}
    </div>
  )
}
