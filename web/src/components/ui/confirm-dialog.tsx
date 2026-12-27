import * as React from 'react'
import { Button } from './button'
import { Dialog, DialogContent, DialogFooter } from './dialog'

interface ConfirmDialogProps {
  open: boolean
  onOpenChange: (open: boolean) => void
  title: string
  description?: React.ReactNode
  /** What the action affects, below the description. */
  children?: React.ReactNode
  confirmLabel: string
  cancelLabel?: string
  tone?: 'default' | 'danger'
  /** May return a promise; the dialog stays open and busy until it settles, and closes on success. */
  onConfirm: () => unknown | Promise<unknown>
}

/** ConfirmDialog asks before a destructive or irreversible action. Focus starts on the cancel button, so Enter never confirms. */
export function ConfirmDialog({ open, onOpenChange, title, description, confirmLabel, cancelLabel = 'Cancel', tone = 'default', children, onConfirm }: ConfirmDialogProps) {
  const [busy, setBusy] = React.useState(false)
  const cancelRef = React.useRef<HTMLButtonElement>(null)
  const run = async () => {
    setBusy(true)
    try {
      await onConfirm()
      onOpenChange(false)
    } catch {
      // The caller reports the error (toast or inline); keep the dialog open to retry.
    } finally {
      setBusy(false)
    }
  }
  return (
    <Dialog open={open} onOpenChange={(o) => !busy && onOpenChange(o)}>
      <DialogContent title={title} description={description} size="sm"
        role="alertdialog"
        onOpenAutoFocus={(e) => {
          e.preventDefault()
          cancelRef.current?.focus()
        }}
      >
        {children}
        <DialogFooter className={children ? undefined : 'mt-2'}>
          <Button ref={cancelRef} onClick={() => onOpenChange(false)} disabled={busy}>
            {cancelLabel}
          </Button>
          <Button variant={tone === 'danger' ? 'danger' : 'primary'} onClick={run} disabled={busy}>
            {busy ? 'Working…' : confirmLabel}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
