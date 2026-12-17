import { describe, expect, it, vi } from 'vitest'
import { handleEscape, overlayDepth, pushOverlay } from './overlay-stack'

const esc = (target: EventTarget = document.body) => {
  const e = new KeyboardEvent('keydown', { key: 'Escape', bubbles: true, cancelable: true })
  Object.defineProperty(e, 'target', { value: target })
  return e
}

describe('overlay stack', () => {
  it('Escape closes only the topmost overlay', () => {
    const bottom = vi.fn()
    const top = vi.fn()
    const offBottom = pushOverlay(bottom)
    const offTop = pushOverlay(top)
    expect(overlayDepth()).toBe(2)
    expect(handleEscape(esc())).toBe(true)
    expect(top).toHaveBeenCalledTimes(1)
    expect(bottom).not.toHaveBeenCalled()
    offTop()
    handleEscape(esc())
    expect(bottom).toHaveBeenCalledTimes(1)
    offBottom()
    expect(overlayDepth()).toBe(0)
    expect(handleEscape(esc())).toBe(false)
  })

  it('leaves Escape to an open menu inside the overlay', () => {
    const close = vi.fn()
    const off = pushOverlay(close)
    const menu = document.createElement('div')
    menu.setAttribute('role', 'menu')
    const item = document.createElement('div')
    menu.appendChild(item)
    document.body.appendChild(menu)
    expect(handleEscape(esc(item))).toBe(false)
    expect(close).not.toHaveBeenCalled()
    off()
    menu.remove()
  })
})
