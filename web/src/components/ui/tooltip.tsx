import * as React from 'react'
import { Tooltip as T } from 'radix-ui'
import { KbdCombo } from './kbd'

export const TooltipProvider = T.Provider

/** Tooltip supplements, never replaces, a visible or accessible name. Touch devices never see it. */
export function Tooltip({
  content,
  shortcut,
  side = 'top',
  children,
}: {
  content: React.ReactNode
  shortcut?: string
  side?: 'top' | 'bottom' | 'left' | 'right'
  children: React.ReactElement
}) {
  if (!content) return children
  return (
    <T.Root>
      <T.Trigger asChild>{children}</T.Trigger>
      <T.Portal>
        <T.Content
          side={side}
          sideOffset={6}
          collisionPadding={8}
          className="z-[80] flex max-w-xs items-center gap-2 rounded-md bg-elevated px-2 py-1 text-meta text-primary shadow-float data-[state=closed]:animate-fade-out data-[state=delayed-open]:animate-fade-in pointer-coarse:hidden"
        >
          {content}
          {shortcut && <KbdCombo combo={shortcut} />}
        </T.Content>
      </T.Portal>
    </T.Root>
  )
}
