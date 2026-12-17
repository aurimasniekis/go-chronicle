import type { Me } from './api/auth-types'
import { apiURL } from './api/client'

/** The steps of the sign-in page; `done` means the session is complete. */
export type SignInStep = 'password' | 'code' | 'done'

export function stepFor(me: Pick<Me, 'authenticated' | 'limited'> | undefined): SignInStep {
  if (!me?.authenticated) return 'password'
  return me.limited ? 'code' : 'done'
}

/**
 * safeNext returns the local path to continue to after sign-in. Anything that
 * could leave the origin, or lead back to the sign-in page, becomes Home.
 */
export function safeNext(next: string | undefined | null): string {
  if (!next || next.length > 2048 || !/^\/(?![/\\])/.test(next)) return '/'
  // Control characters, spaces and backslashes: browsers rewrite them before they parse.
  if ([...next].some((c) => c <= ' ' || c === '\\' || c === '\x7f')) return '/'
  let url: URL
  try {
    url = new URL(next, 'http://chronicle.invalid')
  } catch {
    return '/'
  }
  if (url.origin !== 'http://chronicle.invalid' || url.pathname.startsWith('//')) return '/'
  if (/^\/(sign-in|api)(\/|$)/.test(url.pathname)) return '/'
  return url.pathname + url.search + url.hash
}

/** ssoHref starts single sign-on with a provider. */
export const ssoHref = (provider: string, next: string | undefined) => apiURL(`/auth/sso/${encodeURIComponent(provider)}/start`, { next: safeNext(next) })

const ssoErrors: Record<string, string> = {
  denied: 'Single sign-on was cancelled.',
  unavailable: 'The identity provider could not be reached. Try again later.',
  not_allowed: 'This account has no access to Chronicle. Ask an administrator.',
  rate_limited: 'Too many attempts. Wait a minute and try again.',
  linked_elsewhere: 'That account is already linked to another user.',
}

/** ssoErrorText explains the sso_error code a failed single sign-on returns with. */
export function ssoErrorText(code: string | undefined): string | undefined {
  return code ? (ssoErrors[code] ?? 'Single sign-on failed. Try again.') : undefined
}
