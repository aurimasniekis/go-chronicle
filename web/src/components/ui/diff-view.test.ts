import { expect, it } from 'vitest'
import { diffRows } from './diff-view'

it('numbers both sides of a hunk', () => {
  const rows = diffRows({ old_start: 10, new_start: 12, lines: [' same', '-old', '+new', '+more', ' end', '\\ No newline at end of file'] })
  expect(rows.map((r) => [r.kind, r.old, r.new, r.text])).toEqual([
    ['same', 10, 12, 'same'],
    ['del', 11, undefined, 'old'],
    ['add', undefined, 13, 'new'],
    ['add', undefined, 14, 'more'],
    ['same', 12, 15, 'end'],
    ['note', undefined, undefined, 'No newline at end of file'],
  ])
})
