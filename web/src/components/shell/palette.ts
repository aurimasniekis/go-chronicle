import type { LucideIcon } from 'lucide-react'
import { Keyboard, LogOut, Moon, PanelLeft, Sun } from 'lucide-react'
import * as React from 'react'
import { Store, useSelector } from '@tanstack/react-store'
import { settingsPages } from '@/features/settings/registry'
import type { Me } from '@/lib/api/auth-types'
import type { LayoutMode } from '@/lib/platform'
import { can, type Permission } from '@/lib/session'
import { openShortcutsHelp } from '@/lib/shortcuts'
import { setTheme, toggleSidebar } from '@/lib/ui-store'
import { mainNav } from './nav'

/**
 * Command palette entries come from providers. The shell registers navigation,
 * settings pages and its own actions; features add theirs at module load or
 * from a component:
 *
 *   registerPaletteEntries('calendars', [
 *     { id: 'calendars.connect', group: 'Actions', label: 'Connect account', icon: Plus, perm: 'accounts:manage',
 *       perform: (ctx) => ctx.navigate('/calendars') },
 *   ])
 *
 * Entries that depend on what is typed, such as events found by the server,
 * come from registerAsyncPaletteEntries.
 */

export interface PaletteContext {
  /** Opens a local address, search parameters included. */
  navigate: (href: string) => void
  signOut: () => void
}

export interface PaletteEntry {
  /** Unique and stable. */
  id: string
  label: string
  /** Heading the entry is grouped under. */
  group: string
  icon: LucideIcon
  description?: string
  keywords?: string[]
  /** Shortcut shown on the right, such as "g r". */
  shortcut?: string
  perm?: Permission
  perform: (ctx: PaletteContext) => void
}

export interface PaletteEnv {
  me: Me | undefined
  /** Current shell layout, so providers can leave out entries that do nothing there. */
  layout: LayoutMode
}

export type PaletteProvider = (env: PaletteEnv) => PaletteEntry[]

/** Group order in the palette; unknown groups follow in registration order. */
export const GROUP_ORDER = ['Navigation', 'Actions', 'Settings', 'Account']

const providers = new Store<Map<string, PaletteProvider>>(new Map())

/** registerPaletteEntries adds (or replaces) a provider under `id` and returns its removal. */
export function registerPaletteEntries(id: string, provider: PaletteProvider | PaletteEntry[]): () => void {
  const fn: PaletteProvider = typeof provider === 'function' ? provider : () => provider
  providers.setState((m) => new Map(m).set(id, fn))
  return () =>
    providers.setState((m) => {
      if (m.get(id) !== fn) return m
      const next = new Map(m)
      next.delete(id)
      return next
    })
}

/** collectPaletteEntries runs every provider and drops entries the session may not use. */
export function collectPaletteEntries(env: PaletteEnv, map: Map<string, PaletteProvider> = providers.state): PaletteEntry[] {
  const out: PaletteEntry[] = []
  const seen = new Set<string>()
  for (const p of map.values()) {
    for (const e of p(env)) {
      if (seen.has(e.id) || (e.perm && !can(env.me, e.perm))) continue
      seen.add(e.id)
      out.push(e)
    }
  }
  return out
}

// ---- Async providers (entries that depend on what is typed) --------------------

/**
 * An async provider answers the palette's text, e.g. matching items from the
 * server. It runs after a short pause once the query is at least `minChars`
 * long, and its request is aborted when the text changes again. Entries come
 * back like any other (own `group`, `perform`).
 */
export type PaletteAsyncProvider = (query: string, signal: AbortSignal, env: PaletteEnv) => Promise<PaletteEntry[]>

interface AsyncRegistration {
  provider: PaletteAsyncProvider
  minChars: number
}

const asyncProviders = new Store<Map<string, AsyncRegistration>>(new Map())

/** registerAsyncPaletteEntries adds (or replaces) an async provider under `id` and returns its removal. */
export function registerAsyncPaletteEntries(id: string, provider: PaletteAsyncProvider, opts: { minChars?: number } = {}): () => void {
  const reg: AsyncRegistration = { provider, minChars: opts.minChars ?? 2 }
  asyncProviders.setState((m) => new Map(m).set(id, reg))
  return () =>
    asyncProviders.setState((m) => {
      if (m.get(id) !== reg) return m
      const next = new Map(m)
      next.delete(id)
      return next
    })
}

/** collectAsyncPaletteEntries runs the providers whose minimum length the query reaches; a failing provider adds nothing. */
export async function collectAsyncPaletteEntries(query: string, env: PaletteEnv, signal: AbortSignal, map: Map<string, AsyncRegistration> = asyncProviders.state): Promise<PaletteEntry[]> {
  const q = query.trim()
  const runs = [...map.values()].filter((r) => q.length >= r.minChars).map((r) => r.provider(q, signal, env).catch(() => [] as PaletteEntry[]))
  const seen = new Set<string>()
  const out: PaletteEntry[] = []
  for (const e of (await Promise.all(runs)).flat()) {
    if (seen.has(e.id) || (e.perm && !can(env.me, e.perm))) continue
    seen.add(e.id)
    out.push(e)
  }
  return out
}

/** useAsyncPaletteEntries returns the async entries for the typed text (debounced); empty while the palette is closed. */
export function useAsyncPaletteEntries(query: string, env: PaletteEnv, enabled: boolean, debounceMs = 200): PaletteEntry[] {
  const registered = useSelector(asyncProviders)
  const [result, setResult] = React.useState<{ query: string; entries: PaletteEntry[] }>({ query: '', entries: [] })
  const envRef = React.useRef(env)
  React.useEffect(() => {
    envRef.current = env
  })
  const q = query.trim()
  React.useEffect(() => {
    if (!enabled || registered.size === 0) return
    const ctl = new AbortController()
    const t = setTimeout(() => {
      void collectAsyncPaletteEntries(q, envRef.current, ctl.signal, registered).then((entries) => {
        if (!ctl.signal.aborted) setResult({ query: q, entries })
      })
    }, debounceMs)
    return () => {
      clearTimeout(t)
      ctl.abort()
    }
  }, [q, enabled, registered, debounceMs])
  // Stale answers (for text that has since changed) are dropped by the palette's own filter; none are shown for a different query.
  return enabled && result.query === q ? result.entries : []
}

export function usePaletteProviders() {
  return useSelector(providers)
}

/** groupEntries orders entries into headed groups. */
export function groupEntries(entries: PaletteEntry[]): [string, PaletteEntry[]][] {
  const groups = new Map<string, PaletteEntry[]>()
  for (const e of entries) groups.set(e.group, [...(groups.get(e.group) ?? []), e])
  const rank = (g: string) => {
    const i = GROUP_ORDER.indexOf(g)
    return i === -1 ? GROUP_ORDER.length : i
  }
  return [...groups.entries()].sort((a, b) => rank(a[0]) - rank(b[0]))
}

// ---- Palette open state ------------------------------------------------------

export const paletteStore = new Store({ open: false })
export const openPalette = () => paletteStore.setState(() => ({ open: true }))
export const closePalette = () => paletteStore.setState(() => ({ open: false }))
export const togglePalette = () => paletteStore.setState((s) => ({ open: !s.open }))
export const usePaletteOpen = () => useSelector(paletteStore, (s) => s.open)

// ---- Built-in providers ------------------------------------------------------

registerPaletteEntries('core.navigation', () => [
  ...mainNav.map((n): PaletteEntry => ({ ...n, id: `nav.${n.id}`, group: 'Navigation', perform: (ctx) => ctx.navigate(n.to) })),
  ...settingsPages.map((n): PaletteEntry => ({ ...n, id: `settings.${n.id}`, group: 'Settings', keywords: ['settings', ...(n.keywords ?? [])], perform: (ctx) => ctx.navigate(n.to) })),
])

registerPaletteEntries('core.actions', ({ layout }) => [
  ...(layout === 'desktop'
    ? [{ id: 'action.toggle-sidebar', group: 'Actions', label: 'Toggle sidebar', icon: PanelLeft, shortcut: '[', keywords: ['collapse', 'expand'], perform: toggleSidebar }]
    : []),
  // Phones have no keyboard to show shortcuts for.
  ...(layout === 'mobile' ? [] : [{ id: 'action.shortcuts', group: 'Actions', label: 'Keyboard shortcuts', icon: Keyboard, shortcut: '?', keywords: ['help', 'keys'], perform: openShortcutsHelp }]),
  { id: 'action.theme-dark', group: 'Actions', label: 'Use dark theme', icon: Moon, keywords: ['appearance', 'colours'], perform: () => setTheme('dark') },
  { id: 'action.theme-light', group: 'Actions', label: 'Use light theme', icon: Sun, keywords: ['appearance', 'colours'], perform: () => setTheme('light') },
  { id: 'action.sign-out', group: 'Account', label: 'Sign out', icon: LogOut, keywords: ['log out', 'logout', 'exit'], perform: (ctx) => ctx.signOut() },
])
