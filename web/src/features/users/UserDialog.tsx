import { useForm } from '@tanstack/react-form'
import { Button } from '@/components/ui/button'
import { Dialog, DialogContent, DialogFooter } from '@/components/ui/dialog'
import { Field } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { KVList } from '@/components/ui/kv-list'
import { Notice } from '@/components/ui/notice'
import { Switch } from '@/components/ui/switch'
import type { Versioned } from '@/lib/api/client'
import { api } from '@/lib/api/client'
import type { User } from '@/lib/api/types'
import { firstError, submitTo } from '@/lib/form'
import { formatDate } from '@/lib/format'
import { useAppMutation } from '@/lib/mutation'
import { ROLES, strongestRole, type Role } from '@/lib/roles'
import { cn } from '@/lib/utils'
import { TurnedOff } from './TurnedOff'

/** UserDialog creates a user, or changes `user`, which carries the version to change. */
export function UserDialog({ user, self, onClose }: { user?: Versioned<User>; self?: boolean; onClose: () => void }) {
  const u = user?.data
  return (
    <Dialog open onOpenChange={(o) => !o && onClose()}>
      <DialogContent title={u ? `Change ${u.username}` : 'New user'} size="lg">
        <UserForm user={user} self={self} onClose={onClose} />
      </DialogContent>
    </Dialog>
  )
}

function UserForm({ user, self, onClose }: { user?: Versioned<User>; self?: boolean; onClose: () => void }) {
  const u = user?.data
  const save = useAppMutation({
    mutationFn: (v: { username: string; display_name: string; role: Role; enabled: boolean; password: string }) => {
      const body = { username: v.username.trim(), display_name: v.display_name.trim(), roles: [v.role], disabled: !v.enabled, ...(v.password ? { password: v.password } : {}) }
      return u ? api.put('/users/{id}', { path: { id: u.id }, body, ifMatch: user!.etag }) : api.post('/users', { body })
    },
    invalidate: [['users'], ['session'], ['mcp-clients'], ['webhook']],
    success: (_, v) => (u ? `${v.username} was changed.` : `${v.username} was created.`),
    silentErrors: true,
  })
  const form = useForm({
    defaultValues: { username: u?.username ?? '', display_name: u?.display_name ?? '', role: (u ? (strongestRole(u.roles) ?? 'viewer') : 'operator') as Role, enabled: !u?.disabled, password: '' },
    canSubmitWhenInvalid: true,
    validators: { onSubmitAsync: ({ value }) => submitTo(() => save.mutateAsync(value), ['username', 'display_name', 'password', 'roles']) },
    onSubmit: onClose,
  })
  return (
    <form
      noValidate
      onSubmit={(e) => {
        e.preventDefault()
        void form.handleSubmit()
      }}
      className="flex flex-col gap-4"
    >
      <form.Subscribe selector={(s) => firstError(s.errors)}>{(error) => error && <Notice tone="danger">{error}</Notice>}</form.Subscribe>
      {u && (
        <KVList
          items={[
            { label: 'Sign-in', value: u.has_password ? 'Password' : 'Single sign-on only' },
            { label: 'Two-factor', value: u.two_factor_enabled ? 'On' : 'Off' },
            { label: 'Created', value: formatDate(u.created_at) },
          ]}
        />
      )}
      <div className="grid gap-4 sm:grid-cols-2">
        <form.Field name="username" validators={{ onSubmit: ({ value }) => (value.trim() ? undefined : 'Enter a username') }}>
          {(f) => (
            <Field label="Username" required error={firstError(f.state.meta.errors)} hint="Lower-case letters, digits, dots, dashes and underscores.">
              {(p) => <Input {...p} autoComplete="off" autoCapitalize="none" spellCheck={false} value={f.state.value} onBlur={f.handleBlur} onChange={(e) => f.handleChange(e.target.value.toLowerCase())} />}
            </Field>
          )}
        </form.Field>
        <form.Field name="display_name">
          {(f) => (
            <Field label="Name" error={firstError(f.state.meta.errors)}>
              {(p) => <Input {...p} autoComplete="off" value={f.state.value} onBlur={f.handleBlur} onChange={(e) => f.handleChange(e.target.value)} />}
            </Field>
          )}
        </form.Field>
      </div>
      <form.Field name="role">
        {(f) => (
          <fieldset disabled={self}>
            <legend className="mb-1.5 text-meta text-secondary">Role</legend>
            <div className="divide-y divide-subtle overflow-hidden rounded-md border border-default">
              {ROLES.map((r) => (
                <label key={r.id} className={cn('flex cursor-pointer items-start gap-3 px-3 py-2 hover:bg-surface-hover has-checked:bg-accent-soft', self && 'cursor-default opacity-60')}>
                  <input type="radio" name="role" value={r.id} checked={f.state.value === r.id} onChange={() => f.handleChange(r.id)} className="mt-1 accent-[var(--accent-primary)]" />
                  <span>
                    <span className="block text-[13px] leading-5 font-medium text-primary">{r.label}</span>
                    <span className="block text-meta font-normal text-muted">{r.description}</span>
                  </span>
                </label>
              ))}
            </div>
            {self && <p className="mt-1.5 text-meta font-normal text-muted">Another administrator has to change your own role.</p>}
          </fieldset>
        )}
      </form.Field>
      {!self && (
        <form.Field name="password">
          {(f) => (
            <Field
              label={u ? 'New password' : 'Password'}
              error={firstError(f.state.meta.errors)}
              hint={u ? 'Leave empty to keep the current one. A new password signs the user out everywhere and revokes their API tokens.' : 'At least 12 characters. Leave empty for an account that signs in with single sign-on only.'}
            >
              {(p) => <Input {...p} type="password" autoComplete="new-password" value={f.state.value} onBlur={f.handleBlur} onChange={(e) => f.handleChange(e.target.value)} />}
            </Field>
          )}
        </form.Field>
      )}
      {u && !self && (
        <form.Field name="enabled">
          {(f) => (
            <div className="flex flex-col gap-3">
              <div className="flex items-center gap-3 text-[13px]">
                <Switch id="user-enabled" checked={f.state.value} onCheckedChange={f.handleChange} />
                <label htmlFor="user-enabled" className="text-primary">
                  May sign in
                </label>
              </div>
              {!u.disabled && !f.state.value && (
                <>
                  <p className="text-[13px] leading-5 text-muted">All sessions end, and the API tokens are revoked for good.</p>
                  <TurnedOff user={u} />
                </>
              )}
            </div>
          )}
        </form.Field>
      )}
      <DialogFooter className="mt-2">
        <Button onClick={onClose}>Cancel</Button>
        <form.Subscribe selector={(s) => s.isSubmitting}>
          {(busy) => (
            <Button type="submit" variant="primary" disabled={busy}>
              {busy ? 'Saving…' : u ? 'Save' : 'Create user'}
            </Button>
          )}
        </form.Subscribe>
      </DialogFooter>
    </form>
  )
}
