import { cn } from '@/lib/utils'

interface LogoProps {
  /** `mark` is the icon alone; `full` adds the wordmark. */
  variant?: 'mark' | 'full'
  /** Mark size in px (the wordmark scales with it). */
  size?: number
  className?: string
  /** Accessible name; "" when a visible name sits next to it. */
  title?: string
}

/**
 * Logo is two calendar pages, one behind the other (the calendars Chronicle
 * gathers), the front one with the hands of a clock. Same geometry as
 * scripts/gen-icons.mjs, which draws public/favicon.svg and the app icons.
 */
export function Logo({ variant = 'mark', size = 24, className, title = 'Chronicle' }: LogoProps) {
  return (
    <span className={cn('inline-flex items-center gap-2', className)} role={title ? 'img' : undefined} aria-label={title || undefined}>
      <svg width={size} height={size} viewBox="3 3 26 26" fill="none" aria-hidden="true" className="shrink-0 text-accent-fg" strokeWidth="2.2" strokeLinecap="round" strokeLinejoin="round">
        <path d="M10.5 7.5A3.5 3.5 0 0 1 14 4h10.5A3.5 3.5 0 0 1 28 7.5V18a3.5 3.5 0 0 1-3.5 3.5" className="text-accent" stroke="currentColor" />
        <rect x="4" y="10" width="18" height="18" rx="3.5" stroke="currentColor" />
        <path d="M4 15h18" stroke="currentColor" />
        <path d="M13 18.5v3.5h3" stroke="currentColor" />
      </svg>
      {variant === 'full' && (
        <span aria-hidden="true" className="text-[16px] leading-none font-semibold tracking-[-0.02em] text-primary">
          Chronicle
        </span>
      )}
    </span>
  )
}
