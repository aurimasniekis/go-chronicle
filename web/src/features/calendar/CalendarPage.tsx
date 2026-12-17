import * as React from 'react'
import { keepPreviousData, useQuery } from '@tanstack/react-query'
import { useNavigate } from '@tanstack/react-router'
import { CalendarDays, ChevronLeft, ChevronRight, List, ListFilter } from 'lucide-react'
import { PageContainer, PageHeader } from '@/components/shell/PageHeader'
import { Button, IconButton } from '@/components/ui/button'
import { ErrorState, Spinner } from '@/components/ui/feedback'
import { Segmented } from '@/components/ui/segmented'
import { Sheet, SheetContent } from '@/components/ui/sheet'
import { calendarsQuery, occurrencesQuery } from '@/lib/api/queries'
import type { Calendar } from '@/lib/api/types'
import { useIsMobile } from '@/lib/platform'
import { useCan } from '@/lib/session'
import { useShortcut } from '@/lib/shortcuts'
import { proposalsQuery } from '@/features/approvals/queries'
import { AgendaView } from './AgendaView'
import { CalendarList } from './CalendarList'
import { EventSheet } from './EventSheet'
import { MiniMonth } from './MiniMonth'
import { fromOccurrence, fromProposal, type CalendarItem } from './model'
import { days, monthTitle, rangeTitle, useDisplayPrefs } from './prefs'
import { useHiddenCalendars } from './store'
import { addDays, dayStart, keyAt, startOfWeek, type DateKey } from './time'
import { useNow } from './useNow'
import { WeekView } from './WeekView'

export type View = 'week' | 'agenda'

export interface CalendarSearch {
  date?: DateKey
  view?: View
}

/** Days the agenda covers at a time. */
const AGENDA_DAYS = 14

interface Props {
  search: CalendarSearch
  onSearch: (s: CalendarSearch, replace?: boolean) => void
}

/** CalendarPage is every visible calendar in one week grid or agenda, filtered by what this browser hides. */
export function CalendarPage({ search, onSearch }: Props) {
  const mobile = useIsMobile()
  const { prefs, ready } = useDisplayPrefs()
  const now = useNow()
  const today = keyAt(now, prefs.timeZone)
  const view: View = search.view ?? prefs.defaultView
  const date = search.date ?? today
  const shown = view === 'week' ? days(startOfWeek(date, prefs.weekStart), 7) : days(date, AGENDA_DAYS)
  const first = shown[0]!
  const last = shown.at(-1)!
  const step = view === 'week' ? 7 : AGENDA_DAYS

  const calendars = useQuery(calendarsQuery)
  const hidden = useHiddenCalendars()
  const from = new Date(dayStart(first, prefs.timeZone)).toISOString()
  const to = new Date(dayStart(addDays(last, 1), prefs.timeZone)).toISOString()
  const occurrences = useQuery({ ...occurrencesQuery(from, to), enabled: ready, placeholderData: keepPreviousData })

  const seesProposals = useCan('proposals:read')
  const proposals = useQuery({ ...proposalsQuery(['pending'], { from, to }), enabled: ready && seesProposals, placeholderData: keepPreviousData })
  const navigate = useNavigate()

  const byId = React.useMemo(() => new Map<string, Calendar>((calendars.data ?? []).map((c) => [c.id, c])), [calendars.data])
  const listed = React.useMemo(() => (calendars.data ?? []).filter((c) => c.visible && !c.removed), [calendars.data])
  const items = React.useMemo<CalendarItem[]>(
    () => [
      ...(occurrences.data ?? []).filter((o) => !hidden.includes(o.calendar_id)).map((o) => fromOccurrence(o, prefs.timeZone)),
      ...(proposals.data ?? []).map((p) => fromProposal(p, prefs.timeZone)).filter((i): i is CalendarItem => !!i && !hidden.includes(i.calendarId)),
    ],
    [occurrences.data, proposals.data, hidden, prefs.timeZone],
  )

  // The open event follows fresh data, and stays open when it leaves the range.
  const [openKey, setOpenKey] = React.useState<string>()
  const [openItem, setOpenItem] = React.useState<CalendarItem>()
  const current = (openKey && items.find((i) => i.key === openKey)) || openItem
  const open = (i: CalendarItem) => {
    // A ghost is a proposal: it is decided in the queue.
    if (i.ghost) return void navigate({ to: '/', search: { proposal: i.ghost.proposalId } })
    setOpenKey(i.key)
    setOpenItem(i)
  }

  const [filters, setFilters] = React.useState(false)
  const go = (d: DateKey) => onSearch({ ...search, date: d === today ? undefined : d })
  const move = (n: number) => go(addDays(date, n * step))
  const setView = (v: View) => onSearch({ ...search, view: v === prefs.defaultView ? undefined : v })

  useShortcut('t', () => go(today), { description: 'Go to today', scope: 'Calendar' })
  useShortcut('j', () => move(1), { description: view === 'week' ? 'Next week' : 'Next days', scope: 'Calendar' })
  useShortcut('k', () => move(-1), { description: view === 'week' ? 'Previous week' : 'Previous days', scope: 'Calendar' })
  useShortcut('v', () => setView(view === 'week' ? 'agenda' : 'week'), { description: 'Switch between week and agenda', scope: 'Calendar' })

  const sidebar = (
    <div className="flex flex-col gap-6">
      <MiniMonth value={date} today={today} weekStart={prefs.weekStart} range={[first, last]} onPick={(d) => (go(d), setFilters(false))} />
      <CalendarList calendars={calendars.data ? listed : undefined} hidden={hidden} />
    </div>
  )

  const fetching = occurrences.isFetching && !occurrences.isPending
  const title = view === 'week' ? (mobile ? monthTitle(first) : rangeTitle(first, last)) : rangeTitle(first, last)

  return (
    <PageContainer wide className="flex flex-col">
      <PageHeader
        title={title}
        icon={CalendarDays}
        actions={
          <>
            {(occurrences.isPending || fetching) && ready && <Spinner className="mr-1" label="Loading events" />}
            {mobile && <IconButton label="Calendars" icon={<ListFilter />} variant="secondary" onClick={() => setFilters(true)} />}
            <Button onClick={() => go(today)} disabled={date === today && !search.date} aria-keyshortcuts="t">
              Today
            </Button>
            <div className="flex">
              <IconButton label={view === 'week' ? 'Previous week' : 'Previous days'} shortcut="k" icon={<ChevronLeft />} onClick={() => move(-1)} />
              <IconButton label={view === 'week' ? 'Next week' : 'Next days'} shortcut="j" icon={<ChevronRight />} onClick={() => move(1)} />
            </div>
            <Segmented
              label="View"
              value={view}
              onValueChange={setView}
              options={[
                { value: 'week', label: 'Week', icon: <CalendarDays aria-hidden="true" />, iconOnly: mobile },
                { value: 'agenda', label: 'Agenda', icon: <List aria-hidden="true" />, iconOnly: mobile },
              ]}
            />
          </>
        }
      />
      <div className="flex min-h-0 gap-6">
        {!mobile && (
          <aside aria-label="Calendars" className="sticky top-6 max-h-[calc(100dvh-3rem)] w-56 shrink-0 self-start overflow-y-auto pb-4">
            {sidebar}
          </aside>
        )}
        <div className="flex min-w-0 flex-1 flex-col gap-3">
          {occurrences.isError && !occurrences.data ? (
            <ErrorState title="Events could not be loaded" error={occurrences.error} onRetry={() => void occurrences.refetch()} className="rounded-lg border border-subtle bg-surface" />
          ) : view === 'week' ? (
            <div className="flex flex-col" style={{ height: mobile ? 'calc(100dvh - 15rem)' : 'calc(100dvh - 8.5rem)', minHeight: 420 }}>
              <WeekView days={shown} items={items} calendars={byId} prefs={prefs} onOpen={open} selected={current?.key} busy={fetching || !ready} />
            </div>
          ) : occurrences.isPending ? (
            <div className="h-64 rounded-lg border border-subtle bg-surface" aria-busy="true" />
          ) : (
            <AgendaView days={shown} items={items} calendars={byId} prefs={prefs} onOpen={open} selected={current?.key} busy={fetching} />
          )}
        </div>
      </div>
      <EventSheet item={current} calendar={current && byId.get(current.calendarId)} prefs={prefs} onClose={() => (setOpenKey(undefined), setOpenItem(undefined))} />
      {mobile && (
        <Sheet open={filters} onOpenChange={setFilters}>
          <SheetContent title="Calendars">{sidebar}</SheetContent>
        </Sheet>
      )}
    </PageContainer>
  )
}
