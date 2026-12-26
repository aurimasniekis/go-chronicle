import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { render, screen } from '@testing-library/react'
import { describe, expect, it } from 'vitest'
import type { User } from '@/lib/api/types'
import { UserDialog } from './UserDialog'

const user = (more: Partial<User>) => ({ id: 'u1', username: 'alice', display_name: 'Alice Example', roles: ['operator'], disabled: false, created_at: '2026-03-04T12:00:00Z', ...more }) as User

// The users table hides these three in narrower windows, so the dialog has to show them.
describe('UserDialog', () => {
  it.each([
    { self: false, has_password: true, two_factor_enabled: true, signIn: 'Password', twoFactor: 'On' },
    { self: true, has_password: false, two_factor_enabled: false, signIn: 'Single sign-on only', twoFactor: 'Off' },
  ])('shows sign-in, two-factor and the created date (own account: $self)', ({ self, signIn, twoFactor, ...more }) => {
    render(
      <QueryClientProvider client={new QueryClient()}>
        <UserDialog user={{ data: user(more), etag: '"1"' }} self={self} onClose={() => {}} />
      </QueryClientProvider>,
    )
    for (const [label, value] of [['Sign-in', signIn], ['Two-factor', twoFactor], ['Created', '4 Mar 2026']]) {
      expect(screen.getByText(label!, { selector: 'dt' }).nextElementSibling).toHaveTextContent(value!)
    }
  })
})
