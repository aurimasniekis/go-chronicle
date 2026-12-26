import * as React from 'react'
import { Link, type LinkProps } from '@tanstack/react-router'
import type { LucideIcon } from 'lucide-react'
import { ChevronLeft, Search } from 'lucide-react'
import { IconButton } from '@/components/ui/button'
import { useIsMobile } from '@/lib/platform'
import { cn } from '@/lib/utils'
import { openPalette } from './palette'

/** PageContainer is the content column: 1100 px, or 1600 px with `wide` for tables. */
export function PageContainer({ className, wide, ...props }: React.ComponentProps<'div'> & { wide?: boolean }) {
  return <div className={cn('mx-auto w-full px-4 sm:px-6 lg:px-10', wide ? 'max-w-[1600px]' : 'max-w-[1100px]', className)} {...props} />
}

interface PageHeaderProps {
  title: string
  icon?: LucideIcon
  /** One line under the title. */
  description?: React.ReactNode
  /** Small line above the description, such as a status. */
  eyebrow?: React.ReactNode
  /** Right side: filters, primary action. */
  actions?: React.ReactNode
  /** Phone-only back link (list → detail screens). */
  back?: { to: LinkProps['to']; label: string }
  className?: string
}

/**
 * PageHeader is the title of a page with its description and actions. On
 * phones the title is large, has a button for the command palette, and turns
 * into a compact bar when it scrolls away. It also sets the document title.
 */
export function PageHeader({ title, icon: Icon, description, eyebrow, actions, back, className }: PageHeaderProps) {
  const titleRef = React.useRef<HTMLHeadingElement>(null)
  const mobile = useIsMobile()
  React.useEffect(() => {
    document.title = `${title} · Chronicle`
  }, [title])
  return (
    <header className={cn('pt-4 pb-4 md:pt-9 md:pb-6', className)}>
      {mobile && <CompactTitle title={title} target={titleRef} />}
      {back && (
        <Link to={back.to} className="-ml-1.5 mb-1 inline-flex h-9 items-center gap-0.5 rounded-md pr-2 text-[15px] text-accent-fg md:hidden">
          <ChevronLeft className="size-5" strokeWidth={2} aria-hidden="true" />
          {back.label}
        </Link>
      )}
      <div className="flex flex-wrap items-end justify-between gap-x-4 gap-y-3">
        <div className="flex min-w-0 items-center gap-3">
          {Icon && (
            <span className="hidden size-8 shrink-0 items-center justify-center rounded-md border border-subtle bg-surface text-accent-fg md:flex">
              <Icon className="size-4" strokeWidth={1.75} aria-hidden="true" />
            </span>
          )}
          <div className="min-w-0">
            <h1 ref={titleRef} className="truncate text-large-title text-primary md:text-title">{title}</h1>
          </div>
        </div>
        <div className="flex shrink-0 items-center gap-2">
          {actions}
          {mobile && !back && <IconButton label="Search" icon={<Search />} onClick={openPalette} tooltip={false} />}
        </div>
      </div>
      {(eyebrow || description) && (
        <div className={cn('mt-1 md:mt-1.5', Icon && 'md:pl-11')}>
          {eyebrow && <p className="text-[13px] font-medium text-secondary">{eyebrow}</p>}
          {description && <p className="max-w-prose text-[13px] leading-5 text-muted">{description}</p>}
        </div>
      )}
    </header>
  )
}

/**
 * CompactTitle is the phone's collapsed header, shown once the large title has
 * scrolled away. It repeats the h1, so assistive tech does not see it.
 */
function CompactTitle({ title, target }: { title: string; target: React.RefObject<HTMLElement | null> }) {
  const [shown, setShown] = React.useState(false)
  const bar = React.useRef<HTMLDivElement>(null)
  React.useEffect(() => {
    const el = target.current
    if (!el || typeof IntersectionObserver === 'undefined') return
    // The bar is laid out (transparent) from the start, so its height, safe area included, is known.
    const top = bar.current?.offsetHeight ?? 44
    const io = new IntersectionObserver(([e]) => setShown(!!e && !e.isIntersecting && e.boundingClientRect.top < top), { rootMargin: `-${top}px 0px 0px 0px` })
    io.observe(el)
    return () => io.disconnect()
  }, [target])
  return (
    <div
      ref={bar}
      aria-hidden="true"
      data-compact-title=""
      data-shown={shown || undefined}
      className={cn(
        'fixed inset-x-0 top-0 z-30 border-b border-subtle bg-canvas/95 pt-[env(safe-area-inset-top)] backdrop-blur-xl backdrop-saturate-150',
        shown ? 'opacity-100' : 'pointer-events-none opacity-0',
      )}
    >
      <div className="flex h-[var(--compact-header-height)] items-center justify-center px-14">
        <span className="truncate text-[15px] font-semibold text-primary">{title}</span>
      </div>
    </div>
  )
}
