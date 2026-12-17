import * as React from 'react'
import { ToggleGroup as G } from 'radix-ui'
import { cn } from '@/lib/utils'
import { Tooltip } from './tooltip'

export interface SegmentedOption<V extends string> {
  value: V
  label: string
  icon?: React.ReactNode
  /** Show only the icon; the label becomes the accessible name and tooltip. */
  iconOnly?: boolean
  disabled?: boolean
}

interface SegmentedProps<V extends string> {
  value: V
  onValueChange: (v: V) => void
  options: SegmentedOption<V>[]
  /** Accessible name of the group. */
  label: string
  disabled?: boolean
  size?: 'sm' | 'md'
  className?: string
}

/** Segmented is a single-choice toggle row (layout switchers, small filters). */
export function Segmented<V extends string>({ value, onValueChange, options, label, disabled, size = 'md', className }: SegmentedProps<V>) {
  return (
    <G.Root
      type="single"
      value={value}
      onValueChange={(v) => v && onValueChange(v as V)}
      aria-label={label}
      disabled={disabled}
      className={cn('inline-flex items-center gap-0.5 rounded-md border border-subtle bg-surface p-0.5', disabled && 'opacity-60', className)}
    >
      {options.map((o) => {
        const item = (
          <G.Item
            key={o.value}
            value={o.value}
            disabled={o.disabled}
            aria-label={o.iconOnly ? o.label : undefined}
            className={cn(
              'inline-flex items-center justify-center gap-1.5 rounded-[6px] font-medium text-muted transition-colors duration-150 ease-standard',
              size === 'sm' ? 'h-6 px-2 text-micro' : 'h-7 px-2.5 text-meta',
              o.iconOnly && (size === 'sm' ? 'w-6 px-0' : 'w-7 px-0'),
              'hover:text-primary disabled:pointer-events-none',
              'data-[state=on]:bg-elevated data-[state=on]:text-primary data-[state=on]:shadow-[0_0_0_1px_var(--border-default)]',
              '[&_svg]:size-3.5 [&_svg]:shrink-0',
            )}
          >
            {o.icon}
            {!o.iconOnly && o.label}
          </G.Item>
        )
        return o.iconOnly ? (
          <Tooltip key={o.value} content={o.label}>
            {item}
          </Tooltip>
        ) : (
          item
        )
      })}
    </G.Root>
  )
}
