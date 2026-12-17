import * as React from 'react'
import { Slot } from 'radix-ui'
import { cva, type VariantProps } from 'class-variance-authority'
import { cn } from '@/lib/utils'
import { Tooltip } from './tooltip'

export const buttonVariants = cva(
  [
    'relative inline-flex shrink-0 items-center justify-center gap-2 rounded-md border font-medium whitespace-nowrap select-none',
    'transition-[background-color,border-color,color,opacity] duration-150 ease-standard',
    'disabled:pointer-events-none disabled:opacity-45 aria-disabled:pointer-events-none aria-disabled:opacity-45',
    '[&_svg]:pointer-events-none [&_svg]:shrink-0',
  ],
  {
    variants: {
      variant: {
        primary: 'border-transparent bg-accent-solid text-on-accent hover:bg-accent-solid-hover',
        secondary: 'border-default bg-elevated text-primary hover:border-strong hover:bg-elevated-hover',
        ghost: 'border-transparent bg-transparent text-secondary hover:bg-surface-hover hover:text-primary data-[state=open]:bg-surface-hover data-[state=open]:text-primary',
        danger: 'border-danger/30 bg-danger-soft text-danger-fg hover:border-danger/50 hover:bg-danger/20',
        link: 'h-auto border-transparent bg-transparent px-0 text-accent-fg underline-offset-4 hover:underline',
      },
      size: {
        sm: 'h-7 gap-1.5 px-2.5 text-meta [&_svg]:size-3.5',
        md: 'h-8 px-3 text-[13px] leading-5 pointer-coarse:h-10 [&_svg]:size-4',
        lg: 'h-10 px-4 text-sm pointer-coarse:h-11 [&_svg]:size-4',
        icon: 'size-8 p-0 pointer-coarse:size-10 [&_svg]:size-4',
        'icon-sm': 'size-7 p-0 [&_svg]:size-3.5 pointer-coarse:size-9',
      },
      block: { true: 'w-full' },
    },
    defaultVariants: { variant: 'secondary', size: 'md' },
  },
)

export interface ButtonProps extends React.ComponentProps<'button'>, VariantProps<typeof buttonVariants> {
  asChild?: boolean
}

/** Button: primary (one per view), secondary (elevated + hairline), ghost, danger, link; sm 28 · md 32 · lg 40. */
export function Button({ className, variant, size, block, asChild, type, ...props }: ButtonProps) {
  const Comp = asChild ? Slot.Root : 'button'
  return <Comp type={asChild ? undefined : (type ?? 'button')} className={cn(buttonVariants({ variant, size, block }), className)} {...props} />
}

export interface IconButtonProps extends Omit<ButtonProps, 'aria-label' | 'children' | 'size'> {
  /** Accessible name; also shown as the tooltip. Required. */
  label: string
  icon: React.ReactNode
  /** Optional shortcut shown in the tooltip, e.g. "mod+k". */
  shortcut?: string
  size?: 'icon' | 'icon-sm'
  tooltip?: boolean
  tooltipSide?: 'top' | 'bottom' | 'left' | 'right'
}

/** IconButton is an icon-only button whose label is its accessible name and tooltip. */
export function IconButton({ label, icon, shortcut, variant = 'ghost', size = 'icon', tooltip = true, tooltipSide, ...props }: IconButtonProps) {
  const button = (
    <Button variant={variant} size={size} aria-label={label} {...props}>
      {icon}
    </Button>
  )
  if (!tooltip) return button
  return (
    <Tooltip content={label} shortcut={shortcut} side={tooltipSide}>
      {button}
    </Tooltip>
  )
}
