import { request, type APIRequestContext } from '@playwright/test'
import { ADMIN } from './server'

/** Admin is a signed-in API session for arranging data, as the browser would send it. */
export interface Admin {
  ctx: APIRequestContext
  call: <T = unknown>(method: string, path: string, body?: unknown, ifMatch?: string) => Promise<{ status: number; body: T; etag: string }>
  /** update reads a resource and writes it back changed, with its ETag. */
  update: <T extends object>(path: string, change: (cur: T) => unknown) => Promise<T>
}

export async function admin(baseURL: string, who: { username: string; password: string } = ADMIN): Promise<Admin> {
  const ctx = await request.newContext({ baseURL, extraHTTPHeaders: { Origin: baseURL } })
  const login = await ctx.post('/api/v1/auth/login', { data: who })
  if (!login.ok()) throw new Error(`sign-in: ${login.status()} ${await login.text()}`)
  const csrf = ((await login.json()) as { csrf_token: string }).csrf_token
  const call: Admin['call'] = async (method, path, body, ifMatch) => {
    const res = await ctx.fetch('/api/v1' + path, {
      method,
      data: body,
      headers: { 'X-CSRF-Token': csrf, ...(ifMatch ? { 'If-Match': ifMatch } : {}) },
    })
    const text = await res.text()
    return { status: res.status(), body: (text ? JSON.parse(text) : undefined) as never, etag: res.headers()['etag'] ?? '' }
  }
  const update: Admin['update'] = async (path, change) => {
    const cur = await call<never>('GET', path)
    const res = await call<never>('PUT', path, change(cur.body), cur.etag)
    if (res.status !== 200) throw new Error(`PUT ${path}: ${res.status} ${JSON.stringify(res.body)}`)
    return res.body
  }
  return { ctx, call, update }
}

/** agent calls the agent API with an MCP client token. */
export async function agent(baseURL: string, token: string) {
  const ctx = await request.newContext({ baseURL, extraHTTPHeaders: { Authorization: `Bearer ${token}` } })
  return async <T = unknown>(method: string, path: string, body?: unknown): Promise<T> => {
    const res = await ctx.fetch('/agent/v1' + path, { method, data: body })
    if (!res.ok()) throw new Error(`${method} ${path}: ${res.status()} ${await res.text()}`)
    return (await res.json()) as T
  }
}
