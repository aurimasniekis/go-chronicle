import * as React from 'react'
import { cva, type VariantProps } from 'class-variance-authority'
import { cn } from '@/lib/utils'

/** Badge marks a status ("Enabled", "This session") or a count. Use Chip for metadata and RunStatus for the state of a run. */
export const badgeVariants = cva('inline-flex shrink-0 items-center gap-1 font-medium whitespace-nowrap [&_svg]:size-3', {
  variants: {
    tone: {
      neutral: 'bg-surface-hover text-secondary',
      accent: 'bg-accent-soft text-accent-fg',
      warning: 'bg-warning-soft text-warning-fg',
      success: 'bg-success-soft text-success-fg',
      danger: 'bg-danger-soft text-danger-fg',
      mcp: 'bg-mcp-soft text-mcp-fg',
    },
    shape: {
      label: 'h-5 rounded-xs px-1.5 text-micro',
      count: 'h-[18px] min-w-[18px] justify-center rounded-full px-1.5 font-mono text-micro tabular',
    },
  },
  defaultVariants: { tone: 'neutral', shape: 'label' },
})

export function Badge({ className, tone, shape, ...props }: React.ComponentProps<'span'> & VariantProps<typeof badgeVariants>) {
  return <span className={cn(badgeVariants({ tone, shape }), className)} {...props} />
}
