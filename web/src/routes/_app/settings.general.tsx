import * as React from 'react'
import { Link, createFileRoute } from '@tanstack/react-router'
import { useQuery } from '@tanstack/react-query'
import { THEMES } from '@/components/shell/themes'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import { ErrorState, Skeleton } from '@/components/ui/feedback'
import { KVList } from '@/components/ui/kv-list'
import { Segmented } from '@/components/ui/segmented'
import { RelativeTime } from '@/components/ui/time'
import { HealthStatus } from '@/features/settings/HealthStatus'
import { Row, SectionForm, SelectField, TextField, useSectionForm, type Parsed } from '@/features/settings/SectionForm'
import { SettingsPage, SettingsSection } from '@/features/settings/SettingsPage'
import { Checker } from '@/features/settings/units'
import { api } from '@/lib/api/client'
import { generalSettingsVersionedQuery, healthQuery, versionQuery } from '@/lib/api/queries'
import type { GeneralSettings } from '@/lib/api/types'
import { formatDateTime } from '@/lib/format'
import { useCan } from '@/lib/session'
import { timeZones } from '@/lib/timezones'
import { setTheme, useUI, type Theme } from '@/lib/ui-store'

export const Route = createFileRoute('/_app/settings/general')({ component: General })

function General() {
  const version = useQuery(versionQuery)
  const seesHealth = useCan('settings:read')
  const theme = useUI((s) => s.theme)
  const v = version.data
  return (
    <SettingsPage title="General" description="This installation, your time zone and working hours, and how it looks in your browser.">
      {seesHealth && <Preferences />}
      <SettingsSection title="Appearance" description="Kept in this browser.">
        <Segmented label="Theme" value={theme} onValueChange={(t: Theme) => setTheme(t)} options={THEMES.map((t) => ({ value: t.value, label: t.label, icon: <t.icon aria-hidden="true" /> }))} />
      </SettingsSection>
      {seesHealth && <Status />}
      <SettingsSection title="About">
        {version.isPending && <Skeleton className="h-24" />}
        {version.isError && <ErrorState title="The version could not be loaded" error={version.error} onRetry={() => void version.refetch()} className="py-4" />}
        {v && (
          <KVList
            items={[
              { label: 'Version', value: v.version, mono: true },
              v.commit && v.commit !== v.version && { label: 'Commit', value: v.commit + (v.modified ? ' (with local changes)' : ''), mono: true },
              v.date && { label: 'Built from', value: formatDateTime(v.date) },
              { label: 'Platform', value: v.platform, mono: true },
              { label: 'Go', value: v.go_version, mono: true },
            ]}
          />
        )}
      </SettingsSection>
    </SettingsPage>
  )
}

const WEEKDAYS = ['monday', 'tuesday', 'wednesday', 'thursday', 'friday', 'saturday', 'sunday'] as const

type Values = {
  service_name: string
  timezone: string
  date_format: string
  time_format: string
  week_start: string
  default_view: string
  workday_start: string
  workday_end: string
  meeting_minutes: string
  buffer_minutes: string
} & Record<`day_${(typeof WEEKDAYS)[number]}`, boolean>

function toDraft(g: GeneralSettings): Values {
  const days = Object.fromEntries(WEEKDAYS.map((d) => [`day_${d}`, (g.working_days ?? []).includes(d)])) as Record<`day_${(typeof WEEKDAYS)[number]}`, boolean>
  return {
    service_name: g.service_name,
    timezone: g.timezone,
    date_format: g.date_format,
    time_format: g.time_format,
    week_start: g.week_start,
    default_view: g.default_view,
    workday_start: g.workday_start,
    workday_end: g.workday_end,
    meeting_minutes: String(g.meeting_minutes || ''),
    buffer_minutes: String(g.buffer_minutes || ''),
    ...days,
  }
}

const HHMM = /^([01]\d|2[0-3]):[0-5]\d$/

function fromDraft(v: Values, base: GeneralSettings): Parsed<GeneralSettings> {
  const c = new Checker()
  c.check(HHMM.test(v.workday_start), 'workday_start', 'A time such as 09:00')
  c.check(HHMM.test(v.workday_end), 'workday_end', 'A time such as 17:30')
  c.check(!HHMM.test(v.workday_start) || !HHMM.test(v.workday_end) || v.workday_start < v.workday_end, 'workday_end', 'After the start of the day')
  const working = WEEKDAYS.filter((d) => v[`day_${d}`])
  c.check(working.length > 0, 'day_monday', 'Choose at least one day')
  const value: GeneralSettings = {
    ...base,
    service_name: v.service_name.trim(),
    timezone: v.timezone,
    date_format: v.date_format as GeneralSettings['date_format'],
    time_format: v.time_format as GeneralSettings['time_format'],
    week_start: v.week_start as GeneralSettings['week_start'],
    default_view: v.default_view as GeneralSettings['default_view'],
    workday_start: v.workday_start,
    workday_end: v.workday_end,
    working_days: working,
    meeting_minutes: c.number('meeting_minutes', v.meeting_minutes, { whole: true, min: 5, required: true, message: 'Whole minutes, at least 5' }),
    buffer_minutes: c.number('buffer_minutes', v.buffer_minutes, { whole: true, message: 'Whole minutes' }),
  }
  return c.ok ? { value } : { errors: c.errors }
}

/** Preferences are the owner's: the zone, formats and working hours every view and the availability answers use. */
function Preferences() {
  const query = useQuery(generalSettingsVersionedQuery)
  const manage = useCan('settings:manage')
  return (
    <SectionForm
      noun="The general settings"
      query={query}
      queryKey={generalSettingsVersionedQuery.queryKey}
      invalidate={[['settings', 'general']]}
      toDraft={toDraft}
      fromDraft={fromDraft}
      put={(body, etag) => api.putVersioned('/settings/general', { body, ifMatch: etag })}
      fields={{ working_days: 'day_monday' }}
      readOnly={!manage}
    >
      {(v) => (
        <>
          <SettingsSection title="Time and display" description="Used by the calendar views, agendas and what MCP clients are told about your availability.">
            <div className="flex flex-col gap-4">
              <Row>
                <TextField name="service_name" label="Name of this service" placeholder="Chronicle" hint="Shown to MCP clients and in published events." />
                <SelectField name="timezone" label="Time zone" options={zoneOptions(v.timezone)} hint="Your zone; events are shown in it. Until it is saved here, the server’s own zone (TZ) is used." />
              </Row>
              <Row cols={3}>
                <SelectField
                  name="date_format"
                  label="Date format"
                  options={[
                    { value: 'iso', label: '2026-03-12' },
                    { value: 'eu', label: '12/03/2026' },
                    { value: 'us', label: '03/12/2026' },
                  ]}
                />
                <SelectField
                  name="time_format"
                  label="Time format"
                  options={[
                    { value: '24h', label: '24-hour (14:30)' },
                    { value: '12h', label: '12-hour (2:30 pm)' },
                  ]}
                />
                <SelectField
                  name="week_start"
                  label="Week starts on"
                  options={[
                    { value: 'monday', label: 'Monday' },
                    { value: 'sunday', label: 'Sunday' },
                    { value: 'saturday', label: 'Saturday' },
                  ]}
                />
              </Row>
              <Row cols={3}>
                <SelectField
                  name="default_view"
                  label="Calendar opens in"
                  options={[
                    { value: 'week', label: 'Week view' },
                    { value: 'agenda', label: 'Agenda' },
                  ]}
                />
              </Row>
            </div>
          </SettingsSection>
          <SettingsSection title="Working hours" description="The calendar scrolls to them, and MCP clients use them to suggest meeting times.">
            <div className="flex flex-col gap-4">
              <WorkingDays />
              <Row cols={2}>
                <TextField name="workday_start" label="Day starts" placeholder="09:00" mono />
                <TextField name="workday_end" label="Day ends" placeholder="17:30" mono />
              </Row>
              <Row cols={2}>
                <TextField name="meeting_minutes" label="Default meeting length" unit="min" number="whole" />
                <TextField name="buffer_minutes" label="Buffer around meetings" unit="min" number="whole" placeholder="None" hint="Free time kept before and after meetings." />
              </Row>
            </div>
          </SettingsSection>
        </>
      )}
    </SectionForm>
  )
}

function zoneOptions(current: string) {
  const zones = timeZones()
  return (zones.includes(current) || !current ? zones : [current, ...zones]).map((z) => ({ value: z, label: z.replaceAll('_', ' ') }))
}

const DAY_LABELS: Record<(typeof WEEKDAYS)[number], string> = { monday: 'Mon', tuesday: 'Tue', wednesday: 'Wed', thursday: 'Thu', friday: 'Fri', saturday: 'Sat', sunday: 'Sun' }

function WorkingDays() {
  const { draft, set, errors, readOnly } = useSectionForm()
  const id = React.useId()
  const error = errors.day_monday
  return (
    <fieldset aria-describedby={error ? `${id}-err` : undefined}>
      <legend className="mb-1.5 text-meta text-secondary">Working days</legend>
      <div className="flex flex-wrap gap-x-4 gap-y-2">
        {WEEKDAYS.map((d) => (
          <label key={d} className="flex items-center gap-2 text-[13px] text-primary">
            <Checkbox checked={draft[`day_${d}`] === true} disabled={readOnly} onCheckedChange={(on) => set(`day_${d}`, on === true)} aria-invalid={d === 'monday' && !!error ? true : undefined} />
            {DAY_LABELS[d]}
          </label>
        ))}
      </div>
      {error && (
        <p id={`${id}-err`} className="mt-1.5 text-meta font-normal text-danger-fg">
          {error}
        </p>
      )}
    </fieldset>
  )
}

function Status() {
  const health = useQuery(healthQuery)
  const h = health.data
  const bad = h?.checks?.filter((c) => c.status !== 'ok') ?? []
  return (
    <SettingsSection
      title="Status"
      actions={
        <Button asChild size="sm">
          <Link to="/settings/health">All checks</Link>
        </Button>
      }
    >
      {health.isPending && <Skeleton className="h-5 w-40" />}
      {health.isError && <ErrorState title="The status could not be loaded" error={health.error} onRetry={() => void health.refetch()} className="py-4" />}
      {h && (
        <div className="flex flex-wrap items-center gap-x-3 gap-y-2 text-[13px] text-secondary">
          <HealthStatus status={h.status} />
          <span>{bad.length === 0 ? `All ${h.checks?.length ?? 0} checks pass` : `Needs attention: ${bad.map((c) => c.name).join(', ')}`}</span>
          <span className="text-muted">
            checked <RelativeTime value={h.checked_at} />
          </span>
        </div>
      )}
    </SettingsSection>
  )
}
