import { useQuery } from '@tanstack/react-query'
import { request, type ResponseOf } from '@/lib/api/client'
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

/**
 * startGoogle begins the consent flow through a client. The default client is
 * named by leaving the body out, as it always was. (The generated client types
 * leave out a request body the API treats as optional.)
 */
export const startGoogle = (client?: string) =>
  request<ResponseOf<'/accounts/google/start', 'post'>>('/accounts/google/start', { method: 'POST', body: client && client !== 'default' ? { client } : undefined })
