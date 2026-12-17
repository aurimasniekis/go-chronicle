import { useEffect, useRef } from 'react'
import { Store, useSelector } from '@tanstack/react-store'
import { overlayDepth } from './overlay-stack'
import { isApplePlatform } from './platform'

/**
 * Keyboard shortcut registry.
 *
 * Combos are written in lower case: modifiers joined with `+`, chords of a
 * sequence separated by a space. `mod` is ⌘ on Apple platforms and Ctrl
 * elsewhere.
 *
 *   register('mod+k', openPalette, { description: 'Open command palette', scope: 'General' })
 *   register('g i', goInbox, { description: 'Go to Inbox', scope: 'Navigation' })
 *   register('?', showHelp, { description: 'Keyboard shortcuts', scope: 'General' })
 *
 * Plain-key shortcuts are ignored while typing in a field and while a modal
 * overlay is open; combos with a modifier (mod, ctrl, alt) work everywhere
 * unless the options say otherwise. The most recently registered handler for
 * a combo wins, so a screen can temporarily take over a global key.
 */

export interface ShortcutOptions {
  description: string
  /** Groups the shortcut in the help dialog, e.g. "General", "Navigation". */
  scope?: string
  /** Fire even when focus is in a text field (default: only for modifier combos). */
  allowInInput?: boolean
  /** Fire even while a dialog, sheet or palette is open (default: only for modifier combos). */
  allowInOverlay?: boolean
  /** Hide from the help dialog. */
  hidden?: boolean
  /** Extra per-event condition; when it returns false the key is left to the page (no preventDefault). */
  when?: (e: KeyboardEvent) => boolean
}

export interface Chord {
  key: string
  mod: boolean
  ctrl: boolean
  alt: boolean
  shift: boolean
}

export interface ShortcutInfo {
  combo: string
  description: string
  scope: string
}

type Handler = (e: KeyboardEvent) => void
interface Binding {
  id: number
  combo: string
  chords: Chord[]
  handler: Handler
  opts: ShortcutOptions
}

const SEQUENCE_TIMEOUT_MS = 1000

export function parseCombo(combo: string): Chord[] {
  return combo
    .trim()
    .toLowerCase()
    .split(/\s+/)
    .map((part) => {
      // "+" itself can be bound as "shift++" or "plus".
      const tokens = part === '+' ? ['+'] : part.replace(/\+\+$/, '+plus').split('+')
      const c: Chord = { key: '', mod: false, ctrl: false, alt: false, shift: false }
      for (const t of tokens) {
        if (t === 'mod' || t === 'cmd' || t === 'meta') c.mod = true
        else if (t === 'ctrl' || t === 'control') c.ctrl = true
        else if (t === 'alt' || t === 'option') c.alt = true
        else if (t === 'shift') c.shift = true
        else c.key = t === 'plus' ? '+' : t === 'esc' ? 'escape' : t
      }
      return c
    })
}

/** eventKey normalises the pressed key: layout-independent letters and digits, lower-case names otherwise. */
export function eventKey(e: KeyboardEvent): string {
  if (e.code?.startsWith('Key')) return e.code.slice(3).toLowerCase()
  if (e.code?.startsWith('Digit')) return e.code.slice(5)
  if (e.key === ' ') return 'space'
  return (e.key ?? '').toLowerCase()
}

/** Symbols such as `?` or `/` are typed with Shift on many layouts, so Shift is not compared for them. */
function isSymbol(key: string) {
  return key.length === 1 && !/[a-z0-9]/.test(key)
}

function hasModifier(chords: Chord[]) {
  return chords.some((c) => c.mod || c.ctrl || c.alt)
}

export function chordMatches(c: Chord, e: KeyboardEvent, apple: boolean): boolean {
  const key = eventKey(e)
  const keyOk = c.key === key || (isSymbol(c.key) && e.key === c.key)
  if (!keyOk) return false
  const wantMeta = apple && c.mod
  const wantCtrl = c.ctrl || (!apple && c.mod)
  if (e.metaKey !== wantMeta || e.ctrlKey !== wantCtrl || e.altKey !== c.alt) return false
  if (!isSymbol(c.key) && e.shiftKey !== c.shift) return false
  return true
}

export function isTypingTarget(t: EventTarget | null): boolean {
  const el = t as HTMLElement | null
  if (!el || !el.tagName) return false
  const tag = el.tagName
  if (tag === 'TEXTAREA' || tag === 'SELECT') return true
  if (tag === 'INPUT') {
    const type = ((el as HTMLInputElement).type || 'text').toLowerCase()
    return !['checkbox', 'radio', 'button', 'submit', 'reset', 'range', 'color', 'file'].includes(type)
  }
  return el.isContentEditable || el.closest?.('[contenteditable=""], [contenteditable="true"]') != null
}

export interface RegistryOptions {
  isApple?: () => boolean
  overlayDepth?: () => number
  now?: () => number
}

/** createShortcutRegistry builds an independent registry (the app uses the shared one below). */
export function createShortcutRegistry(o: RegistryOptions = {}) {
  const apple = o.isApple ?? isApplePlatform
  const depth = o.overlayDepth ?? overlayDepth
  const now = o.now ?? Date.now
  let bindings: Binding[] = []
  let nextId = 1
  let pending: { chord: number; at: number; candidates: Binding[] } | null = null
  const version = new Store(0)

  function register(combo: string, handler: Handler, opts: ShortcutOptions): () => void {
    const b: Binding = { id: nextId++, combo, chords: parseCombo(combo), handler, opts }
    bindings = [...bindings, b]
    version.setState((v) => v + 1)
    return () => {
      bindings = bindings.filter((x) => x.id !== b.id)
      version.setState((v) => v + 1)
    }
  }

  function allowed(b: Binding, e: KeyboardEvent) {
    const modified = hasModifier(b.chords)
    if (isTypingTarget(e.target) && !(modified || b.opts.allowInInput)) return false
    if (depth() > 0 && !(modified || b.opts.allowInOverlay)) return false
    if (b.opts.when && !b.opts.when(e)) return false
    return true
  }

  function fire(b: Binding, e: KeyboardEvent) {
    e.preventDefault()
    b.handler(e)
  }

  /** dispatch handles one keydown; returns true when a shortcut ran. */
  function dispatch(e: KeyboardEvent): boolean {
    if (e.isComposing || e.repeat || e.defaultPrevented) return false
    if (['shift', 'control', 'alt', 'meta'].includes((e.key ?? '').toLowerCase())) return false
    const isApple = apple()
    const active = [...bindings].reverse()

    if (pending && now() - pending.at <= SEQUENCE_TIMEOUT_MS) {
      const step = pending.chord
      const done = pending.candidates.find((b) => b.chords[step] && chordMatches(b.chords[step]!, e, isApple) && allowed(b, e))
      if (done && done.chords.length === step + 1) {
        pending = null
        fire(done, e)
        return true
      }
      const cont = pending.candidates.filter((b) => b.chords.length > step + 1 && chordMatches(b.chords[step]!, e, isApple))
      if (cont.length) {
        pending = { chord: step + 1, at: now(), candidates: cont }
        return true
      }
    }
    pending = null

    const single = active.find((b) => b.chords.length === 1 && chordMatches(b.chords[0]!, e, isApple) && allowed(b, e))
    if (single) {
      fire(single, e)
      return true
    }
    const starts = active.filter((b) => b.chords.length > 1 && chordMatches(b.chords[0]!, e, isApple) && allowed(b, e))
    if (starts.length) {
      pending = { chord: 1, at: now(), candidates: starts }
      return true
    }
    return false
  }

  /** list returns the visible shortcuts, newest registration per combo. */
  function list(): ShortcutInfo[] {
    const seen = new Map<string, ShortcutInfo>()
    for (const b of bindings) {
      if (b.opts.hidden) continue
      seen.set(b.combo, { combo: b.combo, description: b.opts.description, scope: b.opts.scope ?? 'General' })
    }
    return [...seen.values()]
  }

  function reset() {
    bindings = []
    pending = null
    version.setState((v) => v + 1)
  }

  return { register, dispatch, list, reset, version }
}

export const shortcuts = createShortcutRegistry()
export const register = shortcuts.register

let listening = false
/** installShortcuts attaches the shared registry to the window (once). */
export function installShortcuts() {
  if (listening || typeof window === 'undefined') return
  window.addEventListener('keydown', (e) => shortcuts.dispatch(e))
  listening = true
}

/** useShortcut registers a shortcut for the lifetime of the component. */
export function useShortcut(combo: string, handler: Handler, opts: ShortcutOptions, enabled = true) {
  const ref = useRef(handler)
  useEffect(() => {
    ref.current = handler
  })
  const { description, scope, allowInInput, allowInOverlay, hidden } = opts
  const when = useRef(opts.when)
  useEffect(() => {
    when.current = opts.when
  })
  const hasWhen = !!opts.when
  useEffect(() => {
    if (!enabled) return
    return register(combo, (e) => ref.current(e), {
      description,
      scope,
      allowInInput,
      allowInOverlay,
      hidden,
      when: hasWhen ? (e) => when.current?.(e) ?? true : undefined,
    })
  }, [combo, enabled, description, scope, allowInInput, allowInOverlay, hidden, hasWhen])
}

/** useShortcutList re-renders when shortcuts are added or removed. */
export function useShortcutList(): ShortcutInfo[] {
  useSelector(shortcuts.version)
  return shortcuts.list()
}

/** Open state of the shortcuts help dialog (opened with `?`). */
export const shortcutsHelpStore = new Store(false)
export const openShortcutsHelp = () => shortcutsHelpStore.setState(() => true)
export const closeShortcutsHelp = () => shortcutsHelpStore.setState(() => false)

const appleNames: Record<string, string> = { mod: '⌘', ctrl: '⌃', alt: '⌥', shift: '⇧' }
const otherNames: Record<string, string> = { mod: 'Ctrl', ctrl: 'Ctrl', alt: 'Alt', shift: 'Shift' }
const keyNames: Record<string, string> = {
  enter: '↵',
  escape: 'Esc',
  arrowup: '↑',
  arrowdown: '↓',
  arrowleft: '←',
  arrowright: '→',
  space: 'Space',
  backspace: '⌫',
  tab: 'Tab',
}

/** formatCombo turns "mod+k" into key caps: ["⌘", "K"]; sequences are joined with "then". */
export function formatCombo(combo: string, apple = isApplePlatform()): string[][] {
  const names = apple ? appleNames : otherNames
  return parseCombo(combo).map((c) => {
    const caps: string[] = []
    if (c.ctrl) caps.push(names.ctrl!)
    if (c.alt) caps.push(names.alt!)
    if (c.shift) caps.push(names.shift!)
    if (c.mod) caps.push(names.mod!)
    caps.push(keyNames[c.key] ?? (c.key.length === 1 ? c.key.toUpperCase() : c.key[0]!.toUpperCase() + c.key.slice(1)))
    return caps
  })
}
