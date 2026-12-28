import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { ApiError, api } from '@/lib/api/client'
import type { Account } from '@/lib/api/types'
import { AccountPolicySheet } from './AccountPolicySheet'

vi.mock('@/lib/api/client', async (importOriginal) => {
  const m = await importOriginal<typeof import('@/lib/api/client')>()
  return { ...m, api: { ...m.api, put: vi.fn(), get: vi.fn() } }
})

/** An account whose MCP policy is policy, at the version etag. Invented data. */
const account = (etag: string, policy: string) =>
  ({ id: 'a1', name: 'Work', etag, policy, restrictions: { hidden_fields: [], conflicts: 'allow' } }) as unknown as Account

function renderSheet(first: Account) {
  const qc = new QueryClient({ defaultOptions: { queries: { staleTime: Infinity, retry: false } } })
  const ui = (a: Account) => (
    <QueryClientProvider client={qc}>
      <AccountPolicySheet account={a} calendars={[]} readOnly={false} onClose={() => {}} />
    </QueryClientProvider>
  )
  const r = render(ui(first))
  return { rerender: (a: Account) => r.rerender(ui(a)) }
}

describe('AccountPolicySheet', () => {
  beforeEach(() => vi.clearAllMocks())

  it('refuses a save after a change elsewhere and a refetch, and keeps what was typed', () => {
    const { rerender } = renderSheet(account('"1"', 'read_only'))
    fireEvent.click(screen.getByText('Approval required'))
    rerender(account('"2"', 'auto_approve'))
    expect(screen.getByText(/changed after you started editing/)).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Save' })).toBeDisabled()
    expect(api.put).not.toHaveBeenCalled()
  })

  it('sends the version the changes started from, and says what to do on a 412', async () => {
    vi.mocked(api.put).mockRejectedValueOnce(new ApiError(412, 'precondition_failed', 'changed'))
    renderSheet(account('"1"', 'read_only'))
    fireEvent.click(screen.getByText('Approval required'))
    fireEvent.click(screen.getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(api.put).toHaveBeenCalledWith('/accounts/{id}/policy', expect.objectContaining({ ifMatch: '"1"' })))
    expect(await screen.findByText(/Someone else changed this account after you opened it/)).toBeInTheDocument()
  })

  it('takes a change elsewhere while nothing is changed here', () => {
    const { rerender } = renderSheet(account('"1"', 'read_only'))
    rerender(account('"2"', 'auto_approve'))
    expect(screen.queryByText(/changed after you started editing/)).not.toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Save' })).toBeDisabled()
  })
})
