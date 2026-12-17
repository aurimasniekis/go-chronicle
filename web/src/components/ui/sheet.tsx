import * as React from 'react'
import { Dialog as D } from 'radix-ui'
import { X } from 'lucide-react'
import { useOverlayEscape } from '@/lib/overlay-stack'
import { useIsMobile } from '@/lib/platform'
import { cn } from '@/lib/utils'
import { IconButton } from './button'
import { OverlayContext, useOverlayRoot, type OverlayRootProps } from './overlay-root'

/**
 * Sheet is one responsive drawer: a 400 px panel from the right on desktop,
 * a bottom sheet with a grab handle on phones that can be dragged down to
 * dismiss and rides above the on-screen keyboard (lib/keyboard). Escape closes only the topmost overlay (lib/overlay-stack).
 */
export function Sheet({ children, ...props }: OverlayRootProps) {
  const state = useOverlayRoot(props)
  return (
    <OverlayContext.Provider value={state}>
      <D.Root open={state.open} onOpenChange={state.setOpen}>
        {children}
      </D.Root>
    </OverlayContext.Provider>
  )
}

export const SheetTrigger = D.Trigger
export const SheetClose = D.Close

export interface SheetContentProps extends Omit<React.ComponentProps<typeof D.Content>, 'title'> {
  title: React.ReactNode
  description?: React.ReactNode
  /** Optional icon or element before the title. */
  leading?: React.ReactNode
  /** Header actions next to the close button. */
  actions?: React.ReactNode
  footer?: React.ReactNode
  /** Desktop width in px (default 400). */
  width?: number
  /** Hide the visible header; the title is still announced. */
  bare?: boolean
  bodyClassName?: string
}

const DISMISS_DISTANCE = 120
const DISMISS_VELOCITY = 0.6 // px per ms

export function SheetContent({ title, description, leading, actions, footer, width = 400, bare, className, bodyClassName, children, style, ...props }: SheetContentProps) {
  const { open, setOpen } = React.useContext(OverlayContext)
  const mobile = useIsMobile()
  const contentRef = React.useRef<HTMLDivElement>(null)
  const drag = React.useRef<{ y0: number; y: number; t: number; v: number } | null>(null)
  useOverlayEscape(open, () => setOpen(false))

  const onPointerDown = (e: React.PointerEvent) => {
    if (!mobile || e.button !== 0) return
    if ((e.target as HTMLElement).closest('button, a, input, textarea, select, [role="button"]')) return
    drag.current = { y0: e.clientY, y: e.clientY, t: e.timeStamp, v: 0 }
    e.currentTarget.setPointerCapture(e.pointerId)
    if (contentRef.current) contentRef.current.style.transition = 'none'
  }
  const onPointerMove = (e: React.PointerEvent) => {
    const d = drag.current
    const el = contentRef.current
    if (!d || !el) return
    const dt = Math.max(1, e.timeStamp - d.t)
    d.v = (e.clientY - d.y) / dt
    d.y = e.clientY
    d.t = e.timeStamp
    const dy = e.clientY - d.y0
    // Resist upward drags; follow the finger downwards.
    el.style.transform = `translateY(${dy > 0 ? dy : dy / 6}px)`
  }
  const onPointerUp = (e: React.PointerEvent) => {
    const d = drag.current
    const el = contentRef.current
    drag.current = null
    if (!d || !el) return
    e.currentTarget.releasePointerCapture(e.pointerId)
    const dy = e.clientY - d.y0
    if (dy > Math.min(DISMISS_DISTANCE, el.offsetHeight * 0.3) || d.v > DISMISS_VELOCITY) {
      // The exit animation starts from the current inline transform.
      setOpen(false)
      return
    }
    el.style.transition = 'transform var(--motion-sheet) cubic-bezier(0.16, 1, 0.3, 1)'
    el.style.transform = ''
  }

  return (
    <D.Portal>
      <D.Overlay className="fixed inset-0 z-50 bg-scrim data-[state=closed]:animate-fade-out data-[state=open]:animate-fade-in" />
      <D.Content
        ref={contentRef}
        onEscapeKeyDown={(e) => e.preventDefault()}
        {...(description ? {} : { 'aria-describedby': undefined })}
        style={mobile ? style : { width: `min(${width}px, 100vw)`, ...style }}
        className={cn(
          'fixed z-50 flex flex-col bg-surface shadow-float outline-none',
          mobile
            ? 'inset-x-0 bottom-[var(--keyboard-inset,0px)] max-h-[min(92dvh,calc(var(--visual-height,100dvh)-8px))] rounded-t-xl transition-[bottom] duration-100 ease-out data-[state=closed]:animate-sheet-up-out data-[state=open]:animate-sheet-up-in'
            : 'inset-y-0 right-0 data-[state=closed]:animate-sheet-right-out data-[state=open]:animate-sheet-right-in',
          className,
        )}
        {...props}
      >
        <div
          className={cn('shrink-0', mobile && 'touch-none select-none')}
          onPointerDown={onPointerDown}
          onPointerMove={onPointerMove}
          onPointerUp={onPointerUp}
          onPointerCancel={onPointerUp}
        >
          {mobile && (
            <div className="flex justify-center pt-2 pb-1" aria-hidden="true">
              <span className="h-1 w-9 rounded-full bg-strong" />
            </div>
          )}
          {bare ? (
            <D.Title className="sr-only">{title}</D.Title>
          ) : (
            <div className={cn('flex items-start gap-3 px-5 pb-3', mobile ? 'pt-2' : 'pt-5')}>
              {leading && <div className="mt-0.5 shrink-0">{leading}</div>}
              <div className="min-w-0 flex-1">
                <D.Title className="text-[15px] leading-6 font-semibold tracking-[-0.01em] text-primary">{title}</D.Title>
                {description && <D.Description className="mt-0.5 text-[13px] leading-5 text-muted">{description}</D.Description>}
              </div>
              <div className="-mt-1 -mr-1.5 flex shrink-0 items-center gap-1">
                {actions}
                <D.Close asChild>
                  <IconButton label="Close" icon={<X />} size="icon-sm" tooltip={false} />
                </D.Close>
              </div>
            </div>
          )}
        </div>
        <div className={cn('min-h-0 flex-1 overflow-y-auto overscroll-contain px-5 pb-5', bodyClassName)}>{children}</div>
        {footer && (
          <div className="flex shrink-0 flex-col-reverse gap-2 border-t border-subtle px-5 pt-3.5 pb-[max(0.875rem,env(safe-area-inset-bottom))] sm:flex-row sm:items-center sm:justify-end">
            {footer}
          </div>
        )}
        {!footer && mobile && <div className="h-[env(safe-area-inset-bottom)] shrink-0" aria-hidden="true" />}
      </D.Content>
    </D.Portal>
  )
}
