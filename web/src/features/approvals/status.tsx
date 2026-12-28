import { ArrowRightLeft, CalendarPlus, MessageSquareReply, PencilLine, Trash2 } from 'lucide-react'
import type { LucideIcon } from 'lucide-react'
import { Badge } from '@/components/ui/badge'
import type { ProposalOperation, ProposalStatus } from '@/lib/api/types'

type Tone = 'neutral' | 'accent' | 'warning' | 'success' | 'danger' | 'mcp'

export const OPERATIONS: Record<ProposalOperation, { label: string; verb: string; icon: LucideIcon; tone: Tone }> = {
  create: { label: 'Create', verb: 'create', icon: CalendarPlus, tone: 'success' },
  update: { label: 'Update', verb: 'change', icon: PencilLine, tone: 'accent' },
  delete: { label: 'Delete', verb: 'delete', icon: Trash2, tone: 'danger' },
  move: { label: 'Move', verb: 'move', icon: ArrowRightLeft, tone: 'warning' },
  respond: { label: 'Respond', verb: 'answer', icon: MessageSquareReply, tone: 'neutral' },
}

export function OperationBadge({ op }: { op: ProposalOperation }) {
  const o = OPERATIONS[op] ?? OPERATIONS.update
  return (
    <Badge tone={o.tone}>
      <o.icon aria-hidden="true" /> {o.label}
    </Badge>
  )
}

export const STATUSES: Record<ProposalStatus, { label: string; tone: Tone; description: string }> = {
  pending: { label: 'Pending', tone: 'mcp', description: 'Waiting for a decision.' },
  approved: { label: 'Approved', tone: 'accent', description: 'Approved; about to be applied.' },
  applying: { label: 'Applying', tone: 'accent', description: 'Being written to the calendar.' },
  applied: { label: 'Applied', tone: 'success', description: 'The change is in the calendar.' },
  rejected: { label: 'Rejected', tone: 'neutral', description: 'Turned down.' },
  withdrawn: { label: 'Withdrawn', tone: 'neutral', description: 'The client or a reviewer took it back, or it was stopped before it was written.' },
  expired: { label: 'Expired', tone: 'neutral', description: 'Nobody decided in time.' },
  stale: { label: 'Stale', tone: 'warning', description: 'The event changed after the proposal was made, so it was not applied.' },
  failed: { label: 'Failed', tone: 'danger', description: 'The provider refused the change.' },
}

export function StatusBadge({ status }: { status: ProposalStatus }) {
  const s = STATUSES[status] ?? { label: status, tone: 'neutral' as Tone }
  return <Badge tone={s.tone}>{s.label}</Badge>
}

/** The filters of the queue, with the states each shows. */
export const FILTERS = [
  { id: 'pending', label: 'Pending', status: ['pending'] },
  { id: 'applied', label: 'Applied', status: ['approved', 'applying', 'applied'] },
  { id: 'rejected', label: 'Rejected', status: ['rejected', 'withdrawn', 'expired'] },
  { id: 'failed', label: 'Failed', status: ['failed', 'stale'] },
  { id: 'all', label: 'All', status: [] },
] as const satisfies readonly { id: string; label: string; status: readonly ProposalStatus[] }[]

export type FilterId = (typeof FILTERS)[number]['id']
