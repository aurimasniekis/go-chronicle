import * as React from 'react'
import { createFileRoute } from '@tanstack/react-router'
import { useQuery } from '@tanstack/react-query'
import { Ellipsis, Pencil, Plus, ScrollText, ShieldOff, Trash2, UserCheck, UserX } from 'lucide-react'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { ConfirmDialog } from '@/components/ui/confirm-dialog'
import { DataTable, type Column } from '@/components/ui/data-table'
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuSeparator, DropdownMenuTrigger } from '@/components/ui/dropdown-menu'
import { ErrorState } from '@/components/ui/feedback'
import { SettingsPage } from '@/features/settings/SettingsPage'
import { TurnedOff } from '@/features/users/TurnedOff'
import { UserDialog } from '@/features/users/UserDialog'
import { announce } from '@/lib/announce'
import { api, errorMessage, type Versioned } from '@/lib/api/client'
import { usersQuery } from '@/lib/api/queries'
import type { User } from '@/lib/api/types'
import { formatDate } from '@/lib/format'
import { useAppMutation } from '@/lib/mutation'
import { requirePermission } from '@/lib/require'
import { roleLabel, strongestRole } from '@/lib/roles'
import { useCan, useSession } from '@/lib/session'

export const Route = createFileRoute('/_app/settings/users')({ beforeLoad: requirePermission('users:manage'), component: Users })

type Open = { kind: 'create' } | { kind: 'edit'; user: Versioned<User> } | { kind: 'disable' | 'reset' | 'delete'; user: User }

function Users() {
  const q = useQuery(usersQuery)
  const { data: me } = useSession()
  const [open, setOpen] = React.useState<Open>()
  const close = () => setOpen(undefined)

  const setDisabled = useAppMutation({
    mutationFn: async ({ user, disabled }: { user: User; disabled: boolean }) => {
      const { data: u, etag } = await api.getVersioned('/users/{id}', { path: { id: user.id } })
      return api.put('/users/{id}', { path: { id: u.id }, ifMatch: etag, body: { username: u.username, display_name: u.display_name, roles: u.roles, disabled } })
    },
    invalidate: [['users'], ['mcp-clients'], ['webhook']],
    success: (_, v) => (v.disabled ? `${v.user.username} can no longer sign in.` : `${v.user.username} may sign in again.`),
  })
  const reset = useAppMutation({
    mutationFn: (u: User) => api.post('/users/{id}/reset-two-factor', { path: { id: u.id } }),
    invalidate: [['users']],
    success: (_, u) => `Two-factor authentication is off for ${u.username}.`,
  })
  const remove = useAppMutation({
    mutationFn: (u: User) => api.delete('/users/{id}', { path: { id: u.id } }),
    invalidate: [['users'], ['mcp-clients'], ['webhook']],
    success: (_, u) => `${u.username} was deleted.`,
  })

  /** Loads the current version first: a change names the version it is based on. */
  const edit = async (u: User) => {
    try {
      setOpen({ kind: 'edit', user: await api.getVersioned('/users/{id}', { path: { id: u.id } }) })
    } catch (e) {
      announce(errorMessage(e), 'error')
    }
  }

  const columns: Column<User>[] = [
    {
      id: 'user',
      header: 'User',
      className: 'md:w-full md:max-w-0',
      cell: (u) => (
        <div className="flex min-w-0 flex-col py-0.5">
          <span className="flex min-w-0 flex-wrap items-center gap-2">
            <button type="button" title={u.username} onClick={() => void edit(u)} className="max-w-full truncate rounded-xs font-medium text-primary hover:underline">
              {u.username}
            </button>
            {u.id === me?.user?.id && <Badge tone="accent">You</Badge>}
            {u.disabled && <Badge tone="danger">Disabled</Badge>}
          </span>
          {u.display_name && <span title={u.display_name} className="truncate text-meta font-normal text-muted">{u.display_name}</span>}
        </div>
      ),
    },
    { id: 'role', header: 'Role', width: '8rem', cell: (u) => roleLabel(strongestRole(u.roles)) },
    { id: 'signin', header: 'Sign-in', width: '15rem', from: 'xl', cell: (u) => [u.has_password ? 'Password' : 'Single sign-on only', u.two_factor_enabled && 'two-factor'].filter(Boolean).join(', ') },
    { id: 'created', header: 'Created', width: '8rem', from: 'xl', className: 'whitespace-nowrap', cell: (u) => formatDate(u.created_at) },
    { id: 'menu', header: '', width: '3rem', align: 'right', cell: (u) => <RowMenu user={u} self={u.id === me?.user?.id} onEdit={() => void edit(u)} onOpen={(kind) => setOpen({ kind, user: u })} onEnable={() => setDisabled.mutate({ user: u, disabled: false })} /> },
  ]

  return (
    <SettingsPage
      title="Users & Access"
      description="People who can sign in. A role decides what each of them may do."
      actions={
        <Button variant="primary" onClick={() => setOpen({ kind: 'create' })}>
          <Plus aria-hidden="true" /> New user
        </Button>
      }
    >
      {q.isError && !q.data ? (
        <ErrorState title="The users could not be loaded" error={q.error} onRetry={() => void q.refetch()} />
      ) : (
        <DataTable label="Users" columns={columns} rows={q.data} rowId={(u) => u.id} rowHeight={44} />
      )}

      {open?.kind === 'create' && <UserDialog onClose={close} />}
      {open?.kind === 'edit' && <UserDialog user={open.user} self={open.user.data.id === me?.user?.id} onClose={close} />}
      {open?.kind === 'disable' && (
        <ConfirmDialog
          open
          onOpenChange={close}
          tone="danger"
          title={`Disable ${open.user.username}?`}
          description="All sessions end now, and the user cannot sign in until you enable the account again. Their API tokens are revoked for good."
          confirmLabel="Disable"
          onConfirm={() => setDisabled.mutateAsync({ user: open.user, disabled: true })}
        >
          <TurnedOff user={open.user} />
        </ConfirmDialog>
      )}
      {open?.kind === 'reset' && (
        <ConfirmDialog
          open
          onOpenChange={close}
          tone="danger"
          title={`Turn off two-factor for ${open.user.username}?`}
          description="For someone who lost their authenticator and recovery codes. Until they set it up again, the password alone signs them in. All their sessions end, and their API tokens are revoked for good."
          confirmLabel="Turn off"
          onConfirm={() => reset.mutateAsync(open.user)}
        />
      )}
      {open?.kind === 'delete' && (
        <ConfirmDialog
          open
          onOpenChange={close}
          tone="danger"
          title={`Delete ${open.user.username}?`}
          description="The account, its sessions and its API tokens are removed. What the user did stays in the audit log. This cannot be undone."
          confirmLabel="Delete user"
          onConfirm={() => remove.mutateAsync(open.user)}
        >
          <TurnedOff user={open.user} />
        </ConfirmDialog>
      )}
    </SettingsPage>
  )
}

function RowMenu({ user, self, onEdit, onOpen, onEnable }: { user: User; self: boolean; onEdit: () => void; onOpen: (k: 'disable' | 'reset' | 'delete') => void; onEnable: () => void }) {
  const navigate = Route.useNavigate()
  const audit = useCan('audit:read')
  return (
    <DropdownMenu>
      <DropdownMenuTrigger asChild>
        <Button variant="ghost" size="icon-sm" aria-label={`Actions for ${user.username}`}>
          <Ellipsis aria-hidden="true" />
        </Button>
      </DropdownMenuTrigger>
      <DropdownMenuContent align="end">
        <DropdownMenuItem onSelect={onEdit}>
          <Pencil /> Change
        </DropdownMenuItem>
        {audit && (
          <DropdownMenuItem onSelect={() => void navigate({ to: '/settings/audit', search: { actor: user.id } })}>
            <ScrollText /> What they did
          </DropdownMenuItem>
        )}
        {user.two_factor_enabled && !self && (
          <DropdownMenuItem onSelect={() => onOpen('reset')}>
            <ShieldOff /> Turn off two-factor
          </DropdownMenuItem>
        )}
        {!self && (
          <>
            {user.disabled ? (
              <DropdownMenuItem onSelect={onEnable}>
                <UserCheck /> Enable
              </DropdownMenuItem>
            ) : (
              <DropdownMenuItem onSelect={() => onOpen('disable')}>
                <UserX /> Disable
              </DropdownMenuItem>
            )}
            <DropdownMenuSeparator />
            <DropdownMenuItem destructive onSelect={() => onOpen('delete')}>
              <Trash2 /> Delete
            </DropdownMenuItem>
          </>
        )}
      </DropdownMenuContent>
    </DropdownMenu>
  )
}
