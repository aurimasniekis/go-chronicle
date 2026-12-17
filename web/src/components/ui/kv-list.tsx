import * as React from 'react'
import { cn } from '@/lib/utils'

export interface KVItem {
  label: string
  value: React.ReactNode
  /** Monospace, for IDs, digests and versions. */
  mono?: boolean
}

/** KVList shows facts as label and value. Falsy items are left out, so conditions can stay inline. */
export function KVList({ items, className, labelWidth = '9rem' }: { items: (KVItem | false | '' | null | undefined)[]; className?: string; labelWidth?: string }) {
  return (
    <dl className={cn('grid gap-x-4 gap-y-2 text-[13px] leading-5', className)} style={{ gridTemplateColumns: `minmax(0, ${labelWidth}) minmax(0, 1fr)` }}>
      {items.map(
        (i) =>
          i && (
            <React.Fragment key={i.label}>
              <dt className="text-muted">{i.label}</dt>
              <dd className={cn('min-w-0 break-words text-primary', i.mono && 'font-mono text-[12.5px]')}>{i.value ?? '–'}</dd>
            </React.Fragment>
          ),
      )}
    </dl>
  )
}
