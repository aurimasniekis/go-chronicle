import { describe, expect, it } from 'vitest'
import type { Calendar } from '@/lib/api/types'
import { changesCalendars, effectiveAccess, toolLabel } from './access'

const cal = (o: Partial<Calendar> & { write?: boolean } = {}) =>
  ({ sync_enabled: true, account_active: true, removed: false, policy: 'approval_required', capabilities: { write: o.write ?? true }, ...o }) as Calendar

describe('effectiveAccess', () => {
  it('takes the lower of policy and grant', () => {
    expect(effectiveAccess(cal(), 'write')).toBe('approval_required')
    expect(effectiveAccess(cal(), 'read')).toBe('read_only')
    expect(effectiveAccess(cal({ policy: 'availability_only' }), 'read')).toBe('availability_only')
    expect(effectiveAccess(cal({ policy: 'auto_approve' }), 'propose')).toBe('approval_required')
  })

  it('reads only what Chronicle cannot write', () => {
    expect(effectiveAccess(cal({ policy: 'auto_approve', write: false }), 'write')).toBe('read_only')
  })

  it('hides inactive calendars and missing grants', () => {
    expect(effectiveAccess(cal({ sync_enabled: false }), 'write')).toBe('hidden')
    expect(effectiveAccess(cal({ removed: true }), 'read')).toBe('hidden')
    expect(effectiveAccess(cal(), 'none')).toBe('hidden')
  })
})

it('sorts and names tools', () => {
  expect(changesCalendars('create_event')).toBe(true)
  expect(changesCalendars('list_events')).toBe(false)
  expect(toolLabel('find_free_slots')).toBe('Find free slots')
})
