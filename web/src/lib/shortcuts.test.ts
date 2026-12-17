import { describe, expect, it, vi } from 'vitest'
import { createShortcutRegistry, formatCombo, parseCombo } from './shortcuts'

function key(k: string, init: KeyboardEventInit & { target?: EventTarget } = {}): KeyboardEvent {
  const code = /^[a-z]$/i.test(k) ? `Key${k.toUpperCase()}` : /^\d$/.test(k) ? `Digit${k}` : ''
  const e = new KeyboardEvent('keydown', { key: k, code, bubbles: true, cancelable: true, ...init })
  if (init.target) Object.defineProperty(e, 'target', { value: init.target })
  return e
}

function setup(o: { apple?: boolean; depth?: number } = {}) {
  let t = 0
  const clock = { advance: (ms: number) => (t += ms) }
  let depth = o.depth ?? 0
  const reg = createShortcutRegistry({ isApple: () => o.apple ?? true, overlayDepth: () => depth, now: () => t })
  return { reg, clock, setDepth: (d: number) => (depth = d) }
}

describe('shortcut registry', () => {
  it('a when condition leaves the key to the page when it says no', () => {
    const { reg } = setup()
    const fn = vi.fn()
    const button = document.createElement('button')
    reg.register('enter', fn, { description: 'Open', when: (e) => e.target !== button })
    const onButton = key('Enter', { target: button })
    expect(reg.dispatch(onButton)).toBe(false)
    expect(onButton.defaultPrevented).toBe(false)
    expect(reg.dispatch(key('Enter', { target: document.body }))).toBe(true)
    expect(fn).toHaveBeenCalledTimes(1)
  })

  it('parses combos and sequences', () => {
    expect(parseCombo('mod+shift+k')).toEqual([{ key: 'k', mod: true, ctrl: false, alt: false, shift: true }])
    expect(parseCombo('g i').map((c) => c.key)).toEqual(['g', 'i'])
    expect(parseCombo('esc')[0]!.key).toBe('escape')
  })

  it('maps mod to ⌘ on Apple and Ctrl elsewhere', () => {
    const mac = setup({ apple: true })
    const fn = vi.fn()
    mac.reg.register('mod+k', fn, { description: 'Palette' })
    expect(mac.reg.dispatch(key('k', { ctrlKey: true }))).toBe(false)
    expect(mac.reg.dispatch(key('k', { metaKey: true }))).toBe(true)
    const pc = setup({ apple: false })
    const fn2 = vi.fn()
    pc.reg.register('mod+k', fn2, { description: 'Palette' })
    expect(pc.reg.dispatch(key('k', { metaKey: true }))).toBe(false)
    pc.reg.dispatch(key('k', { ctrlKey: true }))
    expect(fn).toHaveBeenCalledTimes(1)
    expect(fn2).toHaveBeenCalledTimes(1)
  })

  it('ignores plain keys while typing, but not modifier combos', () => {
    const { reg } = setup()
    const plain = vi.fn()
    const combo = vi.fn()
    reg.register('c', plain, { description: 'New item' })
    reg.register('mod+k', combo, { description: 'Palette' })
    const input = document.createElement('input')
    const editable = document.createElement('div')
    editable.setAttribute('contenteditable', 'true') // jsdom does not implement isContentEditable
    reg.dispatch(key('c', { target: input }))
    reg.dispatch(key('c', { target: document.createElement('textarea') }))
    reg.dispatch(key('c', { target: editable }))
    expect(plain).not.toHaveBeenCalled()
    reg.dispatch(key('k', { metaKey: true, target: input }))
    expect(combo).toHaveBeenCalledTimes(1)
    // A checkbox is not a text field.
    const cb = document.createElement('input')
    cb.type = 'checkbox'
    reg.dispatch(key('c', { target: cb }))
    expect(plain).toHaveBeenCalledTimes(1)
  })

  it('allowInInput opts a plain key into text fields', () => {
    const { reg } = setup()
    const fn = vi.fn()
    reg.register('escape', fn, { description: 'Blur', allowInInput: true })
    reg.dispatch(key('Escape', { target: document.createElement('input') }))
    expect(fn).toHaveBeenCalled()
  })

  it('stays quiet while an overlay is open unless the combo has a modifier', () => {
    const { reg, setDepth } = setup({ depth: 1 })
    const plain = vi.fn()
    const combo = vi.fn()
    reg.register('c', plain, { description: 'New item' })
    reg.register('mod+k', combo, { description: 'Palette' })
    reg.dispatch(key('c'))
    reg.dispatch(key('k', { metaKey: true }))
    expect(plain).not.toHaveBeenCalled()
    expect(combo).toHaveBeenCalled()
    setDepth(0)
    reg.dispatch(key('c'))
    expect(plain).toHaveBeenCalled()
  })

  it('matches `?` regardless of the Shift needed to type it', () => {
    const { reg } = setup()
    const fn = vi.fn()
    reg.register('?', fn, { description: 'Help' })
    reg.dispatch(key('?', { shiftKey: true, code: 'Slash' }))
    expect(fn).toHaveBeenCalledTimes(1)
  })

  it('requires exact modifiers for letters', () => {
    const { reg } = setup()
    const fn = vi.fn()
    reg.register('c', fn, { description: 'New item' })
    reg.dispatch(key('C', { shiftKey: true }))
    reg.dispatch(key('c', { altKey: true }))
    expect(fn).not.toHaveBeenCalled()
  })

  it('runs two-key sequences within the timeout only', () => {
    const { reg, clock } = setup()
    const fn = vi.fn()
    reg.register('g i', fn, { description: 'Go to Inbox' })
    reg.dispatch(key('g'))
    reg.dispatch(key('i'))
    expect(fn).toHaveBeenCalledTimes(1)
    reg.dispatch(key('g'))
    clock.advance(1500)
    reg.dispatch(key('i'))
    expect(fn).toHaveBeenCalledTimes(1)
    // A wrong second key resets the sequence.
    reg.dispatch(key('g'))
    reg.dispatch(key('x'))
    reg.dispatch(key('i'))
    expect(fn).toHaveBeenCalledTimes(1)
  })

  it('the newest registration wins and unregistering restores the previous', () => {
    const { reg } = setup()
    const a = vi.fn()
    const b = vi.fn()
    reg.register('c', a, { description: 'A' })
    const off = reg.register('c', b, { description: 'B' })
    reg.dispatch(key('c'))
    expect(b).toHaveBeenCalledTimes(1)
    expect(a).not.toHaveBeenCalled()
    off()
    reg.dispatch(key('c'))
    expect(a).toHaveBeenCalledTimes(1)
  })

  it('prevents the browser default when a shortcut runs, and ignores key repeat', () => {
    const { reg } = setup()
    const fn = vi.fn()
    reg.register('mod+k', fn, { description: 'Palette' })
    const e = key('k', { metaKey: true })
    reg.dispatch(e)
    expect(e.defaultPrevented).toBe(true)
    reg.dispatch(key('k', { metaKey: true, repeat: true }))
    expect(fn).toHaveBeenCalledTimes(1)
  })

  it('lists visible shortcuts for the help dialog', () => {
    const { reg } = setup()
    reg.register('c', () => {}, { description: 'New item', scope: 'General' })
    reg.register('g i', () => {}, { description: 'Go to Inbox', scope: 'Navigation' })
    reg.register('x', () => {}, { description: 'Secret', hidden: true })
    expect(reg.list()).toEqual([
      { combo: 'c', description: 'New item', scope: 'General' },
      { combo: 'g i', description: 'Go to Inbox', scope: 'Navigation' },
    ])
  })

  it('formats key caps per platform', () => {
    expect(formatCombo('mod+k', true)).toEqual([['⌘', 'K']])
    expect(formatCombo('mod+shift+enter', false)).toEqual([['Shift', 'Ctrl', '↵']])
    expect(formatCombo('g i', true)).toEqual([['G'], ['I']])
  })
})
