import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import * as React from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { TooltipProvider } from '@/components/ui/tooltip'
import { shortcuts } from '@/lib/shortcuts'
import { sessionQuery } from '@/lib/session'
import { fakeServer, held, refused } from '@/test/server'
import { ApprovalsPage, type ApprovalsSearch } from './ApprovalsPage'

const at = '2026-03-04T12:00:00Z'
const event = (title: string) => ({ title, start: { date_time: at, time_zone: 'UTC' }, end: { date_time: '2026-03-04T13:00:00Z', time_zone: 'UTC' } })
const proposal = (n: number, title: string) => ({ id: `p${n}`, number: n, title, status: 'pending', operation: 'create', calendar: 'work', calendar_id: 'c1', requester: { name: 'assistant' }, effective_access: 'approval_required', created_at: at, proposed: event(title), version: 1 })

/** A server whose queue lists the newest proposal first, on a wide screen. */
function start({ late }: { late?: Promise<void> } = {}) {
  const queue = [proposal(1, 'Lunch')]
  const view = (p: (typeof queue)[number]) => ({ body: p, etag: `"${p.id}-${p.version}"` })
  const decision = (p: string, status: string) => async ({ ifMatch }: { ifMatch?: string }) => {
    await late
    const found = queue.find((x) => x.id === p)!
    if (ifMatch !== view(found).etag) return refused
    Object.assign(found, { status, version: found.version + 1 })
    return view(found)
  }
  const routes: Parameters<typeof fakeServer>[0] = {
    'GET /proposals': () => ({ body: { items: queue.filter((p) => p.status === 'pending') } }),
  }
  for (const id of ['p1', 'p2', 'p3']) {
    routes[`GET /proposals/${id}`] = () => view(queue.find((p) => p.id === id)!)
    routes[`POST /proposals/${id}/approve`] = decision(id, 'applied')
    routes[`POST /proposals/${id}/edit-approve`] = decision(id, 'applied')
    routes[`POST /proposals/${id}/withdraw`] = async (r) => {
      const found = queue.find((x) => x.id === id)!
      Object.assign(found, { waiting: false })
      return decision(id, 'withdrawn')(r)
    }
  }
  const sent = fakeServer(routes)
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  qc.setQueryData(sessionQuery.queryKey, { authenticated: true, permissions: [{ object: '*', action: '*' }] } as never)
  const searched = vi.fn()
  let leave = () => {}
  let enter = () => {}
  let open = (_: string) => {}
  function Page() {
    const [search, setSearch] = React.useState<ApprovalsSearch>({})
    const [left, setLeft] = React.useState(false)
    leave = () => setLeft(true)
    enter = () => setLeft(false)
    open = (proposal) => setSearch({ proposal })
    const onSearch = (s: ApprovalsSearch) => {
      searched(s)
      setSearch(s)
    }
    return left ? null : <ApprovalsPage search={search} onSearch={onSearch} />
  }
  render(
    <QueryClientProvider client={qc}>
      <TooltipProvider>
        <Page />
      </TooltipProvider>
    </QueryClientProvider>,
  )
  const update = () => act(() => qc.invalidateQueries({ queryKey: ['proposals'] }))
  const arrive = async () => {
    queue.unshift(proposal(2, 'Dentist'))
    await update()
    await screen.findByRole('button', { name: /Dentist/, hidden: true })
  }
  return { queue, sent, arrive, update, searched, leave: () => act(async () => leave()), enter: () => act(async () => enter()), open: (id: string) => act(async () => open(id)) }
}

const shown = (name: string) => screen.findByRole('heading', { level: 2, name })
const approve = async () => {
  const b = await screen.findByRole('button', { name: /^Approve/ })
  await waitFor(() => expect(b).toBeEnabled())
  return b
}
const press = (key: string) => act(() => void shortcuts.dispatch(new KeyboardEvent('keydown', { key, code: `Key${key.toUpperCase()}` })))

beforeEach(() => {
  vi.stubGlobal('matchMedia', (query: string) => ({ matches: query.includes('min-width'), media: query, addEventListener: () => {}, removeEventListener: () => {} }))
})
afterEach(() => vi.unstubAllGlobals())

describe('the preview of a pending proposal', () => {
  it('says why it waits for a person', async () => {
    const s = start()
    Object.assign(s.queue[0]!, { decision_reason: 'the move needs approval' })
    await shown('Lunch')
    expect(await screen.findByText('the move needs approval')).toBeVisible()
  })
})

describe('deciding while the queue changes', () => {
  it('keeps the shown proposal when a new one arrives before a click on Approve', async () => {
    const s = start()
    await shown('Lunch')
    await approve()
    await s.arrive()
    fireEvent.click(await approve())
    await waitFor(() => expect(s.sent).toHaveLength(1))
    expect(s.sent[0]).toMatchObject({ route: 'POST /proposals/p1/approve', ifMatch: '"p1-1"' })
  })

  it('keeps the shown proposal when a new one arrives before the shortcut', async () => {
    const s = start()
    await shown('Lunch')
    await approve()
    await s.arrive()
    await press('a')
    await waitFor(() => expect(s.sent).toHaveLength(1))
    expect(s.sent[0]).toMatchObject({ route: 'POST /proposals/p1/approve', ifMatch: '"p1-1"' })
  })

  it('edits the proposal the dialog opened with, though a new one arrives', async () => {
    const s = start()
    await shown('Lunch')
    await approve()
    fireEvent.click(screen.getByRole('button', { name: /^Edit/ }))
    const dialog = await screen.findByRole('dialog')
    fireEvent.change(within(dialog).getByRole('textbox', { name: /^Title/ }), { target: { value: 'Long lunch' } })
    await s.arrive()
    fireEvent.click(within(dialog).getByRole('button', { name: 'Save and approve' }))
    await waitFor(() => expect(s.sent).toHaveLength(1))
    expect(s.sent[0]).toMatchObject({ route: 'POST /proposals/p1/edit-approve', ifMatch: '"p1-1"', body: { patch: { title: 'Long lunch' } } })
  })

  it('refuses in the dialog a proposal that changed meanwhile, and keeps what was typed', async () => {
    const s = start()
    await shown('Lunch')
    await approve()
    fireEvent.click(screen.getByRole('button', { name: /^Reject ?R$/ }))
    const dialog = await screen.findByRole('dialog')
    fireEvent.change(within(dialog).getByRole('textbox', { name: 'Reason' }), { target: { value: 'Too late' } })
    s.queue[0]!.version++
    await s.update()
    expect(await within(dialog).findByRole('alert')).toHaveTextContent('This proposal changed')
    expect(within(dialog).getByRole('button', { name: 'Reject' })).toBeDisabled()
    expect(within(dialog).getByRole('textbox', { name: 'Reason' })).toHaveValue('Too late')
  })

  it('says when the shown proposal is decided elsewhere, and stays on it', async () => {
    const s = start()
    await shown('Lunch')
    await s.arrive()
    Object.assign(s.queue[1]!, { status: 'rejected', version: 2 })
    await s.update()
    expect(await screen.findByText(/no longer waits for a decision/)).toBeInTheDocument()
    await shown('Lunch')
    expect(screen.queryByRole('button', { name: /^Approve/ })).toBeNull()
  })

  it('moves on after a decision, without letting a second press decide the next one', async () => {
    const s = start()
    await shown('Lunch')
    await approve()
    await s.arrive()
    fireEvent.click(await approve())
    await shown('Dentist')
    fireEvent.click(screen.getByRole('button', { name: /^Approve/ }))
    await press('a')
    expect(s.sent).toHaveLength(1)
    fireEvent.click(await approve())
    await waitFor(() => expect(s.sent).toHaveLength(2))
  })
})

describe('a change that waits', () => {
  const until = 'waits until change #1 of the same event is finished'

  it('can be withdrawn', async () => {
    const s = start()
    Object.assign(s.queue[0]!, { status: 'approved', waiting: true, last_error: until })
    await s.open('p1')
    expect(await screen.findByText(until)).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: 'Withdraw' }))
    await waitFor(() => expect(s.sent).toHaveLength(1))
    expect(s.sent[0]).toMatchObject({ route: 'POST /proposals/p1/withdraw', ifMatch: '"p1-1"' })
    await waitFor(() => expect(screen.queryByRole('button', { name: 'Withdraw' })).toBeNull())
  })
})

describe('a decision that is answered late', () => {
  /** Lunch is approved with two more waiting, and the answer is held back. */
  const approveLunch = async () => {
    const gate = held()
    const s = start({ late: gate.wait })
    await shown('Lunch')
    await approve()
    await s.arrive()
    s.queue.unshift(proposal(3, 'Gym'))
    await s.update()
    fireEvent.click(await approve())
    await waitFor(() => expect(s.sent).toHaveLength(1))
    const answer = async () => {
      await act(async () => gate.release())
      await waitFor(() => expect(screen.queryByRole('button', { name: /Lunch/, hidden: true })).toBeNull())
      // The rest of the decision runs after the list was fetched again.
      await act(() => new Promise<void>((done) => setTimeout(done, 20)))
    }
    return { ...s, answer, release: gate.release }
  }

  it('stays on a proposal opened meanwhile, which the next click decides', async () => {
    const s = await approveLunch()
    fireEvent.click(screen.getByRole('button', { name: /Gym/ }))
    await shown('Gym')
    await s.answer()
    await shown('Gym')
    fireEvent.click(await approve())
    await waitFor(() => expect(s.sent).toHaveLength(2))
    expect(s.sent[1]).toMatchObject({ route: 'POST /proposals/p3/approve' })
  })

  it('leaves a filter changed meanwhile', async () => {
    const s = await approveLunch()
    fireEvent.click(screen.getByRole('button', { name: /^All/ }))
    s.searched.mockClear()
    await s.answer()
    expect(screen.getByRole('button', { name: /^All/ })).toHaveAttribute('aria-current', 'page')
    expect(s.searched).not.toHaveBeenCalled()
  })

  it('moves nowhere once the page is left', async () => {
    const s = await approveLunch()
    await s.leave()
    s.searched.mockClear()
    await s.answer()
    await waitFor(() => expect(s.queue.find((p) => p.id === 'p1')!.status).toBe('applied'))
    expect(s.searched).not.toHaveBeenCalled()
  })

  it('keeps Approve disabled on coming back to the proposal, and does not call the decision someone else’s', async () => {
    const s = await approveLunch()
    await s.leave()
    await s.enter()
    fireEvent.click(await screen.findByRole('button', { name: /Lunch/ }))
    await shown('Lunch')
    expect(screen.getByRole('button', { name: /^Approve/ })).toBeDisabled()
    await press('a')
    await act(async () => s.release())
    await waitFor(() => expect(screen.queryByRole('button', { name: /^Approve/ })).toBeNull())
    expect(screen.queryByText(/no longer waits for a decision/)).toBeNull()
    expect(s.sent).toHaveLength(1)
  })

  it('enables Approve again when the decision fails after coming back', async () => {
    const s = await approveLunch()
    await s.leave()
    await s.enter()
    fireEvent.click(await screen.findByRole('button', { name: /Lunch/ }))
    await shown('Lunch')
    // Changed meanwhile, so the decision on its way is refused.
    s.queue.find((p) => p.id === 'p1')!.version++
    await act(async () => s.release())
    await s.update()
    fireEvent.click(await approve())
    await waitFor(() => expect(s.sent).toHaveLength(2))
    expect(s.sent[1]).toMatchObject({ route: 'POST /proposals/p1/approve', ifMatch: '"p1-2"' })
    expect(screen.queryByText(/no longer waits for a decision/)).toBeNull()
  })

  it('sends one decision for a click handled twice', async () => {
    const gate = held()
    const s = start({ late: gate.wait })
    await shown('Lunch')
    const button = await approve()
    act(() => {
      button.click()
      button.click()
    })
    await act(async () => gate.release())
    await waitFor(() => expect(s.queue[0]!.status).toBe('applied'))
    expect(s.sent).toHaveLength(1)
  })
})
