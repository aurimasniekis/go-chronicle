import * as React from 'react'
import { Dialog as D } from 'radix-ui'
import { X } from 'lucide-react'
import { useOverlayEscape } from '@/lib/overlay-stack'
import { cn } from '@/lib/utils'
import { IconButton } from './button'
import { OverlayContext, useOverlayRoot, type OverlayRootProps } from './overlay-root'

/** Dialog is a modal; on phones it rises from the bottom like a sheet. */
export function Dialog({ children, ...props }: OverlayRootProps) {
  const state = useOverlayRoot(props)
  return (
    <OverlayContext.Provider value={state}>
      <D.Root open={state.open} onOpenChange={state.setOpen}>
        {children}
      </D.Root>
    </OverlayContext.Provider>
  )
}

export const DialogTrigger = D.Trigger
export const DialogClose = D.Close

const sizes = { sm: 'md:max-w-sm', md: 'md:max-w-md', lg: 'md:max-w-xl', xl: 'md:max-w-3xl' }

export interface DialogContentProps extends Omit<React.ComponentProps<typeof D.Content>, 'title'> {
  title: React.ReactNode
  description?: React.ReactNode
  /** Footer actions, right-aligned; full-width stack on phones. */
  footer?: React.ReactNode
  size?: keyof typeof sizes
  /** Hide the visible header (the title is still announced). */
  bare?: boolean
}

export function DialogContent({ title, description, footer, size = 'md', bare, className, children, ...props }: DialogContentProps) {
  const { open, setOpen } = React.useContext(OverlayContext)
  useOverlayEscape(open, () => setOpen(false))
  return (
    <D.Portal>
      <D.Overlay className="fixed inset-0 z-50 bg-scrim data-[state=closed]:animate-fade-out data-[state=open]:animate-fade-in" />
      <D.Content
        onEscapeKeyDown={(e) => e.preventDefault()}
        className={cn(
          'fixed z-50 flex flex-col overflow-hidden bg-surface shadow-float outline-none',
          // Phone: bottom sheet above the keyboard (lib/keyboard). Desktop: centred card.
          'inset-x-0 bottom-[var(--keyboard-inset,0px)] max-h-[min(92dvh,calc(var(--visual-height,100dvh)-8px))] rounded-t-xl transition-[bottom] duration-100 ease-out pb-[env(safe-area-inset-bottom)] data-[state=closed]:animate-sheet-up-out data-[state=open]:animate-sheet-up-in',
          'md:inset-x-auto md:top-[12vh] md:bottom-auto md:transition-none md:left-1/2 md:max-h-[76vh] md:w-[calc(100vw-2rem)] md:-translate-x-1/2 md:rounded-xl md:pb-0 md:data-[state=closed]:animate-pop-out md:data-[state=open]:animate-pop-in',
          sizes[size],
          className,
        )}
        {...(description ? {} : { 'aria-describedby': undefined })}
        {...props}
      >
        {bare ? (
          <D.Title className="sr-only">{title}</D.Title>
        ) : (
          <div className="flex items-start justify-between gap-3 px-5 pt-5 pb-3">
            <div className="min-w-0">
              <D.Title className="text-[15px] leading-6 font-semibold tracking-[-0.01em] text-primary">{title}</D.Title>
              {description && <D.Description className="mt-1 text-[13px] leading-5 text-muted">{description}</D.Description>}
            </div>
            <D.Close asChild>
              <IconButton label="Close" icon={<X />} size="icon-sm" className="-mt-1 -mr-1.5" tooltip={false} />
            </D.Close>
          </div>
        )}
        <div className={cn('min-h-0 flex-1 overflow-y-auto px-5', bare ? 'py-5' : 'pb-5')}>{children}</div>
        {footer && <DialogFooter className="mt-0 border-t border-subtle px-5 py-3.5">{footer}</DialogFooter>}
      </D.Content>
    </D.Portal>
  )
}

/** DialogFooter lays out actions: right-aligned row on desktop, full-width stack on phones. Use inside forms. */
export function DialogFooter({ className, ...props }: React.ComponentProps<'div'>) {
  return <div className={cn('mt-6 flex flex-col-reverse gap-2 sm:flex-row sm:items-center sm:justify-end [&>*]:max-sm:w-full', className)} {...props} />
}
