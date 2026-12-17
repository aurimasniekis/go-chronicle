import { Outlet, createFileRoute, redirect } from '@tanstack/react-router'
import { AppShell } from '@/components/shell/AppShell'
import { ReauthDialog } from '@/features/auth/ReauthDialog'
import { useLiveUpdates } from '@/lib/live'
import { sessionQuery, signedIn } from '@/lib/session'

/** _app guards every signed-in page: without a session, or with half a sign-in, it leads to /sign-in. */
export const Route = createFileRoute('/_app')({
  beforeLoad: async ({ context, location }) => {
    const me = await context.queryClient.ensureQueryData(sessionQuery)
    if (!signedIn(me)) throw redirect({ to: '/sign-in', search: { next: location.href === '/' ? undefined : location.href } })
  },
  component: AppLayout,
})

function AppLayout() {
  useLiveUpdates()
  return (
    <AppShell>
      <Outlet />
      <ReauthDialog />
    </AppShell>
  )
}
