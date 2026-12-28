import { clsx, type ClassValue } from 'clsx'
import { extendTailwindMerge } from 'tailwind-merge'

/**
 * The type scale of src/styles/index.css (text-meta, text-micro, …) is made
 * of font sizes. tailwind-merge does not know them, and would take them for
 * text colours and drop them next to one, such as `text-meta text-muted`.
 */
const twMerge = extendTailwindMerge({
  extend: { classGroups: { 'font-size': [{ text: ['large-title', 'title', 'section', 'item', 'body', 'meta', 'micro'] }] } },
})

export function cn(...inputs: ClassValue[]) {
  return twMerge(clsx(inputs))
}

/** actionFrom is v when it is named like an audit action, such as user.update, or the start of one. */
export function actionFrom(v: unknown): string | undefined {
  return typeof v === 'string' && v.length <= 64 && /^[a-z][a-z0-9_]*(\.[a-z0-9_]*)*$/.test(v) ? v : undefined
}

/** filterName names the actor or target an ID filters by: as the log does, or else as the account with that ID. */
export function filterName(id: string, logged: { id?: string; name?: string } | undefined, accounts: { id: string; username: string; display_name: string }[] = []): string {
  const account = accounts.find((a) => a.id === id)
  return logged?.name || logged?.id || account?.display_name || account?.username || '(unknown)'
}

/** calendarIdFrom is v when it is a calendar's ID, so that other text from an address is not shown. */
export function calendarIdFrom(v: unknown): string | undefined {
  return typeof v === 'string' && /^cal_[0-9a-hjkmnp-tv-z]{26}$/i.test(v) ? v : undefined
}
