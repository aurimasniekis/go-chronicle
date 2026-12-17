import * as React from 'react'
import { useQueryClient } from '@tanstack/react-query'
import { QRCodeSVG } from 'qrcode.react'
import { Button } from '@/components/ui/button'
import { CopyButton } from '@/components/ui/code-block'
import { Field } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import type { Confirmation, Enrollment } from '@/lib/api/auth-types'
import { errorMessage, request } from '@/lib/api/client'
import { storeSession } from '@/lib/session'

/** TOTPEnrollment adds the account to an authenticator app and confirms it with a first code. */
export function TOTPEnrollment({ enrollment, onEnabled, onCancel }: { enrollment: Enrollment; onEnabled: (recoveryCodes: string[]) => void; onCancel: () => void }) {
  const qc = useQueryClient()
  const [code, setCode] = React.useState('')
  const [error, setError] = React.useState<string>()
  const [busy, setBusy] = React.useState(false)
  const digits = code.replace(/\s/g, '')

  const confirm = async (e: React.FormEvent) => {
    e.preventDefault()
    setBusy(true)
    setError(undefined)
    try {
      const r = await request<Confirmation>('/auth/2fa/confirm', { method: 'POST', body: { code: digits } })
      if (r.me) storeSession(qc, r.me)
      onEnabled(r.recovery_codes)
    } catch (err) {
      setError(errorMessage(err))
      setBusy(false)
    }
  }

  return (
    <form onSubmit={confirm} className="flex flex-col gap-5">
      <div className="flex flex-col gap-5 sm:flex-row">
        {/* Always dark on white: scanners need it, in every theme. */}
        <div className="shrink-0 self-start rounded-lg bg-qr p-3">
          <QRCodeSVG value={enrollment.otpauth_uri} size={148} title="QR code for your authenticator app" />
        </div>
        <div className="flex min-w-0 flex-col gap-3 text-[13px] leading-5 text-secondary">
          <p>Scan the code with an authenticator app, or enter this key by hand:</p>
          <code className="rounded-md border border-default bg-canvas px-3 py-2 font-mono text-[13px] tracking-wide break-words text-primary" aria-label="Setup key">
            {enrollment.secret.replace(/(.{4})(?=.)/g, '$1 ')}
          </code>
          <div className="flex flex-wrap items-center gap-3">
            <CopyButton text={enrollment.secret} label="Copy key" done="Setup key copied" />
            <a href={enrollment.otpauth_uri} className="text-accent-fg underline-offset-4 hover:underline">
              Open in an app on this device
            </a>
          </div>
        </div>
      </div>
      <Field label="Code from the app" error={error} className="max-w-60">
        {(p) => <Input {...p} inputMode="numeric" autoComplete="one-time-code" placeholder="123 456" className="font-mono tracking-widest" value={code} onChange={(e) => setCode(e.target.value)} />}
      </Field>
      <div className="flex gap-2">
        <Button type="submit" variant="primary" disabled={busy || !/^\d{6}$/.test(digits)}>
          {busy ? 'Verifying…' : 'Turn on'}
        </Button>
        <Button onClick={onCancel}>Cancel</Button>
      </div>
    </form>
  )
}
