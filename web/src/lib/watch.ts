import { Store, useSelector } from '@tanstack/react-store'
import { apiURL } from './api/client'

/**
 * Live changes: one EventSource on GET /api/v1/changes (go-x changefeed).
 * `position` gives the sequence number to resume from, `change` names a
 * resource that changed, `gap` says changes were missed for good, and `end`
 * that the session is over.
 *
 * Reconnecting is done here instead of by the browser, to back off and to
 * stop when the session ended: a refused stream is a bare error to
 * EventSource, so after one the client asks `checkSession`.
 */

export type WatchState = 'idle' | 'connecting' | 'online' | 'reconnecting'

export interface ChangeEvent {
  seq: number
  /** Kind of the resource, such as `user`, `task` or `run`. */
  type: string
  id: string
  action: 'created' | 'updated' | 'deleted' | (string & {})
}

/** The part of EventSource that is used; tests pass a fake. */
export interface EventSourceLike {
  addEventListener(type: string, listener: (e: MessageEvent<string>) => void): void
  onerror: (() => void) | null
  close(): void
}

export interface WatchOptions {
  onChange: (c: ChangeEvent) => void
  /** Changes were missed: everything shown may be stale. */
  onGap: () => void
  onState?: (s: WatchState) => void
  /** Whether the session still holds, asked after an error. A throw means "unknown", and the stream retries. */
  checkSession: () => Promise<boolean>
  createEventSource?: (url: string) => EventSourceLike
  random?: () => number
}

/** backoffDelay is the wait before attempt n (from 0): doubling from 1 s to 30 s, half of it random. */
export function backoffDelay(n: number, random: () => number = Math.random): number {
  const full = Math.min(30_000, 1000 * 2 ** Math.min(n, 10))
  return Math.round(full / 2 + (random() * full) / 2)
}

export function createWatch(o: WatchOptions) {
  const make = o.createEventSource ?? ((url: string): EventSourceLike => new EventSource(url) as unknown as EventSourceLike)
  let source: EventSourceLike | undefined
  let timer: ReturnType<typeof setTimeout> | undefined
  let attempt = 0
  let last: number | undefined
  let running = false

  function connect() {
    timer = undefined
    o.onState?.(attempt ? 'reconnecting' : 'connecting')
    const src = make(apiURL('/changes', last === undefined ? { live: 1 } : { after: last }))
    source = src
    const on = (type: string, fn: (data: string, id: string) => void) =>
      src.addEventListener(type, (e) => {
        if (source === src) fn(e.data, e.lastEventId)
      })
    const online = () => {
      attempt = 0
      o.onState?.('online')
    }
    on('open', online)
    on('position', (data) => {
      last = (JSON.parse(data) as { seq: number }).seq
      online()
    })
    on('change', (data) => {
      const c = JSON.parse(data) as ChangeEvent
      last = c.seq
      o.onChange(c)
    })
    on('gap', () => o.onGap())
    on('end', () => failed(src))
    src.onerror = () => failed(src)
  }

  function failed(src: EventSourceLike) {
    if (source !== src) return
    src.close()
    source = undefined
    o.onState?.('reconnecting')
    const wait = backoffDelay(attempt++, o.random)
    const retry = () => {
      if (running && !source && timer === undefined) timer = setTimeout(connect, wait)
    }
    o.checkSession().then((ok) => (ok ? retry() : stop()), retry)
  }

  function stop() {
    running = false
    clearTimeout(timer)
    timer = undefined
    source?.close()
    source = undefined
    o.onState?.('idle')
  }

  return {
    start() {
      if (running) return
      running = true
      attempt = 0
      connect()
    },
    stop,
    /** Skips the rest of the wait, when the browser is back online. */
    reconnectNow() {
      if (!running || source) return
      clearTimeout(timer)
      connect()
    },
  }
}

export const watchStore = new Store<WatchState>('idle')
export const useWatchState = () => useSelector(watchStore)
