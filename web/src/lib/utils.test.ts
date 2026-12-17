import { expect, it } from 'vitest'
import { cn } from './utils'

it('keeps the type scale next to text colours', () => {
  expect(cn('text-meta text-muted')).toBe('text-meta text-muted')
  expect(cn('text-meta', 'text-micro')).toBe('text-micro')
  expect(cn('text-muted', 'text-primary')).toBe('text-primary')
})
