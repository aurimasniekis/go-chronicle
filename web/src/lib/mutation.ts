import { useMutation, useQueryClient, type QueryKey } from '@tanstack/react-query'
import { withReauth } from '@/features/auth/reauth'
import { announce } from './announce'
import { errorMessage } from './api/client'

interface Options<V, D> {
  /** Names the mutation, for useMutationState. */
  mutationKey?: QueryKey
  mutationFn: (vars: V) => Promise<D>
  /** Query key prefixes to fetch again after success. */
  invalidate?: QueryKey[]
  /** Announced once the server confirmed. */
  success?: string | ((data: D, vars: V) => string)
  /** The caller shows errors itself, next to the form. */
  silentErrors?: boolean
  onSuccess?: (data: D, vars: V) => void
  /** The result holds a secret that is shown once: drop it from the cache. */
  forget?: boolean
}

/**
 * useAppMutation is useMutation with announcements and invalidation. When the
 * server wants a recent sign-in, it asks for it and repeats the call.
 */
export function useAppMutation<V = void, D = unknown>(o: Options<V, D>) {
  const qc = useQueryClient()
  return useMutation<D, Error, V>({
    mutationKey: o.mutationKey,
    gcTime: o.forget ? 0 : undefined,
    mutationFn: (v) => withReauth(() => o.mutationFn(v)),
    onSuccess: async (data, vars) => {
      await Promise.all((o.invalidate ?? []).map((queryKey) => qc.invalidateQueries({ queryKey })))
      if (o.success) announce(typeof o.success === 'function' ? o.success(data, vars) : o.success, 'success')
      o.onSuccess?.(data, vars)
    },
    onError: (e) => {
      if (!o.silentErrors) announce(errorMessage(e), 'error')
    },
  })
}
