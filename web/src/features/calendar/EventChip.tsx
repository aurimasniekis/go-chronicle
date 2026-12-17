import type * as React from 'react'
import { Lock, Repeat, Sparkles } from 'lucide-react'
import type { Calendar } from '@/lib/api/types'
import { cn } from '@/lib/utils'
import type { CalendarItem } from './model'

/**
 * The colours of an event come from its calendar, which is data: a tint of
 * the colour over the surface for the block and the colour itself for the
 * edge. color-mix keeps both themes readable, since the text stays the
 * theme's own.
 */
export function itemStyle(item: CalendarItem, cal: Calendar | undefined): React.CSSProperties {
  const color = cal?.color
  if (item.ghost || !color) return {}
  const share = item.free || item.status === 'cancelled' ? 10 : 22
  return { backgroundColor: `color-mix(in srgb, ${color} ${share}%, var(--bg-surface))`, borderLeftColor: color }
}

/** Classes shared by every drawing of an event: ghosts are dashed and translucent, cancelled ones struck through. */
export function itemClass(item: CalendarItem, selected: boolean) {
  return cn(
    'text-left text-primary outline-none transition-[filter,box-shadow] duration-150 ease-standard hover:brightness-110 focus-visible:ring-2 focus-visible:ring-accent',
    'border-l-[3px] border-l-secondary bg-surface-hover',
    item.ghost && 'border border-dashed border-mcp/70 border-l-[3px] border-l-mcp bg-mcp-soft opacity-85',
    item.status === 'tentative' && !item.ghost && 'border border-dashed border-default border-l-[3px]',
    item.status === 'cancelled' && 'text-muted line-through',
    selected && 'ring-2 ring-accent',
  )
}

/** Marks after a title: private, recurring, proposed by an MCP client. */
export function ItemMarks({ item, className }: { item: CalendarItem; className?: string }) {
  return (
    <>
      {item.private && <Lock className={cn('inline size-3 shrink-0 text-secondary', className)} aria-label="Private" />}
      {item.recurring && !item.ghost && <Repeat className={cn('inline size-3 shrink-0 text-muted', className)} aria-label="Recurring" />}
      {item.ghost && <Sparkles className={cn('inline size-3 shrink-0 text-mcp-fg', className)} aria-label="Proposed by an MCP client" />}
    </>
  )
}
