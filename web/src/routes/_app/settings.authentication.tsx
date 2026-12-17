import * as React from 'react'
import { createFileRoute, useNavigate } from '@tanstack/react-router'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { useForm } from '@tanstack/react-form'
import { LogOut } from 'lucide-react'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { ConfirmDialog } from '@/components/ui/confirm-dialog'
import { ErrorState, Skeleton } from '@/components/ui/feedback'
import { Field } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { KVList } from '@/components/ui/kv-list'
import { Notice } from '@/components/ui/notice'
import { RelativeTime } from '@/components/ui/time'
import { RecoveryCodes } from '@/features/auth/RecoveryCodes'
import { SingleSignOn } from '@/features/auth/SingleSignOn'
import { TOTPEnrollment } from '@/features/auth/TOTPEnrollment'
import { Meta, SettingsList, SettingsPage, SettingsRow, SettingsSection } from '@/features/settings/SettingsPage'
import type { AuthSession, Confirmation, Enrollment, Me } from '@/lib/api/auth-types'
import { request } from '@/lib/api/client'
import { authSessionsQuery } from '@/lib/api/queries'
import { firstError, submitTo } from '@/lib/form'
import { clientName, formatDateTime } from '@/lib/format'
import { useAppMutation } from '@/lib/mutation'
import { roleLabel, strongestRole } from '@/lib/roles'
import { storeSession, useSession } from '@/lib/session'
import { ssoErrorText } from '@/lib/signin'

export const Route = createFileRoute('/_app/settings/authentication')({
  validateSearch: (s: Record<string, unknown>): { sso_error?: string } => (typeof s.sso_error === 'string' ? { sso_error: s.sso_error } : {}),
  component: Authentication,
})

function Authentication() {
  const { data: me } = useSession()
  const { sso_error } = Route.useSearch()
  // A failed link comes back here with sso_error; show it once and drop it from the address.
  const [ssoError] = React.useState(() => ssoErrorText(sso_error))
  const navigate = useNavigate()
  React.useEffect(() => {
    if (sso_error) void navigate({ to: '/settings/authentication', search: {}, replace: true })
  }, [sso_error, navigate])
  if (!me?.user) return null
  return (
    <SettingsPage title="Authentication" description="How you sign in, and where you are signed in.">
      <SettingsSection title="Account">
        <KVList
          items={[
            { label: 'Username', value: me.user.username, mono: true },
            me.user.name !== me.user.username && { label: 'Name', value: me.user.name },
            { label: 'Role', value: roleLabel(strongestRole(me.roles)) },
            me.identities > 0 && { label: 'Single sign-on', value: `${me.identities} linked ${me.identities === 1 ? 'account' : 'accounts'}` },
          ]}
        />
      </SettingsSection>
      <SettingsSection title="Password">{me.has_password ? <PasswordForm /> : <p className="text-[13px] text-muted">Your account has no password; you sign in with single sign-on. An administrator can set one.</p>}</SettingsSection>
      <SingleSignOn error={ssoError} />
      <TwoFactor me={me} />
      <Sessions />
    </SettingsPage>
  )
}

function PasswordForm() {
  const qc = useQueryClient()
  const change = useAppMutation({
    mutationFn: (v: { current: string; next: string }) => request<Me>('/auth/password', { method: 'POST', body: { current_password: v.current, new_password: v.next } }),
    invalidate: [authSessionsQuery.queryKey],
    success: 'Your password was changed. Other sessions were signed out.',
    silentErrors: true,
    onSuccess: (now) => storeSession(qc, now),
  })
  const form = useForm({
    defaultValues: { current_password: '', new_password: '', again: '' },
    canSubmitWhenInvalid: true,
    validators: { onSubmitAsync: ({ value }) => submitTo(() => change.mutateAsync({ current: value.current_password, next: value.new_password }), ['current_password', 'new_password']) },
    onSubmit: ({ formApi }) => formApi.reset(),
  })
  const fields = [
    { name: 'current_password', label: 'Current password', autoComplete: 'current-password', hint: undefined },
    { name: 'new_password', label: 'New password', autoComplete: 'new-password', hint: 'At least 12 characters.' },
    { name: 'again', label: 'New password again', autoComplete: 'new-password', hint: undefined },
  ] as const
  return (
    <form
      noValidate
      className="flex max-w-sm flex-col gap-4"
      onSubmit={(e) => {
        e.preventDefault()
        void form.handleSubmit()
      }}
    >
      <form.Subscribe selector={(s) => firstError(s.errors)}>{(error) => error && <Notice tone="danger">{error}</Notice>}</form.Subscribe>
      {fields.map((d) => (
        <form.Field
          key={d.name}
          name={d.name}
          validators={{
            onSubmit: ({ value, fieldApi }) => (!value ? 'This is required' : d.name === 'again' && value !== fieldApi.form.getFieldValue('new_password') ? 'The two passwords differ' : undefined),
          }}
        >
          {(f) => (
            <Field label={d.label} hint={d.hint} error={firstError(f.state.meta.errors)}>
              {(p) => <Input {...p} type="password" autoComplete={d.autoComplete} value={f.state.value} onBlur={f.handleBlur} onChange={(e) => f.handleChange(e.target.value)} />}
            </Field>
          )}
        </form.Field>
      ))}
      <form.Subscribe selector={(s) => s.isSubmitting}>
        {(busy) => (
          <Button type="submit" disabled={busy} className="self-start">
            {busy ? 'Changing…' : 'Change password'}
          </Button>
        )}
      </form.Subscribe>
    </form>
  )
}

function TwoFactor({ me }: { me: Me }) {
  const qc = useQueryClient()
  const [enrollment, setEnrollment] = React.useState<Enrollment>()
  const [codes, setCodes] = React.useState<string[]>()
  const [confirm, setConfirm] = React.useState<'disable' | 'codes'>()
  const refresh = () => qc.invalidateQueries({ queryKey: ['session'] })

  const start = useAppMutation({ mutationFn: () => request<Enrollment>('/auth/2fa/enroll', { method: 'POST' }), onSuccess: setEnrollment, forget: true })
  const regenerate = useAppMutation({ mutationFn: () => request<Confirmation>('/auth/2fa/recovery-codes', { method: 'POST' }), onSuccess: (r) => setCodes(r.recovery_codes), forget: true })
  const disable = useAppMutation({ mutationFn: () => request<void>('/auth/2fa/disable', { method: 'POST' }), success: 'Two-factor authentication is off.', onSuccess: () => void refresh() })

  let body: React.ReactNode
  if (codes) {
    body = <RecoveryCodes codes={codes} onDone={() => setCodes(undefined)} />
  } else if (enrollment) {
    body = (
      <TOTPEnrollment
        enrollment={enrollment}
        onCancel={() => setEnrollment(undefined)}
        onEnabled={(c) => {
          setEnrollment(undefined)
          setCodes(c)
          void refresh()
        }}
      />
    )
  } else if (me.two_factor_enabled) {
    body = (
      <div className="flex flex-wrap gap-2">
        <Button onClick={() => setConfirm('codes')}>New recovery codes</Button>
        <Button variant="danger" onClick={() => setConfirm('disable')}>
          Turn off
        </Button>
      </div>
    )
  } else {
    body = (
      <Button onClick={() => start.mutate()} disabled={start.isPending}>
        {start.isPending ? 'Starting…' : 'Set up an authenticator app'}
      </Button>
    )
  }
  return (
    <SettingsSection
      title="Two-factor authentication"
      description="A code from an authenticator app, asked for after your password."
      actions={me.two_factor_enabled ? <Badge tone="success">On</Badge> : <Badge>Off</Badge>}
    >
      {body}
      <ConfirmDialog
        open={confirm === 'codes'}
        onOpenChange={() => setConfirm(undefined)}
        title="Make new recovery codes?"
        description="The codes you have now stop working."
        confirmLabel="Make new codes"
        onConfirm={() => regenerate.mutateAsync()}
      />
      <ConfirmDialog
        open={confirm === 'disable'}
        onOpenChange={() => setConfirm(undefined)}
        tone="danger"
        title="Turn off two-factor authentication?"
        description="Your password alone will sign you in, and your recovery codes stop working."
        confirmLabel="Turn off"
        onConfirm={() => disable.mutateAsync()}
      />
    </SettingsSection>
  )
}

function Sessions() {
  const q = useQuery(authSessionsQuery)
  const [confirm, setConfirm] = React.useState(false)
  const invalidate = [authSessionsQuery.queryKey]
  const revoke = useAppMutation({ mutationFn: (s: AuthSession) => request(`/auth/sessions/${encodeURIComponent(s.id)}`, { method: 'DELETE' }), invalidate, success: 'The session was signed out.' })
  const others = useAppMutation({
    mutationFn: () => request<{ revoked: number }>('/auth/logout/others', { method: 'POST' }),
    invalidate,
    success: (r) => `${r.revoked} other ${r.revoked === 1 ? 'session was' : 'sessions were'} signed out.`,
  })
  return (
    <SettingsSection
      title="Sessions"
      description="Browsers that are signed in to your account."
      bare
      actions={
        (q.data?.length ?? 0) > 1 && (
          <Button size="sm" onClick={() => setConfirm(true)}>
            <LogOut aria-hidden="true" /> Sign out others
          </Button>
        )
      }
    >
      {q.isPending && <Skeleton className="h-16 rounded-lg" />}
      {q.isError && <ErrorState title="Your sessions could not be loaded" error={q.error} onRetry={() => void q.refetch()} className="py-6" />}
      {q.data && (
        <SettingsList label="Sessions">
          {q.data.map((s) => (
            <SettingsRow key={s.id}>
              <div className="min-w-0 flex-1">
                <p className="flex flex-wrap items-center gap-2 text-[13px] font-medium text-primary">
                  <span title={s.user_agent}>{clientName(s.user_agent)}</span>
                  {s.current && <Badge tone="accent">This session</Badge>}
                </p>
                <Meta
                  items={[
                    s.ip && <span className="font-mono">{s.ip}</span>,
                    <>
                      active <RelativeTime value={s.last_seen_at} />
                    </>,
                    `signed in ${formatDateTime(s.created_at)}${s.method === 'password' ? '' : ` with ${s.provider || s.method}`}`,
                  ]}
                />
              </div>
              {!s.current && (
                <Button size="sm" className="self-start sm:self-auto" disabled={revoke.isPending} onClick={() => revoke.mutate(s)} aria-label={`Sign out ${clientName(s.user_agent)}`}>
                  Sign out
                </Button>
              )}
            </SettingsRow>
          ))}
        </SettingsList>
      )}
      <ConfirmDialog
        open={confirm}
        onOpenChange={setConfirm}
        title="Sign out every other session?"
        description="Only this browser stays signed in. API tokens keep working."
        confirmLabel="Sign out others"
        onConfirm={() => others.mutateAsync()}
      />
    </SettingsSection>
  )
}
