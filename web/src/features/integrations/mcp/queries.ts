import { queryOptions } from '@tanstack/react-query'
import { api } from '@/lib/api/client'
import type { components } from '@/lib/api/schema.gen'

/** Keys start with 'mcp-clients', which the live change feed marks stale on every mcp_client change (lib/live.ts). */

type Schemas = components['schemas']
export type McpClient = Schemas['ClientsClient']
export type McpClientInput = Schemas['ClientsInput']
export type McpGrant = Schemas['ClientsGrant']
export type McpGrantInput = Schemas['ClientsGrantInput']
export type McpAccountGrant = Schemas['ClientsAccountGrant']
export type McpToken = Schemas['ClientsToken']
export type McpRequest = Schemas['ClientsRequest']

export const mcpClientsQuery = queryOptions({
  queryKey: ['mcp-clients', 'list'],
  queryFn: async ({ signal }) => (await api.get('/mcp-clients', { signal })).items ?? [],
})

export const mcpToolsQuery = queryOptions({
  queryKey: ['mcp-clients', 'tools'],
  queryFn: async ({ signal }) => (await api.get('/mcp-clients/tools', { signal })).items ?? [],
  staleTime: Infinity,
})

/** Recent requests of MCP clients, newest first; of one client, or of all. Requests do not announce themselves, so the list is refreshed now and then. */
export const mcpRequestsQuery = (client?: string, limit = 50) =>
  queryOptions({
    queryKey: ['mcp-clients', 'requests', client ?? 'all', limit],
    queryFn: async ({ signal }) => (await api.get('/mcp-requests', { query: { client, limit }, signal })).items ?? [],
    refetchInterval: 15_000,
  })
