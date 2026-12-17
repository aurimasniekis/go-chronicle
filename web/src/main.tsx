import './lib/csp'
import { StrictMode } from 'react'
import { createRoot } from 'react-dom/client'
import { MutationCache, QueryCache, QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { RouterProvider, createRouter } from '@tanstack/react-router'
import { TooltipProvider } from '@/components/ui/tooltip'
import { ApiError } from '@/lib/api/client'
import type { Me } from '@/lib/api/auth-types'
import { sessionQuery, signedIn } from '@/lib/session'
import { installTheme } from '@/lib/ui-store'
import { registerServiceWorker } from '@/lib/sw-register'
import { routeTree } from './routeTree.gen'
import './styles/index.css'

installTheme()

/** When a request finds the session gone, ask for it again; the answer sends the user to the sign-in page. */
function onError(err: unknown) {
  if (err instanceof ApiError && err.code === 'unauthenticated') void queryClient.invalidateQueries({ queryKey: sessionQuery.queryKey })
}

const queryClient: QueryClient = new QueryClient({
  queryCache: new QueryCache({ onError }),
  mutationCache: new MutationCache({ onError }),
  defaultOptions: {
    queries: {
      staleTime: 15_000,
      // The server's answer to a bad request does not change by asking again.
      retry: (count, err) => !(err instanceof ApiError && err.status >= 400 && err.status < 500) && count < 2,
    },
  },
})

const router = createRouter({ routeTree, context: { queryClient }, defaultPreload: 'intent', scrollRestoration: true })

declare module '@tanstack/react-router' {
  interface Register {
    router: typeof router
  }
}

// A session that ended, here or in another tab, runs the route guards again.
queryClient.getQueryCache().subscribe((e) => {
  if (e.type !== 'updated' || e.query.queryKey[0] !== sessionQuery.queryKey[0]) return
  const me = e.query.state.data as Me | undefined
  if (me && !signedIn(me) && router.state.location.pathname !== '/sign-in') void router.invalidate()
})

createRoot(document.getElementById('root')!).render(
  <StrictMode>
    <QueryClientProvider client={queryClient}>
      <TooltipProvider delayDuration={400} skipDelayDuration={200}>
        <RouterProvider router={router} />
      </TooltipProvider>
    </QueryClientProvider>
  </StrictMode>,
)

registerServiceWorker()
