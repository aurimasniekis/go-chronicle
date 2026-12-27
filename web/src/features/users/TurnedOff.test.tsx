import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { fireEvent, render, screen, within } from '@testing-library/react'
import { describe, expect, it } from 'vitest'
import { creatorLabel } from '@/features/integrations/creator'
import { mcpClientsQuery, type McpClient } from '@/features/integrations/mcp/queries'
import { webhooksQuery } from '@/lib/api/queries'
import type { User, Webhook } from '@/lib/api/types'
import { UserDialog } from './UserDialog'

const user = { id: 'u1', username: 'alice', display_name: '', roles: ['manager'], disabled: false, has_password: true, two_factor_enabled: false, created_at: '2026-03-04T12:00:00Z' } as unknown as User
const item = (name: string, created_by: string, enabled = true) => ({ id: name, name, created_by, created_by_name: '', enabled })

function show(u: User, items: ReturnType<typeof item>[]) {
  const qc = new QueryClient({ defaultOptions: { queries: { staleTime: Infinity, retry: false } } })
  qc.setQueryData(mcpClientsQuery.queryKey, items as unknown as McpClient[])
  qc.setQueryData(webhooksQuery.queryKey, items as unknown as Webhook[])
  render(
    <QueryClientProvider client={qc}>
      <UserDialog user={{ data: u, etag: '"1"' }} onClose={() => {}} />
    </QueryClientProvider>,
  )
}

describe('disabling an account', () => {
  it('lists the enabled MCP clients and webhooks the user created', () => {
    show(user, [item('Mine', 'u1'), item('Off', 'u1', false), item('Other', 'u2'), item('Unknown', '')])
    expect(screen.queryByRole('list', { name: 'Turned off' })).toBeNull()
    fireEvent.click(screen.getByRole('switch', { name: 'May sign in' }))
    const rows = within(screen.getByRole('list', { name: 'Turned off' })).getAllByRole('listitem')
    expect(rows.map((r) => r.textContent)).toEqual(['MCP client Mine', 'Webhook Mine'])
  })

  it('says when nothing is turned off', () => {
    show(user, [item('Other', 'u2')])
    fireEvent.click(screen.getByRole('switch', { name: 'May sign in' }))
    expect(screen.getByText(/No MCP client or webhook is turned off/)).toBeInTheDocument()
  })
})

it.each([
  ['u1', 'alice', 'alice'],
  ['u1', '', 'A deleted account'],
  ['', '', 'Unknown'],
])('names the creator (%s, %s)', (created_by, created_by_name, label) => {
  expect(creatorLabel({ created_by, created_by_name })).toBe(label)
})
