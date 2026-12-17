import { Server } from 'lucide-react'
import { Badge } from '@/components/ui/badge'
import { RelativeTime } from '@/components/ui/time'
import { Tooltip } from '@/components/ui/tooltip'
import type { Account, Calendar } from '@/lib/api/types'
import { cn } from '@/lib/utils'
import { policyInfo, type Policy } from './policy'

export const PROVIDER_LABEL: Record<Account['provider'], string> = { google: 'Google', caldav: 'CalDAV' }

/** ProviderIcon marks where an account lives: Google, or a CalDAV server. */
export function ProviderIcon({ provider, className }: { provider: Account['provider']; className?: string }) {
  return (
    <span
      role="img"
      aria-label={PROVIDER_LABEL[provider]}
      className={cn('flex size-8 shrink-0 items-center justify-center rounded-md border border-subtle bg-elevated text-secondary', className)}
    >
      {provider === 'google' ? (
        <span aria-hidden="true" className="text-[15px] leading-none font-bold tracking-tight">
          G
        </span>
      ) : (
        <Server className="size-4" strokeWidth={1.75} aria-hidden="true" />
      )}
    </span>
  )
}

const ACCOUNT_STATUS: Record<Account['status'], { label: string; tone: 'success' | 'danger' | 'warning' | 'neutral' }> = {
  ok: { label: 'Connected', tone: 'success' },
  error: { label: 'Error', tone: 'danger' },
  needs_reauth: { label: 'Needs sign-in', tone: 'warning' },
  pending: { label: 'Pending', tone: 'neutral' },
}

export function AccountStatusBadge({ account }: { account: Account }) {
  if (!account.enabled) return <Badge>Paused</Badge>
  const s = ACCOUNT_STATUS[account.status] ?? ACCOUNT_STATUS.pending
  return <Badge tone={s.tone}>{s.label}</Badge>
}

export function PolicyBadge({ policy }: { policy: Policy }) {
  const p = policyInfo(policy)
  return <Badge tone={p.tone}>{p.label}</Badge>
}

const dotTone: Record<Calendar['sync']['status'], string> = {
  ok: 'bg-success',
  syncing: 'bg-accent animate-pulse',
  pending: 'bg-faint',
  error: 'bg-danger',
  disabled: 'bg-faint',
}

const syncLabel: Record<Calendar['sync']['status'], string> = { ok: 'Synchronized', syncing: 'Synchronizing', pending: 'Waiting', error: 'Failing', disabled: 'Off' }

/** SyncStatus is a calendar's synchronization in one line: a dot, the last success, and why it fails. */
export function SyncStatus({ calendar }: { calendar: Calendar }) {
  const s = calendar.sync
  const status = calendar.sync_enabled ? s.status : 'disabled'
  const problem = status === 'error' ? s.last_error || 'The last synchronization failed.' : s.stale ? 'No successful synchronization for a while.' : ''
  const line = (
    <span className="inline-flex min-w-0 items-center gap-2 text-[12.5px]">
      <span aria-hidden="true" className={cn('size-1.5 shrink-0 rounded-full', s.stale && status === 'ok' ? 'bg-warning' : dotTone[status])} />
      <span className={cn('shrink-0', status === 'error' ? 'text-danger-fg' : s.stale ? 'text-warning-fg' : 'text-secondary')}>{s.stale && status === 'ok' ? 'Stale' : syncLabel[status]}</span>
      {status !== 'disabled' && s.last_sync_at && (
        <span className="truncate text-muted">
          <RelativeTime value={s.last_sync_at} />
        </span>
      )}
    </span>
  )
  if (!problem) return line
  return (
    <Tooltip content={problem}>
      {/* The tooltip needs something focusable for keyboard users. */}
      {/* eslint-disable-next-line jsx-a11y/no-noninteractive-tabindex */}
      <span tabIndex={0} className="min-w-0 rounded-xs" aria-label={`${syncLabel[status]}: ${problem}`}>
        {line}
      </span>
    </Tooltip>
  )
}
