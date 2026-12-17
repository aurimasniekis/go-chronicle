import * as React from 'react'
import type { LucideIcon } from 'lucide-react'
import { RefreshCw, TriangleExclamationPoint } from 'lucide-react'
import { ApiError } from '@/lib/api/client'
import { cn } from '@/lib/utils'
import { Button } from './button'

/** Skeleton is a shimmering placeholder block; size it with classes. */
export function Skeleton({ className, ...props }: React.ComponentProps<'div'>) {
  return (
    <div
      aria-hidden="true"
      className={cn(
        'animate-shimmer rounded-sm bg-[linear-gradient(90deg,var(--bg-surface)_0%,var(--bg-surface-hover)_50%,var(--bg-surface)_100%)] bg-[length:200%_100%]',
        className,
      )}
      {...props}
    />
  )
}

/** Spinner is an indeterminate progress ring; it announces its label to screen readers. */
export function Spinner({ className, size = 16, label = 'Loading' }: { className?: string; size?: number; label?: string }) {
  return (
    <span role="status" className={cn('inline-flex text-muted', className)}>
      <svg width={size} height={size} viewBox="0 0 16 16" fill="none" className="animate-spin" aria-hidden="true">
        <circle cx="8" cy="8" r="6.25" stroke="currentColor" strokeOpacity="0.25" strokeWidth="1.75" />
        <path d="M14.25 8A6.25 6.25 0 0 0 8 1.75" stroke="currentColor" strokeWidth="1.75" strokeLinecap="round" />
      </svg>
      <span className="sr-only">{label}</span>
    </span>
  )
}

interface EmptyStateProps {
  icon: LucideIcon
  /** One sentence. */
  title: React.ReactNode
  description?: React.ReactNode
  /** One action. */
  action?: React.ReactNode
  className?: string
  /** Accent wash behind the icon. */
  tone?: 'neutral' | 'accent'
}

/** EmptyState: one muted icon, one sentence, one action. No illustrations. */
export function EmptyState({ icon: Icon, title, description, action, className, tone = 'neutral' }: EmptyStateProps) {
  return (
    <div className={cn('mx-auto flex max-w-sm flex-col items-center px-6 py-16 text-center', className)}>
      <div
        className={cn(
          'mb-4 flex size-11 items-center justify-center rounded-xl border',
          tone === 'accent' ? 'border-accent/20 bg-accent-soft text-accent-fg' : 'border-subtle bg-surface text-muted',
        )}
      >
        <Icon className="size-5" strokeWidth={1.75} aria-hidden="true" />
      </div>
      <p className="text-item text-primary">{title}</p>
      {description && <p className="mt-1.5 text-[13px] leading-5 text-muted">{description}</p>}
      {action && <div className="mt-5 flex flex-wrap justify-center gap-2">{action}</div>}
    </div>
  )
}

interface ErrorStateProps {
  title?: string
  error?: unknown
  onRetry?: () => void
  className?: string
}

/** ErrorState explains a failed load and offers a retry; the request id helps match server logs. */
export function ErrorState({ title = 'Something went wrong', error, onRetry, className }: ErrorStateProps) {
  const message = error instanceof ApiError ? error.message : error instanceof Error ? 'An unexpected error occurred.' : undefined
  const requestId = error instanceof ApiError ? error.requestId : undefined
  return (
    <div role="alert" className={cn('mx-auto flex max-w-sm flex-col items-center px-6 py-16 text-center', className)}>
      <div className="mb-4 flex size-11 items-center justify-center rounded-xl border border-danger/20 bg-danger-soft text-danger-fg">
        <TriangleExclamationPoint className="size-5" strokeWidth={1.75} aria-hidden="true" />
      </div>
      <p className="text-item text-primary">{title}</p>
      {message && <p className="mt-1.5 text-[13px] leading-5 text-muted">{message}</p>}
      {requestId && <p className="mt-2 font-mono text-micro text-muted">request {requestId}</p>}
      {onRetry && (
        <Button className="mt-5" onClick={onRetry}>
          <RefreshCw aria-hidden="true" /> Try again
        </Button>
      )}
    </div>
  )
}
