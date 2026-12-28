import { act, renderHook } from '@testing-library/react'
import { describe, expect, it } from 'vitest'
import { useVersionedDraft, type Version } from './versioned-draft'

const v = (etag: string, n: number): Version<{ n: number }> => ({ etag, values: { n } })

describe('useVersionedDraft', () => {
  it('shows a newer version while nothing is changed', () => {
    const { result, rerender } = renderHook(({ c }) => useVersionedDraft(c), { initialProps: { c: v('"1"', 1) } })
    rerender({ c: v('"2"', 2) })
    expect(result.current.values).toEqual({ n: 2 })
    expect(result.current.outdated).toBe(false)
  })

  it('keeps the changes and the version they started from when a newer version arrives', () => {
    const { result, rerender } = renderHook(({ c }) => useVersionedDraft(c), { initialProps: { c: v('"1"', 1) } })
    act(() => result.current.change(() => ({ n: 5 })))
    rerender({ c: v('"2"', 2) })
    expect(result.current.values).toEqual({ n: 5 })
    expect(result.current.initial).toEqual({ n: 1 })
    expect(result.current.edit?.etag).toBe('"1"')
    expect(result.current.outdated).toBe(true)
  })

  it('is no change when the value is set back to what the form started from', () => {
    const { result } = renderHook(() => useVersionedDraft(v('"1"', 1)))
    act(() => result.current.change(() => ({ n: 5 })))
    act(() => result.current.change(() => ({ n: 1 })))
    expect(result.current.edit).toBeUndefined()
  })

  it('after an own save, what was changed meanwhile starts from the saved version', () => {
    const { result, rerender } = renderHook(({ c }) => useVersionedDraft(c), { initialProps: { c: v('"1"', 1) } })
    act(() => result.current.change(() => ({ n: 5 })))
    act(() => result.current.change(() => ({ n: 6 })))
    act(() => result.current.saved({ etag: '"2"', values: { n: 5 } }, { n: 5 }))
    expect(result.current.edit).toMatchObject({ etag: '"2"', initial: { n: 5 }, draft: { n: 6 } })
    rerender({ c: v('"2"', 5) })
    expect(result.current.outdated).toBe(false)
  })
})
