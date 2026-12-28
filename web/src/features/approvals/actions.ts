import { useMutationState, useQueryClient } from '@tanstack/react-query'
import { announce } from '@/lib/announce'
import { ApiError, api, errorMessage, type Versioned } from '@/lib/api/client'
import type { Proposal, ProposalPatch } from '@/lib/api/types'
import { useAppMutation } from '@/lib/mutation'
import { proposalQuery } from './queries'

export type Decision = { kind: 'approve'; note?: string } | { kind: 'edit'; patch: ProposalPatch; note?: string } | { kind: 'reject'; reason?: string } | { kind: 'retry' } | { kind: 'withdraw' }

/** outcome tells what became of a decided proposal: the server answers with its new state. */
function outcome(p: Proposal, d: Decision): [string, 'success' | 'error' | 'info'] {
  const n = `#${p.number}`
  if (d.kind === 'reject') return [`${n} was rejected.`, 'success']
  if (d.kind === 'withdraw') {
    if (p.status === 'withdrawn') return [`${n} was withdrawn and is not written.`, 'success']
    if (p.status === 'failed') return [`${n} was withdrawn, but an earlier attempt may have reached the calendar: ${p.last_error}.`, 'error']
  }
  switch (p.status) {
    case 'applied':
      return [`${n} was applied to ${p.calendar}.`, 'success']
    case 'applying':
    case 'approved':
      // What it waits for reads on as a sentence: "waits until …".
      return [`${n} was approved and ${p.waiting ? p.last_error : 'is being applied'}.`, 'info']
    case 'stale':
      return [`${n} is stale: the event changed after it was proposed, so nothing was applied.`, 'error']
    case 'failed':
      return [`${n} could not be applied: ${p.last_error || 'the provider refused it'}.`, 'error']
    default:
      return [`${n} is now ${p.status}.`, 'info']
  }
}

const DECISION = ['decide-proposal']

/**
 * useSentDecisions tells what became of the decisions this person sent, also
 * from a page that was left meanwhile.
 */
export function useSentDecisions() {
  return useMutationState({
    filters: { mutationKey: DECISION },
    select: (m) => ({ id: (m.state.variables as { p: Proposal }).p.id, status: m.state.status }),
  })
}

/**
 * useDecision approves, edits, rejects, retries or withdraws a proposal. Each names the
 * version that was shown, so a proposal that changed meanwhile is refused
 * and shown again as it is now.
 */
export function useDecision() {
  const qc = useQueryClient()
  const m = useAppMutation({
    mutationKey: DECISION,
    mutationFn: async ({ p, etag, d }: { p: Proposal; etag: string; d: Decision }): Promise<Versioned<Proposal>> => {
      const path = { id: p.id }
      switch (d.kind) {
        case 'approve':
          return api.postVersioned('/proposals/{id}/approve', { path, body: { note: d.note || undefined }, ifMatch: etag })
        case 'edit':
          return api.postVersioned('/proposals/{id}/edit-approve', { path, body: { patch: d.patch, note: d.note || undefined }, ifMatch: etag })
        case 'reject':
          return api.postVersioned('/proposals/{id}/reject', { path, body: { reason: d.reason || undefined }, ifMatch: etag })
        case 'retry':
          return api.postVersioned('/proposals/{id}/retry', { path, ifMatch: etag })
        case 'withdraw':
          return api.postVersioned('/proposals/{id}/withdraw', { path, ifMatch: etag })
      }
    },
    invalidate: [['proposals'], ['events']],
    silentErrors: true,
    onSuccess: (v, { d }) => {
      qc.setQueryData(proposalQuery(v.data.id).queryKey, v)
      const [text, tone] = outcome(v.data, d)
      announce(text, tone)
    },
  })

  const decide = async (p: Proposal, etag: string, d: Decision): Promise<boolean> => {
    try {
      await m.mutateAsync({ p, etag, d })
      return true
    } catch (e) {
      if (e instanceof ApiError && (e.status === 412 || e.status === 409)) {
        announce(`#${p.number} changed meanwhile. It is shown as it is now; decide again.`, 'error')
        void qc.invalidateQueries({ queryKey: ['proposals'] })
      } else announce(errorMessage(e), 'error')
      return false
    }
  }
  return { decide, pending: m.isPending }
}
