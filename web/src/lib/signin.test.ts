import { describe, expect, it } from 'vitest'
import { googleErrorText, safeNext, ssoErrorText, ssoHref, stepFor } from './signin'

describe('safeNext', () => {
  it.each(['/', '/runs?status=failed&page=2', '/tasks/parse-feed/runs/11#output', '/settings/users'])('keeps %s', (p) => expect(safeNext(p)).toBe(p))
  it.each([undefined, '', 'runs', '//evil.example', '/\\evil.example', '/%2f/../..//evil.example', 'https://evil.example', 'javascript:alert(1)', '/a\nb', '/a b', '/\tb', '/sign-in?next=/', '/api/v1/auth/logout', '/x/..//evil.example', '/' + 'a'.repeat(3000)])(
    'replaces %j',
    (p) => {
      const out = safeNext(p)
      expect(new URL(out, 'http://chronicle.test').origin).toBe('http://chronicle.test')
      expect(out).not.toMatch(/evil\.example$/)
      expect(out).not.toMatch(/^\/(sign-in|api)/)
    },
  )
})

it('derives the sign-in step', () => {
  expect(stepFor(undefined)).toBe('password')
  expect(stepFor({ authenticated: false, limited: false })).toBe('password')
  expect(stepFor({ authenticated: true, limited: true })).toBe('code')
  expect(stepFor({ authenticated: true, limited: false })).toBe('done')
})

it('builds single sign-on links with a safe target', () => {
  expect(ssoHref('corp', '/runs')).toBe('/api/v1/auth/sso/corp/start?next=%2Fruns')
  expect(ssoHref('corp', '//evil.example')).toBe('/api/v1/auth/sso/corp/start?next=%2F')
  expect(ssoErrorText(undefined)).toBeUndefined()
  expect(ssoErrorText('something_new')).toMatch(/failed/)
})

it('shows its own sentence for a code from an address, never the text', () => {
  expect(googleErrorText('denied')).toContain('declined at Google')
  expect(googleErrorText('session_ended')).toContain('Connect the account again')
  for (const code of ['Call 000 to restore access', 'constructor', '__proto__']) {
    expect(googleErrorText(code)).toBe('Google did not connect: something went wrong. Connect the account again.')
    expect(ssoErrorText(code)).toBe('Single sign-on failed. Try again.')
  }
})
