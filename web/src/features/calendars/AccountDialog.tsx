import { useForm } from '@tanstack/react-form'
import { Button } from '@/components/ui/button'
import { Dialog, DialogContent, DialogFooter } from '@/components/ui/dialog'
import { Field } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { Notice } from '@/components/ui/notice'
import { Switch } from '@/components/ui/switch'
import { ApiError, api, type Versioned } from '@/lib/api/client'
import type { Account } from '@/lib/api/types'
import { firstError, submitTo } from '@/lib/form'
import { useAppMutation } from '@/lib/mutation'

interface Values {
  name: string
  email: string
  enabled: boolean
  password: string
}

/** AccountDialog changes an account's name, e-mail and whether it synchronizes; for CalDAV also the password. */
export function AccountDialog({ account, onClose }: { account: Versioned<Account>; onClose: () => void }) {
  const a = account.data
  const save = useAppMutation({
    mutationFn: (v: Values) =>
      api.put('/accounts/{id}', {
        path: { id: a.id },
        ifMatch: account.etag,
        body: { name: v.name.trim(), email: v.email.trim(), enabled: v.enabled, ...(a.provider === 'caldav' && v.password ? { password: v.password } : {}) },
      }),
    invalidate: [['accounts'], ['calendars']],
    silentErrors: true,
    success: (saved) => `${saved.name} was saved.`,
    onSuccess: onClose,
  })
  const form = useForm({
    defaultValues: { name: a.name, email: a.email, enabled: a.enabled, password: '' } as Values,
    canSubmitWhenInvalid: true,
    validators: {
      onSubmitAsync: ({ value }) =>
        submitTo(async () => {
          try {
            await save.mutateAsync(value)
          } catch (e) {
            // A refused version means someone else saved first.
            if (e instanceof ApiError && e.status === 412) throw new ApiError(412, e.code, 'Someone else changed this account after you opened it. Close and open it again to see their version.')
            throw e
          }
        }, ['name', 'email', 'password']),
    },
  })

  return (
    <Dialog open onOpenChange={(o) => !o && onClose()}>
      <DialogContent title={`Edit ${a.name}`} description={a.identity || undefined} size="md">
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
          <form.Field name="name" validators={{ onSubmit: ({ value }) => (value.trim() ? undefined : 'Enter a name') }}>
            {(f) => (
              <Field label="Name" required error={firstError(f.state.meta.errors)}>
                {(p) => <Input {...p} value={f.state.value} onBlur={f.handleBlur} onChange={(e) => f.handleChange(e.target.value)} />}
              </Field>
            )}
          </form.Field>
          <form.Field name="email">
            {(f) => (
              <Field label="Your calendar e-mail" hint="Recognizes your entry among the attendees of invitations." error={firstError(f.state.meta.errors)}>
                {(p) => <Input {...p} type="email" spellCheck={false} autoCapitalize="none" value={f.state.value} onBlur={f.handleBlur} onChange={(e) => f.handleChange(e.target.value)} />}
              </Field>
            )}
          </form.Field>
          {a.provider === 'caldav' && (
            <form.Field name="password">
              {(f) => (
                <Field label="New password" hint="Leave empty to keep the stored one. A new one is checked before it is stored." error={firstError(f.state.meta.errors)}>
                  {(p) => <Input {...p} type="password" autoComplete="new-password" value={f.state.value} onBlur={f.handleBlur} onChange={(e) => f.handleChange(e.target.value)} />}
                </Field>
              )}
            </form.Field>
          )}
          <form.Field name="enabled">
            {(f) => (
              <div className="flex items-start gap-3">
                <Switch id="account-enabled" checked={f.state.value} onCheckedChange={f.handleChange} className="mt-0.5" aria-describedby="account-enabled-hint" />
                <div>
                  <label htmlFor="account-enabled" className="text-[13px] font-medium text-primary">
                    Synchronize this account
                  </label>
                  <p id="account-enabled-hint" className="text-meta font-normal text-muted">
                    When off, its calendars keep their events but are no longer updated.
                  </p>
                </div>
              </div>
            )}
          </form.Field>
          <DialogFooter className="mt-2">
            <Button onClick={onClose}>Cancel</Button>
            <form.Subscribe selector={(s) => s.isSubmitting}>
              {(busy) => (
                <Button type="submit" variant="primary" disabled={busy}>
                  {busy ? 'Saving…' : 'Save'}
                </Button>
              )}
            </form.Subscribe>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  )
}
