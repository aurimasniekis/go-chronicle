import { useQuery } from '@tanstack/react-query'
import { ApiError, api } from '@/lib/api/client'
import { googleClientsQuery, googleConnectionClientsQuery } from '@/lib/api/queries'
import type { GoogleClientChoice } from '@/lib/api/types'
import { useCan } from '@/lib/session'

/**
 * useGoogleClients lists the Google OAuth clients. Someone who may connect
 * accounts gets the usable ones from the connection list; someone who may only
 * read settings gets them from the settings list. `clients` is undefined
 * while unknown, or when the person may see neither.
 */
export function useGoogleClients() {
  const manageAccounts = useCan('accounts:manage')
  const readSettings = useCan('settings:read')
  const choices = useQuery({ ...googleConnectionClientsQuery, enabled: manageAccounts })
  const settings = useQuery({ ...googleClientsQuery, enabled: !manageAccounts && readSettings })
  const clients: GoogleClientChoice[] | undefined = manageAccounts
    ? choices.data?.items ?? undefined
    : settings.data?.items?.map((c) => ({ name: c.name, label: c.label, ready: !!c.client_id && c.has_client_secret }))
  const ready = (clients ?? []).filter((c) => c.ready)
  return {
    clients,
    ready,
    /** The client is only worth showing when there is a choice. */
    multiple: (clients?.length ?? 0) >= 2,
    labelOf: (name: string | undefined) => clients?.find((c) => c.name === name)?.label || name || '',
  }
}

/** startGoogle begins the consent flow through a client. The default client is named by leaving the body out, as it always was. */
export const startGoogle = (client?: string) => api.post('/accounts/google/start', client && client !== 'default' ? { body: { client } } : undefined)

export const IN_USE = 'Accounts still use this client. Reconnect them with another client or remove them first.'
export const CHANGED = 'Someone else changed this client after you opened it. Close the dialog and open it again to see their version.'

/**
 * clientError explains what the server refused when saving or removing a
 * client. Saving without If-Match is only allowed for a new client, so a 428
 * on creating means the name is taken.
 */
export function clientError(e: unknown, what: 'create' | 'edit' | 'remove'): unknown {
  if (!(e instanceof ApiError)) return e
  if (what === 'create' && e.status === 428) {
    const message = 'A client with this name already exists.'
    return new ApiError(e.status, e.code, message, { fields: [{ field: 'body.name', message }], requestId: e.requestId })
  }
  if (what === 'remove' && e.status === 409) return new ApiError(e.status, e.code, IN_USE, { requestId: e.requestId })
  if (what === 'edit' && e.status === 412) return new ApiError(e.status, e.code, CHANGED, { requestId: e.requestId })
  return e
}
