import * as React from 'react'
import { useQuery } from '@tanstack/react-query'
import { KeyRound, Link2 } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { ConfirmDialog } from '@/components/ui/confirm-dialog'
import { ErrorState, Skeleton } from '@/components/ui/feedback'
import { Notice } from '@/components/ui/notice'
import { Meta, SettingsList, SettingsRow, SettingsSection } from '@/features/settings/SettingsPage'
import { api } from '@/lib/api/client'
import { identitiesQuery } from '@/lib/api/queries'
import { formatDateTime } from '@/lib/format'
import { useAppMutation } from '@/lib/mutation'
import { useSession } from '@/lib/session'

type Identity = NonNullable<Awaited<ReturnType<NonNullable<typeof identitiesQuery.queryFn>>>>[number]

/**
 * SingleSignOn lists the identities linked to the user, with unlink, and
 * starts the link flow of the configured provider. error is what a failed
 * link brought back (sso_error).
 */
export function SingleSignOn({ error }: { error?: string }) {
  const { data: me } = useSession()
  const q = useQuery(identitiesQuery)
  const [confirm, setConfirm] = React.useState<Identity>()
  const providers = me?.providers ?? []
  // A provider with a linked identity has nothing to link again.
  const linked = new Set((q.data ?? []).map((i) => i.provider))
  const linkable = providers.filter((p) => !linked.has(p.id))
  const next = '/settings/authentication'

  // Unlinking asks for a recent sign-in first (useAppMutation repeats it after that).
  const unlink = useAppMutation({
    mutationFn: (i: Identity) => api.delete('/auth/identities/{id}', { path: { id: i.id } }),
    invalidate: [identitiesQuery.queryKey, ['session']],
    success: 'The account was unlinked.',
  })
  // The browser leaves for the identity provider, which sends it back to the callback.
  const link = useAppMutation({
    mutationFn: (provider: string) => api.post('/auth/sso/{provider}/link', { path: { provider }, query: { next } }),
    onSuccess: (r) => location.assign(r.url),
  })

  if (providers.length === 0 && !q.data?.length && !error) return null
  return (
    <SettingsSection title="Single sign-on" description="Accounts at an identity provider that sign you in without a password." bare>
      {error && (
        <Notice tone="danger" className="mb-3">
          {error}
        </Notice>
      )}
      {q.isPending && <Skeleton className="h-16 rounded-lg" />}
      {q.isError && <ErrorState title="Your linked accounts could not be loaded" error={q.error} onRetry={() => void q.refetch()} className="py-6" />}
      {q.data &&
        (q.data.length === 0 ? (
          <p className="text-[13px] text-muted">No account is linked yet.</p>
        ) : (
          <SettingsList label="Linked accounts">
            {q.data.map((i) => (
              <SettingsRow key={i.id}>
                <div className="min-w-0 flex-1">
                  <p className="flex items-center gap-2 text-[13px] font-medium text-primary">
                    <KeyRound className="size-4 text-muted" aria-hidden="true" /> {i.label}
                  </p>
                  <Meta items={[<span key="i" className="font-mono">{i.issuer}</span>, `linked ${formatDateTime(i.linked_at)}`]} />
                </div>
                <Button size="sm" className="self-start sm:self-auto" onClick={() => setConfirm(i)} aria-label={`Unlink ${i.label}`}>
                  Unlink
                </Button>
              </SettingsRow>
            ))}
          </SettingsList>
        ))}
      <div className="mt-3 flex flex-wrap gap-2">
        {linkable.map((p) => (
          <Button key={p.id} onClick={() => link.mutate(p.id)} disabled={link.isPending}>
            <Link2 aria-hidden="true" /> {link.isPending ? 'Opening…' : `Link ${p.label}`}
          </Button>
        ))}
      </div>
      <ConfirmDialog
        open={!!confirm}
        onOpenChange={(o) => !o && setConfirm(undefined)}
        tone="danger"
        title={`Unlink ${confirm?.label ?? 'this account'}?`}
        description="You can no longer sign in with it, and your other sessions that used it are signed out. Linking it again needs a new sign-in with the provider."
        confirmLabel="Unlink"
        onConfirm={() => confirm && unlink.mutateAsync(confirm)}
      />
    </SettingsSection>
  )
}
