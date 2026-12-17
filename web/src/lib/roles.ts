/** Roles from weakest to strongest; each includes the ones before it (internal/identity/permissions.go). */
export const ROLES = [
  { id: 'viewer', label: 'Viewer', description: 'Sees calendars, events (private ones as busy) and proposals' },
  { id: 'reviewer', label: 'Reviewer', description: 'Also approves and rejects proposals, and sees private events' },
  { id: 'manager', label: 'Manager', description: 'Also connects accounts, sets policies, MCP clients and publishing' },
  { id: 'admin', label: 'Administrator', description: 'Everything, including users and settings' },
] as const

export type Role = (typeof ROLES)[number]['id']

/** strongestRole names the role that decides what a user may do. */
export function strongestRole(roles: readonly string[] | null | undefined): Role | undefined {
  return ROLES.findLast((r) => roles?.includes(r.id))?.id
}

export const roleLabel = (id: string | undefined) => ROLES.find((r) => r.id === id)?.label ?? id ?? 'No role'
