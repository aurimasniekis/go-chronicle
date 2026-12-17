import * as React from 'react'
import { useForm } from '@tanstack/react-form'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import { CodeBlock } from '@/components/ui/code-block'
import { Dialog, DialogContent, DialogFooter } from '@/components/ui/dialog'
import { Field } from '@/components/ui/field'
import { Input, NativeSelect } from '@/components/ui/input'
import { Notice } from '@/components/ui/notice'
import { Segmented } from '@/components/ui/segmented'
import type { IssuedToken } from '@/lib/api/auth-types'
import { API_PREFIX, request } from '@/lib/api/client'
import { firstError, submitTo } from '@/lib/form'
import { formatDate } from '@/lib/format'
import { useAppMutation } from '@/lib/mutation'
import { can, PERMISSIONS, useSession, type Permission } from '@/lib/session'

const DAY = 86_400
const lifetimes = [7, 30, 90, 365]

/** TokenDialog creates an API token and then shows it, once. */
export function TokenDialog({ onClose }: { onClose: () => void }) {
  const [issued, setIssued] = React.useState<IssuedToken>()
  return (
    <Dialog open onOpenChange={(o) => !o && onClose()}>
      {issued ? (
        <DialogContent
          title="Copy your token now"
          description={`It is shown only once. Anyone who has it can act as you until ${formatDate(issued.expires_at)}.`}
          size="lg"
          // A click beside the dialog must not lose the token.
          onInteractOutside={(e) => e.preventDefault()}
        >
          <div className="flex flex-col gap-4">
            <CodeBlock caption={issued.name} code={issued.token} copyLabel="Copy token" />
            <CodeBlock caption="Try it" code={`curl -H "Authorization: Bearer $CHRONICLE_TOKEN" ${location.origin}${API_PREFIX}/version`} copyLabel="Copy command" />
            <CodeBlock
              caption="Use it from an MCP client, such as Claude Code"
              code={`claude mcp add --transport http chronicle ${location.origin}/mcp --header "Authorization: Bearer $CHRONICLE_TOKEN"`}
              copyLabel="Copy command"
            />
          </div>
          <DialogFooter>
            <Button variant="primary" onClick={onClose}>
              I have copied it
            </Button>
          </DialogFooter>
        </DialogContent>
      ) : (
        <DialogContent title="New API token" description="A token acts as you, with the permissions you give it here." size="lg">
          <TokenForm onIssued={setIssued} onClose={onClose} />
        </DialogContent>
      )}
    </Dialog>
  )
}

function TokenForm({ onIssued, onClose }: { onIssued: (t: IssuedToken) => void; onClose: () => void }) {
  const { data: me } = useSession()
  const mine = (Object.keys(PERMISSIONS) as Permission[]).filter((p) => can(me, p))
  const create = useAppMutation({
    mutationFn: (v: { name: string; days: string; scope: string; permissions: Permission[] }) =>
      request<IssuedToken>('/auth/tokens', {
        method: 'POST',
        body: {
          name: v.name.trim(),
          expires_in: Number(v.days) * DAY,
          ...(v.scope === 'some' ? { permissions: v.permissions.map((p) => ({ object: p.split(':')[0], action: p.split(':')[1] })) } : {}),
        },
      }),
    invalidate: [['tokens']],
    silentErrors: true,
    forget: true,
    onSuccess: onIssued,
  })
  const form = useForm({
    defaultValues: { name: '', days: '90', scope: 'all', permissions: [] as Permission[] },
    canSubmitWhenInvalid: true,
    validators: { onSubmitAsync: ({ value }) => submitTo(() => create.mutateAsync(value), ['name', 'expires_in']) },
  })
  return (
    <form
      noValidate
      className="flex flex-col gap-4"
      onSubmit={(e) => {
        e.preventDefault()
        void form.handleSubmit()
      }}
    >
      <form.Subscribe selector={(s) => firstError(s.errors)}>{(error) => error && <Notice tone="danger">{error}</Notice>}</form.Subscribe>
      <div className="grid gap-4 sm:grid-cols-[2fr_1fr]">
        <form.Field name="name" validators={{ onSubmit: ({ value }) => (value.trim() ? undefined : 'Enter a name') }}>
          {(f) => (
            <Field label="Name" required hint="What uses it, such as terraform or ci." error={firstError(f.state.meta.errors)}>
              {(p) => <Input {...p} autoComplete="off" value={f.state.value} onBlur={f.handleBlur} onChange={(e) => f.handleChange(e.target.value)} />}
            </Field>
          )}
        </form.Field>
        <form.Field name="days">
          {(f) => (
            <Field label="Expires after">
              {(p) => (
                <NativeSelect {...p} value={f.state.value} onChange={(e) => f.handleChange(e.target.value)}>
                  {lifetimes.map((d) => (
                    <option key={d} value={d}>
                      {d} days
                    </option>
                  ))}
                </NativeSelect>
              )}
            </Field>
          )}
        </form.Field>
      </div>
      <form.Field name="scope">
        {(f) => (
          <div className="flex flex-col items-start gap-1.5">
            <span className="text-meta text-secondary">Permissions</span>
            <Segmented
              label="Permissions"
              value={f.state.value}
              onValueChange={f.handleChange}
              options={[
                { value: 'all', label: 'Everything I may do' },
                { value: 'some', label: 'Only selected' },
              ]}
            />
          </div>
        )}
      </form.Field>
      <form.Subscribe selector={(s) => s.values.scope}>
        {(scope) =>
          scope === 'some' && (
            <form.Field name="permissions" validators={{ onSubmit: ({ value }) => (value.length ? undefined : 'Select at least one permission') }}>
              {(f) => (
                <div>
                  <ul aria-label="Permissions of the token" className="grid gap-x-6 rounded-md border border-default px-3 py-1.5 sm:grid-cols-2">
                    {mine.map((p) => (
                      <li key={p} className="flex items-start gap-2.5 py-1.5">
                        <Checkbox
                          id={`perm-${p}`}
                          className="mt-0.5"
                          checked={f.state.value.includes(p)}
                          onCheckedChange={(on) => f.handleChange(on === true ? [...f.state.value, p] : f.state.value.filter((x) => x !== p))}
                        />
                        <label htmlFor={`perm-${p}`} className="min-w-0 text-[13px] leading-5 text-primary">
                          {PERMISSIONS[p]} <span className="block font-mono text-micro font-normal text-muted">{p}</span>
                        </label>
                      </li>
                    ))}
                  </ul>
                  {firstError(f.state.meta.errors) && (
                    <p role="alert" className="mt-1.5 text-meta font-normal text-danger-fg">
                      {firstError(f.state.meta.errors)}
                    </p>
                  )}
                </div>
              )}
            </form.Field>
          )
        }
      </form.Subscribe>
      <DialogFooter className="mt-2">
        <Button onClick={onClose}>Cancel</Button>
        <form.Subscribe selector={(s) => s.isSubmitting}>
          {(busy) => (
            <Button type="submit" variant="primary" disabled={busy}>
              {busy ? 'Creating…' : 'Create token'}
            </Button>
          )}
        </form.Subscribe>
      </DialogFooter>
    </form>
  )
}
