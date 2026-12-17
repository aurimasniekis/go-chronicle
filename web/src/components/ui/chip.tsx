import * as React from 'react'
import type { LucideIcon } from 'lucide-react'
import { X } from 'lucide-react'
import { cva, type VariantProps } from 'class-variance-authority'
import { cn } from '@/lib/utils'

/** Chip tones: the accents on their soft wash, six muted tints for labels, and `tag`, a lighter style. */
export const chipVariants = cva(
  'inline-flex h-[22px] max-w-full shrink-0 items-center gap-1 rounded-sm border px-1.5 text-meta whitespace-nowrap [&_svg]:size-3 [&_svg]:shrink-0',
  {
    variants: {
      tone: {
        neutral: 'border-subtle bg-elevated text-secondary',
        primary: 'border-accent/25 bg-accent-soft text-accent-fg',
        warning: 'border-warning/25 bg-warning-soft text-warning-fg',
        success: 'border-success/25 bg-success-soft text-success-fg',
        danger: 'border-danger/25 bg-danger-soft text-danger-fg',
        mcp: 'border-mcp/25 bg-mcp-soft text-mcp-fg',
        tint1: 'border-tint1/25 bg-tint1-soft text-tint1-fg',
        tint2: 'border-tint2/25 bg-tint2-soft text-tint2-fg',
        tint3: 'border-tint3/25 bg-tint3-soft text-tint3-fg',
        tint4: 'border-tint4/25 bg-tint4-soft text-tint4-fg',
        tint5: 'border-tint5/25 bg-tint5-soft text-tint5-fg',
        tint6: 'border-tint6/25 bg-tint6-soft text-tint6-fg',
        tag: 'border-transparent bg-transparent px-1 font-normal text-muted',
      },
    },
    defaultVariants: { tone: 'neutral' },
  },
)

export type ChipTone = NonNullable<VariantProps<typeof chipVariants>['tone']>

const tints = [1, 2, 3, 4, 5, 6] as const

/** The colour of a tone as a dot or a mark. */
export const toneDot: Record<ChipTone, string> = {
  neutral: 'bg-secondary',
  primary: 'bg-accent',
  warning: 'bg-warning',
  success: 'bg-success',
  danger: 'bg-danger',
  mcp: 'bg-mcp',
  tag: 'bg-muted',
  tint1: 'bg-tint1',
  tint2: 'bg-tint2',
  tint3: 'bg-tint3',
  tint4: 'bg-tint4',
  tint5: 'bg-tint5',
  tint6: 'bg-tint6',
}
/** tintFor picks a tint for a value deterministically (FNV-1a of its lower-cased text). */
export function tintFor(value: string): ChipTone {
  let h = 0x811c9dc5
  for (const ch of value.trim().toLowerCase()) {
    h ^= ch.codePointAt(0)!
    h = Math.imul(h, 0x01000193)
  }
  return `tint${tints[(h >>> 0) % tints.length]}` as ChipTone
}

export interface ChipProps extends Omit<React.ComponentProps<'span'>, 'children'> {
  tone?: ChipTone
  children: React.ReactNode
  /** Leading lucide icon. */
  icon?: LucideIcon
  /** Leading colour dot in the tone's accent. */
  dot?: boolean
  /** Renders a remove button; its accessible name is "Remove <label>". */
  onRemove?: () => void
  /** Text for the remove button's name when children are not plain text. */
  removeLabel?: string
}

/** Chip shows one piece of metadata: a label, a trigger, a tool name, an active filter. */
export function Chip({ tone = 'neutral', icon: Icon, dot, onRemove, removeLabel, className, children, ...props }: ChipProps) {
  const name = removeLabel ?? (typeof children === 'string' ? children : 'item')
  return (
    <span className={cn(chipVariants({ tone }), onRemove && 'pr-0.5', className)} {...props}>
      {dot && <span aria-hidden="true" data-slot="dot" className={cn('size-1.5 shrink-0 rounded-full', toneDot[tone])} />}
      {Icon && <Icon aria-hidden="true" strokeWidth={1.75} />}
      <span className="min-w-0 truncate">{children}</span>
      {onRemove && (
        <button
          type="button"
          onClick={onRemove}
          aria-label={`Remove ${name}`}
          className="relative ml-0.5 inline-flex size-4 items-center justify-center rounded-xs opacity-70 transition-opacity hover:bg-current/10 hover:opacity-100 pointer-coarse:before:absolute pointer-coarse:before:-inset-3 pointer-coarse:before:content-['']"
        >
          <X className="size-3" aria-hidden="true" />
        </button>
      )}
    </span>
  )
}
