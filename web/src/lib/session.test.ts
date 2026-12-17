import { expect, it } from 'vitest'
import type { Me, PermissionGrant } from './api/auth-types'
import { can } from './session'
import { strongestRole } from './roles'

const me = (permissions: PermissionGrant[], limited = false) => ({ authenticated: true, limited, permissions }) as Me

it('understands permissions and wildcards', () => {
  expect(can(undefined, 'calendars:read')).toBe(false)
  expect(can(me([{ object: 'calendars', action: 'read' }]), 'calendars:read')).toBe(true)
  expect(can(me([{ object: 'calendars', action: 'read' }]), 'calendars:manage')).toBe(false)
  expect(can(me([{ object: 'calendars', action: '*' }]), 'calendars:manage')).toBe(true)
  expect(can(me([{ object: '*', action: '*' }]), 'users:manage')).toBe(true)
  expect(can(me([{ object: '*', action: '*' }], true), 'users:manage')).toBe(false)
})

it('names the strongest role', () => {
  expect(strongestRole(['viewer', 'manager', 'reviewer'])).toBe('manager')
  expect(strongestRole([])).toBeUndefined()
})
