import * as React from 'react'
import { DropdownMenu as M } from 'radix-ui'
import { Check } from 'lucide-react'
import { cn } from '@/lib/utils'
import { KbdCombo } from './kbd'

export const DropdownMenu = M.Root
export const DropdownMenuTrigger = M.Trigger
export const DropdownMenuGroup = M.Group
export const DropdownMenuRadioGroup = M.RadioGroup

export function DropdownMenuContent({ className, sideOffset = 6, align = 'start', ...props }: React.ComponentProps<typeof M.Content>) {
  return (
    <M.Portal>
      <M.Content
        sideOffset={sideOffset}
        align={align}
        collisionPadding={8}
        className={cn(
          'z-[70] max-h-[var(--radix-dropdown-menu-content-available-height)] min-w-48 overflow-y-auto rounded-lg bg-elevated p-1 shadow-float outline-none',
          'origin-[var(--radix-dropdown-menu-content-transform-origin)] data-[state=closed]:animate-pop-out data-[state=open]:animate-pop-in',
          className,
        )}
        {...props}
      />
    </M.Portal>
  )
}

const itemClass = cn(
  'relative flex h-8 cursor-default items-center gap-2.5 rounded-sm px-2.5 text-[13px] text-secondary outline-none select-none',
  'data-[disabled]:opacity-45 data-[highlighted]:bg-elevated-hover data-[highlighted]:text-primary pointer-coarse:h-11',
  '[&_svg]:size-4 [&_svg]:shrink-0 [&_svg]:text-muted data-[highlighted]:[&_svg]:text-secondary',
)

export function DropdownMenuItem({
  className,
  destructive,
  shortcut,
  children,
  ...props
}: React.ComponentProps<typeof M.Item> & { destructive?: boolean; shortcut?: string }) {
  return (
    <M.Item className={cn(itemClass, destructive && 'text-danger-fg data-[highlighted]:text-danger-fg [&_svg]:text-danger-fg', className)} {...props}>
      {children}
      {shortcut && <KbdCombo combo={shortcut} className="ml-auto pl-4" />}
    </M.Item>
  )
}

export function DropdownMenuRadioItem({ className, children, ...props }: React.ComponentProps<typeof M.RadioItem>) {
  return (
    <M.RadioItem className={cn(itemClass, 'pr-8', className)} {...props}>
      {children}
      <M.ItemIndicator className="absolute right-2.5">
        <Check className="size-3.5 text-accent-fg" aria-hidden="true" />
      </M.ItemIndicator>
    </M.RadioItem>
  )
}

export function DropdownMenuSeparator({ className }: { className?: string }) {
  return <M.Separator className={cn('-mx-1 my-1 h-px bg-default', className)} />
}

export function DropdownMenuLabel({ className, ...props }: React.ComponentProps<typeof M.Label>) {
  return <M.Label className={cn('px-2.5 pt-1.5 pb-1 text-micro text-muted', className)} {...props} />
}
