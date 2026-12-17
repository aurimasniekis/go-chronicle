/**
 * Documents of the sign-in API (/auth/*, go-x auth/webapi). openapi.yaml describes only its single sign-on endpoints
 * (link, identities: see schema.gen.ts); the rest is here.
 */

/** One thing a user may do, such as tasks:write. `*` matches everything. */
export interface PermissionGrant {
  object: string
  action: string
}

export interface Me {
  authenticated: boolean
  user: { id: string; username: string; name: string } | null
  roles: string[] | null
  permissions: PermissionGrant[] | null
  two_factor_enabled: boolean
  has_password: boolean
  /** The second factor is still missing. */
  limited: boolean
  mfa_required: boolean
  csrf_token: string
  providers: { id: string; label: string }[] | null
  identities: number
}

export interface AuthSession {
  id: string
  current: boolean
  method: string
  provider?: string
  created_at: string
  last_seen_at: string
  expires_at: string
  ip?: string
  user_agent?: string
}

export interface ApiToken {
  id: string
  name: string
  hint: string
  permissions: PermissionGrant[] | null
  created_at: string
  expires_at: string | null
  last_used_at: string | null
}

/** The answer to creating a token. `token` is shown once. */
export type IssuedToken = ApiToken & { token: string }

export interface Enrollment {
  secret: string
  otpauth_uri: string
}

export interface Confirmation {
  recovery_codes: string[]
  me?: Me
}
