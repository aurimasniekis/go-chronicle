import type { paths } from './schema.gen'

/**
 * The API client. `api` is typed from api/openapi.yaml:
 *
 *   const { items } = await api.get('/users')
 *   await api.post('/users', { body: { username, roles } })
 *   await api.put('/users/{id}', { path: { id }, body, ifMatch: etag })
 *
 * The sign-in endpoints are not part of that document; use `request` with the
 * types in auth-types.ts. Both send the CSRF token, turn problem+json into
 * ApiError, and renew a stale token once.
 */

export const API_PREFIX = '/api/v1'

export interface FieldError {
  field: string
  message: string
}

interface Problem {
  title?: string
  detail?: string
  status?: number
  code?: string
  errors?: FieldError[] | null
}

export class ApiError extends Error {
  readonly status: number
  /** Stable machine-readable code, such as `validation_failed`; `network_error` when there was no answer. */
  readonly code: string
  readonly fields: FieldError[]
  readonly requestId?: string
  /** Seconds to wait, from Retry-After. */
  readonly retryAfter?: number

  constructor(status: number, code: string, message: string, o: { fields?: FieldError[] | null; requestId?: string; retryAfter?: number } = {}) {
    super(message)
    this.name = 'ApiError'
    this.status = status
    this.code = code
    this.fields = o.fields ?? []
    this.requestId = o.requestId
    this.retryAfter = o.retryAfter
  }

  /** The first message per body field, for showing next to the inputs. */
  fieldErrors(): Record<string, string> {
    const out: Record<string, string> = {}
    for (const f of this.fields) out[f.field.replace(/^body\./, '')] ??= f.message
    return out
  }
}

/** errorMessage is what to tell the user, with the request ID for finding it in the server's log. */
export function errorMessage(e: unknown): string {
  if (!(e instanceof ApiError)) return 'Something went wrong. Try again.'
  const wait = e.retryAfter ? ` Try again in ${e.retryAfter} s.` : ''
  return e.message + wait + (e.requestId && e.status >= 500 ? ` (request ${e.requestId})` : '')
}

let csrf = ''
export const setCSRFToken = (t: string | undefined) => void (csrf = t ?? '')

type QueryValue = string | number | boolean | null | undefined
export interface RequestOptions {
  method?: string
  body?: unknown
  query?: Record<string, QueryValue>
  ifMatch?: string
  signal?: AbortSignal
}

/** apiURL builds a URL of the API, leaving out empty query values. */
export function apiURL(path: string, query: Record<string, QueryValue> = {}): string {
  const q = new URLSearchParams()
  for (const [k, v] of Object.entries(query)) if (v !== undefined && v !== null && v !== '') q.set(k, String(v))
  const s = q.toString()
  return API_PREFIX + path + (s ? `?${s}` : '')
}

/**
 * Changes to /auth may replace the session cookie (sign-in, a second factor,
 * a new password). A request that goes out meanwhile carries the old cookie,
 * and the server answers it by deleting the cookie, which signs the user out.
 * So every other request waits until those are answered.
 */
let rotation: Promise<unknown> = Promise.resolve()
const mayRotate = (path: string, method: string) => method !== 'GET' && path.startsWith('/auth/')

async function send(path: string, o: RequestOptions): Promise<Response> {
  const method = o.method ?? 'GET'
  if (mayRotate(path, method)) {
    const res = sendNow(path, method, o)
    rotation = Promise.all([rotation, res.catch(() => undefined)])
    return res
  }
  await rotation
  return sendNow(path, method, o)
}

async function sendNow(path: string, method: string, o: RequestOptions): Promise<Response> {
  const headers: Record<string, string> = { Accept: 'application/json' }
  if (o.body !== undefined) headers['Content-Type'] = 'application/json'
  if (method !== 'GET' && csrf) headers['X-CSRF-Token'] = csrf
  if (o.ifMatch) headers['If-Match'] = o.ifMatch
  try {
    return await fetch(apiURL(path, o.query), {
      method,
      headers,
      credentials: 'same-origin',
      signal: o.signal,
      body: o.body === undefined ? undefined : JSON.stringify(o.body),
    })
  } catch (e) {
    if ((e as Error).name === 'AbortError') throw e
    throw new ApiError(0, 'network_error', 'Chronicle could not be reached. Check that the server is running.')
  }
}

async function problem(res: Response): Promise<ApiError> {
  const text = await res.text()
  let p: Problem = {}
  try {
    p = JSON.parse(text) as Problem
  } catch {
    // A proxy in front of Chronicle may answer with something else.
  }
  return new ApiError(res.status, p.code ?? 'error', p.detail || p.title || `The request failed (HTTP ${res.status}).`, {
    fields: p.errors,
    requestId: res.headers.get('X-Request-ID') ?? undefined,
    retryAfter: Number(res.headers.get('Retry-After')) || undefined,
  })
}

/** requestRaw returns the successful response, for downloads and headers. */
export async function requestRaw(path: string, o: RequestOptions = {}): Promise<Response> {
  let res = await send(path, o)
  if (res.ok) return res
  let err = await problem(res)
  if (err.code === 'csrf_failed') {
    // Another tab rotated the session; take its token and try once more.
    const me = await send('/auth/me', {})
    setCSRFToken(((await me.json()) as { csrf_token?: string }).csrf_token)
    res = await send(path, o)
    if (res.ok) return res
    err = await problem(res)
  }
  throw err
}

async function decode<T>(res: Response): Promise<T> {
  if (res.status === 204) return undefined as T
  const text = await res.text()
  return (text ? JSON.parse(text) : undefined) as T
}

export async function request<T>(path: string, o: RequestOptions = {}): Promise<T> {
  return decode<T>(await requestRaw(path, o))
}

// ---- Typed by the OpenAPI document ---------------------------------------------

type Method = 'get' | 'post' | 'put' | 'patch' | 'delete'
type PathsWith<M extends Method> = { [P in keyof paths]: paths[P][M] extends { responses: unknown } ? P : never }[keyof paths]
type Op<P extends keyof paths, M extends Method> = NonNullable<paths[P][M]>

type JSONOf<C> = C extends { content: { 'application/json': infer T } } ? T : undefined
type OkStatus = 200 | 201 | 202 | 204
type Responses<O> = O extends { responses: infer R } ? R : never
export type ResponseOf<P extends keyof paths, M extends Method = 'get'> = JSONOf<Responses<Op<P, M>>[OkStatus & keyof Responses<Op<P, M>>]>
export type BodyOf<P extends keyof paths, M extends Method> = Op<P, M> extends { requestBody: { content: { 'application/json': infer B } } } ? B : never
export type QueryOf<P extends keyof paths, M extends Method = 'get'> = Op<P, M> extends { parameters: { query?: infer Q } } ? Exclude<Q, undefined> : never
type PathOf<P extends keyof paths, M extends Method> = Op<P, M> extends { parameters: { path: infer Q } } ? Q : never

type Options<P extends keyof paths, M extends Method> = { signal?: AbortSignal; ifMatch?: string } & ([PathOf<P, M>] extends [never] ? { path?: undefined } : { path: PathOf<P, M> }) &
  ([BodyOf<P, M>] extends [never] ? { body?: undefined } : { body: BodyOf<P, M> }) &
  ([QueryOf<P, M>] extends [never] ? { query?: undefined } : { query?: QueryOf<P, M> })
type Args<P extends keyof paths, M extends Method> = [PathOf<P, M>] extends [never] ? ([BodyOf<P, M>] extends [never] ? [o?: Options<P, M>] : [o: Options<P, M>]) : [o: Options<P, M>]

/** expand fills {name} in a path template. */
export function expand(template: string, values: Record<string, unknown> = {}): string {
  return template.replace(/\{([^}]+)\}/g, (_, k: string) => {
    const v = values[k]
    if (v === undefined || v === '') throw new Error(`no value for {${k}} in ${template}`)
    return encodeURIComponent(String(v))
  })
}

function raw(method: Method, template: string, o: { path?: unknown; body?: unknown; query?: unknown; ifMatch?: string; signal?: AbortSignal } = {}) {
  const { path, query, ...rest } = o
  return requestRaw(expand(template, path as Record<string, unknown>), { ...rest, query: query as Record<string, QueryValue>, method: method.toUpperCase() })
}

const call =
  <M extends Method>(method: M) =>
  async <P extends PathsWith<M>>(template: P, ...[o]: Args<P, M>): Promise<ResponseOf<P, M>> =>
    decode(await raw(method, template, o))

/** A resource with the entity tag to send as `ifMatch` with an update. */
export interface Versioned<T> {
  data: T
  etag: string
}

const callVersioned =
  <M extends Method>(method: M) =>
  async <P extends PathsWith<M>>(template: P, ...[o]: Args<P, M>): Promise<Versioned<ResponseOf<P, M>>> => {
    const res = await raw(method, template, o)
    return { etag: res.headers.get('ETag') ?? '', data: await decode<ResponseOf<P, M>>(res) }
  }

export const api = {
  get: call('get'),
  post: call('post'),
  put: call('put'),
  patch: call('patch'),
  delete: call('delete'),
  /** Like get, with the entity tag an update has to name. */
  getVersioned: callVersioned('get'),
  /** Like post and put, with the entity tag of the stored result. */
  postVersioned: callVersioned('post'),
  putVersioned: callVersioned('put'),
}

/**
 * versionTag is the entity tag the server gives a resource of this version
 * (humakit.ETag of the version number: the first 16 bytes of its SHA-256, in
 * hex), for updates of items read from a list, which carries no ETag headers.
 */
export async function versionTag(version: number): Promise<string> {
  const sum = await crypto.subtle.digest('SHA-256', new TextEncoder().encode(JSON.stringify(version)))
  const hex = [...new Uint8Array(sum).slice(0, 16)].map((b) => b.toString(16).padStart(2, '0')).join('')
  return `"${hex}"`
}
