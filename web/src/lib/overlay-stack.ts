import { useEffect, useRef } from 'react'

/**
 * One Escape handler for every open overlay (dialog, sheet, palette).
 *
 * Overlays register while open; Escape closes only the most recently opened
 * one. Dialog and Sheet turn off Radix's own Escape handling and register
 * here instead, so a confirm opened from a sheet closes alone. Menus,
 * selects and popovers inside an overlay keep handling their own Escape.
 *
 * The shortcut registry reads overlayDepth() to keep page shortcuts quiet
 * while something modal is open.
 */

type Entry = { id: number; onEscape: () => void }

const stack: Entry[] = []
let nextId = 1
let listening = false

/** True when the Escape belongs to a nested popup (menu, listbox, popover) rather than the overlay. */
function ownedByPopup(target: HTMLElement | null): boolean {
  if (!target?.closest) return false
  if (target.closest('[data-radix-popper-content-wrapper], [role="menu"], [role="listbox"]')) return true
  return target.getAttribute('aria-expanded') === 'true' && target.hasAttribute('aria-haspopup')
}

export function handleEscape(e: KeyboardEvent): boolean {
  if (e.key !== 'Escape' || e.isComposing || e.defaultPrevented) return false
  if (ownedByPopup(e.target as HTMLElement | null)) return false
  const top = stack[stack.length - 1]
  if (!top) return false
  e.preventDefault()
  e.stopPropagation()
  top.onEscape()
  return true
}

function ensureListener(): void {
  if (listening || typeof window === 'undefined') return
  window.addEventListener('keydown', handleEscape, { capture: true })
  listening = true
}

/** pushOverlay registers an Escape handler and returns its removal. */
export function pushOverlay(onEscape: () => void): () => void {
  ensureListener()
  const entry: Entry = { id: nextId++, onEscape }
  stack.push(entry)
  return () => {
    const i = stack.findIndex((x) => x.id === entry.id)
    if (i >= 0) stack.splice(i, 1)
  }
}

/** useOverlayEscape registers the overlay while `open`; Escape calls `onEscape` when it is on top. */
export function useOverlayEscape(open: boolean, onEscape: () => void): void {
  const handler = useRef(onEscape)
  useEffect(() => {
    handler.current = onEscape
  })
  useEffect(() => {
    if (!open) return
    return pushOverlay(() => handler.current())
  }, [open])
}

/** Number of open overlays. */
export function overlayDepth(): number {
  return stack.length
}
