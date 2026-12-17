import { describe, expect, it, vi } from 'vitest'
import { ApiError } from '@/lib/api/client'
import { reauthStore, withReauth } from './reauth'

const need = (code: string) => new ApiError(401, code, code)
const answer = async (kind: string, ok: boolean) => {
  await vi.waitFor(() => expect(reauthStore.state.pending?.kind).toBe(kind))
  reauthStore.state.pending!.settle(ok)
}

describe('withReauth', () => {
  it('asks for the password and then the code, and repeats the call', async () => {
    const fn = vi.fn().mockRejectedValueOnce(need('reauth_required')).mockRejectedValueOnce(need('mfa_required')).mockResolvedValue('done')
    const p = withReauth(fn)
    await answer('password', true)
    await answer('code', true)
    await expect(p).resolves.toBe('done')
    expect(fn).toHaveBeenCalledTimes(3)
    expect(reauthStore.state.pending).toBeNull()
  })

  it('gives up when the user cancels, and when the server keeps asking', async () => {
    const p = withReauth(() => Promise.reject(need('reauth_required')))
    const cancelled = expect(p).rejects.toMatchObject({ code: 'reauth_required' })
    await answer('password', false)
    await cancelled
    const fn = vi.fn(() => Promise.reject(need('reauth_required')))
    const q = expect(withReauth(fn)).rejects.toMatchObject({ code: 'reauth_required' })
    await answer('password', true)
    await answer('password', true)
    await q
    expect(fn).toHaveBeenCalledTimes(3)
  })

  it('passes other errors on', async () => {
    await expect(withReauth(() => Promise.reject(need('forbidden')))).rejects.toMatchObject({ code: 'forbidden' })
  })

  it('answers two callers with one dialog', async () => {
    const make = () => vi.fn().mockRejectedValueOnce(need('reauth_required')).mockResolvedValue(1)
    const both = Promise.all([withReauth(make()), withReauth(make())])
    await vi.waitFor(() => expect(reauthStore.state.pending).not.toBeNull())
    await Promise.resolve()
    await answer('password', true)
    await expect(both).resolves.toEqual([1, 1])
  })
})
