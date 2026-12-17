import * as React from 'react'

/**
 * The on-screen keyboard on phones. iOS does not shrink the layout viewport
 * when the keyboard opens, so bottom sheets pinned to `bottom: 0` end up
 * behind it. The visual viewport says how much of the screen the keyboard
 * (and any scroll iOS applied to reveal a field) takes.
 */
export interface KeyboardState {
  /** Pixels between the bottom of the visual viewport and the bottom of the layout viewport. */
  inset: number
  /** Height of the visible area. */
  height: number
}

export function readKeyboard(): KeyboardState {
  const vv = typeof window !== 'undefined' ? window.visualViewport : null
  if (!vv) return { inset: 0, height: typeof window !== 'undefined' ? window.innerHeight : 800 }
  return { inset: Math.max(0, Math.round(window.innerHeight - vv.height - vv.offsetTop)), height: Math.round(vv.height) }
}

/** useKeyboardInset tracks the visual viewport, so a sheet can sit on top of the keyboard. */
export function useKeyboardInset(): KeyboardState {
  const [state, setState] = React.useState(readKeyboard)
  React.useEffect(() => {
    const vv = window.visualViewport
    if (!vv) return
    const on = () => setState(readKeyboard())
    vv.addEventListener('resize', on)
    vv.addEventListener('scroll', on)
    on()
    return () => {
      vv.removeEventListener('resize', on)
      vv.removeEventListener('scroll', on)
    }
  }, [])
  return state
}

/**
 * installKeyboardVars keeps `--keyboard-inset` and `--visual-height` on the
 * root element current, for the CSS of bottom sheets and dialogs (sheet.tsx,
 * dialog.tsx). Returns the cleanup.
 */
export function installKeyboardVars(): () => void {
  const vv = typeof window !== 'undefined' ? window.visualViewport : null
  if (!vv) return () => {}
  const root = document.documentElement
  const on = () => {
    const k = readKeyboard()
    root.style.setProperty('--keyboard-inset', `${k.inset}px`)
    root.style.setProperty('--visual-height', `${k.height}px`)
  }
  vv.addEventListener('resize', on)
  vv.addEventListener('scroll', on)
  on()
  return () => {
    vv.removeEventListener('resize', on)
    vv.removeEventListener('scroll', on)
    root.style.removeProperty('--keyboard-inset')
    root.style.removeProperty('--visual-height')
  }
}
