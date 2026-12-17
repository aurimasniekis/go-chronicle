/**
 * Numbers in settings forms. Fields hold what is typed; the server stores
 * whole numbers in its own unit (millicores, MB, seconds, bytes). An empty
 * field is 0, which the settings read as "no limit".
 */

export const MB_PER_GIB = 1024
export const BYTES_PER_MB = 1024 * 1024

/** shown is a stored number as a field shows it in a unit `scale` times larger: 0 is empty. */
export function shown(n: number | undefined, scale = 1): string {
  if (!n) return ''
  return String(Number((n / scale).toFixed(4)))
}

export interface NumberRule {
  /** Stored units per typed unit, such as 1000 for cores stored as millicores. */
  scale?: number
  /** Smallest and largest typed value. */
  min?: number
  max?: number
  /** Only whole typed numbers. */
  whole?: boolean
  required?: boolean
  /** What to say when the value breaks a rule. */
  message?: string
}

/** parseNumber turns a field into the stored number, or says what is wrong with it. */
export function parseNumber(text: string, r: NumberRule = {}): { value: number; error?: undefined } | { value?: undefined; error: string } {
  const s = text.trim()
  const message = r.message ?? (r.whole ? 'Enter a whole number' : 'Enter a number')
  if (s === '') return r.required ? { error: 'Required' } : { value: 0 }
  if (!/^\d*\.?\d*$/.test(s) || s === '.') return { error: message }
  const n = Number(s)
  if (!Number.isFinite(n) || (r.whole && !Number.isInteger(n))) return { error: message }
  if ((r.min !== undefined && n < r.min) || (r.max !== undefined && n > r.max)) return { error: message }
  return { value: Math.round(n * (r.scale ?? 1)) }
}

/** lines splits a list typed one per line; commas and spaces separate too. */
export function lines(text: string): string[] {
  return text
    .split(/[\s,]+/)
    .map((l) => l.trim())
    .filter(Boolean)
}

/** Checker collects the problems of a form while its values are read. */
export class Checker {
  readonly errors: Record<string, string> = {}

  number(key: string, text: string, rule?: NumberRule): number {
    const r = parseNumber(text, rule)
    if (r.error !== undefined) {
      this.errors[key] ??= r.error
      return 0
    }
    return r.value
  }

  check(ok: boolean, key: string, message: string) {
    if (!ok) this.errors[key] ??= message
  }

  get ok() {
    return Object.keys(this.errors).length === 0
  }
}
