import * as React from 'react'
import { Link } from '@tanstack/react-router'
import { useForm } from '@tanstack/react-form'
import { ChevronDown, Plus, Server } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { Dialog, DialogContent, DialogFooter } from '@/components/ui/dialog'
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } from '@/components/ui/dropdown-menu'
import { Field } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { Notice } from '@/components/ui/notice'
import { announce } from '@/lib/announce'
import { api } from '@/lib/api/client'
import type { CalDAVInput } from '@/lib/api/types'
import { firstError, submitTo } from '@/lib/form'
import { useAppMutation } from '@/lib/mutation'
import { useCan } from '@/lib/session'
import { googleErrorText } from '@/lib/signin'
import { startGoogle, useGoogleClients } from './googleClients'

type Open = 'caldav' | 'google-setup' | undefined

/** ConnectAccount offers the two kinds of account: Google, by its consent page, and CalDAV, by a form. */
export function ConnectAccount({ variant = 'primary', label = 'Connect account' }: { variant?: 'primary' | 'secondary'; label?: string }) {
  const [open, setOpen] = React.useState<Open>()
  const settingsReadable = useCan('settings:read')
  // Until the clients are known the server answers if Google is not set up.
  const { clients, ready } = useGoogleClients()
  const googleReady = !clients || ready.length > 0
  // With one usable client the menu is the same as ever; with several, each gets an item. Whoever may read settings also sees the unusable ones, disabled.
  const several = ready.length >= 2 || (settingsReadable && ready.length > 0 && (clients?.length ?? 0) >= 2)
  const start = useAppMutation({
    mutationFn: (client?: string) => startGoogle(client),
    onSuccess: ({ url }) => window.location.assign(url),
  })

  return (
    <>
      <DropdownMenu>
        <DropdownMenuTrigger asChild>
          <Button variant={variant} disabled={start.isPending}>
            <Plus aria-hidden="true" />
            {start.isPending ? 'Opening Google…' : label}
            <ChevronDown aria-hidden="true" className="-mr-1 opacity-70" />
          </Button>
        </DropdownMenuTrigger>
        <DropdownMenuContent align="end" className="w-72">
          {several && clients ? (
            clients.map((c) => (
              <DropdownMenuItem key={c.name} className="h-auto items-start py-2" disabled={!c.ready} onSelect={() => start.mutate(c.name)}>
                <GoogleMark />
                <span className="flex flex-col">
                  <span className="text-primary">Google — {c.label || c.name}</span>
                  <span className="text-meta font-normal text-muted">{c.ready ? 'Sign in with Google to allow access.' : settingsReadable ? 'Not set up: add its client ID and secret in Settings → Google.' : 'Not set up. Ask an administrator.'}</span>
                </span>
              </DropdownMenuItem>
            ))
          ) : (
            <DropdownMenuItem className="h-auto items-start py-2" onSelect={() => (googleReady ? start.mutate(ready[0]?.name) : setOpen('google-setup'))}>
              <GoogleMark />
              <span className="flex flex-col">
                <span className="text-primary">Google</span>
                <span className="text-meta font-normal text-muted">Sign in with Google to allow access.</span>
              </span>
            </DropdownMenuItem>
          )}
          <DropdownMenuItem className="h-auto items-start py-2" onSelect={() => setOpen('caldav')}>
            <Server className="mt-0.5" aria-hidden="true" />
            <span className="flex flex-col">
              <span className="text-primary">CalDAV</span>
              <span className="text-meta font-normal text-muted">iCloud, Fastmail, Nextcloud, Radicale and others.</span>
            </span>
          </DropdownMenuItem>
        </DropdownMenuContent>
      </DropdownMenu>
      {open === 'caldav' && <CalDAVDialog onClose={() => setOpen(undefined)} />}
      {open === 'google-setup' && (
        <Dialog open onOpenChange={(o) => !o && setOpen(undefined)}>
          <DialogContent title="Google is not set up yet" description="Chronicle needs an OAuth client of its own before Google accounts can be connected." size="sm">
            <Notice tone="warning">
              {settingsReadable ? 'Add the client ID and secret of a Google Cloud OAuth client in Settings → Google, then connect again.' : 'Ask an administrator to add a Google OAuth client, then connect again.'}
            </Notice>
            <DialogFooter>
              <Button onClick={() => setOpen(undefined)}>Close</Button>
              {settingsReadable && (
                <Button asChild variant="primary">
                  <Link to="/settings/google">Open Google settings</Link>
                </Button>
              )}
            </DialogFooter>
          </DialogContent>
        </Dialog>
      )}
    </>
  )
}

function GoogleMark() {
  return (
    <span aria-hidden="true" className="mt-0.5 flex size-4 items-center justify-center text-[13px] font-bold">
      G
    </span>
  )
}

const FIELDS = ['name', 'url', 'username', 'password', 'email'] as const

function CalDAVDialog({ onClose }: { onClose: () => void }) {
  const connect = useAppMutation({
    mutationFn: (body: CalDAVInput) => api.post('/accounts/caldav', { body: { ...body, name: body.name.trim(), url: body.url.trim(), username: body.username.trim(), email: body.email?.trim() } }),
    invalidate: [['accounts'], ['calendars']],
    silentErrors: true,
    success: (a) => `${a.name} is connected. Its calendars are being synchronized.`,
    onSuccess: onClose,
  })
  const form = useForm({
    defaultValues: { name: '', url: '', username: '', password: '', email: '' } as CalDAVInput,
    canSubmitWhenInvalid: true,
    validators: { onSubmitAsync: ({ value }) => submitTo(() => connect.mutateAsync(value), FIELDS) },
  })
  const required = (label: string) => ({ onSubmit: ({ value }: { value: string | undefined }) => (value?.trim() ? undefined : `Enter the ${label}`) })

  return (
    <Dialog open onOpenChange={(o) => !o && onClose()}>
      <DialogContent title="Connect a CalDAV account" description="Chronicle checks the credentials and lists the calendars before anything is stored." size="lg">
        <form
          noValidate
          autoComplete="off"
          className="flex flex-col gap-4"
          onSubmit={(e) => {
            e.preventDefault()
            void form.handleSubmit()
          }}
        >
          <form.Subscribe selector={(s) => firstError(s.errors)}>{(error) => error && <Notice tone="danger">{error}</Notice>}</form.Subscribe>
          <form.Field name="url" validators={required('server address')}>
            {(f) => (
              <Field label="Server address" required hint="The server, or your calendar home, such as https://dav.example.com/." error={firstError(f.state.meta.errors)}>
                {(p) => <Input {...p} type="url" inputMode="url" spellCheck={false} autoCapitalize="none" placeholder="https://" value={f.state.value} onBlur={f.handleBlur} onChange={(e) => f.handleChange(e.target.value)} />}
              </Field>
            )}
          </form.Field>
          <div className="grid gap-4 sm:grid-cols-2">
            <form.Field name="username" validators={required('username')}>
              {(f) => (
                <Field label="Username" required error={firstError(f.state.meta.errors)}>
                  {(p) => <Input {...p} spellCheck={false} autoCapitalize="none" autoComplete="username" value={f.state.value} onBlur={f.handleBlur} onChange={(e) => f.handleChange(e.target.value)} />}
                </Field>
              )}
            </form.Field>
            <form.Field name="password" validators={required('password')}>
              {(f) => (
                <Field label="Password" required hint="An app password where the provider offers one." error={firstError(f.state.meta.errors)}>
                  {(p) => <Input {...p} type="password" autoComplete="new-password" value={f.state.value} onBlur={f.handleBlur} onChange={(e) => f.handleChange(e.target.value)} />}
                </Field>
              )}
            </form.Field>
          </div>
          <div className="grid gap-4 sm:grid-cols-2">
            <form.Field name="name">
              {(f) => (
                <Field label="Name" hint="Default: the username and host." error={firstError(f.state.meta.errors)}>
                  {(p) => <Input {...p} placeholder="Personal" value={f.state.value} onBlur={f.handleBlur} onChange={(e) => f.handleChange(e.target.value)} />}
                </Field>
              )}
            </form.Field>
            <form.Field name="email">
              {(f) => (
                <Field label="Your calendar e-mail" hint="Recognizes your entry among the attendees of invitations." error={firstError(f.state.meta.errors)}>
                  {(p) => <Input {...p} type="email" spellCheck={false} autoCapitalize="none" value={f.state.value ?? ''} onBlur={f.handleBlur} onChange={(e) => f.handleChange(e.target.value)} />}
                </Field>
              )}
            </form.Field>
          </div>
          <DialogFooter className="mt-2">
            <Button onClick={onClose}>Cancel</Button>
            <form.Subscribe selector={(s) => s.isSubmitting}>
              {(busy) => (
                <Button type="submit" variant="primary" disabled={busy}>
                  {busy ? 'Connecting…' : 'Connect'}
                </Button>
              )}
            </form.Subscribe>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  )
}

/** reportGoogle shows what Google's redirect back to /calendars said. */
export function reportGoogle(connected: string | undefined, error: string | undefined) {
  if (connected) announce(`The Google account is connected. Its calendars are being synchronized.`, 'success')
  if (error) announce(googleErrorText(error), 'error')
}
