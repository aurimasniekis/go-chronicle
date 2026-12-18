import type { LucideIcon } from 'lucide-react'
import { Activity, Archive, CalendarCheck, Globe, Info, KeyRound, RefreshCw, ScrollText, Server, ShieldCheck, Users, Webhook } from 'lucide-react'
import type { FileRouteTypes } from '@/routeTree.gen'
import type { Permission } from '@/lib/session'

export interface SettingsEntry {
  id: string
  to: Extract<FileRouteTypes['to'], `/settings/${string}`>
  label: string
  icon: LucideIcon
  /** One short line for the list on phones and the command palette. */
  description: string
  group: SettingsGroup
  /** Hidden unless the session holds this permission. Leave out for pages about the user's own account. */
  perm?: Permission
  /** Extra words the command palette matches. */
  keywords?: string[]
}

/** Groups in the order they are shown. */
export const SETTINGS_GROUPS = ['General', 'Calendars', 'Access', 'System'] as const
export type SettingsGroup = (typeof SETTINGS_GROUPS)[number]

/**
 * Every settings page. The sub-navigation, the list on phones and the command
 * palette are made from it. To add a page, create
 * src/routes/_app/settings.<id>.tsx and add a line here.
 */
export const settingsPages: SettingsEntry[] = [
  {
    id: 'general',
    to: '/settings/general',
    label: 'General',
    icon: Info,
    group: 'General',
    description: 'Time zone, working hours and appearance',
    keywords: ['about', 'theme', 'dark', 'light', 'version', 'timezone', 'time zone', 'week', 'working hours', 'date format'],
  },
  {
    id: 'sync',
    to: '/settings/sync',
    label: 'Synchronization',
    icon: RefreshCw,
    group: 'Calendars',
    perm: 'settings:read',
    description: 'How often and how far calendars are synchronized',
    keywords: ['sync', 'interval', 'history', 'future', 'recurring', 'stale', 'backoff', 'concurrency'],
  },
  {
    id: 'approvals',
    to: '/settings/approvals',
    label: 'Approvals',
    icon: CalendarCheck,
    group: 'Calendars',
    perm: 'settings:read',
    description: 'Expiry of proposals and default restrictions',
    keywords: ['proposals', 'expire', 'restrictions', 'availability', 'conflicts', 'mcp'],
  },
  {
    id: 'google',
    to: '/settings/google',
    label: 'Google',
    icon: Globe,
    group: 'Calendars',
    perm: 'settings:read',
    description: 'OAuth client for connecting Google accounts',
    keywords: ['google', 'oauth', 'client id', 'client secret', 'gmail', 'workspace', 'clients', 'work', 'personal'],
  },
  {
    id: 'caldav',
    to: '/settings/caldav',
    label: 'CalDAV',
    icon: Server,
    group: 'Calendars',
    perm: 'settings:read',
    description: 'Which CalDAV servers may be reached',
    keywords: ['caldav', 'radicale', 'nextcloud', 'icloud', 'fastmail', 'networks', 'http', 'timeout'],
  },
  {
    id: 'webhooks',
    to: '/settings/webhooks',
    label: 'Webhooks',
    icon: Webhook,
    group: 'Calendars',
    perm: 'settings:read',
    description: 'Which addresses webhooks may call',
    keywords: ['webhooks', 'networks', 'http', 'private', 'cidr'],
  },
  { id: 'users', to: '/settings/users', label: 'Users & Access', icon: Users, group: 'Access', perm: 'users:manage', description: 'Who can sign in and what they may do', keywords: ['roles', 'accounts', 'admin', 'permissions'] },
  {
    id: 'authentication',
    to: '/settings/authentication',
    label: 'Authentication',
    icon: ShieldCheck,
    group: 'Access',
    description: 'Your password, two-factor and sessions',
    keywords: ['2fa', 'totp', 'mfa', 'recovery codes', 'sign-in', 'profile', 'account'],
  },
  { id: 'tokens', to: '/settings/tokens', label: 'API Tokens', icon: KeyRound, group: 'Access', description: 'Access for scripts and tools', keywords: ['bearer', 'terraform', 'automation'] },
  { id: 'audit', to: '/settings/audit', label: 'Audit Logs', icon: ScrollText, group: 'System', perm: 'audit:read', description: 'Who did what, and when', keywords: ['history', 'events', 'security'] },
  {
    id: 'retention',
    to: '/settings/retention',
    label: 'Retention',
    icon: Archive,
    group: 'System',
    perm: 'settings:read',
    description: 'How long proposals, deliveries and logs are kept',
    keywords: ['retention', 'cleanup', 'delete', 'storage', 'days', 'keep', 'audit', 'deliveries'],
  },
  { id: 'health', to: '/settings/health', label: 'System Health', icon: Activity, group: 'System', perm: 'settings:read', description: 'Checks of the server', keywords: ['status', 'database', 'disk'] },
]
