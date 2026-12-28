import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { render, screen } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { TooltipProvider } from '@/components/ui/tooltip'
import { fakeServer } from '@/test/server'
import { History } from './History'

const at = '2026-03-04T12:00:00Z'

describe('History', () => {
  afterEach(() => vi.unstubAllGlobals())

  it('tells a withdrawal that ended as failed from an attempt that failed', async () => {
    fakeServer({
      'GET /proposals/p1/history': () => ({
        body: {
          items: [
            { at, action: 'failed', actor: { kind: 'system', name: 'Chronicle' } },
            { at, action: 'failed', actor: { kind: 'user', name: 'alice' } },
          ],
        },
      }),
    })
    render(
      <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
        <TooltipProvider>
          <History id="p1" />
        </TooltipProvider>
      </QueryClientProvider>,
    )
    const [attempt, withdrawal] = await screen.findAllByRole('listitem')
    expect(attempt).toHaveTextContent('Chronicle could not apply it')
    expect(withdrawal).toHaveTextContent('alice withdrew it; it ended as failed')
  })
})
