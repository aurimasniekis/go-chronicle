import { queryOptions } from '@tanstack/react-query'
import { api } from '@/lib/api/client'

/**
 * Queries of this page that lib/api/queries.ts does not have. Their keys start
 * with 'webhook' or 'published_event', so the live change feed marks them
 * stale (lib/live.ts).
 */

/** Deliveries of one webhook, newest first. A published event adds some, so they are refreshed now and then too. */
export const webhookDeliveriesQuery = (id: string) =>
  queryOptions({
    queryKey: ['webhook', 'deliveries', id],
    queryFn: async ({ signal }) => (await api.get('/webhooks/{id}/deliveries', { path: { id }, signal })).items ?? [],
    refetchInterval: 15_000,
  })
