import * as React from 'react'
import { useForm } from '@tanstack/react-form'
import { useQuery } from '@tanstack/react-query'
import { Ellipsis, Pencil, Plus, Trash2 } from 'lucide-react'
import { Badge } from '@/components/ui/badge'
import { Button, IconButton } from '@/components/ui/button'
import { ConfirmDialog } from '@/components/ui/confirm-dialog'
import { Dialog, DialogContent, DialogFooter } from '@/components/ui/dialog'
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } from '@/components/ui/dropdown-menu'
import { ErrorState, Skeleton } from '@/components/ui/feedback'
import { Field } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { Notice } from '@/components/ui/notice'
import { Switch } from '@/components/ui/switch'
import { Tooltip } from '@/components/ui/tooltip'
import { ApiError, api, errorMessage, type Versioned } from '@/lib/api/client'
import { announce } from '@/lib/announce'
import { googleClientsQuery } from '@/lib/api/queries'
import type { GoogleClient, GoogleClientInput } from '@/lib/api/types'
import { firstError, submitTo } from '@/lib/form'
import { useAppMutation } from '@/lib/mutation'
import { useCan } from '@/lib/session'
import { clientError, IN_USE, CHANGED } from '@/features/calendars/googleClients'
import { SettingsList, SettingsRow, SettingsSection } from './SettingsPage'

const SOURCE: Record<GoogleClient['source'], string> = { default: 'Default', config: 'Configuration', settings: 'Settings' }

type Open = { kind: 'create' } | { kind: 'edit'; client: Versioned<GoogleClient> } | { kind: 'delete'; client: GoogleClient }

/** GoogleClients lists the Google OAuth clients: the default one, the configuration's and the stored ones, which can be added, changed and removed here. */
export function GoogleClients() {
  const q = useQuery(googleClientsQuery)
  const manage = useCan('settings:manage')
  const [open, setOpen] = React.useState<Open>()
  const close = () => setOpen(undefined)
  const remove = useAppMutation({
    mutationFn: (c: GoogleClient) => api.delete('/settings/google/clients/{name}', { path: { name: c.name } }).catch((e: unknown) => Promise.reject(clientError(e, 'remove'))),
    invalidate: [['settings', 'google'], ['accounts']],
    success: (_, c) => `${c.label || c.name} was removed.`,
  })
  const edit = async (c: GoogleClient) => {
    try {
      setOpen({ kind: 'edit', client: await api.getVersioned('/settings/google/clients/{name}', { path: { name: c.name } }) })
    } catch (e) {
      announce(errorMessage(e), 'error')
    }
  }

  return (
    <SettingsSection
      title="Clients"
      description="Accounts can connect through other OAuth clients, such as one of a work organization. Each account stays with the client it was connected through."
      bare
      actions={
        manage && (
          <Button onClick={() => setOpen({ kind: 'create' })}>
            <Plus aria-hidden="true" /> Add client
          </Button>
        )
      }
    >
      {q.isError ? (
        <ErrorState title="The clients could not be loaded" error={q.error} onRetry={() => void q.refetch()} />
      ) : q.isPending ? (
        <Skeleton className="h-16" />
      ) : (
        <SettingsList label="Google clients">
          {(q.data.items ?? []).map((c) => (
            <SettingsRow key={c.name}>
              <div className="min-w-0 flex-1">
                <div className="flex flex-wrap items-center gap-2">
                  <span className="truncate text-[13px] font-medium text-primary">{c.label || c.name}</span>
                  {c.label && c.label !== c.name && <span className="font-mono text-micro font-normal text-muted">{c.name}</span>}
                  <Badge>{SOURCE[c.source]}</Badge>
                  {(!c.client_id || !c.has_client_secret) && <Badge tone="warning">Not set up</Badge>}
                </div>
                <span className="mt-0.5 block truncate font-mono text-micro font-normal text-muted">{c.client_id || 'No client ID'}</span>
              </div>
              <span className="text-meta font-normal text-muted tabular">
                {c.accounts} {c.accounts === 1 ? 'account' : 'accounts'}
              </span>
              {manage && c.source === 'settings' && (
                <DropdownMenu>
                  <DropdownMenuTrigger asChild>
                    <IconButton label={`Actions for ${c.label || c.name}`} icon={<Ellipsis />} size="icon-sm" tooltip={false} />
                  </DropdownMenuTrigger>
                  <DropdownMenuContent align="end">
                    <DropdownMenuItem onSelect={() => void edit(c)}>
                      <Pencil aria-hidden="true" /> Edit
                    </DropdownMenuItem>
                    {/* aria-disabled, not disabled, keeps the item focusable so the reason is reachable from the keyboard. */}
                    <Tooltip content={c.accounts > 0 ? IN_USE : undefined} side="left">
                      <DropdownMenuItem
                        destructive
                        aria-disabled={c.accounts > 0 || undefined}
                        data-disabled={c.accounts > 0 ? '' : undefined}
                        onSelect={(e) => (c.accounts > 0 ? e.preventDefault() : setOpen({ kind: 'delete', client: c }))}
                      >
                        <Trash2 aria-hidden="true" /> Remove
                      </DropdownMenuItem>
                    </Tooltip>
                  </DropdownMenuContent>
                </DropdownMenu>
              )}
              {c.source === 'config' && <span className="text-meta font-normal text-muted">Managed by configuration</span>}
            </SettingsRow>
          ))}
        </SettingsList>
      )}
      {(open?.kind === 'create' || open?.kind === 'edit') && <ClientDialog client={open.kind === 'edit' ? open.client : undefined} onClose={close} />}
      {open?.kind === 'delete' && (
        <ConfirmDialog
          open
          onOpenChange={(o) => !o && close()}
          tone="danger"
          title={`Remove ${open.client.label || open.client.name}?`}
          description="No account uses it. It can be added again later."
          confirmLabel="Remove client"
          onConfirm={() => remove.mutateAsync(open.client)}
        />
      )}
    </SettingsSection>
  )
}

interface Values {
  name: string
  label: string
  client_id: string
  client_secret: string
  clear_client_secret: boolean
}

const FIELDS = ['name', 'label', 'client_id', 'client_secret'] as const

/** ClientDialog adds a stored client, or changes the version it was given. The secret is write-only. */
function ClientDialog({ client, onClose }: { client?: Versioned<GoogleClient>; onClose: () => void }) {
  const c = client?.data
  const editing = !!c
  const save = useAppMutation({
    mutationFn: (v: Values) => {
      const body: GoogleClientInput = {
        client_id: v.client_id.trim(),
        label: v.label.trim() || undefined,
        client_secret: v.client_secret.trim() || undefined,
        clear_client_secret: !v.client_secret.trim() && v.clear_client_secret ? true : undefined,
      }
      return api.put('/settings/google/clients/{name}', { path: { name: v.name.trim() }, body, ifMatch: client?.etag }).catch((e: unknown) => Promise.reject(clientError(e, editing ? 'edit' : 'create')))
    },
    invalidate: [['settings', 'google'], ['accounts']],
    silentErrors: true,
    forget: true, // the mutation's variables hold the client secret
    success: (r) => `${r.label || r.name} was saved.`,
    onSuccess: onClose,
  })
  const form = useForm({
    defaultValues: { name: c?.name ?? '', label: c?.label === c?.name ? '' : (c?.label ?? ''), client_id: c?.client_id ?? '', client_secret: '', clear_client_secret: false } as Values,
    canSubmitWhenInvalid: true,
    validators: { onSubmitAsync: ({ value }) => submitTo(() => save.mutateAsync(value), FIELDS) },
  })
  const conflict = save.error instanceof ApiError && save.error.status === 412
  const inUse = (c?.accounts ?? 0) > 0

  return (
    <Dialog open onOpenChange={(o) => !o && onClose()}>
      <DialogContent title={editing ? `Edit ${c.label || c.name}` : 'Add a Google client'} description="Create the OAuth client in the Google Cloud console, of the type “Web application”, with the redirect address above." size="lg">
        <form
          noValidate
          autoComplete="off"
          className="flex flex-col gap-4"
          onSubmit={(e) => {
            e.preventDefault()
            void form.handleSubmit()
          }}
        >
          {conflict ? (
            <Notice tone="danger">{CHANGED}</Notice>
          ) : (
            <form.Subscribe selector={(s) => firstError(s.errors)}>{(error) => error && <Notice tone="danger">{error}</Notice>}</form.Subscribe>
          )}
          {c && inUse && <Notice tone="neutral">{c.accounts} {c.accounts === 1 ? 'account uses' : 'accounts use'} this client: its client ID cannot change and its secret cannot be removed, but a new secret can replace it.</Notice>}
          <div className="grid gap-4 sm:grid-cols-2">
            <form.Field name="name" validators={{ onSubmit: ({ value }) => (/^[a-z0-9][a-z0-9_-]{0,31}$/.test(value.trim()) ? (value.trim() === 'default' ? 'default is reserved' : undefined) : 'Lowercase letters, digits, - and _, up to 32; it cannot be changed later') }}>
              {(f) => (
                <Field label="Name" required hint={editing ? 'Fixed for good.' : 'Fixed for good, such as work.'} error={firstError(f.state.meta.errors)}>
                  {(p) => <Input {...p} readOnly={editing} spellCheck={false} autoCapitalize="none" className="font-mono text-[13px]" placeholder="work" value={f.state.value} onBlur={f.handleBlur} onChange={(e) => f.handleChange(e.target.value)} />}
                </Field>
              )}
            </form.Field>
            <form.Field name="label">
              {(f) => (
                <Field label="Label" hint="Shown when connecting an account. Default: the name." error={firstError(f.state.meta.errors)}>
                  {(p) => <Input {...p} placeholder="Work (Example Corp)" value={f.state.value} onBlur={f.handleBlur} onChange={(e) => f.handleChange(e.target.value)} />}
                </Field>
              )}
            </form.Field>
          </div>
          <form.Field name="client_id" validators={{ onSubmit: ({ value }) => (value.trim() ? undefined : 'Enter the client ID') }}>
            {(f) => (
              <Field label="Client ID" required error={firstError(f.state.meta.errors)}>
                {(p) => <Input {...p} spellCheck={false} autoCapitalize="none" className="font-mono text-[13px]" placeholder="1234-abc.apps.googleusercontent.com" value={f.state.value} onBlur={f.handleBlur} onChange={(e) => f.handleChange(e.target.value)} />}
              </Field>
            )}
          </form.Field>
          <form.Field name="client_secret">
            {(f) => (
              <Field label="Client secret" required={!editing} hint={editing && c.has_client_secret ? 'Stored, and never shown again. Leave empty to keep it.' : undefined} error={firstError(f.state.meta.errors)}>
                {(p) => <Input {...p} type="password" autoComplete="new-password" spellCheck={false} className="font-mono text-[13px]" placeholder={editing && c.has_client_secret ? '•••••••• stored — type to replace' : 'GOCSPX-…'} value={f.state.value} onBlur={f.handleBlur} onChange={(e) => f.handleChange(e.target.value)} />}
              </Field>
            )}
          </form.Field>
          {editing && c.has_client_secret && (
            <form.Field name="clear_client_secret">
              {(f) => (
                <div className="flex items-center gap-3">
                  <Switch id="google-client-clear" checked={f.state.value} onCheckedChange={f.handleChange} />
                  <label htmlFor="google-client-clear" className="text-[13px] font-medium text-primary">
                    Remove the stored secret
                  </label>
                </div>
              )}
            </form.Field>
          )}
          <DialogFooter className="mt-2">
            <Button onClick={onClose}>Cancel</Button>
            <form.Subscribe selector={(s) => s.isSubmitting}>
              {(busy) => (
                <Button type="submit" variant="primary" disabled={busy || conflict}>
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
