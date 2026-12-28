import { QueryClient, QueryClientProvider, useQuery } from '@tanstack/react-query'
import { act, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { accountsQuery } from '@/lib/api/queries'
import type { Account } from '@/lib/api/types'
import { fakeServer, refused } from '@/test/server'
import { AccountPolicySheet } from './AccountPolicySheet'

const restrictions = { allow_create: true, allow_update: true, allow_delete: false, allow_series_changes: false, allow_attendee_changes: false, allow_invitations: false, allow_responses: false, conflicts: 'warn', hidden_fields: [] }

/** A server with one account whose version counts its changes. */
function start() {
  const account = { id: 'a1', name: 'Example', policy: 'read_only', restrictions, version: 1 }
  const view = () => ({ ...account, etag: `"${account.version}"` })
  const sent = fakeServer({
    'GET /accounts': () => ({ body: { items: [view()] } }),
    'PUT /accounts/a1/policy': ({ body, ifMatch }) => {
      if (ifMatch !== view().etag) return refused
      Object.assign(account, body, { version: account.version + 1 })
      return { body: view(), etag: view().etag }
    },
  })
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  const onClose = vi.fn()
  function Sheet() {
    const a = useQuery(accountsQuery).data?.[0]
    return a ? <AccountPolicySheet account={a as Account} calendars={[]} readOnly={false} onClose={onClose} /> : null
  }
  render(
    <QueryClientProvider client={qc}>
      <Sheet />
    </QueryClientProvider>,
  )
  /** Someone else saves, and the live updates fetch it. */
  const elsewhere = async (change: Partial<typeof account>) => {
    Object.assign(account, change, { version: account.version + 1 })
    await act(() => qc.invalidateQueries({ queryKey: ['accounts'] }))
  }
  return { account, sent, onClose, elsewhere }
}

const radio = (name: RegExp) => screen.findByRole('radio', { name })
const save = () => fireEvent.click(screen.getByRole('button', { name: 'Save' }))

afterEach(() => vi.unstubAllGlobals())

describe('the MCP policy of an account', () => {
  it('does not overwrite a change made elsewhere while there are unsaved changes', async () => {
    const s = start()
    fireEvent.click(await radio(/^Approval required/))
    await s.elsewhere({ policy: 'hidden' })

    // What was typed stays, with what to do about it.
    expect(await radio(/^Approval required/)).toBeChecked()
    save()
    await waitFor(() => expect(s.sent).toHaveLength(1))
    expect(s.sent[0]!.ifMatch).toBe('"1"')
    expect(s.account.policy).toBe('hidden')
    expect(await screen.findByRole('alert')).toHaveTextContent('This account changed')
    expect(await radio(/^Approval required/)).toBeChecked()
    expect(s.onClose).not.toHaveBeenCalled()

    // Reloading shows their version, and a change on top of it saves.
    fireEvent.click(screen.getByRole('button', { name: 'Reload' }))
    await waitFor(async () => expect(await radio(/^Hidden/)).toBeChecked())
    expect(screen.queryByRole('alert')).toBeNull()
    fireEvent.click(await radio(/^Availability only/))
    save()
    await waitFor(() => expect(s.onClose).toHaveBeenCalled())
    expect(s.account.policy).toBe('availability_only')
  })

  it('shows a change made elsewhere while nothing is changed here', async () => {
    const s = start()
    expect(await radio(/^Read only/)).toBeChecked()
    await s.elsewhere({ policy: 'hidden' })
    expect(await radio(/^Hidden/)).toBeChecked()
    fireEvent.click(await radio(/^Availability only/))
    save()
    await waitFor(() => expect(s.account.policy).toBe('availability_only'))
  })

  it('keeps what was typed when the save is refused before the change arrived', async () => {
    const s = start()
    fireEvent.click(await radio(/^Approval required/))
    Object.assign(s.account, { policy: 'hidden', version: 2 })
    save()
    expect(await screen.findByRole('alert')).toHaveTextContent('This account changed')
    expect(await radio(/^Approval required/)).toBeChecked()
    expect(s.account.policy).toBe('hidden')
  })
})
