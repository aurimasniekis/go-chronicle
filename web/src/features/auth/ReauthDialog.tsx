import * as React from 'react'
import { useQueryClient } from '@tanstack/react-query'
import { useSelector } from '@tanstack/react-store'
import { Button } from '@/components/ui/button'
import { Dialog, DialogContent, DialogFooter } from '@/components/ui/dialog'
import { Field } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import type { Me } from '@/lib/api/auth-types'
import { apiURL, errorMessage, request } from '@/lib/api/client'
import { storeSession, useSession } from '@/lib/session'
import { secondFactorBody } from './second-factor'
import { reauthStore } from './reauth'

/** ReauthDialog asks for the password or the second factor before a sensitive change (withReauth). Mounted once. */
export function ReauthDialog() {
  const pending = useSelector(reauthStore, (s) => s.pending)
  return (
    <Dialog open={!!pending} onOpenChange={(o) => !o && pending?.settle(false)}>
      <DialogContent title="Confirm it is you" description="This change needs a recent sign-in. The confirmation is valid for a few minutes." size="sm">
        {pending && <Form key={pending.kind} kind={pending.kind} settle={pending.settle} />}
      </DialogContent>
    </Dialog>
  )
}

function Form({ kind, settle }: { kind: 'password' | 'code'; settle: (ok: boolean) => void }) {
  const qc = useQueryClient()
  const { data: me } = useSession()
  const [value, setValue] = React.useState('')
  const [error, setError] = React.useState<string>()
  const [busy, setBusy] = React.useState(false)
  const provider = me?.providers?.[0]

  if (kind === 'password' && !me?.has_password)
    return (
      <>
        <p className="text-[13px] leading-5 text-secondary">Your account has no password. Sign in again with {provider?.label ?? 'your identity provider'}, then repeat the change.</p>
        <DialogFooter>
          <Button onClick={() => settle(false)}>Cancel</Button>
          {provider && (
            <Button asChild variant="primary">
              <a href={apiURL(`/auth/sso/${encodeURIComponent(provider.id)}/start`, { reauth: 1, next: location.pathname + location.search })}>Continue with {provider.label}</a>
            </Button>
          )}
        </DialogFooter>
      </>
    )

  const submit = async (e: React.FormEvent) => {
    e.preventDefault()
    setBusy(true)
    setError(undefined)
    try {
      const answer = await request<Me | undefined>('/auth/reauth', { method: 'POST', body: kind === 'password' ? { password: value } : secondFactorBody(value) })
      if (answer?.csrf_token) storeSession(qc, answer)
      settle(true)
    } catch (err) {
      setError(errorMessage(err))
      setBusy(false)
    }
  }
  return (
    <form onSubmit={submit}>
      <Field label={kind === 'password' ? 'Password' : 'Authentication code'} hint={kind === 'code' ? 'From your authenticator app, or a recovery code.' : undefined} error={error}>
        {(p) => (
          <Input
            {...p}
             
            autoFocus
            type={kind === 'password' ? 'password' : 'text'}
            autoComplete={kind === 'password' ? 'current-password' : 'one-time-code'}
            value={value}
            onChange={(e) => setValue(e.target.value)}
          />
        )}
      </Field>
      <DialogFooter>
        <Button onClick={() => settle(false)}>Cancel</Button>
        <Button type="submit" variant="primary" disabled={busy || !value}>
          {busy ? 'Confirming…' : 'Confirm'}
        </Button>
      </DialogFooter>
    </form>
  )
}
