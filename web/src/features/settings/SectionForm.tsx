import * as React from 'react'
import { useQueryClient, type QueryKey, type UseQueryResult } from '@tanstack/react-query'
import { useBlocker } from '@tanstack/react-router'
import { Button } from '@/components/ui/button'
import { ConfirmDialog } from '@/components/ui/confirm-dialog'
import { ErrorState, Skeleton } from '@/components/ui/feedback'
import { Field } from '@/components/ui/field'
import { Input, NativeSelect, Textarea } from '@/components/ui/input'
import { Notice } from '@/components/ui/notice'
import { Switch } from '@/components/ui/switch'
import { ApiError, errorMessage, type Versioned } from '@/lib/api/client'
import { useAppMutation } from '@/lib/mutation'
import { useIsMobile } from '@/lib/platform'
import { cn } from '@/lib/utils'

/** A form's values as typed: text for fields, booleans for switches. */
export type Draft = Record<string, string | boolean>
export type Errors = Record<string, string>
export type Parsed<T> = { value: T; errors?: undefined } | { value?: undefined; errors: Errors }

interface State {
  draft: Draft
  set: (key: string, value: string | boolean) => void
  errors: Errors
  readOnly: boolean
}

const Ctx = React.createContext<State | null>(null)

function useSection(): State {
  const s = React.useContext(Ctx)
  if (!s) throw new Error('settings fields belong in a SectionForm')
  return s
}

interface Props<T, D extends Draft> {
  /** What is changed, for messages, such as "The container policy". */
  noun: string
  /** The section, read with its version. */
  query: UseQueryResult<Versioned<T>>
  queryKey: QueryKey
  /** Query key prefixes to fetch again after a save. */
  invalidate: QueryKey[]
  toDraft: (value: T) => D
  /** fromDraft makes the value to store, keeping what the form does not show from `base`. */
  fromDraft: (draft: D, base: T) => Parsed<T>
  put: (value: T, etag: string) => Promise<Versioned<T>>
  /** Fields the server names, such as defaults.memory_mb, and the form field that shows their problems. Keys of the draft are matched by themselves. */
  fields?: Record<string, keyof D & string>
  readOnly: boolean
  children: (draft: D) => React.ReactNode
}

/**
 * SectionForm edits one settings section. Changes stay in the page until
 * saved; a save names the version it was based on, so two people cannot
 * overwrite each other unnoticed. Problems the server finds appear next to
 * their fields.
 */
export function SectionForm<T, D extends Draft>(p: Props<T, D>) {
  const { query } = p
  if (query.isPending) return <Skeleton className="h-48" />
  if (query.isError && !query.data) return <ErrorState title={`${p.noun} could not be loaded`} error={query.error} onRetry={() => void query.refetch()} />
  return <Editor {...p} current={query.data!} />
}

/** fieldFor finds the form field for a field the server names: without list positions, then its parents. */
function fieldFor(name: string, draft: Draft, fields: Record<string, string>): string | undefined {
  let k = name.replace(/\[\d+\]/g, '')
  for (;;) {
    if (fields[k]) return fields[k]
    if (k in draft) return k
    const dot = k.lastIndexOf('.')
    if (dot < 0) return undefined
    k = k.slice(0, dot)
  }
}

function Editor<T, D extends Draft>({ noun, query, queryKey, invalidate, toDraft, fromDraft, put, fields = {}, readOnly, children, current }: Props<T, D> & { current: Versioned<T> }) {
  const qc = useQueryClient()
  const mobile = useIsMobile()
  const form = React.useRef<HTMLFormElement>(null)
  const [base, setBase] = React.useState(current)
  const [initial, setInitial] = React.useState(() => toDraft(current.data))
  const [draft, setDraft] = React.useState(initial)
  const [errors, setErrors] = React.useState<Errors>({})
  const [formError, setFormError] = React.useState<string>()
  const [conflict, setConflict] = React.useState(false)
  const dirty = React.useMemo(() => JSON.stringify(draft) !== JSON.stringify(initial), [draft, initial])
  // The version this page saved itself, which is no news.
  const ours = React.useRef('')

  const take = React.useCallback(
    (v: Versioned<T>) => {
      const d = toDraft(v.data)
      setBase(v)
      setInitial(d)
      setDraft(d)
      setErrors({})
      setFormError(undefined)
      setConflict(false)
    },
    [toDraft],
  )

  // Someone else saved: take their version while nothing is changed here.
  React.useEffect(() => {
    if (current.etag === base.etag || current.etag === ours.current) return
    if (dirty) return setConflict(true)
    take(current)
    // eslint-disable-next-line react-hooks/exhaustive-deps -- only a new version from the server matters
  }, [current.etag])

  const set = React.useCallback((key: string, value: string | boolean) => {
    setDraft((d) => ({ ...d, [key]: value }))
    setErrors((e) => (e[key] ? Object.fromEntries(Object.entries(e).filter(([k]) => k !== key)) : e))
  }, [])

  const showErrors = (e: Errors) => {
    setErrors(e)
    // The first field with a problem takes the focus, so it is seen and read out.
    requestAnimationFrame(() => form.current?.querySelector<HTMLElement>('[aria-invalid="true"]')?.focus())
  }

  const save = useAppMutation({
    mutationFn: async ({ value, etag }: { value: T; etag: string }) => {
      const saved = await put(value, etag)
      ours.current = saved.etag
      qc.setQueryData(queryKey, saved)
      return saved
    },
    invalidate,
    silentErrors: true,
    success: `${noun} was saved.`,
  })

  const submit = async () => {
    setFormError(undefined)
    const out = fromDraft(draft, base.data)
    if (out.errors) return showErrors(out.errors)
    try {
      take(await save.mutateAsync({ value: out.value, etag: base.etag }))
    } catch (e) {
      if (e instanceof ApiError && e.status === 412) {
        setConflict(true)
        setFormError(`Someone else changed ${noun.toLowerCase()} after you opened it. Reload to see their version, then make your change again.`)
      } else if (e instanceof ApiError && e.fields.length) {
        const mapped: Errors = {}
        const rest: string[] = []
        for (const [k, m] of Object.entries(e.fieldErrors())) {
          const f = fieldFor(k, draft, fields)
          const message = m.replace(new RegExp(`^${k.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')}: `), '')
          if (f) mapped[f] ??= message
          else rest.push(`${k}: ${message}`)
        }
        if (rest.length) setFormError(rest.join('; '))
        showErrors(mapped)
      } else setFormError(errorMessage(e))
    }
  }

  const reload = async () => {
    const fresh = await query.refetch()
    if (fresh.data) take(fresh.data)
  }

  const blocker = useBlocker({
    shouldBlockFn: ({ current: from, next }) => dirty && from.pathname !== next.pathname,
    enableBeforeUnload: () => dirty,
    withResolver: true,
  })

  return (
    <Ctx.Provider value={{ draft, set, errors, readOnly }}>
      <form
        ref={form}
        noValidate
        autoComplete="off"
        onSubmit={(e) => {
          e.preventDefault()
          void submit()
        }}
        className="flex flex-col gap-8"
      >
        {readOnly && <Notice>You can see these settings. Changing them needs the permission to manage settings.</Notice>}
        {conflict && !formError && (
          <Notice tone="warning" className="flex flex-wrap items-center justify-between gap-3">
            <span>Someone else saved a newer version. Saving yours will be refused until you reload.</span>
            <Button size="sm" onClick={() => void reload()}>
              Reload
            </Button>
          </Notice>
        )}
        {formError && (
          <Notice tone="danger" className="flex flex-wrap items-center justify-between gap-3">
            <span>{formError}</span>
            {conflict && (
              <Button size="sm" onClick={() => void reload()}>
                Reload
              </Button>
            )}
          </Notice>
        )}
        {children(draft)}
        {!readOnly && dirty && (
          // Sticks to the bottom of the window, above the tab bar on phones.
          <div className={cn('sticky z-30 -mt-2 rounded-lg border border-default bg-elevated/95 shadow-lg backdrop-blur', mobile ? 'bottom-[calc(var(--tabbar-height)+env(safe-area-inset-bottom)+8px)]' : 'bottom-4')}>
            <div className="flex flex-wrap items-center gap-3 px-4 py-3">
              <span className="text-[13px] text-secondary">Unsaved changes</span>
              <div className="ml-auto flex gap-2">
                <Button
                  disabled={save.isPending}
                  onClick={() => {
                    // After a conflict, discarding takes the newer version.
                    if (conflict) take(query.data ?? base)
                    else {
                      setDraft(initial)
                      setErrors({})
                      setFormError(undefined)
                    }
                  }}
                >
                  Discard
                </Button>
                <Button type="submit" variant="primary" disabled={save.isPending}>
                  {save.isPending ? 'Saving…' : 'Save'}
                </Button>
              </div>
            </div>
          </div>
        )}
      </form>
      {blocker.status === 'blocked' && (
        <ConfirmDialog
          open
          onOpenChange={(o) => !o && blocker.reset()}
          tone="danger"
          title="Leave without saving?"
          description={`Your changes to ${noun.toLowerCase()} have not been saved.`}
          confirmLabel="Leave"
          onConfirm={() => blocker.proceed()}
        />
      )}
    </Ctx.Provider>
  )
}

// ---- Fields ------------------------------------------------------------------

interface Common {
  name: string
  label: string
  hint?: React.ReactNode
  className?: string
  required?: boolean
}

function useField<V extends string | boolean>(name: string) {
  const { draft, set, errors, readOnly } = useSection()
  return { value: draft[name] as V, set: (v: V) => set(name, v), error: errors[name], readOnly }
}

/** TextField is a line of text; with `unit`, a number in that unit. */
export function TextField({
  name,
  label,
  hint,
  className,
  required,
  unit,
  placeholder,
  mono,
  number,
  readOnly,
}: Common & { unit?: string; placeholder?: string; mono?: boolean; number?: 'whole' | 'decimal'; readOnly?: boolean }) {
  const f = useField<string>(name)
  return (
    <Field label={label} hint={hint} error={f.error} className={className} required={required}>
      {(p) => (
        <div className="relative">
          <Input
            {...p}
            type={number ? 'number' : 'text'}
            inputMode={number === 'whole' ? 'numeric' : number ? 'decimal' : undefined}
            min={number ? 0 : undefined}
            step={number === 'decimal' ? 'any' : undefined}
            spellCheck={false}
            autoComplete="off"
            value={f.value}
            readOnly={f.readOnly || readOnly}
            placeholder={placeholder}
            className={cn(number && 'tabular', mono && 'font-mono', unit && 'pr-16')}
            onChange={(e) => f.set(e.target.value)}
          />
          {unit && <span className="pointer-events-none absolute top-1/2 right-3 -translate-y-1/2 text-meta text-muted">{unit}</span>}
        </div>
      )}
    </Field>
  )
}

/** LinesField is a list, one entry per line. */
export function LinesField({ name, label, hint, className, placeholder, minRows = 2, readOnly }: Common & { placeholder?: string; minRows?: number; readOnly?: boolean }) {
  const f = useField<string>(name)
  return (
    <Field label={label} hint={hint} error={f.error} className={className}>
      {(p) => <Textarea {...p} mono minRows={minRows} maxRows={12} spellCheck={false} autoCapitalize="none" placeholder={placeholder} value={f.value} readOnly={f.readOnly || readOnly} onChange={(e) => f.set(e.target.value)} />}
    </Field>
  )
}

/** TextAreaField is free text. */
export function TextAreaField({ name, label, hint, className, placeholder, minRows = 3 }: Common & { placeholder?: string; minRows?: number }) {
  const f = useField<string>(name)
  return (
    <Field label={label} hint={hint} error={f.error} className={className}>
      {(p) => <Textarea {...p} minRows={minRows} maxRows={16} placeholder={placeholder} value={f.value} readOnly={f.readOnly} onChange={(e) => f.set(e.target.value)} />}
    </Field>
  )
}

export function SelectField({ name, label, hint, className, options }: Common & { options: readonly { value: string; label: string; disabled?: boolean }[] }) {
  const f = useField<string>(name)
  return (
    <Field label={label} hint={hint} error={f.error} className={className}>
      {(p) => (
        <NativeSelect {...p} disabled={f.readOnly} value={f.value} onChange={(e) => f.set(e.target.value)}>
          {options.map((o) => (
            <option key={o.value} value={o.value} disabled={o.disabled}>
              {o.label}
            </option>
          ))}
        </NativeSelect>
      )}
    </Field>
  )
}

export function SwitchField({ name, label, hint, readOnly }: Common & { readOnly?: boolean }) {
  const f = useField<boolean>(name)
  const id = React.useId()
  return (
    <div className="flex items-start gap-3">
      <Switch id={id} checked={f.value} disabled={f.readOnly || readOnly} onCheckedChange={f.set} className="mt-0.5" aria-describedby={hint || f.error ? `${id}-hint` : undefined} />
      <div>
        <label htmlFor={id} className="text-[13px] font-medium text-primary">
          {label}
        </label>
        {(hint || f.error) && (
          <p id={`${id}-hint`} className={cn('text-meta font-normal', f.error ? 'text-danger-fg' : 'text-muted')}>
            {f.error ?? hint}
          </p>
        )}
      </div>
    </div>
  )
}

/** Fields side by side from small screens on. */
export function Row({ children, cols = 2 }: { children: React.ReactNode; cols?: 2 | 3 }) {
  return <div className={cn('grid gap-4', cols === 2 ? 'sm:grid-cols-2' : 'sm:grid-cols-3')}>{children}</div>
}

export { useSection as useSectionForm }
