import { createFileRoute, redirect } from '@tanstack/react-router'
import { ApprovalsPage, type ApprovalsSearch } from '@/features/approvals/ApprovalsPage'
import { FILTERS } from '@/features/approvals/status'
import { can, sessionQuery } from '@/lib/session'

export const Route = createFileRoute('/_app/')({
  // Home is the queue; who may not see proposals starts in the calendar.
  beforeLoad: async ({ context }) => {
    if (!can(await context.queryClient.ensureQueryData(sessionQuery), 'proposals:read')) throw redirect({ to: '/calendar' })
  },
  validateSearch: (s: Record<string, unknown>): ApprovalsSearch => ({
    status: FILTERS.find((f) => f.id === s.status && f.id !== 'pending')?.id,
    proposal: typeof s.proposal === 'string' && /^[\w-]{1,64}$/.test(s.proposal) ? s.proposal : undefined,
  }),
  component: Approvals,
})

function Approvals() {
  const search = Route.useSearch()
  const navigate = Route.useNavigate()
  return <ApprovalsPage search={search} onSearch={(s, replace) => void navigate({ search: s, replace })} />
}
