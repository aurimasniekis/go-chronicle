import { Store, useSelector } from '@tanstack/react-store'

/** Which calendars this browser hides in the calendar views. A filter only: the server and MCP clients are not affected. */
interface CalendarViewState {
  hidden: string[]
}

const KEY = 'chronicle.calendar.v1'

function load(): CalendarViewState {
  try {
    const v = JSON.parse(localStorage.getItem(KEY) ?? '{}') as Partial<CalendarViewState>
    return { hidden: Array.isArray(v.hidden) ? v.hidden.filter((x) => typeof x === 'string') : [] }
  } catch {
    return { hidden: [] }
  }
}

export const calendarViewStore = new Store<CalendarViewState>(load())

calendarViewStore.subscribe(() => {
  try {
    localStorage.setItem(KEY, JSON.stringify(calendarViewStore.state))
  } catch {
    // Kept until the page is closed.
  }
})

export const useHiddenCalendars = () => useSelector(calendarViewStore, (s) => s.hidden)

export function setCalendarShown(id: string, shown: boolean) {
  calendarViewStore.setState((s) => ({ hidden: shown ? s.hidden.filter((x) => x !== id) : [...new Set([...s.hidden, id])] }))
}

export function setCalendarsShown(ids: string[], shown: boolean) {
  calendarViewStore.setState((s) => ({ hidden: shown ? s.hidden.filter((x) => !ids.includes(x)) : [...new Set([...s.hidden, ...ids])] }))
}
