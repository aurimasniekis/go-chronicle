import { Store } from '@tanstack/react-store'
import { ApiError } from '@/lib/api/client'

/** What the server wants to see again: the password, or the second factor. */
export type ReauthKind = 'password' | 'code'

interface Pending {
  kind: ReauthKind
  settle: (ok: boolean) => void
}

/** reauthStore holds the question ReauthDialog shows. */
export const reauthStore = new Store<{ pending: Pending | null }>({ pending: null })

function ask(kind: ReauthKind): Promise<boolean> {
  return new Promise((resolve) => {
    const before = reauthStore.state.pending
    reauthStore.setState(() => ({
      pending: {
        kind,
        settle: (ok) => {
          reauthStore.setState(() => ({ pending: null }))
          before?.settle(ok) // asked twice at the same time: one answer serves both
          resolve(ok)
        },
      },
    }))
  })
}

/**
 * withReauth runs fn. When the server wants a recent sign-in, it asks for the
 * password and, if that is not enough, for the second factor, then repeats fn.
 */
export async function withReauth<T>(fn: () => Promise<T>): Promise<T> {
  for (let asked = 0; ; asked++) {
    try {
      return await fn()
    } catch (e) {
      const code = e instanceof ApiError ? e.code : ''
      const kind = code === 'reauth_required' ? 'password' : code === 'mfa_required' ? 'code' : undefined
      if (!kind || asked === 2 || !(await ask(kind))) throw e
    }
  }
}
