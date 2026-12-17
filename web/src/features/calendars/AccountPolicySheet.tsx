import * as React from 'react'
import { Button } from '@/components/ui/button'
import { Notice } from '@/components/ui/notice'
import { Sheet, SheetContent } from '@/components/ui/sheet'
import { ApiError, api, errorMessage } from '@/lib/api/client'
import type { Account, Calendar } from '@/lib/api/types'
import { useAppMutation } from '@/lib/mutation'
import { PolicyFields, type PolicyValue } from './PolicyFields'

const copy = (a: Account): PolicyValue => ({ policy: a.policy, restrictions: { ...a.restrictions, hidden_fields: [...(a.restrictions.hidden_fields ?? [])] } })

/**
 * AccountPolicySheet edits the MCP policy of an account: what clients may do
 * with each of its calendars that does not set its own, those found later
 * included.
 */
export function AccountPolicySheet({ account: a, calendars, readOnly, onClose }: { account: Account; calendars: Calendar[]; readOnly: boolean; onClose: () => void }) {
  const [draft, setDraft] = React.useState(() => copy(a))
  const dirty = JSON.stringify(draft) !== JSON.stringify(copy(a))
  const own = calendars.filter((c) => c.policy_source === 'calendar' && !c.removed)
  const save = useAppMutation({
    mutationFn: () => api.put('/accounts/{id}/policy', { path: { id: a.id }, ifMatch: a.etag, body: draft }),
    invalidate: [['accounts'], ['calendars'], ['mcp-clients']],
    silentErrors: true,
    success: `The MCP policy of ${a.name} was saved.`,
    onSuccess: onClose,
  })
  const e = save.error
  const error = !e
    ? undefined
    : e instanceof ApiError && e.status === 412
      ? 'Someone else changed this account after you opened it. Close and open it again to see their version.'
      : errorMessage(e)
  return (
    <Sheet open onOpenChange={(o) => !o && onClose()}>
      <SheetContent
        width={540}
        title={`MCP policy of ${a.name}`}
        description="Applies to every calendar of the account that does not set its own, including calendars the account gets later."
        footer={
          !readOnly && (
            <>
              {dirty && <span className="mr-auto hidden text-[13px] text-secondary sm:inline">Unsaved changes</span>}
              <Button onClick={onClose}>Cancel</Button>
              <Button variant="primary" disabled={!dirty || save.isPending} onClick={() => save.mutate()}>
                {save.isPending ? 'Saving…' : 'Save'}
              </Button>
            </>
          )
        }
      >
        <div className="flex flex-col gap-6">
          {error && <Notice tone="danger">{error}</Notice>}
          {own.length > 0 && (
            <Notice>
              {own.length === 1 ? `${own[0]!.name} sets its own policy` : `${own.length} calendars set their own policy`} and {own.length === 1 ? 'is' : 'are'} not affected:{' '}
              {own.map((c) => c.name).join(', ')}.
            </Notice>
          )}
          <PolicyFields value={draft} onChange={setDraft} disabled={readOnly} description="What MCP clients may see and do with the account’s calendars. A client also needs a grant of the account or of the calendar." />
        </div>
      </SheetContent>
    </Sheet>
  )
}
