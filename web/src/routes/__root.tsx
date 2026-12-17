import * as React from 'react'
import { Link, Outlet, createRootRouteWithContext } from '@tanstack/react-router'
import type { QueryClient } from '@tanstack/react-query'
import { FileQuestionMark } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { EmptyState, ErrorState } from '@/components/ui/feedback'
import { Toaster } from '@/components/ui/toaster'

// Router and Query devtools are part of development builds only.
const Devtools = import.meta.env.DEV ? React.lazy(() => import('@/components/dev/Devtools')) : () => null

export const Route = createRootRouteWithContext<{ queryClient: QueryClient }>()({
  component: () => (
    <>
      <Outlet />
      <Toaster />
      <React.Suspense>
        <Devtools />
      </React.Suspense>
    </>
  ),
  notFoundComponent: NotFound,
  errorComponent: ({ error, reset }) => (
    <main id="main" className="flex min-h-dvh items-center justify-center">
      <ErrorState title="This page could not be shown" error={error} onRetry={reset} />
    </main>
  ),
})

/** NotFound is the answer to an address that leads nowhere. */
function NotFound() {
  React.useEffect(() => {
    document.title = 'Not found · Chronicle'
  }, [])
  return (
    <main id="main" className="flex min-h-dvh items-center justify-center">
      <EmptyState
        icon={FileQuestionMark}
        title="There is no page at this address."
        description="It may be mistyped, or what it showed has been deleted."
        action={
          <Button asChild variant="primary">
            <Link to="/">Go to Home</Link>
          </Button>
        }
      />
    </main>
  )
}
