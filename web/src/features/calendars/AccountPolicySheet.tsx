import * as React from 'react'
import { Button } from '@/components/ui/button'
import { Notice } from '@/components/ui/notice'
import { Sheet, SheetContent } from '@/components/ui/sheet'
import { useQueryClient } from '@tanstack/react-query'
import { ApiError, api, errorMessage } from '@/lib/api/client'
import type { Account, Calendar } from '@/lib/api/types'
import { useAppMutation } from '@/lib/mutation'
import { ChangedNotice, useVersionedDraft } from '@/lib/versioned-draft'
import { PolicyFields, type PolicyValue } from './PolicyFields'

const copy = (a: Account): PolicyValue => ({ policy: a.policy, restrictions: { ...a.restrictions, hidden_fields: [...(a.restrictions.hidden_fields ?? [])] } })

/**
 * AccountPolicySheet edits the MCP policy of an account: what clients may do
 * with each of its calendars that does not set its own, those found later
 * included.
 */
export function AccountPolicySheet({ account: a, calendars, readOnly, onClose }: { account: Account; calendars: Calendar[]; readOnly: boolean; onClose: () => void }) {
  const qc = useQueryClient()
  // The values and the version they started from are frozen together when the person first changes something.
  const { values: draft, edit, outdated, change, discard } = useVersionedDraft({ etag: a.etag ?? '', values: copy(a) })
  const [formError, setFormError] = React.useState<string>()
  const dirty = !!edit
  const own = calendars.filter((c) => c.policy_source === 'calendar' && !c.removed)
  const save = useAppMutation({
    mutationFn: ({ values, etag }: { values: PolicyValue; etag: string }) => api.put('/accounts/{id}/policy', { path: { id: a.id }, ifMatch: etag, body: values }),
    invalidate: [['accounts'], ['calendars'], ['mcp-clients']],
    silentErrors: true,
    success: `The MCP policy of ${a.name} was saved.`,
    onSuccess: onClose,
  })
  const submit = async () => {
    if (!edit) return
    setFormError(undefined)
    try {
      await save.mutateAsync({ values: draft, etag: edit.etag })
    } catch (e) {
      if (e instanceof ApiError && e.status === 412) {
        setFormError('Someone else changed this account after you opened it. Reload to see their version, then make your change again.')
        void qc.invalidateQueries({ queryKey: ['accounts'] })
      } else setFormError(errorMessage(e))
    }
  }
  const reload = () => {
    discard()
    setFormError(undefined)
    void qc.invalidateQueries({ queryKey: ['accounts'] })
  }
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
              <Button variant="primary" disabled={!dirty || outdated || save.isPending} onClick={() => void submit()}>
                {save.isPending ? 'Saving…' : 'Save'}
              </Button>
            </>
          )
        }
      >
        <div className="flex flex-col gap-6">
          {outdated && <ChangedNotice noun="account" onReload={reload} />}
          {formError && <Notice tone="danger">{formError}</Notice>}
          {own.length > 0 && (
            <Notice>
              {own.length === 1 ? `${own[0]!.name} sets its own policy` : `${own.length} calendars set their own policy`} and {own.length === 1 ? 'is' : 'are'} not affected:{' '}
              {own.map((c) => c.name).join(', ')}.
            </Notice>
          )}
          <PolicyFields value={draft} onChange={(v) => change(() => v)} disabled={readOnly} description="What MCP clients may see and do with the account’s calendars. A client also needs a grant of the account or of the calendar." />
        </div>
      </SheetContent>
    </Sheet>
  )
}
