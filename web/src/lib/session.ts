import { queryOptions, useQuery, type QueryClient } from '@tanstack/react-query'
import type { Me } from './api/auth-types'
import { request, setCSRFToken } from './api/client'

/** Every permission of the server (internal/identity/permissions.go), as object:action. */
export const PERMISSIONS = {
  'calendars:read': 'See calendars, accounts and events (private ones as busy)',
  'events:private': 'See the details of private events',
  'calendars:manage': 'Configure calendars: alias, policy, restrictions, publishing',
  'accounts:manage': 'Connect and remove accounts',
  'proposals:read': 'See proposals and their history',
  'proposals:review': 'Approve, edit and reject proposals',
  'clients:read': 'See MCP clients and their grants',
  'clients:manage': 'Manage MCP clients, grants and tokens',
  'publishing:read': 'See Pulse, webhooks and published events',
  'publishing:manage': 'Configure Pulse and webhooks',
  'settings:read': 'See settings and system health',
  'settings:manage': 'Change settings',
  'users:manage': 'Manage users',
  'audit:read': 'Read the audit log',
  'terralink:manage': 'Manage configuration through TerraLink',
} as const

export type Permission = keyof typeof PERMISSIONS

const ME = ['session'] as const

export const sessionQuery = queryOptions({
  queryKey: ME,
  queryFn: async () => {
    const me = await request<Me>('/auth/me')
    setCSRFToken(me.csrf_token)
    return me
  },
  staleTime: 30_000,
})

/** useSession is the signed-in user, their roles and permissions. */
export const useSession = () => useQuery(sessionQuery)

/** storeSession keeps the document an auth call returned; its CSRF token replaces the old one. */
export function storeSession(qc: QueryClient, me: Me) {
  setCSRFToken(me.csrf_token)
  qc.setQueryData(sessionQuery.queryKey, me)
}

/** signedIn is false while the second factor is missing. */
export const signedIn = (me: Me | undefined) => !!me?.authenticated && !me.limited

/** can reports whether the session holds the permission. The server checks again. */
export function can(me: Me | undefined, p: Permission): boolean {
  if (!signedIn(me)) return false
  const [object, action] = p.split(':')
  return (me?.permissions ?? []).some((g) => (g.object === '*' || g.object === object) && (g.action === '*' || g.action === action))
}

/** useCan is can for the current session. */
export function useCan(p: Permission): boolean {
  return can(useSession().data, p)
}

export const displayName = (me: Me | undefined) => me?.user?.name || me?.user?.username || ''
