import * as React from 'react'
import { cn } from '@/lib/utils'

const tones = {
  danger: 'border-danger/25 bg-danger-soft text-danger-fg',
  warning: 'border-warning/25 bg-warning-soft text-warning-fg',
  success: 'border-success/25 bg-success-soft text-success-fg',
  neutral: 'border-subtle bg-surface-hover text-secondary',
}

/** Notice is a short message inside a page or form. `danger` ones are announced. */
export function Notice({ tone = 'neutral', className, ...props }: React.ComponentProps<'div'> & { tone?: keyof typeof tones }) {
  return <div role={tone === 'danger' ? 'alert' : undefined} className={cn('rounded-md border px-3 py-2 text-[13px] leading-5 break-words', tones[tone], className)} {...props} />
}
