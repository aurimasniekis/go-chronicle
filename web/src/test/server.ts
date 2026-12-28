import { vi } from 'vitest'

type Reply = { status?: number; body?: unknown; etag?: string }
type Handler = (r: { path: string; body: unknown; ifMatch: string | undefined }) => Reply | Promise<Reply>

/** fakeServer answers fetch from routes named "METHOD /path" below /api/v1; anything else is an empty list. */
export function fakeServer(routes: Record<string, Handler>) {
  const sent: { route: string; body: unknown; ifMatch: string | undefined }[] = []
  vi.stubGlobal(
    'fetch',
    vi.fn(async (url: string, init: RequestInit = {}) => {
      const path = url.replace(/^\/api\/v1/, '').replace(/\?.*$/, '')
      const route = `${init.method ?? 'GET'} ${path}`
      const ifMatch = (init.headers as Record<string, string>)['If-Match']
      const body = init.body ? (JSON.parse(init.body as string) as unknown) : undefined
      if (init.method !== 'GET') sent.push({ route, body, ifMatch })
      const r: Reply = (await routes[route]?.({ path, body, ifMatch })) ?? { body: { items: [] } }
      return new Response(JSON.stringify(r.body), { status: r.status ?? 200, headers: r.etag ? { ETag: r.etag } : {} })
    }),
  )
  return sent
}

/** held is a gate for answers that come late: a route awaits `wait`, the test calls `release`. */
export function held() {
  let release = () => {}
  const wait = new Promise<void>((done) => {
    release = done
  })
  return { wait, release }
}

/** refused is the answer to an update that names an old version. */
export const refused = { status: 412, body: { code: 'precondition_failed', detail: 'the resource changed' } }
