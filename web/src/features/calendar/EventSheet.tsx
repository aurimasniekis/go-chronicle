import type * as React from 'react'
import { Link } from '@tanstack/react-router'
import { CalendarDays, Check, CircleHelp, Clock, ExternalLink, Lock, MapPin, Repeat, Sparkles, Users, Video, X } from 'lucide-react'
import { Badge } from '@/components/ui/badge'
import { Sheet, SheetContent } from '@/components/ui/sheet'
import { CalendarDot } from '@/features/calendars/CalendarDot'
import type { Attendee, Calendar } from '@/lib/api/types'
import { cn } from '@/lib/utils'
import type { CalendarItem } from './model'
import { clockRange, longDate, shortDate, zoneLabel, type DisplayPrefs } from './prefs'
import { plainText, safeURL } from './text'
import { addDays, keyAt } from './time'

interface Props {
  item: CalendarItem | undefined
  calendar: Calendar | undefined
  prefs: DisplayPrefs
  onClose: () => void
}

/** EventSheet shows one event: when, where, who and what. Everything in it is the organizer's text, shown as text. */
export function EventSheet({ item, calendar, prefs, onClose }: Props) {
  return (
    <Sheet open={!!item} onOpenChange={(o) => !o && onClose()}>
      {item && <Content item={item} calendar={calendar} prefs={prefs} />}
    </Sheet>
  )
}

function Content({ item, calendar, prefs }: { item: CalendarItem; calendar: Calendar | undefined; prefs: DisplayPrefs }) {
  const e = item.occurrence?.event
  const description = plainText(e?.description)
  const conference = safeURL(e?.conference?.url)
  const link = safeURL(e?.url)
  const attendees = [...(e?.attendees ?? [])].sort((a, b) => Number(!!b.organizer) - Number(!!a.organizer) || (a.name || a.email).localeCompare(b.name || b.email))
  const ownZone = item.occurrence?.start.time_zone
  const masked = item.private && !e?.description && !e?.location && !e?.attendees?.length && item.title === 'Busy'

  return (
    <SheetContent
      width={440}
      title={<span className={cn(item.status === 'cancelled' && 'line-through')}>{item.title}</span>}
      leading={<CalendarDot color={item.ghost ? undefined : calendar?.color} className={cn('mt-1.5', item.ghost && 'bg-mcp')} />}
    >
      <div className="flex flex-col gap-5">
        <div className="flex flex-wrap gap-1.5 empty:hidden">
          {item.ghost && (
            <Badge tone="mcp">
              <Sparkles aria-hidden="true" /> Proposed{item.ghost.client ? ` by ${item.ghost.client}` : ''}
            </Badge>
          )}
          {item.status === 'cancelled' && <Badge tone="danger">Cancelled</Badge>}
          {item.status === 'tentative' && <Badge tone="warning">Tentative</Badge>}
          {item.private && (
            <Badge>
              <Lock aria-hidden="true" /> Private
            </Badge>
          )}
          {item.recurring && (
            <Badge>
              <Repeat aria-hidden="true" /> {item.occurrence?.modified ? 'Recurring, changed occurrence' : 'Recurring'}
            </Badge>
          )}
          {item.free && <Badge tone="success">Shown as free</Badge>}
        </div>

        <ul className="flex flex-col gap-3 text-[13px] leading-5">
          <Row icon={Clock} label="When">
            <When item={item} prefs={prefs} />
            {!item.allDay && ownZone && ownZone !== prefs.timeZone && (
              <span className="block text-meta font-normal text-muted">
                {clockRange(item.startAt, item.endAt, { ...prefs, timeZone: ownZone })} in {ownZone.replaceAll('_', ' ')}
              </span>
            )}
          </Row>
          <Row icon={CalendarDays} label="Calendar">
            <span className="flex items-center gap-2">
              <span className="text-primary">{calendar?.name ?? 'Unknown calendar'}</span>
              {calendar?.alias && <span className="font-mono text-micro text-muted">{calendar.alias}</span>}
            </span>
            {calendar?.account_name && <span className="block text-meta font-normal text-muted">{calendar.account_name}</span>}
          </Row>
          {e?.location && (
            <Row icon={MapPin} label="Location">
              <span className="break-words whitespace-pre-wrap text-primary">{e.location}</span>
            </Row>
          )}
          {(conference || e?.conference?.phone) && (
            <Row icon={Video} label="Conference">
              {conference && (
                <a href={conference} target="_blank" rel="noopener noreferrer nofollow" className="inline-flex items-center gap-1 break-all hover:underline">
                  {e?.conference?.provider || 'Join meeting'}
                  <ExternalLink className="size-3 shrink-0" aria-hidden="true" />
                </a>
              )}
              {e?.conference?.phone && <span className="block text-meta font-normal text-muted">{e.conference.phone}</span>}
            </Row>
          )}
          {attendees.length > 0 && (
            <Row icon={Users} label="Attendees">
              <span className="block text-meta font-normal text-muted">{summary(attendees)}</span>
              <ul className="mt-1.5 flex flex-col gap-1.5">
                {attendees.map((a) => (
                  <AttendeeRow key={a.email || a.name} a={a} />
                ))}
              </ul>
            </Row>
          )}
          {e?.organizer && (e.organizer.name || e.organizer.email) && !attendees.some((a) => a.organizer) && (
            <Row icon={Users} label="Organizer">
              <span className="text-primary">{e.organizer.name || e.organizer.email}</span>
              {e.organizer.name && e.organizer.email && <span className="block text-meta font-normal text-muted">{e.organizer.email}</span>}
            </Row>
          )}
        </ul>

        {description && (
          <section aria-label="Description" className="rounded-md border border-subtle bg-canvas px-3 py-2.5">
            <p className="text-[13px] leading-5 break-words whitespace-pre-wrap text-secondary">{description}</p>
          </section>
        )}

        {masked && <p className="text-meta font-normal text-muted">This event is private. Its details need the permission to see private events.</p>}

        {link && (
          <a href={link} target="_blank" rel="noopener noreferrer nofollow" className="inline-flex items-center gap-1 text-[13px] hover:underline">
            Open in the provider <ExternalLink className="size-3" aria-hidden="true" />
          </a>
        )}

        {calendar && (
          <p className="text-meta font-normal text-muted">
            MCP access is decided by the calendar&rsquo;s policy.{' '}
            <Link to="/calendars" search={{ calendar: calendar.id }} className="hover:underline">
              Configure {calendar.name}
            </Link>
          </p>
        )}
      </div>
    </SheetContent>
  )
}

function When({ item, prefs }: { item: CalendarItem; prefs: DisplayPrefs }) {
  if (item.allDay && item.startDate && item.endDate) {
    const last = addDays(item.endDate, -1)
    return <span className="text-primary">{last === item.startDate ? longDate(item.startDate) : `${shortDate(item.startDate)} – ${shortDate(last)}`}</span>
  }
  const day = keyAt(item.startAt, prefs.timeZone)
  const endDay = keyAt(Math.max(item.startAt, item.endAt - 1), prefs.timeZone)
  return (
    <>
      <span className="block text-primary">{longDate(day)}</span>
      <span className="text-secondary tabular">
        {day === endDay ? clockRange(item.startAt, item.endAt, prefs) : `${clockRange(item.startAt, item.endAt, prefs)}, ends ${shortDate(endDay)}`}
        <span className="text-muted"> · {zoneLabel(item.startAt, prefs.timeZone)}</span>
      </span>
    </>
  )
}

function Row({ icon: Icon, label, children }: { icon: React.ComponentType<{ className?: string; 'aria-hidden'?: boolean }>; label: string; children: React.ReactNode }) {
  return (
    <li className="flex gap-3">
      <Icon className="mt-0.5 size-4 shrink-0 text-muted" aria-hidden />
      <div className="min-w-0 flex-1">
        <span className="sr-only">{label}: </span>
        {children}
      </div>
    </li>
  )
}

const RESPONSES: Record<string, { label: string; icon: React.ComponentType<{ className?: string }>; tone: string }> = {
  accepted: { label: 'Accepted', icon: Check, tone: 'text-success-fg' },
  declined: { label: 'Declined', icon: X, tone: 'text-danger-fg' },
  tentative: { label: 'Maybe', icon: CircleHelp, tone: 'text-warning-fg' },
}

function response(a: Attendee) {
  return RESPONSES[(a.response ?? '').toLowerCase()] ?? { label: 'Not answered', icon: Clock, tone: 'text-muted' }
}

function summary(list: Attendee[]): string {
  const count = (r: string) => list.filter((a) => (a.response ?? '').toLowerCase() === r).length
  const parts = [`${list.length} ${list.length === 1 ? 'guest' : 'guests'}`]
  const yes = count('accepted')
  const no = count('declined')
  const maybe = count('tentative')
  if (yes) parts.push(`${yes} yes`)
  if (maybe) parts.push(`${maybe} maybe`)
  if (no) parts.push(`${no} no`)
  const waiting = list.length - yes - no - maybe
  if (waiting) parts.push(`${waiting} awaiting`)
  return parts.join(', ')
}

function AttendeeRow({ a }: { a: Attendee }) {
  const r = response(a)
  return (
    <li className="flex items-start gap-2">
      <r.icon className={cn('mt-0.5 size-3.5 shrink-0', r.tone)} aria-hidden="true" />
      <div className="min-w-0 flex-1">
        <span className="flex flex-wrap items-center gap-x-1.5 text-primary">
          <span className="truncate">{a.name || a.email}</span>
          {a.self && <span className="text-meta font-normal text-muted">(you)</span>}
          {a.organizer && <Badge>Organizer</Badge>}
          {a.optional && <span className="text-meta font-normal text-muted">optional</span>}
          <span className="sr-only">, {r.label}</span>
        </span>
        {a.name && a.email && <span className="block truncate text-meta font-normal text-muted">{a.email}</span>}
      </div>
    </li>
  )
}
