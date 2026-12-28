import * as React from 'react'
import { Button } from '@/components/ui/button'
import { Notice } from '@/components/ui/notice'

/** The values a form edits, as one version of a record has them. */
export interface Version<T> {
  etag: string
  values: T
}

const sorted = (_: string, v: unknown) => (v && typeof v === 'object' && !Array.isArray(v) ? Object.fromEntries(Object.entries(v).sort(([a], [b]) => a.localeCompare(b))) : v)
const same = (a: unknown, b: unknown) => JSON.stringify(a, sorted) === JSON.stringify(b, sorted)

/**
 * useVersionedDraft holds what a form changed together with the version those
 * changes started from, which is what a save must name. While nothing is
 * changed, the form shows the current version.
 */
export function useVersionedDraft<T>(current: Version<T>) {
  const [edit, setEdit] = React.useState<{ etag: string; initial: T; draft: T }>()
  return {
    values: edit?.draft ?? current.values,
    initial: edit?.initial ?? current.values,
    /** The unsaved changes, if any. */
    edit,
    /** A newer version arrived than the changes started from. */
    outdated: !!edit && edit.etag !== current.etag,
    change: (next: (v: T) => T) =>
      setEdit((e) => {
        const from = e ?? { etag: current.etag, initial: current.values, draft: current.values }
        const draft = next(from.draft)
        // A choice taken back, or set to what the record has now, is no change.
        return same(draft, from.initial) || same(draft, current.values) ? undefined : { ...from, draft }
      }),
    discard: () => setEdit(undefined),
    /** `sent` was saved as `version`: what was changed meanwhile now starts from that. */
    saved: (version: Version<T>, sent: T) => setEdit((e) => (!e || same(e.draft, sent) ? undefined : { etag: version.etag, initial: version.values, draft: e.draft })),
  }
}

/** ChangedNotice says why the changes of a form cannot be saved, and what to do. */
export function ChangedNotice({ noun, onReload }: { noun: string; onReload: () => void }) {
  return (
    <Notice tone="danger" className="flex flex-wrap items-center justify-between gap-3">
      <span>This {noun} changed after you started editing, so saving is refused. Reload to see the new version, then make your change again.</span>
      <Button size="sm" onClick={onReload}>
        Reload
      </Button>
    </Notice>
  )
}
