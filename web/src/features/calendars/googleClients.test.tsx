import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { ApiError, setCSRFToken } from '@/lib/api/client'
import type { Account } from '@/lib/api/types'
import { clientError, CHANGED, IN_USE, startGoogle } from './googleClients'
import { ReconnectGoogle } from './ReconnectGoogle'

const account = (google_client?: string) => ({ id: 'a1', provider: 'google', google_client }) as Account
const clients = (names: string[], ready = names) => ({
  clients: names.map((name) => ({ name, label: name, ready: ready.includes(name) })),
  ready: ready.map((name) => ({ name, label: name, ready: true })),
  multiple: names.length >= 2,
  labelOf: (n?: string) => n ?? '',
})

describe('startGoogle', () => {
  const fetchMock = vi.fn<typeof fetch>()
  beforeEach(() => {
    vi.stubGlobal('fetch', fetchMock.mockReset().mockImplementation(async () => new Response(JSON.stringify({ url: 'https://example.com/consent' }), { status: 200 })))
    setCSRFToken('t')
  })
  afterEach(() => vi.unstubAllGlobals())

  it('names the chosen client in the body', async () => {
    await expect(startGoogle('work')).resolves.toEqual({ url: 'https://example.com/consent' })
    expect(fetchMock.mock.calls[0]![1]).toMatchObject({ method: 'POST', body: '{"client":"work"}' })
  })

  it('sends no body for the default client', async () => {
    await startGoogle('default')
    await startGoogle()
    for (const call of fetchMock.mock.calls) expect(call[1]!.body).toBeUndefined()
  })
})

describe('ReconnectGoogle', () => {
  it('reconnects through the account’s own client', async () => {
    const onPick = vi.fn()
    render(<ReconnectGoogle account={account('work')} clients={clients(['default', 'work'])} pending={false} onPick={onPick} />)
    await userEvent.click(screen.getByRole('button', { name: 'Sign in with Google again' }))
    expect(onPick).toHaveBeenCalledWith('work')
  })

  it('uses the default client for an account without one', async () => {
    const onPick = vi.fn()
    render(<ReconnectGoogle account={account()} clients={clients(['default'])} pending={false} onPick={onPick} />)
    await userEvent.click(screen.getByRole('button', { name: 'Sign in with Google again' }))
    expect(onPick).toHaveBeenCalledWith('default')
  })

  it('offers the usable clients when the account’s own is gone', async () => {
    const onPick = vi.fn()
    render(<ReconnectGoogle account={account('old')} clients={clients(['default', 'work'])} pending={false} onPick={onPick} />)
    await userEvent.click(screen.getByRole('button', { name: 'Sign in with Google again' }))
    await userEvent.click(await screen.findByRole('menuitem', { name: 'work' }))
    expect(onPick).toHaveBeenCalledWith('work')
  })
})

describe('clientError', () => {
  const err = (status: number) => new ApiError(status, 'x', 'generic')

  it('says the name is taken when creating hits an existing client', () => {
    const e = clientError(err(428), 'create') as ApiError
    expect(e.message).toBe('A client with this name already exists.')
    expect(e.fieldErrors()).toEqual({ name: 'A client with this name already exists.' })
  })

  it('explains a client in use when removing', () => {
    expect((clientError(err(409), 'remove') as ApiError).message).toBe(IN_USE)
  })

  it('explains a stale version when editing', () => {
    expect((clientError(err(412), 'edit') as ApiError).message).toBe(CHANGED)
  })

  it('leaves other errors alone', () => {
    const e = err(428)
    expect(clientError(e, 'edit')).toBe(e)
    expect(clientError(err(500), 'remove')).toMatchObject({ message: 'generic' })
  })
})
