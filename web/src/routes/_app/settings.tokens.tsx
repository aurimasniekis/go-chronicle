import * as React from 'react'
import { createFileRoute } from '@tanstack/react-router'
import { useQuery } from '@tanstack/react-query'
import { KeyRound, Plus } from 'lucide-react'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { ConfirmDialog } from '@/components/ui/confirm-dialog'
import { DataTable, type Column } from '@/components/ui/data-table'
import { EmptyState, ErrorState } from '@/components/ui/feedback'
import { RelativeTime } from '@/components/ui/time'
import { Tooltip } from '@/components/ui/tooltip'
import { SettingsPage } from '@/features/settings/SettingsPage'
import { TokenDialog } from '@/features/tokens/TokenDialog'
import type { ApiToken } from '@/lib/api/auth-types'
import { request } from '@/lib/api/client'
import { tokensQuery } from '@/lib/api/queries'
import { useAppMutation } from '@/lib/mutation'

export const Route = createFileRoute('/_app/settings/tokens')({ component: Tokens })

/** Scope says what a token may do: everything, or which permissions. */
function Scope({ token }: { token: ApiToken }) {
  const list = (token.permissions ?? []).map((p) => `${p.object}:${p.action}`)
  if (list.includes('*:*')) return <>Everything</>
  if (list.length <= 2) return <span className="font-mono text-[12px]">{list.join(', ')}</span>
  return (
    <Tooltip content={list.join(', ')}>
      <button type="button" className="cursor-default rounded-xs underline decoration-dotted underline-offset-4">
        {list.length} permissions
      </button>
    </Tooltip>
  )
}

function Tokens() {
  const q = useQuery(tokensQuery)
  const [creating, setCreating] = React.useState(false)
  const [revoking, setRevoking] = React.useState<ApiToken>()
  const revoke = useAppMutation({
    mutationFn: (t: ApiToken) => request(`/auth/tokens/${encodeURIComponent(t.id)}`, { method: 'DELETE' }),
    invalidate: [tokensQuery.queryKey],
    success: (_, t) => `${t.name} no longer works.`,
  })
  const create = (
    <Button variant="primary" onClick={() => setCreating(true)}>
      <Plus aria-hidden="true" /> New token
    </Button>
  )
  const columns: Column<ApiToken>[] = [
    {
      id: 'name',
      header: 'Name',
      className: 'md:w-full md:max-w-0',
      cell: (t) => (
        <span className="flex min-w-0 flex-col py-0.5">
          {/* A button, so a cut-off name can be read in full from the keyboard too. */}
          <Tooltip content={<span className="min-w-0 break-words">{t.name}</span>}>
            <button type="button" className="max-w-full cursor-default self-start truncate rounded-xs text-left font-medium text-primary">
              {t.name}
            </button>
          </Tooltip>
          <span className="font-mono text-micro font-normal text-muted">
            …{t.hint}
            {/* "Last used" has its own column from xl; phones show neither. */}
            <span className="font-sans max-md:hidden xl:hidden">
              {' · '}
              {t.last_used_at ? (
                <>
                  used <RelativeTime value={t.last_used_at} />
                </>
              ) : (
                'never used'
              )}
            </span>
          </span>
        </span>
      ),
    },
    { id: 'scope', header: 'May do', width: '9rem', from: 'sm', cell: (t) => <Scope token={t} /> },
    { id: 'used', header: 'Last used', width: '8rem', from: 'xl', className: 'whitespace-nowrap', cell: (t) => (t.last_used_at ? <RelativeTime value={t.last_used_at} /> : 'Never') },
    {
      id: 'expires',
      header: 'Expires',
      width: '7rem',
      className: 'whitespace-nowrap',
      cell: (t) => (t.expires_at && Date.parse(t.expires_at) < Date.now() ? <Badge tone="danger">Expired</Badge> : t.expires_at ? <RelativeTime value={t.expires_at} /> : 'Never'),
    },
    {
      id: 'revoke',
      header: '',
      width: '5.5rem',
      align: 'right',
      cell: (t) => (
        <Button size="sm" variant="ghost" onClick={() => setRevoking(t)} aria-label={`Revoke ${t.name}`}>
          Revoke
        </Button>
      ),
    },
  ]
  return (
    <SettingsPage title="API Tokens" description="Your own tokens, for scripts and tools that call the API as you." actions={!!q.data?.length && create}>
      {q.isError && !q.data ? (
        <ErrorState title="Your tokens could not be loaded" error={q.error} onRetry={() => void q.refetch()} />
      ) : (
        <DataTable
          label="API tokens"
          columns={columns}
          rows={q.data}
          rowId={(t) => t.id}
          rowHeight={44}
          empty={<EmptyState icon={KeyRound} title="You have no API tokens" description="Create one to call the API from a script, Terraform or another tool." action={create} />}
        />
      )}
      {creating && <TokenDialog onClose={() => setCreating(false)} />}
      <ConfirmDialog
        open={!!revoking}
        onOpenChange={() => setRevoking(undefined)}
        tone="danger"
        title={`Revoke ${revoking?.name ?? ''}?`}
        description="Whatever uses this token loses access immediately. This cannot be undone."
        confirmLabel="Revoke"
        onConfirm={() => revoke.mutateAsync(revoking!)}
      />
    </SettingsPage>
  )
}
