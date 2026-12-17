import { ApiError, errorMessage } from './api/client'

/**
 * Helpers for TanStack Form. The request is the form's submit validator, so
 * what the server refuses appears next to the right field:
 *
 *   const form = useForm({
 *     defaultValues, canSubmitWhenInvalid: true,
 *     validators: { onSubmitAsync: ({ value }) => submitTo(() => save.mutateAsync(value), ['name', 'image']) },
 *     onSubmit: close,
 *   })
 */

export interface SubmitErrors {
  form?: string
  fields: Record<string, string>
}

/** submitTo runs a request and turns its failure into form errors. `fields` names the inputs that can show one; the rest goes above the form. */
export async function submitTo(send: () => Promise<unknown>, fields: readonly string[]): Promise<SubmitErrors | undefined> {
  try {
    await send()
    return undefined
  } catch (e) {
    return serverErrors(e, fields)
  }
}

export function serverErrors(e: unknown, fields: readonly string[]): SubmitErrors {
  const out: SubmitErrors = { fields: {} }
  const rest: string[] = []
  for (const [k, message] of Object.entries(e instanceof ApiError ? e.fieldErrors() : {})) {
    if (fields.includes(k)) out.fields[k] = message.replace(new RegExp(`^${k}: `), '')
    else rest.push(`${k}: ${message}`)
  }
  if (rest.length) out.form = rest.join('; ')
  else if (Object.keys(out.fields).length === 0) out.form = errorMessage(e)
  return out
}

/** firstError is the text to show for a field or form; validators return strings. */
export function firstError(errors: readonly unknown[]): string | undefined {
  for (const e of errors) {
    if (typeof e === 'string' && e) return e
    if (e && typeof e === 'object' && 'form' in e && typeof e.form === 'string') return e.form
  }
  return undefined
}
