import { cn } from '@/lib/utils'

/**
 * CalendarDot is a calendar's colour as a small round mark. The colour comes
 * from the calendar's data, so it is applied as a style; without one the
 * neutral tone is used.
 */
export function CalendarDot({ color, className }: { color?: string; className?: string }) {
  return <span aria-hidden="true" className={cn('inline-block size-2.5 shrink-0 rounded-full bg-secondary', className)} style={color ? { backgroundColor: color } : undefined} />
}
