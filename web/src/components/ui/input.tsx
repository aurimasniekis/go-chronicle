import * as React from 'react'
import { ChevronDown } from 'lucide-react'
import { cn } from '@/lib/utils'

export const inputClass = cn(
  'w-full min-w-0 rounded-md border border-default bg-canvas px-3 text-[14px] text-primary',
  'transition-[border-color,box-shadow] duration-150 ease-standard',
  'hover:border-strong focus-visible:border-accent focus-visible:outline-none focus-visible:ring-[3px] focus-visible:ring-accent/25',
  'disabled:cursor-not-allowed disabled:opacity-50 aria-[invalid=true]:border-danger/70 aria-[invalid=true]:focus-visible:ring-danger/25',
  'read-only:bg-surface',
)

const sizes = { md: 'h-8 pointer-coarse:h-11', lg: 'h-10 pointer-coarse:h-11' }

export interface InputProps extends Omit<React.ComponentProps<'input'>, 'size'> {
  inputSize?: keyof typeof sizes
}

export function Input({ className, inputSize = 'md', ...props }: InputProps) {
  return <input className={cn(inputClass, sizes[inputSize], className)} {...props} />
}

export interface TextareaProps extends React.ComponentProps<'textarea'> {
  /** Grow with the content between minRows and maxRows (default on). */
  autosize?: boolean
  minRows?: number
  maxRows?: number
  mono?: boolean
}

/** Textarea grows with its content; beyond maxRows it scrolls. */
export function Textarea({ className, autosize = true, minRows = 3, maxRows = 16, mono, ref, onChange, style, ...props }: TextareaProps) {
  const inner = React.useRef<HTMLTextAreaElement | null>(null)
  const setRef = React.useCallback(
    (el: HTMLTextAreaElement | null) => {
      inner.current = el
      if (typeof ref === 'function') ref(el)
      else if (ref) ref.current = el
    },
    [ref],
  )
  const resize = React.useCallback(() => {
    const el = inner.current
    if (!el || !autosize) return
    const cs = window.getComputedStyle(el)
    const line = parseFloat(cs.lineHeight) || 22
    const pad = parseFloat(cs.paddingTop) + parseFloat(cs.paddingBottom) + parseFloat(cs.borderTopWidth) + parseFloat(cs.borderBottomWidth)
    el.style.height = 'auto'
    const h = Math.min(Math.max(el.scrollHeight, line * minRows + pad), line * maxRows + pad)
    el.style.height = `${h}px`
    el.style.overflowY = el.scrollHeight > h ? 'auto' : 'hidden'
  }, [autosize, minRows, maxRows])
  React.useLayoutEffect(resize, [resize, props.value])
  return (
    <textarea
      ref={setRef}
      rows={minRows}
      onChange={(e) => {
        onChange?.(e)
        resize()
      }}
      style={style}
      className={cn(inputClass, 'resize-none py-2 leading-[22px]', mono && 'font-mono text-[13px]', className)}
      {...props}
    />
  )
}

export function NativeSelect({ className, children, ...props }: React.ComponentProps<'select'>) {
  return (
    <div className={cn('relative', className)}>
      <select className={cn(inputClass, 'h-8 appearance-none pr-8 pointer-coarse:h-11')} {...props}>
        {children}
      </select>
      <ChevronDown aria-hidden="true" className="pointer-events-none absolute top-1/2 right-2.5 size-4 -translate-y-1/2 text-muted" strokeWidth={1.75} />
    </div>
  )
}
