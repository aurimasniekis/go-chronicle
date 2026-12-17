import { queryOptions } from '@tanstack/react-query'
import { api } from '@/lib/api/client'
import type { ProposalStatus } from '@/lib/api/types'

/** Keys start with ['proposals']: lib/live.ts marks them stale when a proposal changes. */

export const proposalsQuery = (status: readonly ProposalStatus[], range?: { from: string; to: string }) =>
  queryOptions({
    queryKey: ['proposals', 'list', status, range ?? null],
    queryFn: async ({ signal }) => (await api.get('/proposals', { query: { status: status.length ? [...status] : undefined, from: range?.from, to: range?.to, limit: 200 }, signal })).items ?? [],
  })

export const proposalCountsQuery = queryOptions({
  queryKey: ['proposals', 'counts'],
  queryFn: ({ signal }) => api.get('/proposals/counts', { signal }),
})

export const proposalQuery = (id: string) =>
  queryOptions({
    queryKey: ['proposals', 'one', id],
    queryFn: ({ signal }) => api.getVersioned('/proposals/{id}', { path: { id }, signal }),
  })

export const proposalHistoryQuery = (id: string) =>
  queryOptions({
    queryKey: ['proposals', 'history', id],
    queryFn: async ({ signal }) => (await api.get('/proposals/{id}/history', { path: { id }, signal })).items ?? [],
  })
