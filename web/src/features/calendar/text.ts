/**
 * Event content is written by whoever sent the invitation, so it is never
 * rendered as HTML. Descriptions that arrive as HTML (Google sends some so)
 * are read as text: the markup is parsed into a detached document, which
 * runs nothing and loads nothing, and only its text is kept.
 */
export function plainText(s: string | undefined): string {
  if (!s) return ''
  if (!/<[a-z][^>]*>/i.test(s) || typeof DOMParser === 'undefined') return s.trim()
  const withBreaks = s
    .replace(/<br\s*\/?>/gi, '\n')
    .replace(/<(p|div|li|h\d|ul|ol)\b/gi, '\n<$1')
    .replace(/<\/(p|div|li|h\d)>/gi, '\n')
  const doc = new DOMParser().parseFromString(withBreaks, 'text/html')
  doc.querySelectorAll('script, style, template').forEach((el) => el.remove())
  return (doc.body.textContent ?? '')
    .split('\n')
    .map((l) => l.trim())
    .join('\n')
    .replace(/\n{3,}/g, '\n\n')
    .trim()
}

/** safeURL keeps http and https addresses, the only ones offered as links. */
export function safeURL(s: string | undefined): string | undefined {
  if (!s) return undefined
  try {
    const u = new URL(s)
    return u.protocol === 'https:' || u.protocol === 'http:' ? u.href : undefined
  } catch {
    return undefined
  }
}
