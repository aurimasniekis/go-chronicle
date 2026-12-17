import * as React from 'react'
import { cn } from '@/lib/utils'

/** Card: surface, hairline, radius 10. */
export function Card({ className, ...props }: React.ComponentProps<'div'>) {
  return <div className={cn('rounded-lg border border-subtle bg-surface', className)} {...props} />
}
