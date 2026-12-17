import * as React from 'react'
import { Switch as S } from 'radix-ui'
import { cn } from '@/lib/utils'

export function Switch({ className, ...props }: React.ComponentProps<typeof S.Root>) {
  return (
    <S.Root
      className={cn(
        'group relative inline-flex h-[18px] w-8 shrink-0 items-center rounded-full border border-strong bg-elevated',
        'transition-colors duration-150 ease-standard data-[state=checked]:border-accent data-[state=checked]:bg-accent',
        'disabled:cursor-not-allowed disabled:opacity-45',
        'pointer-coarse:before:absolute pointer-coarse:before:-inset-x-1.5 pointer-coarse:before:-inset-y-3.5 pointer-coarse:before:content-[""]',
        className,
      )}
      {...props}
    >
      <S.Thumb className="block size-3 translate-x-[2px] rounded-full bg-secondary shadow-sm transition-transform duration-150 ease-standard data-[state=checked]:translate-x-[16px] data-[state=checked]:bg-primary" />
    </S.Root>
  )
}
