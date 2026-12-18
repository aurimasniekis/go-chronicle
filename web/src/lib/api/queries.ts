import { infiniteQueryOptions, queryOptions } from '@tanstack/react-query'
import type { ApiToken, AuthSession } from './auth-types'
import { api, request, type QueryOf } from './client'

/**
 * Queries of the API. Keys start with the collection, then 'list' or 'one':
 * ['users', 'list'], ['users', 'one', id]. lib/live.ts marks them stale by
 * these prefixes when something changes.
 */

export const versionQuery = queryOptions({ queryKey: ['version'], queryFn: ({ signal }) => api.get('/version', { signal }), staleTime: Infinity })

export const healthQuery = queryOptions({ queryKey: ['health'], queryFn: ({ signal }) => api.get('/health', { signal }), refetchInterval: 15_000 })

export const usersQuery = queryOptions({
  queryKey: ['users', 'list'],
  queryFn: async ({ signal }) => (await api.get('/users', { signal })).items ?? [],
})

export type AuditFilters = Omit<QueryOf<'/audit-events'>, 'cursor' | 'limit'>

export const auditQuery = (filters: AuditFilters) =>
  infiniteQueryOptions({
    queryKey: ['audit', 'list', filters],
    queryFn: ({ pageParam, signal }) => api.get('/audit-events', { query: { ...filters, cursor: pageParam, limit: 50 }, signal }),
    initialPageParam: undefined as string | undefined,
    getNextPageParam: (last) => last.next_cursor,
  })

export const authSessionsQuery = queryOptions({
  queryKey: ['auth-sessions'],
  queryFn: ({ signal }) => request<AuthSession[]>('/auth/sessions', { signal }),
})

export const identitiesQuery = queryOptions({
  queryKey: ['auth-identities'],
  queryFn: async ({ signal }) => (await api.get('/auth/identities', { signal })).identities ?? [],
})

export const tokensQuery = queryOptions({
  queryKey: ['tokens'],
  queryFn: ({ signal }) => request<ApiToken[]>('/auth/tokens', { signal }),
})

/** The display part of the general settings, readable by everyone who sees calendars. */
export const preferencesQuery = queryOptions({ queryKey: ['settings', 'preferences'], queryFn: ({ signal }) => api.get('/preferences', { signal }), staleTime: 60_000 })

export const generalSettingsQuery = queryOptions({ queryKey: ['settings', 'general'], queryFn: ({ signal }) => api.get('/settings/general', { signal }) })
export const retentionSettingsQuery = queryOptions({ queryKey: ['settings', 'retention'], queryFn: ({ signal }) => api.get('/settings/retention', { signal }) })
export const generalSettingsVersionedQuery = queryOptions({ queryKey: ['settings', 'general', 'versioned'], queryFn: ({ signal }) => api.getVersioned('/settings/general', { signal }) })
export const retentionSettingsVersionedQuery = queryOptions({ queryKey: ['settings', 'retention', 'versioned'], queryFn: ({ signal }) => api.getVersioned('/settings/retention', { signal }) })

export const syncSettingsVersionedQuery = queryOptions({ queryKey: ['settings', 'sync', 'versioned'], queryFn: ({ signal }) => api.getVersioned('/settings/sync', { signal }) })
export const approvalSettingsVersionedQuery = queryOptions({ queryKey: ['settings', 'approvals', 'versioned'], queryFn: ({ signal }) => api.getVersioned('/settings/approvals', { signal }) })
export const googleSettingsQuery = queryOptions({ queryKey: ['settings', 'google'], queryFn: ({ signal }) => api.get('/settings/google', { signal }) })
export const googleClientsQuery = queryOptions({ queryKey: ['settings', 'google', 'clients'], queryFn: ({ signal }) => api.get('/settings/google/clients', { signal }) })
/** The Google clients an account can be connected with: only name, label and whether they are ready. */
export const googleConnectionClientsQuery = queryOptions({ queryKey: ['accounts', 'google', 'clients'], queryFn: ({ signal }) => api.get('/accounts/google/clients', { signal }) })
export const googleSettingsVersionedQuery = queryOptions({ queryKey: ['settings', 'google', 'versioned'], queryFn: ({ signal }) => api.getVersioned('/settings/google', { signal }) })
export const caldavSettingsVersionedQuery = queryOptions({ queryKey: ['settings', 'caldav', 'versioned'], queryFn: ({ signal }) => api.getVersioned('/settings/caldav', { signal }) })
export const webhookSettingsVersionedQuery = queryOptions({ queryKey: ['settings', 'webhooks', 'versioned'], queryFn: ({ signal }) => api.getVersioned('/settings/webhooks', { signal }) })
export const pulseSettingsVersionedQuery = queryOptions({ queryKey: ['settings', 'pulse', 'versioned'], queryFn: ({ signal }) => api.getVersioned('/settings/pulse', { signal }) })

export const accountsQuery = queryOptions({
  queryKey: ['accounts', 'list'],
  queryFn: async ({ signal }) => (await api.get('/accounts', { signal })).items ?? [],
})

export const calendarsQuery = queryOptions({
  queryKey: ['calendars', 'list'],
  queryFn: async ({ signal }) => (await api.get('/calendars', { signal })).items ?? [],
})

export const calendarQuery = (id: string) =>
  queryOptions({ queryKey: ['calendars', 'one', id], queryFn: ({ signal }) => api.getVersioned('/calendars/{id}', { path: { id }, signal }) })

export const occurrencesQuery = (from: string, to: string, calendars?: string[]) =>
  queryOptions({
    queryKey: ['events', 'list', from, to, calendars ?? []],
    queryFn: async ({ signal }) => (await api.get('/occurrences', { query: { from, to, calendar: calendars }, signal })).items ?? [],
  })

export const pulseStatusQuery = queryOptions({ queryKey: ['published_event', 'pulse'], queryFn: ({ signal }) => api.get('/publishing/pulse', { signal }), refetchInterval: 10_000 })

export const publishedEventsQuery = queryOptions({
  queryKey: ['published_event', 'list'],
  queryFn: async ({ signal }) => (await api.get('/publishing/events', { query: { limit: 100 }, signal })).items ?? [],
})

export const eventTypesQuery = queryOptions({
  queryKey: ['event-types'],
  queryFn: async ({ signal }) => (await api.get('/publishing/event-types', { signal })).items ?? [],
  staleTime: Infinity,
})

export const webhooksQuery = queryOptions({
  queryKey: ['webhook', 'list'],
  queryFn: async ({ signal }) => (await api.get('/webhooks', { signal })).items ?? [],
})
