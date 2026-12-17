import type { VariantProps } from 'class-variance-authority'
import type { badgeVariants } from '@/components/ui/badge'
import type { Calendar, Publishing, Restrictions } from '@/lib/api/types'

/** What an MCP client may do with a calendar, from nothing to everything. */
export type Policy = Calendar['policy']

export interface PolicyInfo {
  value: Policy
  label: string
  /** One line for the radio list. */
  description: string
  tone: VariantProps<typeof badgeVariants>['tone']
}

export const POLICIES: PolicyInfo[] = [
  { value: 'hidden', label: 'Hidden', description: 'MCP clients do not see the calendar at all.', tone: 'neutral' },
  { value: 'availability_only', label: 'Availability only', description: 'Clients see busy and free times, never titles or details.', tone: 'warning' },
  { value: 'read_only', label: 'Read only', description: 'Clients read events but cannot propose changes.', tone: 'accent' },
  { value: 'approval_required', label: 'Approval required', description: 'Clients propose changes; a person approves each one first.', tone: 'mcp' },
  { value: 'auto_approve', label: 'Auto-approve', description: 'Changes within the restrictions apply at once and are logged.', tone: 'success' },
]

export const policyInfo = (p: Policy): PolicyInfo => POLICIES.find((x) => x.value === p) ?? POLICIES[0]!

type Flag = { [K in keyof Restrictions]: Restrictions[K] extends boolean ? K : never }[keyof Restrictions]

/** The switches of a calendar's restrictions, in the order they are shown. */
export const RESTRICTION_FLAGS: { key: Flag; label: string; hint: string }[] = [
  { key: 'allow_create', label: 'Create events', hint: 'Add new events to this calendar.' },
  { key: 'allow_update', label: 'Change events', hint: 'Edit the time, title and details of events.' },
  { key: 'allow_delete', label: 'Delete events', hint: 'Remove or cancel events.' },
  { key: 'allow_series_changes', label: 'Change recurring series', hint: 'Edit or delete a whole series, not just one occurrence.' },
  { key: 'allow_attendee_changes', label: 'Change attendees', hint: 'Invite or remove people.' },
  { key: 'allow_invitations', label: 'Send invitations', hint: 'Let changes e-mail the attendees.' },
  { key: 'allow_responses', label: 'Answer invitations', hint: 'Accept or decline on your behalf.' },
  { key: 'allow_move_out', label: 'Move to another calendar', hint: 'Move events out of this calendar.' },
  { key: 'own_events_only', label: 'Only events the client made', hint: 'Changes are limited to events the same client created.' },
  { key: 'approve_destructive', label: 'Always approve deletions', hint: 'Deleting or cancelling needs approval even when auto-approved.' },
]

export const CONFLICT_OPTIONS: { value: Restrictions['conflicts']; label: string; hint: string }[] = [
  { value: 'warn', label: 'Warn', hint: 'Allow overlapping events, and mention the conflict.' },
  { value: 'require_approval', label: 'Require approval', hint: 'An overlapping change waits for a person.' },
  { value: 'reject', label: 'Reject', hint: 'Overlapping changes are refused.' },
]

export const HIDDEN_FIELDS = [
  { value: 'description', label: 'Description' },
  { value: 'location', label: 'Location' },
  { value: 'attendees', label: 'Attendees' },
  { value: 'conference', label: 'Conference link' },
  { value: 'organizer', label: 'Organizer' },
] as const

export const PRIVACY_LEVELS: { value: Publishing['privacy']; label: string; description: string }[] = [
  { value: 'busy', label: 'Busy', description: 'Only that a time is taken: start, end and status.' },
  { value: 'basic', label: 'Basic', description: 'Also the title and location.' },
  { value: 'full', label: 'Full', description: 'Everything, including description and attendees.' },
]

export const PUBLISHED_ACTIONS = [
  { value: 'created', label: 'Created' },
  { value: 'updated', label: 'Updated' },
  { value: 'deleted', label: 'Deleted' },
  { value: 'cancelled', label: 'Cancelled' },
  { value: 'rescheduled', label: 'Rescheduled' },
  { value: 'upcoming', label: 'Upcoming' },
  { value: 'started', label: 'Started' },
  { value: 'ended', label: 'Ended' },
] as const
