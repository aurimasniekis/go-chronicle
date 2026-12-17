import * as React from 'react'
import { Checkbox as C } from 'radix-ui'
import { Check, Minus } from 'lucide-react'
import { cn } from '@/lib/utils'

export function Checkbox({ className, ...props }: React.ComponentProps<typeof C.Root>) {
  return (
    <C.Root
      className={cn(
        'peer relative flex size-4 shrink-0 items-center justify-center rounded-xs border border-strong bg-canvas text-on-accent',
        'transition-colors duration-150 ease-standard hover:border-accent/70',
        'data-[state=checked]:border-accent data-[state=checked]:bg-accent data-[state=indeterminate]:border-accent data-[state=indeterminate]:bg-accent',
        'disabled:cursor-not-allowed disabled:opacity-45',
        // 44 px hit area on touch without changing the visual size.
        'pointer-coarse:before:absolute pointer-coarse:before:-inset-3.5 pointer-coarse:before:content-[""]',
        className,
      )}
      {...props}
    >
      <C.Indicator className="flex items-center justify-center">
        {props.checked === 'indeterminate' ? <Minus className="size-3" strokeWidth={2.5} aria-hidden="true" /> : <Check className="size-3" strokeWidth={2.5} aria-hidden="true" />}
      </C.Indicator>
    </C.Root>
  )
}
