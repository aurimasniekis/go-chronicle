import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { ApiError, api } from '@/lib/api/client'
import { accountsQuery, calendarsQuery } from '@/lib/api/queries'
import type { Account } from '@/lib/api/types'
import { ClientSheet } from './ClientSheet'
import type { McpClient } from './queries'

vi.mock('@/lib/api/client', async (importOriginal) => {
  const m = await importOriginal<typeof import('@/lib/api/client')>()
  return { ...m, api: { ...m.api, putVersioned: vi.fn(), put: vi.fn(), get: vi.fn() } }
})
vi.mock('@/lib/session', async (importOriginal) => ({ ...(await importOriginal<typeof import('@/lib/session')>()), useCan: () => true }))

const account = { id: 'a1', name: 'Work' } as unknown as Account
/** A client whose grant on the account is access, at the version etag. Invented data. */
const client = (etag: string, access: string) =>
  ({
    id: 'c1',
    name: 'Assistant',
    slug: 'assistant',
    etag,
    grants: [],
    account_grants: [{ account_id: 'a1', access }],
    tools: [],
    enabled: true,
    rate_per_minute: 0,
    request_count: 0,
    created_at: '2026-01-01T00:00:00Z',
  }) as unknown as McpClient

function renderSheet(first: McpClient) {
  const qc = new QueryClient({ defaultOptions: { queries: { staleTime: Infinity, retry: false } } })
  qc.setQueryData(accountsQuery.queryKey, [account])
  qc.setQueryData(calendarsQuery.queryKey, [])
  const ui = (c: McpClient) => (
    <QueryClientProvider client={qc}>
      <ClientSheet client={c} tab="grants" onTab={() => {}} onClose={() => {}} onEdit={() => {}} onDelete={() => {}} />
    </QueryClientProvider>
  )
  const r = render(ui(first))
  return { rerender: (c: McpClient) => r.rerender(ui(c)) }
}

const select = () => screen.getByRole('combobox', { name: /Work/ }) as HTMLSelectElement
const save = () => screen.getByRole('button', { name: 'Save calendars' })

describe('ClientSheet calendars', () => {
  beforeEach(() => vi.clearAllMocks())

  it('refuses a save after a change elsewhere and a refetch, and keeps what was typed', () => {
    const { rerender } = renderSheet(client('"1"', 'read'))
    fireEvent.change(select(), { target: { value: 'availability' } })
    // Lowered elsewhere: the list brings the new version before the save.
    rerender(client('"2"', 'none'))
    expect(select().value).toBe('availability')
    expect(screen.getByText(/changed after you started editing/)).toBeInTheDocument()
    expect(save()).toBeDisabled()
    expect(api.putVersioned).not.toHaveBeenCalled()
  })

  it('sends the version the changes started from, and says what to do on a 412', async () => {
    vi.mocked(api.putVersioned).mockRejectedValueOnce(new ApiError(412, 'precondition_failed', 'changed'))
    renderSheet(client('"1"', 'read'))
    fireEvent.change(select(), { target: { value: 'availability' } })
    fireEvent.click(save())
    await waitFor(() => expect(api.putVersioned).toHaveBeenCalledWith('/mcp-clients/{id}/grants', expect.objectContaining({ ifMatch: '"1"' })))
    expect(await screen.findByText(/Someone else changed this client after you opened it/)).toBeInTheDocument()
    expect(select().value).toBe('availability')
  })

  it('takes a change elsewhere while nothing is changed here', () => {
    const { rerender } = renderSheet(client('"1"', 'read'))
    rerender(client('"2"', 'availability'))
    expect(select().value).toBe('availability')
    expect(screen.queryByText(/changed after you started editing/)).not.toBeInTheDocument()
  })

  it('an own save is followed by a save that names the version it returned', async () => {
    vi.mocked(api.putVersioned).mockResolvedValueOnce({ etag: '"2"', data: client('"2"', 'availability') } as never)
    vi.mocked(api.putVersioned).mockResolvedValueOnce({ etag: '"3"', data: client('"3"', 'read') } as never)
    const { rerender } = renderSheet(client('"1"', 'read'))
    fireEvent.change(select(), { target: { value: 'availability' } })
    fireEvent.click(save())
    await waitFor(() => expect(api.putVersioned).toHaveBeenCalledTimes(1))
    rerender(client('"2"', 'availability'))
    fireEvent.change(select(), { target: { value: 'read' } })
    fireEvent.click(save())
    await waitFor(() => expect(api.putVersioned).toHaveBeenCalledTimes(2))
    expect(vi.mocked(api.putVersioned).mock.calls[1]?.[1]).toMatchObject({ ifMatch: '"2"' })
  })
})
