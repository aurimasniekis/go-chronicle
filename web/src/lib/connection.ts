import * as React from 'react'
import { useWatchState } from './watch'

export type ConnectionState = 'online' | 'offline' | 'reconnecting'

function subscribe(cb: () => void) {
  window.addEventListener('online', cb)
  window.addEventListener('offline', cb)
  return () => {
    window.removeEventListener('online', cb)
    window.removeEventListener('offline', cb)
  }
}

/** useConnection reports whether changes on the server arrive here by themselves. */
export function useConnection(): { state: ConnectionState; label: string } {
  const online = React.useSyncExternalStore(subscribe, () => navigator.onLine)
  const watch = useWatchState()
  if (!online) return { state: 'offline', label: 'Offline' }
  if (watch === 'online') return { state: 'online', label: 'Live' }
  return { state: 'reconnecting', label: watch === 'reconnecting' ? 'Reconnecting…' : 'Connecting…' }
}
