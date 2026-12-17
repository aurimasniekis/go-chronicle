import * as React from 'react'
import { formatCombo } from '@/lib/shortcuts'
import { cn } from '@/lib/utils'

/** Kbd renders one key cap in the mono micro style. */
export function Kbd({ className, ...props }: React.ComponentProps<'kbd'>) {
  return (
    <kbd
      className={cn(
        'inline-flex h-5 min-w-5 items-center justify-center rounded-xs border border-default bg-surface-hover px-1 font-mono text-micro text-secondary',
        className,
      )}
      {...props}
    />
  )
}

// Spoken names for the symbol caps (screen readers say "⌘" inconsistently).
const SPOKEN: Record<string, string> = { '⌘': 'Command', '⌃': 'Control', '⌥': 'Option', '⇧': 'Shift', '↵': 'Enter', '↑': 'Up', '↓': 'Down', '←': 'Left', '→': 'Right', '⌫': 'Backspace' }

/** kbdLabel is the spoken form of a shortcut: "Command K", "G then I". */
export function kbdLabel(combo: string): string {
  return formatCombo(combo)
    .map((c) => c.map((k) => SPOKEN[k] ?? k).join(' '))
    .join(' then ')
}

/**
 * KbdCombo renders a shortcut such as "mod+k" or "g i" as platform-specific
 * key caps. The caps are hidden from assistive technology and a visually
 * hidden text says the shortcut in words (an aria-label on a plain span is not
 * allowed, and would be ignored).
 */
export function KbdCombo({ combo, className }: { combo: string; className?: string }) {
  const chords = formatCombo(combo)
  return (
    <span className={cn('inline-flex items-center gap-1', className)}>
      <span className="sr-only">{kbdLabel(combo)}</span>
      {chords.map((caps, i) => (
        <React.Fragment key={i}>
          {i > 0 && (
            <span aria-hidden="true" className="text-micro text-muted">
              then
            </span>
          )}
          {caps.map((k) => (
            <Kbd key={k} aria-hidden="true">
              {k}
            </Kbd>
          ))}
        </React.Fragment>
      ))}
    </span>
  )
}
