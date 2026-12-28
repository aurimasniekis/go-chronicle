import { expect, it } from 'vitest'
import { cn, idFrom } from './utils'

it('keeps the type scale next to text colours', () => {
  expect(cn('text-meta text-muted')).toBe('text-meta text-muted')
  expect(cn('text-meta', 'text-micro')).toBe('text-micro')
  expect(cn('text-muted', 'text-primary')).toBe('text-primary')
})

it('takes only the shape of an ID from an address', () => {
  expect(idFrom('cal_01ABC-x')).toBe('cal_01ABC-x')
  for (const v of ['call 000 now', 'x'.repeat(65), '', 7]) expect(idFrom(v)).toBeUndefined()
})
