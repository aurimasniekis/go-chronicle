import * as React from 'react'
import { Checkbox } from '@/components/ui/checkbox'
import { Switch } from '@/components/ui/switch'
import { cn } from '@/lib/utils'

export interface RadioCardOption<V extends string> {
  value: V
  label: string
  description: string
  /** Something beside the label, such as a badge. */
  aside?: React.ReactNode
}

/** RadioCards is a list of choices, each with a line of explanation. Native radios, so arrow keys move between them. */
export function RadioCards<V extends string>({
  legend,
  value,
  onChange,
  options,
  disabled,
  className,
}: {
  legend: string
  value: V
  onChange: (v: V) => void
  options: RadioCardOption<V>[]
  disabled?: boolean
  className?: string
}) {
  const name = React.useId()
  return (
    <fieldset disabled={disabled} className={cn('flex flex-col gap-1.5', className)}>
      <legend className="sr-only">{legend}</legend>
      {options.map((o) => (
        <label
          key={o.value}
          className={cn(
            'flex cursor-pointer items-start gap-3 rounded-md border border-subtle px-3 py-2 transition-colors duration-150 ease-standard',
            'hover:border-default has-[:checked]:border-accent/50 has-[:checked]:bg-accent-soft has-[:focus-visible]:ring-[3px] has-[:focus-visible]:ring-accent/25',
            disabled && 'cursor-default opacity-60',
          )}
        >
          <input type="radio" name={name} value={o.value} checked={value === o.value} onChange={() => onChange(o.value)} className="mt-[3px] size-3.5 shrink-0 accent-[var(--accent-primary)] focus-visible:outline-none" />
          <span className="min-w-0 flex-1">
            <span className="flex items-center gap-2 text-[13px] leading-5 font-medium text-primary">
              {o.label}
              {o.aside}
            </span>
            <span className="block text-meta font-normal text-muted">{o.description}</span>
          </span>
        </label>
      ))}
    </fieldset>
  )
}

/** SwitchRow is a switch with its label and a line of explanation. */
export function SwitchRow({
  label,
  hint,
  checked,
  onChange,
  disabled,
}: {
  label: string
  hint?: React.ReactNode
  checked: boolean
  onChange: (v: boolean) => void
  disabled?: boolean
}) {
  const id = React.useId()
  return (
    <div className={cn('flex items-start gap-3', disabled && 'opacity-60')}>
      <Switch id={id} checked={checked} disabled={disabled} onCheckedChange={onChange} className="mt-0.5" aria-describedby={hint ? `${id}-hint` : undefined} />
      <div className="min-w-0">
        <label htmlFor={id} className="text-[13px] leading-5 font-medium text-primary">
          {label}
        </label>
        {hint && (
          <p id={`${id}-hint`} className="text-meta font-normal text-muted">
            {hint}
          </p>
        )}
      </div>
    </div>
  )
}

/** SheetSection is a titled part of a sheet, separated from the one before by a hairline. */
export function SheetSection({ title, description, children }: { title: string; description?: React.ReactNode; children: React.ReactNode }) {
  const id = React.useId()
  return (
    <section aria-labelledby={id} className="border-t border-subtle pt-5 first:border-t-0 first:pt-0">
      <h3 id={id} className="text-section text-primary">
        {title}
      </h3>
      {description && <p className="mt-0.5 text-meta font-normal text-muted">{description}</p>}
      <div className="mt-3.5 flex flex-col gap-4">{children}</div>
    </section>
  )
}

/** CheckboxGroup picks any number of options. */
export function CheckboxGroup<V extends string>({
  legend,
  hint,
  options,
  value,
  onChange,
  disabled,
  cols = 3,
}: {
  legend: string
  hint?: string
  options: readonly { value: V; label: string }[]
  value: string[]
  onChange: (v: V[]) => void
  disabled?: boolean
  cols?: 3 | 4
}) {
  const id = React.useId()
  return (
    <fieldset disabled={disabled} aria-describedby={hint ? `${id}-hint` : undefined} className={disabled ? 'opacity-60' : undefined}>
      <legend className="mb-2 text-meta text-secondary">{legend}</legend>
      <div className={cols === 4 ? 'grid grid-cols-2 gap-x-4 gap-y-2.5 sm:grid-cols-4' : 'grid grid-cols-2 gap-x-4 gap-y-2.5 sm:grid-cols-3'}>
        {options.map((o) => (
          <label key={o.value} className="flex items-center gap-2 text-[13px] text-primary">
            <Checkbox
              checked={value.includes(o.value)}
              disabled={disabled}
              onCheckedChange={(on) => onChange(options.filter((x) => (x.value === o.value ? on === true : value.includes(x.value))).map((x) => x.value))}
            />
            {o.label}
          </label>
        ))}
      </div>
      {hint && (
        <p id={`${id}-hint`} className="mt-1.5 text-meta font-normal text-muted">
          {hint}
        </p>
      )}
    </fieldset>
  )
}
