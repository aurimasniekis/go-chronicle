import { toast } from 'sonner'
import { TAKEOVER_TIMEOUT_MS, UPDATE_TOAST, watchForUpdates } from './sw-register'

vi.mock('sonner', () => ({ toast: vi.fn() }))

type Action = { label: string; onClick: () => void }

class FakeWorker extends EventTarget {
  state: ServiceWorkerState = 'installing'
  posted: unknown[] = []
  postMessage(m: unknown) {
    this.posted.push(m)
  }
  install() {
    this.state = 'installed'
    this.dispatchEvent(new Event('statechange'))
  }
}

class FakeRegistration extends EventTarget {
  waiting: FakeWorker | null = null
  installing: FakeWorker | null = null
  found(w: FakeWorker) {
    this.installing = w
    this.dispatchEvent(new Event('updatefound'))
  }
}

class FakeContainer extends EventTarget {
  constructor(public controller: object | null) {
    super()
  }
  takeOver() {
    this.dispatchEvent(new Event('controllerchange'))
  }
}

function setup(controller: object | null = {}) {
  const reg = new FakeRegistration()
  const sw = new FakeContainer(controller)
  const reload = vi.fn()
  const start = () => watchForUpdates(reg as unknown as ServiceWorkerRegistration, sw as unknown as ServiceWorkerContainer, reload)
  return { reg, sw, reload, start }
}

const toasts = () => vi.mocked(toast).mock.calls.map(([msg, opts]) => ({ msg, opts: opts as { id: string; action: Action } }))
const lastAction = () => toasts().at(-1)!.opts.action

describe('watchForUpdates', () => {
  beforeEach(() => {
    vi.mocked(toast).mockClear()
    vi.useFakeTimers()
  })
  afterEach(() => vi.useRealTimers())

  it('offers a worker that is already waiting and reloads once it takes over', () => {
    const { reg, sw, reload, start } = setup()
    const w = new FakeWorker()
    reg.waiting = w
    start()
    expect(toasts()).toEqual([{ msg: 'A new version of Chronicle is ready.', opts: expect.objectContaining({ id: UPDATE_TOAST, duration: Infinity }) }])
    lastAction().onClick()
    expect(w.posted).toEqual([{ type: 'SKIP_WAITING' }])
    expect(reload).not.toHaveBeenCalled()
    sw.takeOver()
    expect(reload).toHaveBeenCalledTimes(1)
    // The fallback timer does not reload a second time, and no "another window" toast appears.
    vi.advanceTimersByTime(TAKEOVER_TIMEOUT_MS)
    expect(reload).toHaveBeenCalledTimes(1)
    expect(toasts()).toHaveLength(1)
  })

  it('offers a worker that finishes installing later', () => {
    const { reg, start } = setup()
    start()
    const w = new FakeWorker()
    reg.found(w)
    expect(toasts()).toHaveLength(0)
    w.install()
    expect(toasts().map((t) => t.msg)).toEqual(['A new version of Chronicle is ready.'])
  })

  it('reloads anyway when the new worker never reports the takeover', () => {
    const { reg, reload, start } = setup()
    reg.waiting = new FakeWorker()
    start()
    lastAction().onClick()
    vi.advanceTimersByTime(TAKEOVER_TIMEOUT_MS - 1)
    expect(reload).not.toHaveBeenCalled()
    vi.advanceTimersByTime(1)
    expect(reload).toHaveBeenCalledTimes(1)
  })

  it('asks before reloading when another window accepted the update', () => {
    const { sw, reload, start } = setup()
    start()
    sw.takeOver()
    expect(reload).not.toHaveBeenCalled()
    expect(toasts().map((t) => t.msg)).toEqual(['Chronicle was updated in another window.'])
    lastAction().onClick()
    expect(reload).toHaveBeenCalledTimes(1)
  })

  it('does nothing on the first visit, when no worker controls the page yet', () => {
    const { reg, start } = setup(null)
    start()
    const w = new FakeWorker()
    reg.found(w)
    w.install()
    expect(toasts()).toHaveLength(0)
  })
})
