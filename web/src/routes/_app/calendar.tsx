import { createFileRoute } from '@tanstack/react-router'
import { CalendarPage, type CalendarSearch } from '@/features/calendar/CalendarPage'
import { isDateKey } from '@/features/calendar/time'
import { requirePermission } from '@/lib/require'

export const Route = createFileRoute('/_app/calendar')({
  beforeLoad: requirePermission('calendars:read'),
  validateSearch: (s: Record<string, unknown>): CalendarSearch => ({
    date: isDateKey(s.date) ? s.date : undefined,
    view: s.view === 'week' || s.view === 'agenda' ? s.view : undefined,
  }),
  component: Calendar,
})

function Calendar() {
  const search = Route.useSearch()
  const navigate = Route.useNavigate()
  return <CalendarPage search={search} onSearch={(s, replace) => void navigate({ search: s, replace })} />
}
