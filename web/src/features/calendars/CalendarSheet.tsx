import * as React from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { Plus, RefreshCw, RotateCcw } from 'lucide-react'
import { Button, IconButton } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import { Chip } from '@/components/ui/chip'
import { ConfirmDialog } from '@/components/ui/confirm-dialog'
import { ErrorState, Skeleton } from '@/components/ui/feedback'
import { Field } from '@/components/ui/field'
import { Input, NativeSelect } from '@/components/ui/input'
import { KVList } from '@/components/ui/kv-list'
import { Notice } from '@/components/ui/notice'
import { Sheet, SheetContent } from '@/components/ui/sheet'
import { RelativeTime } from '@/components/ui/time'
import { ApiError, api, errorMessage, type Versioned } from '@/lib/api/client'
import { calendarQuery } from '@/lib/api/queries'
import type { Calendar, CalendarUpdate } from '@/lib/api/types'
import { formatCount } from '@/lib/format'
import { useAppMutation } from '@/lib/mutation'
import { useCan } from '@/lib/session'
import { timeZones } from '@/lib/timezones'
import { CalendarDot } from './CalendarDot'
import { RadioCards, SheetSection, SwitchRow } from './controls'
import { CONFLICT_OPTIONS, HIDDEN_FIELDS, POLICIES, PRIVACY_LEVELS, PUBLISHED_ACTIONS, RESTRICTION_FLAGS } from './policy'
import { PROVIDER_LABEL, PolicyBadge, SyncStatus } from './status'

const WIDTH = 540

/** toUpdate is the part of a calendar that can be changed. */
export function toUpdate(c: Calendar): CalendarUpdate {
  return {
    display_name: c.display_name,
    alias: c.alias,
    color_override: c.color_override,
    timezone_override: c.timezone_override,
    sync_enabled: c.sync_enabled,
    visible: c.visible,
    policy: c.policy,
    restrictions: { ...c.restrictions, hidden_fields: [...(c.restrictions.hidden_fields ?? [])] },
    publishing: {
      ...c.publishing,
      events: [...(c.publishing.events ?? [])],
      notifications: { ...c.publishing.notifications, offsets_minutes: [...(c.publishing.notifications.offsets_minutes ?? [])] },
    },
  }
}

/** CalendarSheet configures one calendar: how it shows, what MCP clients may do with it, and what is published about it. */
export function CalendarSheet({ id, onClose }: { id: string; onClose: () => void }) {
  const q = useQuery(calendarQuery(id))
  const [confirm, setConfirm] = React.useState(false)
  const dirtyRef = React.useRef(false)
  const close = () => (dirtyRef.current ? setConfirm(true) : onClose())
  const onDirty = React.useCallback((d: boolean) => void (dirtyRef.current = d), [])

  return (
    <Sheet open onOpenChange={(o) => !o && close()}>
      {q.data ? (
        <Editor current={q.data} reload={async () => (await q.refetch()).data} onDirty={onDirty} />
      ) : (
        <SheetContent width={WIDTH} title="Calendar">
          {q.isError ? (
            <ErrorState title="The calendar could not be loaded" error={q.error} onRetry={() => void q.refetch()} />
          ) : (
            <div className="flex flex-col gap-4">
              <Skeleton className="h-8 w-2/3" />
              <Skeleton className="h-40" />
              <Skeleton className="h-64" />
            </div>
          )}
        </SheetContent>
      )}
      <ConfirmDialog
        open={confirm}
        onOpenChange={setConfirm}
        tone="danger"
        title="Discard your changes?"
        description="The changes to this calendar have not been saved."
        confirmLabel="Discard"
        onConfirm={onClose}
      />
    </Sheet>
  )
}

type Errors = Record<string, string>

/** Where the server's field names show their problems; the rest go above the form. */
const ERROR_FIELDS: [RegExp, string][] = [
  [/^display_name/, 'display_name'],
  [/^alias/, 'alias'],
  [/^color_override/, 'color_override'],
  [/^timezone/, 'timezone_override'],
  [/^publishing\.notifications/, 'offsets'],
]

const HEX_COLOUR = /^#[0-9a-fA-F]{6}$/

function Editor({
  current,
  reload,
  onDirty,
}: {
  current: Versioned<Calendar>
  reload: () => Promise<Versioned<Calendar> | undefined>
  onDirty: (dirty: boolean) => void
}) {
  const qc = useQueryClient()
  const manage = useCan('calendars:manage')
  const [base, setBase] = React.useState(current)
  const [initial, setInitial] = React.useState(() => toUpdate(current.data))
  const [draft, setDraft] = React.useState(initial)
  const [errors, setErrors] = React.useState<Errors>({})
  const [formError, setFormError] = React.useState<string>()
  const [conflict, setConflict] = React.useState(false)
  const ours = React.useRef('')
  const dirty = React.useMemo(() => JSON.stringify(draft) !== JSON.stringify(initial), [draft, initial])
  // Shown facts, such as the synchronization, follow the server; the draft stays as edited.
  const c = current.data
  const readOnly = !manage

  React.useEffect(() => onDirty(dirty), [dirty, onDirty])

  const take = React.useCallback((v: Versioned<Calendar>) => {
    const d = toUpdate(v.data)
    setBase(v)
    setInitial(d)
    setDraft(d)
    setErrors({})
    setFormError(undefined)
    setConflict(false)
  }, [])

  // A newer version arrived, from the live updates or another person: take it while nothing is changed here.
  React.useEffect(() => {
    if (current.etag === base.etag || current.etag === ours.current) return
    if (dirty) return setConflict(true)
    take(current)
    // eslint-disable-next-line react-hooks/exhaustive-deps -- only a new version from the server matters
  }, [current.etag])

  const save = useAppMutation({
    mutationFn: async ({ body, etag }: { body: CalendarUpdate; etag: string }) => {
      const saved = await api.putVersioned('/calendars/{id}', { path: { id: c.id }, body, ifMatch: etag })
      ours.current = saved.etag
      qc.setQueryData(calendarQuery(c.id).queryKey, saved)
      return saved
    },
    invalidate: [['calendars', 'list'], ['accounts'], ['events']],
    silentErrors: true,
    success: (saved) => `${saved.data.name} was saved.`,
  })

  const sync = useAppMutation({
    mutationFn: () => api.post('/calendars/{id}/sync', { path: { id: c.id } }),
    invalidate: [['calendars']],
    success: `${c.name} is being synchronized.`,
  })

  const set = <K extends keyof CalendarUpdate>(key: K, value: CalendarUpdate[K]) => setDraft((d) => ({ ...d, [key]: value }))
  const setR = <K extends keyof CalendarUpdate['restrictions']>(key: K, value: CalendarUpdate['restrictions'][K]) => setDraft((d) => ({ ...d, restrictions: { ...d.restrictions, [key]: value } }))
  const setP = <K extends keyof CalendarUpdate['publishing']>(key: K, value: CalendarUpdate['publishing'][K]) => setDraft((d) => ({ ...d, publishing: { ...d.publishing, [key]: value } }))
  const setN = <K extends keyof CalendarUpdate['publishing']['notifications']>(key: K, value: CalendarUpdate['publishing']['notifications'][K]) =>
    setDraft((d) => ({ ...d, publishing: { ...d.publishing, notifications: { ...d.publishing.notifications, [key]: value } } }))
  const clearError = (k: string) => setErrors((e) => (e[k] ? Object.fromEntries(Object.entries(e).filter(([x]) => x !== k)) : e))

  const submit = async () => {
    setFormError(undefined)
    const local: Errors = {}
    if (!/^[a-z0-9_-]+$/.test(draft.alias)) local.alias = 'Lowercase letters, digits, - and _ only'
    if (draft.color_override && !HEX_COLOUR.test(draft.color_override)) local.color_override = 'Six hexadecimal digits after a #, or empty for the provider’s colour'
    if (Object.keys(local).length) return setErrors(local)
    try {
      take(await save.mutateAsync({ body: draft, etag: base.etag }))
    } catch (e) {
      if (e instanceof ApiError && e.status === 412) {
        setConflict(true)
        setFormError('Someone else changed this calendar after you opened it. Reload to see their version, then make your change again.')
      } else if (e instanceof ApiError && e.fields.length) {
        const mapped: Errors = {}
        const rest: string[] = []
        for (const [k, m] of Object.entries(e.fieldErrors())) {
          const f = ERROR_FIELDS.find(([r]) => r.test(k))?.[1]
          if (f) mapped[f] ??= m.replace(/^[\w.[\]]+: /, '')
          else rest.push(`${k}: ${m}`)
        }
        if (rest.length) setFormError(rest.join('; '))
        setErrors(mapped)
      } else setFormError(errorMessage(e))
    }
  }

  const doReload = async () => {
    const fresh = await reload()
    if (fresh) take(fresh)
  }

  const proposes = draft.policy === 'approval_required' || draft.policy === 'auto_approve'
  const reads = proposes || draft.policy === 'read_only'
  const publishing = draft.publishing
  const shownColour = draft.color_override || c.provider_color || c.color

  return (
    <SheetContent
      width={WIDTH}
      title={c.name}
      description={`${c.account_name} · ${PROVIDER_LABEL[c.provider]}${c.provider_name && c.provider_name !== c.name ? ` · ${c.provider_name}` : ''}`}
      leading={<CalendarDot color={draft.color_override && HEX_COLOUR.test(draft.color_override) ? draft.color_override : c.color} className="mt-1.5 size-3" />}
      actions={manage && <IconButton label="Synchronize now" icon={<RefreshCw className={sync.isPending ? 'animate-spin' : undefined} />} size="icon-sm" disabled={sync.isPending || !c.sync_enabled} onClick={() => sync.mutate()} />}
      footer={
        manage && (
          <>
            {dirty && <span className="mr-auto hidden text-[13px] text-secondary sm:inline">Unsaved changes</span>}
            <Button
              disabled={save.isPending || (!dirty && !conflict)}
              onClick={() => {
                if (conflict) void doReload()
                else {
                  setDraft(initial)
                  setErrors({})
                  setFormError(undefined)
                }
              }}
            >
              {conflict ? 'Take theirs' : 'Discard'}
            </Button>
            <Button variant="primary" disabled={save.isPending || !dirty} onClick={() => void submit()}>
              {save.isPending ? 'Saving…' : 'Save'}
            </Button>
          </>
        )
      }
    >
      <form
        noValidate
        autoComplete="off"
        className="flex flex-col gap-6"
        onSubmit={(e) => {
          e.preventDefault()
          if (manage && dirty) void submit()
        }}
      >
        {readOnly && <Notice>You can see this calendar’s configuration. Changing it needs the permission to manage calendars.</Notice>}
        {c.removed && <Notice tone="warning">The provider no longer lists this calendar. Its events are kept for a while, then removed.</Notice>}
        {conflict && !formError && (
          <Notice tone="warning" className="flex flex-wrap items-center justify-between gap-3">
            <span>Someone else saved a newer version. Saving yours will be refused until you reload.</span>
            <Button size="sm" onClick={() => void doReload()}>
              Reload
            </Button>
          </Notice>
        )}
        {formError && (
          <Notice tone="danger" className="flex flex-wrap items-center justify-between gap-3">
            <span>{formError}</span>
            {conflict && (
              <Button size="sm" onClick={() => void doReload()}>
                Reload
              </Button>
            )}
          </Notice>
        )}

        <fieldset disabled={readOnly} className="contents">
          <SheetSection title="General">
            <div className="grid gap-4 sm:grid-cols-2">
              <Field label="Display name" hint={`Empty shows the provider’s name, “${c.provider_name}”.`} error={errors.display_name}>
                {(p) => (
                  <Input
                    {...p}
                    value={draft.display_name}
                    placeholder={c.provider_name}
                    onChange={(e) => {
                      set('display_name', e.target.value)
                      clearError('display_name')
                    }}
                  />
                )}
              </Field>
              <Field label="Alias" required hint="Short name MCP clients and event subjects use." error={errors.alias}>
                {(p) => (
                  <Input
                    {...p}
                    className="font-mono"
                    spellCheck={false}
                    autoCapitalize="none"
                    value={draft.alias}
                    onChange={(e) => {
                      set('alias', e.target.value.toLowerCase())
                      clearError('alias')
                    }}
                  />
                )}
              </Field>
            </div>
            <div className="grid gap-4 sm:grid-cols-2">
              <Field label="Colour" error={errors.color_override} hint={draft.color_override ? 'Your own colour.' : 'The provider’s colour.'}>
                {(p) => (
                  <div className="flex items-center gap-2">
                    <input
                      type="color"
                      aria-label="Pick a colour"
                      value={HEX_COLOUR.test(shownColour) ? shownColour.toLowerCase() : undefined}
                      disabled={readOnly}
                      onChange={(e) => {
                        set('color_override', e.target.value)
                        clearError('color_override')
                      }}
                      className="h-8 w-10 shrink-0 cursor-pointer rounded-md border border-default bg-canvas p-0.5 disabled:cursor-default"
                    />
                    <Input
                      {...p}
                      className="font-mono"
                      spellCheck={false}
                      autoCapitalize="none"
                      value={draft.color_override}
                      placeholder={c.provider_color || 'Provider’s'}
                      onChange={(e) => {
                        set('color_override', e.target.value.trim())
                        clearError('color_override')
                      }}
                    />
                    {draft.color_override && !readOnly && <IconButton label="Use the provider’s colour" icon={<RotateCcw />} size="icon-sm" onClick={() => set('color_override', '')} />}
                  </div>
                )}
              </Field>
              <Field label="Time zone" hint="Kept when the provider changes its zone." error={errors.timezone_override}>
                {(p) => (
                  <NativeSelect {...p} value={draft.timezone_override} onChange={(e) => set('timezone_override', e.target.value)}>
                    <option value="">{c.provider_timezone ? `The provider’s (${c.provider_timezone.replaceAll('_', ' ')})` : 'The provider’s'}</option>
                    {[...(draft.timezone_override && !timeZones().includes(draft.timezone_override) ? [draft.timezone_override] : []), ...timeZones()].map((z) => (
                      <option key={z} value={z}>
                        {z.replaceAll('_', ' ')}
                      </option>
                    ))}
                  </NativeSelect>
                )}
              </Field>
            </div>
            <SwitchRow label="Synchronize" hint="Keep a copy of its events and follow changes." checked={draft.sync_enabled} onChange={(v) => set('sync_enabled', v)} disabled={readOnly} />
            <SwitchRow label="Show in the calendar views" hint="Hidden calendars still synchronize and follow their MCP policy." checked={draft.visible} onChange={(v) => set('visible', v)} disabled={readOnly} />
          </SheetSection>

          <SheetSection title="MCP policy" description="What MCP clients may see and do with this calendar.">
            {!c.capabilities.write && proposes && <Notice tone="warning">Chronicle has read-only access to this calendar, so approved changes cannot be applied. Grant write access at the provider first.</Notice>}
            <RadioCards
              legend="MCP policy"
              value={draft.policy}
              onChange={(v) => set('policy', v)}
              disabled={readOnly}
              options={POLICIES}
            />
          </SheetSection>

          <SheetSection title="Restrictions" description="Limits on the changes MCP clients may propose or make.">
            {!proposes && <Notice>These apply once clients may propose changes: choose “Approval required” or “Auto-approve”.</Notice>}
            <div className="grid gap-x-5 gap-y-3.5 sm:grid-cols-2">
              {RESTRICTION_FLAGS.map((f) => (
                <SwitchRow key={f.key} label={f.label} hint={f.hint} checked={draft.restrictions[f.key]} onChange={(v) => setR(f.key, v)} disabled={readOnly || !proposes} />
              ))}
            </div>
            <Field label="Overlapping events" hint={CONFLICT_OPTIONS.find((o) => o.value === draft.restrictions.conflicts)?.hint}>
              {(p) => (
                <NativeSelect {...p} disabled={readOnly || !proposes} value={draft.restrictions.conflicts} onChange={(e) => setR('conflicts', e.target.value as CalendarUpdate['restrictions']['conflicts'])}>
                  {CONFLICT_OPTIONS.map((o) => (
                    <option key={o.value} value={o.value}>
                      {o.label}
                    </option>
                  ))}
                </NativeSelect>
              )}
            </Field>
            <CheckboxGroup
              legend="Hidden from MCP clients"
              hint={reads ? 'Clients read events without these details.' : 'Apply once clients may read events.'}
              options={HIDDEN_FIELDS}
              value={draft.restrictions.hidden_fields ?? []}
              onChange={(v) => setR('hidden_fields', v)}
              disabled={readOnly || !reads}
              cols={3}
            />
          </SheetSection>

          <SheetSection title="Publishing" description="Changes to this calendar’s events sent to Pulse and webhooks.">
            <SwitchRow label="Publish events of this calendar" checked={publishing.enabled} onChange={(v) => setP('enabled', v)} disabled={readOnly} />
            <div className={publishing.enabled ? 'contents' : 'pointer-events-none flex flex-col gap-4 opacity-60'} aria-disabled={!publishing.enabled || undefined}>
              <div>
                <p className="mb-1.5 text-meta text-secondary">What is published</p>
                <RadioCards legend="Privacy of published events" value={publishing.privacy} onChange={(v) => setP('privacy', v)} disabled={readOnly || !publishing.enabled} options={PRIVACY_LEVELS} />
              </div>
              <CheckboxGroup
                legend="Changes published"
                hint="None checked publishes all of them."
                options={PUBLISHED_ACTIONS}
                value={publishing.events ?? []}
                onChange={(v) => setP('events', v)}
                disabled={readOnly || !publishing.enabled}
                cols={4}
              />
              <Offsets
                value={publishing.notifications.offsets_minutes ?? []}
                onChange={(v) => {
                  setN('offsets_minutes', v)
                  clearError('offsets')
                }}
                error={errors.offsets}
                disabled={readOnly || !publishing.enabled}
              />
              <div className="grid gap-x-5 gap-y-3.5 sm:grid-cols-2">
                <SwitchRow label="When an event starts" hint="Publish “started”." checked={publishing.notifications.at_start} onChange={(v) => setN('at_start', v)} disabled={readOnly || !publishing.enabled} />
                <SwitchRow label="When an event ends" hint="Publish “ended”." checked={publishing.notifications.at_end} onChange={(v) => setN('at_end', v)} disabled={readOnly || !publishing.enabled} />
              </div>
            </div>
          </SheetSection>
        </fieldset>

        <SheetSection title="Details">
          <KVList
            labelWidth="8.5rem"
            items={[
              { label: 'Policy now', value: <PolicyBadge policy={c.policy} /> },
              { label: 'Synchronization', value: <SyncStatus calendar={c} /> },
              c.sync.last_error && { label: 'Last error', value: <span className="text-danger-fg">{c.sync.last_error}</span> },
              { label: 'Events', value: formatCount(c.sync.events) },
              c.sync.next_sync_at && c.sync_enabled && { label: 'Next sync', value: <RelativeTime value={c.sync.next_sync_at} /> },
              { label: 'Access', value: [c.access_role, c.capabilities.write ? 'read and write' : 'read only'].filter(Boolean).join(' · ') },
              { label: 'Provider’s name', value: c.provider_name },
              { label: 'ID', value: c.id, mono: true },
            ]}
          />
        </SheetSection>
        {/* Enter in a field saves. */}
        <button type="submit" hidden aria-hidden="true" tabIndex={-1} />
      </form>
    </SheetContent>
  )
}

function CheckboxGroup<V extends string>({
  legend,
  hint,
  options,
  value,
  onChange,
  disabled,
  cols = 3,
}: {
  legend: string
  hint?: string
  options: readonly { value: V; label: string }[]
  value: string[]
  onChange: (v: V[]) => void
  disabled?: boolean
  cols?: 3 | 4
}) {
  const id = React.useId()
  return (
    <fieldset disabled={disabled} aria-describedby={hint ? `${id}-hint` : undefined} className={disabled ? 'opacity-60' : undefined}>
      <legend className="mb-2 text-meta text-secondary">{legend}</legend>
      <div className={cols === 4 ? 'grid grid-cols-2 gap-x-4 gap-y-2.5 sm:grid-cols-4' : 'grid grid-cols-2 gap-x-4 gap-y-2.5 sm:grid-cols-3'}>
        {options.map((o) => (
          <label key={o.value} className="flex items-center gap-2 text-[13px] text-primary">
            <Checkbox
              checked={value.includes(o.value)}
              disabled={disabled}
              onCheckedChange={(on) => onChange(options.filter((x) => (x.value === o.value ? on === true : value.includes(x.value))).map((x) => x.value))}
            />
            {o.label}
          </label>
        ))}
      </div>
      {hint && (
        <p id={`${id}-hint`} className="mt-1.5 text-meta font-normal text-muted">
          {hint}
        </p>
      )}
    </fieldset>
  )
}

/** minutesText is an offset as people say it: 15 min, 1 h, 1 h 30 min, 1 d. */
export function minutesText(m: number): string {
  if (m < 60) return `${m} min`
  if (m % 1440 === 0) return `${m / 1440} d`
  const h = Math.floor(m / 60)
  return m % 60 ? `${h} h ${m % 60} min` : `${h} h`
}

/** Offsets edits the minutes before an event at which "upcoming" is published. */
function Offsets({ value, onChange, error, disabled }: { value: number[]; onChange: (v: number[]) => void; error?: string; disabled?: boolean }) {
  const [text, setText] = React.useState('')
  const [local, setLocal] = React.useState<string>()
  const id = React.useId()
  const add = () => {
    const n = Number(text.trim())
    if (!text.trim() || !Number.isInteger(n) || n < 1 || n > 10_080) return setLocal('Whole minutes, from 1 to 10080 (a week)')
    setLocal(undefined)
    setText('')
    if (!value.includes(n)) onChange([...value, n].sort((a, b) => a - b))
  }
  const shown = local ?? error
  return (
    <div>
      <label htmlFor={id} className="mb-1.5 block text-meta text-secondary">
        Upcoming reminders
      </label>
      <div className="flex flex-wrap items-center gap-1.5">
        {value.length === 0 && <span className="text-[13px] text-muted">None</span>}
        {value.map((m) => (
          <Chip key={m} onRemove={disabled ? undefined : () => onChange(value.filter((x) => x !== m))} removeLabel={`${minutesText(m)} before`}>
            {minutesText(m)} before
          </Chip>
        ))}
      </div>
      {!disabled && (
        <div className="mt-2 flex items-center gap-2">
          <div className="relative w-32">
            <Input
              id={id}
              type="number"
              inputMode="numeric"
              min={1}
              className="tabular pr-12"
              value={text}
              placeholder="15"
              aria-invalid={shown ? true : undefined}
              aria-describedby={`${id}-hint`}
              onChange={(e) => {
                setText(e.target.value)
                setLocal(undefined)
              }}
              onKeyDown={(e) => {
                if (e.key === 'Enter') {
                  e.preventDefault()
                  add()
                }
              }}
            />
            <span className="pointer-events-none absolute top-1/2 right-3 -translate-y-1/2 text-meta text-muted">min</span>
          </div>
          <Button size="sm" onClick={add}>
            <Plus aria-hidden="true" /> Add
          </Button>
        </div>
      )}
      <p id={`${id}-hint`} className={shown ? 'mt-1.5 text-meta font-normal text-danger-fg' : 'mt-1.5 text-meta font-normal text-muted'}>
        {shown ?? '“Upcoming” is published this long before each event starts.'}
      </p>
    </div>
  )
}
