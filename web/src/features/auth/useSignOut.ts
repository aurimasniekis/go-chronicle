import * as React from 'react'
import { useQueryClient } from '@tanstack/react-query'
import { useNavigate } from '@tanstack/react-router'
import { announce } from '@/lib/announce'
import { request } from '@/lib/api/client'

/** useSignOut ends the session, forgets everything that was loaded and shows the sign-in page. */
export function useSignOut() {
  const qc = useQueryClient()
  const navigate = useNavigate()
  return React.useCallback(async () => {
    try {
      await request('/auth/logout', { method: 'POST' })
    } catch {
      announce('The server could not be told, so you may still be signed in. Try again when it is reachable.', 'error')
      return
    }
    qc.clear()
    await navigate({ to: '/sign-in' })
  }, [qc, navigate])
}
