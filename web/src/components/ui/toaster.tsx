import { Toaster as Sonner } from 'sonner'
import { CircleCheck, CircleExclamationPoint, Info, TriangleExclamationPoint } from 'lucide-react'
import { useIsMobile } from '@/lib/platform'

/**
 * Toaster: bottom-right on desktop; bottom-centre on phones, lifted above the
 * tab bar. Styled from tokens only.
 */
export function Toaster() {
  const mobile = useIsMobile()
  return (
    <Sonner
      position={mobile ? 'bottom-center' : 'bottom-right'}
      offset={20}
      mobileOffset={{ bottom: 'calc(var(--tabbar-height) + 16px + env(safe-area-inset-bottom))', left: 12, right: 12 }}
      gap={8}
      visibleToasts={3}
      theme="system"
      icons={{
        success: <CircleCheck className="size-4 text-success-fg" aria-hidden="true" />,
        error: <CircleExclamationPoint className="size-4 text-danger-fg" aria-hidden="true" />,
        warning: <TriangleExclamationPoint className="size-4 text-warning-fg" aria-hidden="true" />,
        info: <Info className="size-4 text-accent-fg" aria-hidden="true" />,
      }}
      toastOptions={{
        unstyled: true,
        classNames: {
          toast:
            'flex w-full items-start gap-2.5 rounded-lg bg-elevated px-3.5 py-3 text-[13px] leading-5 text-primary shadow-float md:w-[360px] [&_[data-icon]]:mt-0.5 [&_[data-icon]]:shrink-0',
          title: 'font-medium',
          description: 'mt-0.5 text-muted',
          content: 'min-w-0 flex-1',
          actionButton:
            'ml-auto shrink-0 rounded-sm px-2 py-0.5 text-meta text-accent-fg hover:bg-elevated-hover focus-visible:outline-2 focus-visible:outline-accent',
          cancelButton: 'shrink-0 rounded-sm px-2 py-0.5 text-meta text-muted hover:bg-elevated-hover',
          closeButton: 'text-muted',
        },
      }}
    />
  )
}
