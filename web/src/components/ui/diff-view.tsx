import { cn } from '@/lib/utils'

/** One part of a change; lines start with '+', '-' or ' ' (internal/event Hunk). */
export interface DiffHunk {
  old_start: number
  new_start: number
  lines: string[]
}

type Row = { kind: 'add' | 'del' | 'same' | 'note'; old?: number; new?: number; text: string }

/** diffRows numbers the lines of a hunk on both sides. */
export function diffRows(h: DiffHunk): Row[] {
  let o = h.old_start
  let n = h.new_start
  return h.lines.map((l) => {
    const text = l.slice(1)
    if (l.startsWith('+')) return { kind: 'add', new: n++, text }
    if (l.startsWith('-')) return { kind: 'del', old: o++, text }
    if (l.startsWith('\\')) return { kind: 'note', text: l.slice(2) } // "\ No newline at end of file"
    return { kind: 'same', old: o++, new: n++, text }
  })
}

const rowClass = { add: 'bg-diff-add', del: 'bg-diff-del', same: '', note: 'text-muted italic' }
const marks = { add: ['+', 'text-diff-add-mark', 'added'], del: ['−', 'text-diff-del-mark', 'removed'], same: ['', '', ''], note: ['', '', ''] } as const

/** DiffView shows a unified diff with line numbers. Long lines scroll inside it. */
export function DiffView({ hunks, className, label = 'Changes' }: { hunks: DiffHunk[]; className?: string; label?: string }) {
  if (hunks.length === 0) return <p className="px-3 py-2 text-[13px] text-muted">No changed lines.</p>
  return (
    // eslint-disable-next-line jsx-a11y/no-noninteractive-tabindex -- a scrolling region has to be reachable by keyboard
    <div role="region" aria-label={label} tabIndex={0} className={cn('overflow-x-auto font-mono text-[12.5px] leading-5', className)}>
      <table className="w-full border-collapse">
        {hunks.map((h, i) => (
          <tbody key={i} className={cn(i > 0 && 'border-t-4 border-double border-default')}>
            {diffRows(h).map((r, j) => {
              const [mark, colour, name] = marks[r.kind]
              return (
                <tr key={j} className={rowClass[r.kind]}>
                  <td className="w-px pr-2 pl-3 text-right text-micro leading-5 text-muted tabular select-none">{r.old}</td>
                  <td className="w-px pr-2 pl-1 text-right text-micro leading-5 text-muted tabular select-none">{r.new}</td>
                  <td className={cn('w-px pr-2 select-none', colour)}>
                    <span aria-hidden="true">{mark}</span>
                    {name && <span className="sr-only">{name}</span>}
                  </td>
                  <td className="pr-3 whitespace-pre text-primary">{r.text || ' '}</td>
                </tr>
              )
            })}
          </tbody>
        ))}
      </table>
    </div>
  )
}
