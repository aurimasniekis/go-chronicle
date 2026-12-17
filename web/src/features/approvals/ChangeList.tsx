import { ArrowRight, Minus, Plus } from 'lucide-react'
import type { DisplayPrefs } from '@/features/calendar/prefs'
import { plainText } from '@/features/calendar/text'
import type { FieldChange } from '@/lib/api/types'
import { cn } from '@/lib/utils'
import { fieldLabel, value } from './format'

/** Fields that change nothing a person needs to decide on. */
const QUIET = new Set(['status', 'uid', 'sequence'])

/** ChangeList shows what a proposal changes, field by field: before, after, and people added or removed. */
export function ChangeList({ changes, prefs, create }: { changes: FieldChange[]; prefs: DisplayPrefs; create: boolean }) {
  const shown = changes.filter((c) => !(create && QUIET.has(c.field) && c.after === 'confirmed'))
  if (shown.length === 0) return <p className="text-[13px] text-muted">No fields change.</p>
  return (
    <dl className="divide-y divide-subtle overflow-hidden rounded-md border border-subtle">
      {shown.map((c) => {
        const before = plainText(value(c.before, prefs))
        const after = plainText(value(c.after, prefs))
        const long = before.length > 60 || after.length > 60 || before.includes('\n') || after.includes('\n')
        return (
          <div key={c.field} className="grid gap-x-4 gap-y-1 px-3 py-2 sm:grid-cols-[7rem_minmax(0,1fr)]">
            <dt className="pt-0.5 text-meta text-muted">{fieldLabel(c.field)}</dt>
            <dd className="min-w-0 text-[13px] leading-5">
              {c.added?.length || c.removed?.length ? (
                <ul className="flex flex-col gap-0.5">
                  {c.added?.map((a) => (
                    <li key={`+${a}`} className="flex items-center gap-1.5 text-success-fg">
                      <Plus className="size-3 shrink-0" aria-label="Added" /> <span className="truncate">{a}</span>
                    </li>
                  ))}
                  {c.removed?.map((a) => (
                    <li key={`-${a}`} className="flex items-center gap-1.5 text-danger-fg line-through">
                      <Minus className="size-3 shrink-0" aria-label="Removed" /> <span className="truncate">{a}</span>
                    </li>
                  ))}
                </ul>
              ) : (
                <div className={cn('flex min-w-0 gap-1.5', long ? 'flex-col' : 'flex-wrap items-center')}>
                  {before && (
                    <span className="rounded-xs bg-diff-del px-1 break-words whitespace-pre-wrap text-secondary line-through decoration-diff-del-mark/60">
                      <span className="sr-only">Before: </span>
                      {before}
                    </span>
                  )}
                  {before && after && !long && <ArrowRight className="size-3 shrink-0 text-muted" aria-hidden="true" />}
                  {after ? (
                    <span className="rounded-xs bg-diff-add px-1 break-words whitespace-pre-wrap text-primary">
                      <span className="sr-only">After: </span>
                      {after}
                    </span>
                  ) : (
                    <span className="text-meta text-muted">removed</span>
                  )}
                </div>
              )}
            </dd>
          </div>
        )
      })}
    </dl>
  )
}
