import * as React from 'react'
import { useQueryClient, type QueryClient, type QueryKey } from '@tanstack/react-query'
import { sessionQuery, signedIn } from './session'
import { createWatch, watchStore, type ChangeEvent } from './watch'

/**
 * Which queries a change makes stale, by kind of resource. Query keys start
 * with the collection: ['users'], ['users', id]. Add a line for every kind
 * the server announces (internal/httpapi/visibility.go).
 */
const affected: Record<string, (id: string) => QueryKey[]> = {
  user: () => [['users']],
  // General settings decide the time zone and formats of every view.
  settings: () => [['settings']],
  // Calendars show their account's name and state.
  account: () => [['accounts'], ['calendars']],
  // A calendar's colour, visibility and policy show in the event views.
  calendar: () => [['calendars'], ['accounts'], ['events']],
  event: () => [['events']],
  // Pending proposals are drawn in the calendar as ghosts.
  proposal: () => [['proposals'], ['events']],
  mcp_client: () => [['mcp-clients']],
  webhook: () => [['webhook']],
  published_event: () => [['published_event']],
}

/** Every change also adds to the audit log. */
const always: QueryKey[] = [['audit']]

/** applyChanges marks what a batch of changes affects as stale; what is on screen is fetched again. */
export function applyChanges(qc: QueryClient, changes: ChangeEvent[]) {
  const keys = new Map(changes.flatMap((c) => affected[c.type]?.(c.id) ?? []).concat(always).map((k) => [JSON.stringify(k), k]))
  for (const queryKey of keys.values()) void qc.invalidateQueries({ queryKey })
}

/** Changes that arrive within this time are applied together. */
const BATCH_MS = 120

/** useLiveUpdates keeps the change stream open while the application shell is mounted. */
export function useLiveUpdates() {
  const qc = useQueryClient()
  React.useEffect(() => {
    let batch: ChangeEvent[] = []
    let timer: ReturnType<typeof setTimeout> | undefined
    const w = createWatch({
      onChange: (c) => {
        batch.push(c)
        timer ??= setTimeout(() => {
          timer = undefined
          applyChanges(qc, batch)
          batch = []
        }, BATCH_MS)
      },
      onGap: () => void qc.invalidateQueries(),
      onState: (s) => watchStore.setState(() => s),
      checkSession: async () => signedIn(await qc.fetchQuery({ ...sessionQuery, staleTime: 0, retry: false })),
    })
    w.start()
    window.addEventListener('online', w.reconnectNow)
    return () => {
      window.removeEventListener('online', w.reconnectNow)
      clearTimeout(timer)
      w.stop()
    }
  }, [qc])
}
