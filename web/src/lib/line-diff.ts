import type { DiffHunk } from '@/components/ui/diff-view'

/**
 * lineDiff compares two texts line by line and returns unified hunks with
 * `context` unchanged lines around each change. It is a plain LCS, fine for
 * documents of a few thousand lines such as task revisions.
 */
export function lineDiff(before: string, after: string, context = 3): DiffHunk[] {
  const a = before === '' ? [] : before.split('\n')
  const b = after === '' ? [] : after.split('\n')
  // lcs[i][j] is the length of the longest common run of a[i:] and b[j:].
  const lcs = Array.from({ length: a.length + 1 }, () => new Uint32Array(b.length + 1))
  for (let i = a.length - 1; i >= 0; i--) for (let j = b.length - 1; j >= 0; j--) lcs[i]![j] = a[i] === b[j] ? lcs[i + 1]![j + 1]! + 1 : Math.max(lcs[i + 1]![j]!, lcs[i]![j + 1]!)

  const ops: string[] = [] // each starts with ' ', '-' or '+'
  let i = 0
  let j = 0
  while (i < a.length || j < b.length) {
    if (i < a.length && j < b.length && a[i] === b[j]) {
      ops.push(' ' + a[i])
      i++
      j++
    } else if (i < a.length && (j === b.length || lcs[i + 1]![j]! >= lcs[i]![j + 1]!)) ops.push('-' + a[i++])
    else ops.push('+' + b[j++])
  }

  // Ranges of ops around each change, merged when they touch.
  const ranges: [number, number][] = []
  ops.forEach((op, k) => {
    if (op.startsWith(' ')) return
    const from = Math.max(0, k - context)
    const to = Math.min(ops.length, k + context + 1)
    const last = ranges.at(-1)
    if (last && from <= last[1]) last[1] = Math.max(last[1], to)
    else ranges.push([from, to])
  })

  let oldLine = 1
  let newLine = 1
  let at = 0
  return ranges.map(([from, to]) => {
    for (; at < from; at++) {
      if (!ops[at]!.startsWith('+')) oldLine++
      if (!ops[at]!.startsWith('-')) newLine++
    }
    return { old_start: oldLine, new_start: newLine, lines: ops.slice(from, to) }
  })
}
