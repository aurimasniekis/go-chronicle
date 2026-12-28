import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { act, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { sessionQuery } from '@/lib/session'
import { fakeServer, refused } from '@/test/server'
import { McpClientsPanel, type Selection } from './McpClientsPanel'

type Grant = { account: string; access: string }
const client = (id: string, name: string, access: string) => ({ id, name, slug: name, version: 1, enabled: true, grants: [], account_grants: [{ account: id, access }] as Grant[], tokens: [], tools: [], request_count: 0, rate_per_minute: 0 })

/** A server with two accounts, and two clients whose versions count their changes. */
function start() {
  const clients = [client('c1', 'first', 'read'), client('c2', 'second', 'none')]
  const accounts = [{ id: 'work', name: 'Work' }]
  const view = (c: (typeof clients)[number]) => ({ ...c, account_grants: c.account_grants.filter((g) => g.access !== 'none').map((g) => ({ account_id: 'work', access: g.access })), etag: `"${c.version}"` })
  const put = (c: (typeof clients)[number]) => ({ body, ifMatch }: { body: unknown; ifMatch?: string }) => {
    if (ifMatch !== view(c).etag) return refused
    c.account_grants = (body as { account_grants: Grant[] }).account_grants
    c.version++
    return { body: view(c), etag: view(c).etag }
  }
  const sent = fakeServer({
    'GET /mcp-clients': () => ({ body: { items: clients.map(view) } }),
    'GET /accounts': () => ({ body: { items: accounts } }),
    'PUT /mcp-clients/c1/grants': put(clients[0]!),
    'PUT /mcp-clients/c2/grants': put(clients[1]!),
  })
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  qc.setQueryData(sessionQuery.queryKey, { authenticated: true, permissions: [{ object: '*', action: '*' }] } as never)
  const ui = (selected: Selection) => (
    <QueryClientProvider client={qc}>
      <McpClientsPanel selected={selected} onSelect={() => {}} />
    </QueryClientProvider>
  )
  const { rerender } = render(ui({ client: 'c1', tab: 'grants' }))
  const select = (id: string) => rerender(ui({ client: id, tab: 'grants' }))
  /** Someone else saves the first client's grants, and the live updates fetch them. */
  const elsewhere = async (access: string) => {
    clients[0]!.account_grants = [{ account: 'work', access }]
    clients[0]!.version++
    await act(() => qc.invalidateQueries({ queryKey: ['mcp-clients'] }))
  }
  return { clients, sent, select, elsewhere }
}

const grant = () => screen.findByRole('combobox', { name: /^Work/ })
const choose = async (access: string) => fireEvent.change(await grant(), { target: { value: access } })
const save = () => fireEvent.click(screen.getByRole('button', { name: 'Save calendars' }))

afterEach(() => vi.unstubAllGlobals())

describe('the calendars of an MCP client', () => {
  it('does not overwrite a change made elsewhere while there are unsaved changes', async () => {
    const s = start()
    await choose('write')
    await s.elsewhere('none')

    expect(await grant()).toHaveValue('write')
    save()
    await waitFor(() => expect(s.sent).toHaveLength(1))
    expect(s.sent[0]!.ifMatch).toBe('"1"')
    expect(s.clients[0]!.account_grants[0]!.access).toBe('none')
    expect(await screen.findByRole('alert')).toHaveTextContent('This client changed')
    expect(await grant()).toHaveValue('write')

    fireEvent.click(screen.getByRole('button', { name: 'Reload' }))
    await waitFor(async () => expect(await grant()).toHaveValue('none'))
    expect(screen.queryByRole('alert')).toBeNull()
  })

  it('shows a change made elsewhere while nothing is changed here', async () => {
    const s = start()
    expect(await grant()).toHaveValue('read')
    await s.elsewhere('none')
    await waitFor(async () => expect(await grant()).toHaveValue('none'))
    // A choice taken back is no change either.
    await choose('write')
    await choose('none')
    expect(screen.queryByRole('button', { name: 'Save calendars' })).toBeNull()
  })

  it('saves again after its own save', async () => {
    const s = start()
    await choose('write')
    save()
    await waitFor(() => expect(screen.queryByRole('button', { name: 'Save calendars' })).toBeNull())
    await choose('propose')
    save()
    await waitFor(() => expect(s.clients[0]!.account_grants[0]!.access).toBe('propose'))
    expect(s.sent.map((r) => r.ifMatch)).toEqual(['"1"', '"2"'])
  })

  it('starts anew when another client is selected', async () => {
    const s = start()
    await choose('write')
    s.select('c2')
    await waitFor(async () => expect(await grant()).toHaveValue('none'))
    expect(screen.queryByRole('button', { name: 'Save calendars' })).toBeNull()
  })
})
