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

/** idFrom is v when it has the shape of an ID, so that other text from an address is not shown. */
export function idFrom(v: unknown): string | undefined {
  return typeof v === 'string' && /^[\w-]{1,64}$/.test(v) ? v : undefined
}
