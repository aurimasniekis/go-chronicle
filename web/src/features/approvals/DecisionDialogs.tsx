import * as React from 'react'
import { Button } from '@/components/ui/button'
import { Dialog, DialogContent, DialogFooter } from '@/components/ui/dialog'
import { Field } from '@/components/ui/field'
import { Input, Textarea } from '@/components/ui/input'
import { Notice } from '@/components/ui/notice'
import type { DisplayPrefs } from '@/features/calendar/prefs'
import { plainText } from '@/features/calendar/text'
import { instantOf, isDateKey, zoned } from '@/features/calendar/time'
import type { EventTime, Proposal, ProposalPatch } from '@/lib/api/types'

const pad = (n: number) => String(n).padStart(2, '0')

/** localValue is an instant as a datetime-local field shows it, in a zone. */
function localValue(t: EventTime | undefined, tz: string): string {
  if (!t) return ''
  if (t.date) return t.date
  if (!t.date_time) return ''
  const p = zoned(Date.parse(t.date_time), tz)
  return `${p.y}-${pad(p.m)}-${pad(p.d)}T${pad(p.h)}:${pad(p.min)}`
}

function toEventTime(v: string, allDay: boolean, tz: string): EventTime | undefined {
  if (allDay) return isDateKey(v) ? { date: v } : undefined
  const m = /^(\d{4}-\d{2}-\d{2})T(\d{2}):(\d{2})$/.exec(v)
  if (!m || !isDateKey(m[1])) return undefined
  return { date_time: new Date(instantOf(m[1], Number(m[2]) * 60 + Number(m[3]), tz)).toISOString(), time_zone: tz }
}

/** Why a dialog cannot decide any more; its own decision changes the proposal too, hence not while busy. */
function Changed() {
  return <Notice tone="danger">This proposal changed after you opened this, so it cannot be decided from here. Close this and look at it again.</Notice>
}

/** EditApproveDialog changes what a client proposed before approving it. Only the fields changed here are sent. */
export function EditApproveDialog({ proposal, changed, prefs, onClose, onSubmit }: { proposal: Proposal; changed: boolean; prefs: DisplayPrefs; onClose: () => void; onSubmit: (patch: ProposalPatch, note: string) => Promise<boolean> }) {
  const ev = proposal.proposed
  const allDay = proposal.all_day
  const tz = ev?.start.time_zone || prefs.timeZone
  const initial = {
    title: ev?.title ?? proposal.title,
    start: localValue(ev?.start, tz),
    end: localValue(ev?.end, tz),
    location: ev?.location ?? '',
    description: plainText(ev?.description),
  }
  const [v, setV] = React.useState(initial)
  const [note, setNote] = React.useState('')
  const [errors, setErrors] = React.useState<Record<string, string>>({})
  const [busy, setBusy] = React.useState(false)
  const set = (k: keyof typeof initial) => (e: React.ChangeEvent<HTMLInputElement | HTMLTextAreaElement>) => setV((x) => ({ ...x, [k]: e.target.value }))

  const submit = async (e: React.FormEvent) => {
    e.preventDefault()
    const errs: Record<string, string> = {}
    const patch: ProposalPatch = {}
    if (v.title !== initial.title) {
      if (!v.title.trim()) errs.title = 'Enter a title'
      patch.title = v.title.trim()
    }
    const start = toEventTime(v.start, allDay, tz)
    const end = toEventTime(v.end, allDay, tz)
    if (!start) errs.start = 'Enter a valid start'
    if (!end) errs.end = 'Enter a valid end'
    if (start && end && (v.end < v.start || (!allDay && v.end === v.start))) errs.end = 'After the start'
    if (v.start !== initial.start && start) patch.start = start
    if (v.end !== initial.end && end) patch.end = end
    if (v.location !== initial.location) patch.location = v.location.trim()
    if (v.description !== initial.description) patch.description = v.description
    setErrors(errs)
    if (Object.keys(errs).length) return
    setBusy(true)
    const ok = await onSubmit(patch, note.trim())
    setBusy(false)
    if (ok) onClose()
  }

  return (
    <Dialog open onOpenChange={(o) => !o && !busy && onClose()}>
      <DialogContent title={`Edit and approve #${proposal.number}`} description={`What ${proposal.requester.name} proposed, as you want it applied. The client sees your changes.`} size="lg">
        <form noValidate onSubmit={submit} className="flex flex-col gap-4">
          {changed && !busy && <Changed />}
          <Field label="Title" required error={errors.title}>
            {(p) => <Input {...p} value={v.title} onChange={set('title')} autoComplete="off" />}
          </Field>
          <div className="grid gap-4 sm:grid-cols-2">
            <Field label={allDay ? 'First day' : 'Start'} error={errors.start} hint={allDay ? undefined : tz.replaceAll('_', ' ')}>
              {(p) => <Input {...p} type={allDay ? 'date' : 'datetime-local'} value={v.start} onChange={set('start')} />}
            </Field>
            <Field label={allDay ? 'Day after the last' : 'End'} error={errors.end}>
              {(p) => <Input {...p} type={allDay ? 'date' : 'datetime-local'} value={v.end} onChange={set('end')} />}
            </Field>
          </div>
          <Field label="Location">{(p) => <Input {...p} value={v.location} onChange={set('location')} autoComplete="off" />}</Field>
          <Field label="Description">{(p) => <Textarea {...p} minRows={3} maxRows={10} value={v.description} onChange={set('description')} />}</Field>
          <Field label="Note" hint="Kept in the history and returned to the client.">
            {(p) => <Input {...p} value={note} onChange={(e) => setNote(e.target.value)} autoComplete="off" placeholder="Moved to the afternoon" />}
          </Field>
          {proposal.conflicts?.length ? <Notice tone="warning">The proposal has conflicts. Changing the time may solve them; they are checked again when it is applied.</Notice> : null}
          <DialogFooter className="mt-2">
            <Button onClick={onClose} disabled={busy}>
              Cancel
            </Button>
            <Button type="submit" variant="primary" disabled={busy || changed}>
              {busy ? 'Approving…' : 'Save and approve'}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  )
}

/** RejectDialog asks why, which the client is told. */
export function RejectDialog({ proposal, changed, onClose, onSubmit }: { proposal: Proposal; changed: boolean; onClose: () => void; onSubmit: (reason: string) => Promise<boolean> }) {
  const [reason, setReason] = React.useState('')
  const [busy, setBusy] = React.useState(false)
  return (
    <Dialog open onOpenChange={(o) => !o && !busy && onClose()}>
      <DialogContent title={`Reject #${proposal.number}?`} description={`${proposal.requester.name} is told it was rejected, with your reason.`}>
        <form
          noValidate
          onSubmit={async (e) => {
            e.preventDefault()
            setBusy(true)
            const ok = await onSubmit(reason.trim())
            setBusy(false)
            if (ok) onClose()
          }}
        >
          {changed && !busy && <Changed />}
          <Field label="Reason" hint="Optional.">
            {(p) => <Textarea {...p} autoFocus minRows={2} maxRows={6} value={reason} onChange={(e) => setReason(e.target.value)} placeholder="I keep Friday afternoons free." />}
          </Field>
          <DialogFooter>
            <Button onClick={onClose} disabled={busy}>
              Cancel
            </Button>
            <Button type="submit" variant="danger" disabled={busy || changed}>
              {busy ? 'Rejecting…' : 'Reject'}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  )
}
