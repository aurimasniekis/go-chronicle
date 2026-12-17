import { redirect } from '@tanstack/react-router'
import type { QueryClient } from '@tanstack/react-query'
import { can, sessionQuery, type Permission } from './session'

/**
 * requirePermission is a route guard: `beforeLoad: requirePermission('audit:read')`.
 * Who may not see the page is taken to Home; the server refuses the data anyway.
 */
export const requirePermission =
  (p: Permission) =>
  async ({ context }: { context: { queryClient: QueryClient } }) => {
    if (!can(await context.queryClient.ensureQueryData(sessionQuery), p)) throw redirect({ to: '/' })
  }
