import { afterEach, beforeEach, describe, expect, expectTypeOf, it, vi } from 'vitest'
import { api, ApiError, apiURL, errorMessage, expand, request, setCSRFToken, type BodyOf } from './client'

const json = (status: number, body: unknown, headers: Record<string, string> = {}) => new Response(status === 204 ? null : JSON.stringify(body), { status, headers })

describe('request', () => {
  const fetchMock = vi.fn<typeof fetch>()
  const sent = (i: number) => {
    const [url, init] = fetchMock.mock.calls[i]!
    return { url, ...init, headers: init!.headers as Record<string, string> }
  }
  beforeEach(() => {
    vi.stubGlobal('fetch', fetchMock.mockReset())
    setCSRFToken('one')
  })
  afterEach(() => vi.unstubAllGlobals())

  it('sends the CSRF token with changes only', async () => {
    fetchMock.mockImplementation(async () => json(204, null))
    await request('/a')
    await request('/a', { method: 'POST', body: { x: 1 } })
    expect(sent(0).headers).not.toHaveProperty('X-CSRF-Token')
    expect(sent(1)).toMatchObject({ body: '{"x":1}', headers: { 'X-CSRF-Token': 'one', 'Content-Type': 'application/json' } })
  })

  it('fetches a new CSRF token once when the old one is refused', async () => {
    fetchMock.mockResolvedValueOnce(json(403, { code: 'csrf_failed' })).mockResolvedValueOnce(json(200, { csrf_token: 'two' })).mockResolvedValueOnce(json(200, { ok: true }))
    await expect(request('/a', { method: 'POST' })).resolves.toEqual({ ok: true })
    expect(sent(1).url).toBe('/api/v1/auth/me')
    expect(sent(2).headers['X-CSRF-Token']).toBe('two')

    fetchMock.mockReset().mockImplementation(async (url) => (url === '/api/v1/auth/me' ? json(200, { csrf_token: 'x' }) : json(403, { code: 'csrf_failed' })))
    await expect(request('/a', { method: 'POST' })).rejects.toMatchObject({ code: 'csrf_failed' })
    expect(fetchMock).toHaveBeenCalledTimes(3)
  })

  it('turns a problem document into an ApiError', async () => {
    fetchMock.mockResolvedValueOnce(json(422, { code: 'validation_failed', title: 'Unprocessable', detail: 'two problems', errors: [{ field: 'body.name', message: 'empty' }, { field: 'name', message: 'second' }] }, { 'X-Request-ID': 'r1' }))
    const e = (await request('/a').catch((x: unknown) => x)) as ApiError
    expect(e).toMatchObject({ status: 422, code: 'validation_failed', message: 'two problems', requestId: 'r1' })
    expect(e.fieldErrors()).toEqual({ name: 'empty' })
  })

  it('explains answers that are not from Chronicle, and no answer at all', async () => {
    fetchMock.mockResolvedValueOnce(new Response('<h1>Bad gateway</h1>', { status: 502 }))
    await expect(request('/a')).rejects.toMatchObject({ status: 502, code: 'error', message: 'The request failed (HTTP 502).' })
    fetchMock.mockRejectedValueOnce(new TypeError('failed to fetch'))
    await expect(request('/a')).rejects.toMatchObject({ code: 'network_error' })
  })

  it('reads the entity tag and sends it back', async () => {
    fetchMock.mockResolvedValueOnce(json(200, { id: 'u/1' }, { ETag: '"v1"' })).mockResolvedValueOnce(json(200, {}))
    const u = await api.getVersioned('/users/{id}', { path: { id: 'u/1' } })
    await api.put('/users/{id}', { path: { id: 'u/1' }, ifMatch: u.etag, body: { username: 'a', roles: ['viewer'] } })
    expect(sent(0).url).toBe('/api/v1/users/u%2F1')
    expect(sent(1)).toMatchObject({ method: 'PUT', headers: { 'If-Match': '"v1"' } })
  })
})

it('builds addresses', () => {
  expect(apiURL('/x', { a: 1, b: '', c: undefined, d: 'x y', e: false })).toBe('/api/v1/x?a=1&d=x+y&e=false')
  expect(() => expand('/users/{id}', {})).toThrow(/no value/)
})

it('words errors for people', () => {
  expect(errorMessage(new ApiError(429, 'rate_limited', 'Too many attempts.', { retryAfter: 12 }))).toBe('Too many attempts. Try again in 12 s.')
  expect(errorMessage(new ApiError(500, 'internal', 'It broke.', { requestId: 'r9' }))).toBe('It broke. (request r9)')
  expect(errorMessage(new Error('x'))).toBe('Something went wrong. Try again.')
})

describe('requests while the session cookie may change', () => {
  it('wait until a change to /auth is answered', async () => {
    const order: string[] = []
    let answer!: () => void
    vi.stubGlobal(
      'fetch',
      vi.fn((url: string, init: RequestInit) => {
        order.push(`${init.method} ${url}`)
        if (url.endsWith('/auth/2fa/confirm')) return new Promise<Response>((r) => (answer = () => r(new Response('{}', { status: 200 }))))
        return Promise.resolve(new Response('{}', { status: 200 }))
      }),
    )
    const confirm = request('/auth/2fa/confirm', { method: 'POST', body: {} })
    const me = request('/auth/me')
    await new Promise((r) => setTimeout(r, 10))
    expect(order).toEqual(['POST /api/v1/auth/2fa/confirm'])
    answer()
    await Promise.all([confirm, me])
    expect(order).toEqual(['POST /api/v1/auth/2fa/confirm', 'GET /api/v1/auth/me'])
    vi.unstubAllGlobals()
  })
})

/**
 * Compile-time checks of request bodies. tsc type-checks this function; it is
 * never called, so none of these calls is sent.
 */
function requestBodyTypes(): void {
  // A GET has no request body, so no body may be passed.
  expectTypeOf<BodyOf<'/settings/google/clients', 'get'>>().toBeNever()
  // @ts-expect-error a GET takes no body
  void api.get('/settings/google/clients', { body: { name: 'work' } })
  // @ts-expect-error a DELETE takes no body
  void api.delete('/accounts/{id}', { path: { id: 'a1' }, body: {} })

  // A required body must be given.
  // @ts-expect-error the body of a PUT is required
  void api.put('/users/{id}', { path: { id: 'u1' } })

  // The body of the start request is optional: omit it, or pass the client.
  void api.post('/accounts/google/start')
  void api.post('/accounts/google/start', { body: { client: 'work' } })
  // @ts-expect-error the field is called client
  void api.post('/accounts/google/start', { body: { clinet: 'work' } })
}
void requestBodyTypes
