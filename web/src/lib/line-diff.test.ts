import { describe, expect, it } from 'vitest'
import { diffRows } from '@/components/ui/diff-view'
import { lineDiff } from './line-diff'

describe('lineDiff', () => {
  it('finds nothing in equal texts', () => {
    expect(lineDiff('a\nb', 'a\nb')).toEqual([])
  })

  it('numbers both sides and keeps context', () => {
    const before = ['1', '2', '3', '4', '5', '6', '7', '8', '9', '10'].join('\n')
    const after = ['1', '2', '3', '4', 'five', '6', '7', '8', '9', '10'].join('\n')
    const [h, ...rest] = lineDiff(before, after, 2)
    expect(rest).toEqual([])
    expect(h!.lines).toEqual([' 3', ' 4', '-5', '+five', ' 6', ' 7'])
    const rows = diffRows(h!)
    expect(rows.find((r) => r.kind === 'del')).toMatchObject({ old: 5 })
    expect(rows.find((r) => r.kind === 'add')).toMatchObject({ new: 5 })
    expect(rows[0]).toMatchObject({ old: 3, new: 3 })
  })

  it('splits distant changes into hunks and joins near ones', () => {
    const lines = Array.from({ length: 30 }, (_, i) => String(i + 1))
    const changed = [...lines]
    changed[1] = 'two'
    changed[27] = 'twenty-eight'
    expect(lineDiff(lines.join('\n'), changed.join('\n'), 3)).toHaveLength(2)
    changed[27] = '28'
    changed[5] = 'six'
    expect(lineDiff(lines.join('\n'), changed.join('\n'), 3)).toHaveLength(1)
  })

  it('handles added and removed text at the ends', () => {
    expect(lineDiff('', 'a\nb')[0]!.lines).toEqual(['+a', '+b'])
    expect(lineDiff('a\nb', '')[0]!.lines).toEqual(['-a', '-b'])
    const [h] = lineDiff('a\nb', 'a\nb\nc')
    expect(h).toMatchObject({ old_start: 1, new_start: 1, lines: [' a', ' b', '+c'] })
  })
})
