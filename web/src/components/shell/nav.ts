import type { LucideIcon } from 'lucide-react'
import { CalendarDays, CalendarCog, Inbox, Radio, Settings } from 'lucide-react'
import type { Me } from '@/lib/api/auth-types'
import { can, type Permission } from '@/lib/session'

export interface NavItem {
  id: string
  to: '/' | '/calendar' | '/calendars' | '/integrations' | '/settings'
  label: string
  icon: LucideIcon
  shortcut: string
  /** Hidden unless the session holds this permission. */
  perm?: Permission
  keywords?: string[]
}

/** The whole navigation: sidebar, tab bar, palette and shortcuts. Everything else lives under Settings. */
export const mainNav: NavItem[] = [
  { id: 'approvals', to: '/', label: 'Approvals', icon: Inbox, shortcut: 'g a', perm: 'proposals:read', keywords: ['queue', 'proposals', 'review', 'pending'] },
  { id: 'calendar', to: '/calendar', label: 'Calendar', icon: CalendarDays, shortcut: 'g c', perm: 'calendars:read', keywords: ['week', 'agenda', 'events'] },
  { id: 'calendars', to: '/calendars', label: 'Calendars', icon: CalendarCog, shortcut: 'g p', perm: 'calendars:read', keywords: ['accounts', 'policies', 'google', 'caldav', 'sync'] },
  { id: 'integrations', to: '/integrations', label: 'MCP & Events', icon: Radio, shortcut: 'g m', perm: 'publishing:read', keywords: ['mcp', 'clients', 'pulse', 'webhooks', 'publishing'] },
  { id: 'settings', to: '/settings', label: 'Settings', icon: Settings, shortcut: 'g s', keywords: ['preferences', 'administration'] },
]

/** visible keeps the entries the session may open. */
export function visible<T extends { perm?: Permission }>(items: readonly T[], me: Me | undefined): T[] {
  return items.filter((i) => !i.perm || can(me, i.perm))
}
