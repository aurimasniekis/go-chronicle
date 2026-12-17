import * as React from 'react'
import { Select as S } from 'radix-ui'
import { Check, ChevronDown } from 'lucide-react'
import { cn } from '@/lib/utils'
import { inputClass } from './input'
import { cspNonce } from '@/lib/csp'

export const Select = S.Root
export const SelectValue = S.Value
export const SelectGroup = S.Group

export function SelectTrigger({ className, children, ...props }: React.ComponentProps<typeof S.Trigger>) {
  return (
    <S.Trigger className={cn(inputClass, 'flex h-8 items-center justify-between gap-2 text-left data-[placeholder]:text-muted pointer-coarse:h-11', className)} {...props}>
      <span className="min-w-0 truncate">{children}</span>
      <S.Icon asChild>
        <ChevronDown className="size-4 shrink-0 text-muted" strokeWidth={1.75} aria-hidden="true" />
      </S.Icon>
    </S.Trigger>
  )
}

export function SelectContent({ className, children, position = 'popper', ...props }: React.ComponentProps<typeof S.Content>) {
  return (
    <S.Portal>
      <S.Content
        position={position}
        sideOffset={6}
        className={cn(
          'z-[70] max-h-[min(var(--radix-select-content-available-height),20rem)] min-w-[var(--radix-select-trigger-width)] overflow-hidden rounded-lg bg-elevated p-1 shadow-float',
          'origin-[var(--radix-select-content-transform-origin)] data-[state=open]:animate-pop-in',
          className,
        )}
        {...props}
      >
        <S.Viewport nonce={cspNonce}>{children}</S.Viewport>
      </S.Content>
    </S.Portal>
  )
}

export function SelectItem({ className, children, ...props }: React.ComponentProps<typeof S.Item>) {
  return (
    <S.Item
      className={cn(
        'relative flex h-8 cursor-default items-center gap-2 rounded-sm pr-8 pl-2.5 text-[13px] text-secondary outline-none select-none',
        'data-[disabled]:opacity-45 data-[highlighted]:bg-elevated-hover data-[highlighted]:text-primary data-[state=checked]:text-primary pointer-coarse:h-11',
        className,
      )}
      {...props}
    >
      <S.ItemText>{children}</S.ItemText>
      <S.ItemIndicator className="absolute right-2.5">
        <Check className="size-3.5 text-accent-fg" aria-hidden="true" />
      </S.ItemIndicator>
    </S.Item>
  )
}

export function SelectSeparator({ className }: { className?: string }) {
  return <S.Separator className={cn('-mx-1 my-1 h-px bg-default', className)} />
}
