import type { Calendar } from '@/lib/api/types'
import { POLICIES, type Policy } from '@/features/calendars/policy'
import type { McpGrantInput } from './queries'

export type Access = McpGrantInput['access']
/** What a client may have on a calendar; `none` is no grant at all. */
export type GrantChoice = Access | 'none'

export const ACCESS: { value: GrantChoice; label: string; description: string }[] = [
  { value: 'none', label: 'None', description: 'The client does not see the calendar.' },
  { value: 'availability', label: 'Availability', description: 'Busy and free times only.' },
  { value: 'read', label: 'Read', description: 'Events with their details.' },
  { value: 'propose', label: 'Propose', description: 'Changes wait for approval.' },
  { value: 'write', label: 'Write', description: 'Changes apply when the policy auto-approves.' },
]

/** The most a grant allows, on the scale of calendar policies (internal/policy Grant.Ceiling). */
const CEILING: Record<GrantChoice, Policy> = {
  none: 'hidden',
  availability: 'availability_only',
  read: 'read_only',
  propose: 'approval_required',
  write: 'auto_approve',
}

/** ceilingOf is the most a grant allows, before the calendar's own limits. */
export const ceilingOf = (choice: GrantChoice): Policy => CEILING[choice]

const rank = (p: Policy) => POLICIES.findIndex((x) => x.value === p)
const min = (a: Policy, b: Policy) => (rank(a) <= rank(b) ? a : b)

/**
 * effectiveAccess is what a client may do with a calendar: the lower of the
 * calendar's policy and the grant, read-only when Chronicle may not write to
 * the calendar, and nothing when the calendar is not active. The server
 * decides (internal/policy Effective); this shows the result of a change
 * before it is saved.
 */
export function effectiveAccess(cal: Calendar, choice: GrantChoice): Policy {
  const active = cal.sync_enabled && cal.account_active && !cal.removed
  if (!active || choice === 'none') return 'hidden'
  const a = min(cal.policy, CEILING[choice])
  return cal.capabilities.write ? a : min(a, 'read_only')
}

/** Tools that change calendars, as opposed to those that read them. */
export const changesCalendars = (tool: string) => /^(create|update|delete|move|respond|withdraw)_/.test(tool)

/** toolLabel writes a tool's name for people: list_events is "List events". */
export const toolLabel = (tool: string) => tool.charAt(0).toUpperCase() + tool.slice(1).replaceAll('_', ' ')
