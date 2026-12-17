import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { backoffDelay, createWatch, type ChangeEvent, type EventSourceLike, type WatchState } from './watch'

class FakeSource implements EventSourceLike {
  static all: FakeSource[] = []
  static get last() {
    return FakeSource.all.at(-1)!
  }
  onerror: (() => void) | null = null
  closed = false
  private listeners = new Map<string, (e: MessageEvent<string>) => void>()
  constructor(readonly url: string) {
    FakeSource.all.push(this)
  }
  addEventListener(type: string, l: (e: MessageEvent<string>) => void) {
    this.listeners.set(type, l)
  }
  emit(type: string, data: unknown = '') {
    this.listeners.get(type)?.({ data: JSON.stringify(data), lastEventId: '' } as MessageEvent<string>)
  }
  close() {
    this.closed = true
  }
}

const change = (seq: number): ChangeEvent => ({ seq, type: 'user', id: 'u1', action: 'updated' })

describe('createWatch', () => {
  let session: boolean | Error
  let states: WatchState[]
  let seen: number[]
  const onGap = vi.fn()
  let watch: ReturnType<typeof createWatch>

  beforeEach(() => {
    vi.useFakeTimers()
    FakeSource.all = []
    session = true
    states = []
    seen = []
    onGap.mockReset()
    watch = createWatch({
      onChange: (c) => seen.push(c.seq),
      onGap,
      onState: (s) => states.push(s),
      checkSession: () => (session instanceof Error ? Promise.reject(session) : Promise.resolve(session)),
      createEventSource: (u) => new FakeSource(u),
      random: () => 1,
    })
    watch.start()
  })
  afterEach(() => {
    watch.stop()
    vi.useRealTimers()
  })

  it('starts live, then resumes after the last change it saw', async () => {
    expect(FakeSource.last.url).toBe('/api/v1/changes?live=1')
    FakeSource.last.emit('position', { seq: 7 })
    FakeSource.last.emit('change', change(9))
    expect(states.at(-1)).toBe('online')
    FakeSource.last.onerror?.()
    expect(FakeSource.last.closed).toBe(true)
    await vi.advanceTimersByTimeAsync(1000)
    expect(FakeSource.last.url).toBe('/api/v1/changes?after=9')
    expect(seen).toEqual([9])
  })

  it('resumes from the position when nothing changed yet', async () => {
    FakeSource.last.emit('position', { seq: 0 })
    FakeSource.last.onerror?.()
    await vi.advanceTimersByTimeAsync(1000)
    expect(FakeSource.last.url).toBe('/api/v1/changes?after=0')
  })

  it('backs off, and starts over after a success', async () => {
    for (const wait of [1000, 2000, 4000]) {
      FakeSource.last.onerror?.()
      const n = FakeSource.all.length
      await vi.advanceTimersByTimeAsync(wait - 1)
      expect(FakeSource.all).toHaveLength(n)
      await vi.advanceTimersByTimeAsync(1)
      expect(FakeSource.all).toHaveLength(n + 1)
    }
    FakeSource.last.emit('open')
    FakeSource.last.onerror?.()
    const n = FakeSource.all.length
    await vi.advanceTimersByTimeAsync(1000)
    expect(FakeSource.all).toHaveLength(n + 1)
  })

  it.each(['end', 'error'])('stops when the session is over (%s)', async (how) => {
    session = false
    if (how === 'end') FakeSource.last.emit('end')
    else FakeSource.last.onerror?.()
    await vi.advanceTimersByTimeAsync(60_000)
    expect(FakeSource.all).toHaveLength(1)
    expect(states.at(-1)).toBe('idle')
  })

  it('keeps trying while the server cannot say whether the session holds', async () => {
    session = new Error('unreachable')
    FakeSource.last.onerror?.()
    await vi.advanceTimersByTimeAsync(1000)
    expect(FakeSource.all).toHaveLength(2)
  })

  it('reports a gap and ignores streams it has left', async () => {
    const old = FakeSource.last
    old.emit('gap', { after: 1, oldest: 5 })
    expect(onGap).toHaveBeenCalledOnce()
    old.onerror?.()
    await vi.advanceTimersByTimeAsync(0)
    watch.reconnectNow()
    expect(FakeSource.all).toHaveLength(2)
    old.emit('change', change(3))
    old.onerror?.()
    await vi.advanceTimersByTimeAsync(60_000)
    expect(seen).toEqual([])
    expect(FakeSource.all).toHaveLength(2)
  })
})

it('backoffDelay stays between half a second and 30 s', () => {
  expect(backoffDelay(0, () => 0)).toBe(500)
  expect(backoffDelay(99, () => 1)).toBe(30_000)
})
