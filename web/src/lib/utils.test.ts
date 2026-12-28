import { expect, it } from 'vitest'
import { actionFrom, calendarIdFrom, cn } from './utils'

it('keeps the type scale next to text colours', () => {
  expect(cn('text-meta text-muted')).toBe('text-meta text-muted')
  expect(cn('text-meta', 'text-micro')).toBe('text-micro')
  expect(cn('text-muted', 'text-primary')).toBe('text-primary')
})

it('takes only a calendar ID from an address', () => {
  expect(calendarIdFrom('cal_01hzy3v9q4m8n2k7d5f6g8h9j0')).toBe('cal_01hzy3v9q4m8n2k7d5f6g8h9j0')
  for (const v of ['call-000-now', 'cal_call_000_now', 'cal_1', '', 7]) expect(calendarIdFrom(v)).toBeUndefined()
})

it('takes only the name of an action from an address', () => {
  for (const v of ['user.update', 'mfa.recovery_code_used', 'user', 'user.']) expect(actionFrom(v)).toBe(v)
  for (const v of ['call 000 now', 'Call.now', 'call-000-now', 'a'.repeat(65), '', 7]) expect(actionFrom(v)).toBeUndefined()
})
