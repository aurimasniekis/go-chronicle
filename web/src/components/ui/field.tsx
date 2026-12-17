import * as React from 'react'
import { Label } from './label'
import { cn } from '@/lib/utils'

export interface FieldControlProps {
  id: string
  'aria-invalid'?: boolean
  'aria-describedby'?: string
  required?: boolean
}

interface FieldProps {
  label: React.ReactNode
  /** Error text; associated with the control through aria-describedby. */
  error?: string | undefined
  hint?: React.ReactNode
  className?: string
  required?: boolean
  /** Right side of the label row, e.g. a "Forgot?" link. */
  aside?: React.ReactNode
  children: (props: FieldControlProps) => React.ReactNode
}

/** Field wires label, hint and validation error to its control accessibly. */
export function Field({ label, error, hint, className, required, aside, children }: FieldProps) {
  const id = React.useId()
  const hintId = `${id}-hint`
  const errId = `${id}-err`
  const describedBy = (error ? errId : hint ? hintId : undefined) || undefined
  return (
    <div className={cn('flex flex-col gap-1.5', className)}>
      <div className="flex items-baseline justify-between gap-2">
        <Label htmlFor={id}>
          {label}
          {required && (
            <span aria-hidden="true" className="text-danger-fg">
              {' '}
              *
            </span>
          )}
        </Label>
        {aside}
      </div>
      {children({ id, 'aria-invalid': error ? true : undefined, 'aria-describedby': describedBy, required })}
      {hint && !error && (
        <p id={hintId} className="text-meta font-normal text-muted">
          {hint}
        </p>
      )}
      {error && (
        <p id={errId} className="text-meta font-normal text-danger-fg">
          {error}
        </p>
      )}
    </div>
  )
}
