import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { createMemoryHistory, createRootRoute, createRouter, RouterProvider } from '@tanstack/react-router'
import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { describe, expect, it } from 'vitest'
import { TooltipProvider } from '@/components/ui/tooltip'
import { tokensQuery } from '@/lib/api/queries'
import { Route } from '@/routes/_app/settings.tokens'

const name = 'A token with a name far too long for its column'
const token = { id: 't1', name, hint: 'abcd', permissions: [], created_at: '2026-01-01T00:00:00Z', expires_at: null, last_used_at: null }

describe('API tokens page', () => {
  const show = () => {
    const client = new QueryClient({ defaultOptions: { queries: { staleTime: Infinity } } })
    client.setQueryData(tokensQuery.queryKey, [token, { ...token, id: 't2', name: 'ci', hint: 'wxyz', last_used_at: new Date(Date.now() - 3 * 86_400_000).toISOString() }])
    // The page header links back, so the page needs a router around it.
    const router = createRouter({ routeTree: createRootRoute({ component: Route.options.component }), history: createMemoryHistory() })
    render(
      <QueryClientProvider client={client}>
        <TooltipProvider>
          <RouterProvider router={router} />
        </TooltipProvider>
      </QueryClientProvider>,
    )
  }

  it('says beside the hint when a token was last used, while that column is hidden', async () => {
    show()
    const never = await screen.findByText('…abcd', { exact: false })
    expect(never).toHaveTextContent('…abcd · never used')
    expect(screen.getByText('…wxyz', { exact: false })).toHaveTextContent('…wxyz · used 3 d ago')
    // Gone where the column is shown (xl) and on phones.
    expect(never.querySelector('span')).toHaveClass('xl:hidden', 'max-md:hidden')
  })

  it('gives the full name to the keyboard', async () => {
    show()
    const button = await screen.findByRole('button', { name })
    await userEvent.tab()
    while (document.activeElement !== button && document.activeElement !== document.body) await userEvent.tab()
    expect(await screen.findByRole('tooltip')).toHaveTextContent(name)
  })
})
