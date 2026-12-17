import * as React from 'react'
import { createFileRoute, redirect, useNavigate } from '@tanstack/react-router'
import { useQueryClient } from '@tanstack/react-query'
import { ArrowLeft, KeyRound } from 'lucide-react'
import { Logo } from '@/components/brand/Logo'
import { Button } from '@/components/ui/button'
import { Field } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { Notice } from '@/components/ui/notice'
import type { Me } from '@/lib/api/auth-types'
import { ApiError, errorMessage, request } from '@/lib/api/client'
import { sessionQuery, storeSession, useSession } from '@/lib/session'
import { safeNext, ssoErrorText, ssoHref, stepFor } from '@/lib/signin'

export const Route = createFileRoute('/sign-in')({
  validateSearch: (s: Record<string, unknown>): { sso_error?: string; next?: string } => ({
    ...(typeof s.sso_error === 'string' ? { sso_error: s.sso_error } : {}),
    ...(typeof s.next === 'string' ? { next: s.next } : {}),
  }),
  beforeLoad: async ({ context, search }) => {
    const me = await context.queryClient.fetchQuery(sessionQuery)
    if (stepFor(me) === 'done') {
      // A failed single sign-on, whether it linked an account or reauthenticated the user, ends here with sso_error.
      // The server has one failure path for both, so the user goes to Settings → Authentication, which shows the reason.
      if (search.sso_error) throw redirect({ href: `/settings/authentication?sso_error=${encodeURIComponent(search.sso_error)}` })
      throw redirect({ href: safeNext(search.next) })
    }
  },
  component: SignIn,
})

function SignIn() {
  const qc = useQueryClient()
  const navigate = useNavigate()
  const { sso_error, next } = Route.useSearch()
  const { data: me } = useSession()
  const [step, setStep] = React.useState<'password' | 'code' | 'recovery'>(stepFor(me) === 'code' ? 'code' : 'password')
  const [error, setError] = React.useState(() => ssoErrorText(sso_error))
  const [fields, setFields] = React.useState<Record<string, string>>({})
  const [busy, setBusy] = React.useState(false)
  React.useEffect(() => {
    document.title = 'Sign in · Chronicle'
  }, [])

  const show = (s: typeof step) => {
    setError(undefined)
    setFields({})
    setStep(s)
  }

  /** Sends one step; the answer says whether another one follows. */
  const send = async (path: string, body: Record<string, string>) => {
    if (busy) return
    const missing = Object.fromEntries(Object.entries(body).flatMap(([k, v]) => (v ? [] : [[k, 'This is required']])))
    setFields(missing)
    setError(undefined)
    if (Object.keys(missing).length) return
    setBusy(true)
    try {
      const now = await request<Me>(path, { method: 'POST', body })
      storeSession(qc, now)
      if (stepFor(now) === 'done') await navigate({ href: safeNext(next), replace: true })
      else show('code')
    } catch (err) {
      setError(errorMessage(err))
      if (err instanceof ApiError) {
        setFields(err.fieldErrors())
        // The half-finished session expired: start again.
        if (err.code === 'unauthenticated') setStep('password')
      }
    } finally {
      setBusy(false)
    }
  }

  // Password managers do not always fire change events, so the form is read as it is.
  const submit = (e: React.FormEvent<HTMLFormElement>) => {
    e.preventDefault()
    const f = new FormData(e.currentTarget)
    const text = (k: string) => String(f.get(k) ?? '')
    if (step === 'password') void send('/auth/login', { username: text('username').trim().toLowerCase(), password: text('password') })
    else if (step === 'code') void send('/auth/login/2fa', { code: text('code').replace(/\s/g, '') })
    else void send('/auth/login/2fa', { recovery_code: text('recovery_code').trim() })
  }

  const startOver = async () => {
    await request('/auth/logout', { method: 'POST' }).catch(() => {}) // the half session expires on its own
    await qc.fetchQuery({ ...sessionQuery, staleTime: 0 }).catch(() => {})
    show('password')
  }

  const providers = me?.providers ?? []
  return (
    <main id="main" className="flex min-h-dvh flex-col items-center px-4 pt-[max(14vh,48px)] pb-8">
      <div className="w-full max-w-[360px]">
        <div className="mb-6 flex items-center gap-3">
          <Logo size={32} title="Chronicle" />
          <h1 className="text-title text-primary">{step === 'password' ? 'Sign in to Chronicle' : 'Two-factor authentication'}</h1>
        </div>

        <div className="rounded-lg border border-subtle bg-surface p-5">
          {error && (
            <Notice tone="danger" className="mb-4">
              {error}
            </Notice>
          )}
          <form key={step} onSubmit={submit} className="flex flex-col gap-4" noValidate>
            {step === 'password' && (
              <>
                <Field label="Username" error={fields.username}>
                  {(p) => (
                     
                    <Input {...p} name="username" inputSize="lg" autoFocus autoComplete="username" autoCapitalize="none" autoCorrect="off" spellCheck={false} />
                  )}
                </Field>
                <Field label="Password" error={fields.password}>
                  {(p) => <Input {...p} name="password" type="password" inputSize="lg" autoComplete="current-password" />}
                </Field>
              </>
            )}
            {step === 'code' && (
              <Field label="Authentication code" hint="The 6 digits your authenticator app shows." error={fields.code}>
                {(p) => (
                   
                  <Input {...p} name="code" inputSize="lg" autoFocus inputMode="numeric" autoComplete="one-time-code" placeholder="123 456" className="font-mono tracking-[0.2em]" />
                )}
              </Field>
            )}
            {step === 'recovery' && (
              <Field label="Recovery code" hint="One of the codes you saved. It works once." error={fields.recovery_code}>
                {(p) => (
                   
                  <Input {...p} name="recovery_code" inputSize="lg" autoFocus autoComplete="off" autoCapitalize="none" spellCheck={false} className="font-mono" />
                )}
              </Field>
            )}
            <Button type="submit" variant="primary" size="lg" block aria-disabled={busy || undefined}>
              {busy ? 'Checking…' : step === 'password' ? 'Sign in' : 'Continue'}
            </Button>
          </form>

          {step !== 'password' && (
            <div className="mt-4 flex items-center justify-between">
              <Button variant="ghost" size="sm" onClick={() => void startOver()} className="-ml-2.5">
                <ArrowLeft aria-hidden="true" /> Start over
              </Button>
              <Button variant="ghost" size="sm" onClick={() => show(step === 'code' ? 'recovery' : 'code')} className="-mr-2.5">
                {step === 'code' ? 'Use a recovery code' : 'Use your app'}
              </Button>
            </div>
          )}

          {step === 'password' && providers.length > 0 && (
            <div className="mt-5 flex flex-col gap-2 border-t border-subtle pt-5">
              {providers.map((p) => (
                <Button key={p.id} asChild size="lg" block>
                  <a href={ssoHref(p.id, next)}>
                    <KeyRound aria-hidden="true" /> Continue with {p.label}
                  </a>
                </Button>
              ))}
            </div>
          )}
        </div>
      </div>
    </main>
  )
}
