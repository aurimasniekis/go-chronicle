# Calendar model

Everything above the provider adapters works on one provider-neutral model,
defined in `internal/calendar`. This document describes it: events, times,
recurrence, changes to recurring events and occurrences.

## Events

An **event component** (`calendar.Event`) is one of:

- a **single event**,
- the **master** of a recurring series (`Recurrence` set, `RecurrenceID`
  empty),
- a **modified occurrence** (override) of a series (`RecurrenceID` set).

A series and its overrides share the iCalendar `UID`.

| Field | Notes |
| --- | --- |
| `uid` | iCalendar UID. Google events without `iCalUID` get `<id>@google.com`. |
| `recurrence_id` | Set on overrides: the original start, as a canonical [recurrence key](#recurrence-keys). |
| `provider_id` | Google event ID, or the CalDAV object path. |
| `status` | `confirmed`, `tentative`, `cancelled`. |
| `title`, `description`, `location` | Free text written by people (untrusted for agents). |
| `start`, `end` | [`EventTime`](#times); the end is exclusive. |
| `organizer`, `attendees` | Email, name, response (`needs_action`, `accepted`, `declined`, `tentative`), `optional`, `organizer`, `self`, `resource`. |
| `conference` | Provider, URL, ID, phone. |
| `visibility` | `default`, `public`, `private`, `confidential`. |
| `transparency` | `opaque` (busy) or `transparent` (free). |
| `recurrence` | `RRULE`, `RDATE` and `EXDATE` lines of a master, e.g. `RRULE:FREQ=WEEKLY;BYDAY=TH`, `EXDATE;TZID=Europe/Vilnius:20260312T140000`. |
| `reminders` | `use_default` and overrides (`method`, `minutes`). |
| `url`, `sequence`, `created`, `updated` | Provider bookkeeping. |

An event is **busy** when it is not cancelled and not transparent.

### Storage

Providers return **objects**: a Google event resource, or a CalDAV calendar
object resource (which can hold a master and its overrides). Chronicle keeps:

- the raw object exactly as last read (`calendar_objects.raw`, with its ETag),
  so a change rewrites only what it changes and keeps what Chronicle does not
  model (attachments, extended properties, unknown iCalendar properties);
- each normalized component (`calendar_events`, unique per
  `(calendar, uid, recurrence_id)`);
- the materialized occurrences (`calendar_occurrences`).

### Change detection

`calendar.ContentHash` fingerprints what people care about: it ignores
`created`, `updated`, `sequence`, `url` and `provider_id`, sorts attendees and
normalizes default visibility and transparency. A provider touching metadata
therefore does not produce an `updated` event.

`calendar.Diff` lists the changed fields in a fixed order (title,
description, location, start, end, status, attendees, organizer, conference,
recurrence, reminders, visibility, transparency). For attendees it reports
added and removed addresses and changed responses.

A change is classified (`calendar.ChangeKind`) as `created`, `deleted`,
`cancelled` (status became cancelled), `rescheduled` (start or end changed)
or `updated`. Removing an object yields `deleted`; a new cancelled override
yields `cancelled`.

## Times

`calendar.EventTime` is the start or end of an event:

```json
{"date": "2026-03-12"}
{"date_time": "2026-03-12T10:00:00+02:00", "time_zone": "Europe/Vilnius"}
{"date_time": "2026-03-12T10:00:00Z", "floating": true}
```

- **All-day** events are civil dates, never instants. The end date is
  exclusive: a one-day event on 12 March ends on 13 March. When an instant is
  needed (busy time, ordering) a date is read as local midnight in the
  calendar's zone.
- **Timed** events keep the IANA zone they were defined in, so a series at
  09:00 Europe/Vilnius stays at 09:00 local time across daylight-saving
  changes.
- **Floating** times (CalDAV without `TZID` or `Z`) keep their wall clock in
  the UTC fields of `date_time` and take the calendar's zone when an instant
  is needed.

Zones are loaded by IANA name; common Windows zone names sent by some
CalDAV servers (`FLE Standard Time`, `W. Europe Standard Time`, ...) and
prefixed TZIDs such as `/freeassociation.sourceforge.net/Europe/Vilnius` are
mapped to IANA names. Local times follow RFC 5545: a time skipped by a
daylight-saving change (02:30 when clocks go from 02:00 to 03:00) is read
with the offset before the gap, so it becomes 03:30, and a time that occurs
twice resolves to the earlier one.

The calendar's zone is its own `timezone` (from the provider, or set on the
calendar). When it has none, storage and occurrence expansion use UTC, while
writes and proposals use the owner's zone from the general settings.

### CalDAV time zones

When Chronicle writes an iCalendar object it adds a `VTIMEZONE` for each zone
used that the object does not already contain, generated from Go's zone data
by [`go-x/ical`](https://pkg.go.dev/github.com/aurimasniekis/go-x/ical)
(`ical.VTimezone`). It covers the times written, a month either side, and for
a recurring object 20 years past them: changes that repeat every year become
one `STANDARD` or `DAYLIGHT` observance with a yearly rule, one-off changes
get observances of their own, and a zone without changes gets a single
`STANDARD`. `UTC` times are written with `Z` and get no `VTIMEZONE`.

## Recurrence

A master's `recurrence` lines are expanded with
[`go-x/ical`](https://pkg.go.dev/github.com/aurimasniekis/go-x/ical)
(`calendar.Expand` over `ical.Expand`):

- `RRULE`, `RDATE` and `EXDATE` are supported; `RDATE;VALUE=PERIOD` lines are
  skipped. The start is always the first occurrence and counts towards
  `COUNT`; a master with only `EXDATE`s still has it. A rule with both
  `COUNT` and `UNTIL` is invalid and is not expanded.
- All-day series are expanded on dates; timed series in the zone of their
  start (the calendar's zone for a start without one), keeping their local
  time across daylight-saving changes.
- Overrides replace the occurrence with the same recurrence key; a cancelled
  override removes it. An override moved into the window from an original
  start outside it is included.
- Limits protect the server from hostile rules: a rule that needs more than
  `ical.MaxIterations` (1,048,576) instances from its start to reach the end
  of the window is not expanded, and at most 5,000 occurrences per series
  are kept per expansion.

A "this and future" change splits the series (`calendar.SplitRecurrence` over
`ical.SplitRecurrence`): the series ends with an `UNTIL` just before the
occurrence (one second earlier, the day before for an all-day series, a
floating `UNTIL` for a floating one), and the new series keeps what is left
of a `COUNT`. `RDATE` and `EXDATE` values go to the part they fall in. From
the first occurrence on, the change is to the entire series.

### Recurrence keys

Providers' recurrence IDs are converted to one canonical form so overrides
find their occurrences (`calendar.RecurrenceKey`):

| Series | Key | Example |
| --- | --- | --- |
| All-day | `YYYYMMDD` of the original date | `20260312` |
| Timed | original start as a UTC instant | `20260312T080000Z` |

Keys written by people and agents may also be RFC 3339 instants or
`YYYY-MM-DD` dates; they are normalized.

### Occurrence references

An occurrence is named by its **ref**:

- `<event id>` for a single event (or a lone override),
- `<event id>:<recurrence key>` for an occurrence of a series, e.g.
  `evt_01J...:20260312T080000Z`.

The event ID is Chronicle's ID of the series master or single event. The MCP
tools and the admin API (`GET /api/v1/occurrences/{ref}`) accept refs; a bare
event ID of a series names the whole series where a tool allows it
(`get_event`, `list_occurrences`).

### Materialization window

Occurrences are stored for a bounded window, from `sync.history_days` (default
90) days ago to `sync.future_days` (default 365) days ahead:

- a series is re-expanded whenever any component with its UID changes;
- every 6 hours the syncer re-expands every series of active calendars for
  the current window (`Syncer.RollWindow`);
- single events always have their one occurrence, whatever their date;
- overrides whose master the calendar does not have (an invitation to one
  occurrence) each stand alone.

The stored `start_at`/`end_at` of a series master span from its first
occurrence to the end of its rule, or the year 9999 for rules without `UNTIL`
or `COUNT`.

`history_days` bounds only the expansion of series; synchronized events are
not deleted by age.

## Changes to recurring events

A change to an occurrence of a series takes a **scope**:

| Scope | Meaning |
| --- | --- |
| `this_occurrence` | Only the named occurrence (default when a ref with a recurrence key is given). |
| `this_and_future` | The named occurrence and every later one: the series is split. |
| `entire_series` | The whole series. If the change names an occurrence and moves its time, the master moves by the same offset. |

An update with `this_and_future` that names a changed occurrence gives the new
part the series' own fields at that occurrence's place in the series, plus what
the update asks for; the changed occurrence's own title, time and other fields
are not taken over.

In a new guest list (`attendees`), a guest who is already on the event keeps
their entry at the provider: the answer and name stay when the list leaves them
out, and so does what Chronicle does not model. `optional` is taken from the
list. Guests who share an address cannot be changed here, so a list has to leave
them as they are; each keeps their own entry. A new e-mail address listed twice
is added once.

Without a recurrence key in the ref, a change to a series is `entire_series`.
`update_event` with `recurrence` is only meaningful with `entire_series`.

An update of the entire series is refused when it would move or remove the
original start of a changed or cancelled occurrence: a new start, time zone,
all-day or recurrence rule, or a rule without the `EXDATE` of a cancelled one.
The changed occurrence could show beside the series on the same date, and the
cancelled one come back. Make such a change in the calendar app, or use
`this_and_future` from an occurrence after every changed or cancelled one.
Chronicle checks what it has stored, when the update is asked for or edited and
again right before it is written. A new title, place, guest list or end leaves
the original starts as they are and is not refused.

### Moving to another calendar

A move copies the event and then deletes the original. The copy is made of what
Chronicle models: title, description, location, start and end, status,
visibility, transparency, guests with their responses, and reminders. A copy in a
CalDAV calendar also keeps the link and name of a video call.

A move never notifies guests: Chronicle asks for no e-mail about the copy or about
the removed original, so `send_updates` has no effect on a move and does not need
`allow_invitations`. The delete of a CalDAV original also asks the server to send
no reply to the organizer (`Schedule-Reply: F`, RFC 6638). A CalDAV server that
does its own scheduling may still tell guests about either step.

Everything else stays behind and goes with the original: attachments,
categories, comments, properties that Chronicle does not know, and the phone
number and ID of a video call. A CalDAV alarm that is set for a fixed time,
counted from the end, or due after the start is not copied either. An event with
a Google calendar's default reminders arrives in a CalDAV calendar without
reminders.

These moves are refused before anything is written, and the original stays:

- recurring events and single occurrences;
- an event stored together with changed occurrences although it has no recurrence
  rule (CalDAV);
- to a Google calendar, a cancelled event: Google treats cancelled events as
  deleted. Another CalDAV calendar takes it, still cancelled;
- to a Google calendar, an event with a video-call link, from CalDAV or from
  another Google calendar: Chronicle cannot hand the link over to Google. Move it
  in the calendar app. A link that is only written in the description or
  location is text and moves with it.

### Splitting a series

`calendar.SplitRecurrence` divides the recurrence at the cut occurrence:

- the **head** keeps the original series and ends before the cut: each
  `RRULE` gets `UNTIL` one second before the cut (for all-day series, the day
  before), replacing `COUNT`/`UNTIL`;
- the **tail** continues from the cut: a `COUNT` rule keeps only the
  occurrences that were left; `EXDATE`/`RDATE` values at or after the cut move
  to the tail.

An update creates the tail as a new series with the changes (and the tail's
rule unless the client gave a new one). A delete ends the head and creates
nothing. Both mark the head with an ID of the change, which calendar apps do not
show. The two provider calls are not atomic: when the second is missing,
Chronicle makes it later or says what is missing; see
[changes in two steps](mcp.md#changes-in-two-steps).

### By provider

| Scope | Google (`internal/provider/google`) | CalDAV (`internal/provider/caldav`) |
| --- | --- | --- |
| `entire_series` update | `PATCH` the master with only the changed fields, `If-Match` its ETag. | Rewrite the master component's changed properties, `PUT` with `If-Match`. |
| `entire_series` delete | `DELETE` the master (`If-Match` when the target is the master); already gone counts as done. | `DELETE` the object with `If-Match`; already gone counts as done. |
| `this_occurrence` update | `PATCH` the instance `<series id>_<recurrence key>` (Google's deterministic instance ID), or the override object itself with its ETag. | Update the existing override, or add one copied from the master (without `RRULE`/`RDATE`/`EXDATE`) with a `RECURRENCE-ID` in the form of the master's `DTSTART`; `PUT` with `If-Match`. |
| `this_occurrence` delete | `PATCH` the instance to `status: cancelled`. | Remove the override and add an `EXDATE` to the master, bump `SEQUENCE`; `PUT` with `If-Match`. |
| `this_and_future` update | `PATCH` the master's recurrence to the head (`If-Match` its ETag), then insert a new event with the tail. | Write the head into the master, drop overrides at or after the cut, `PUT`; then create a new object with UID `<new id>@chronicle` for the tail. |
| `this_and_future` delete | `PATCH` the master's recurrence to the head. | Write the head and drop later overrides, `PUT`. |

An answer of "not found" to the delete of an event or a whole series does not
show that it is gone, as a calendar that is out of reach answers the same; see
[deletes](mcp.md#outcomes).

### Answering invitations

`respond_to_event` sets the response of the attendee entry marked `self`
(Google's `self` flag; for CalDAV the entry matching the account's email). It
fails when the calendar's owner is not an attendee, and changes nothing else of
the event: the other guests' entries stay as they are. Its scope is
`this_occurrence` or `entire_series`. An answer to the entire series leaves the
answer of an already changed occurrence as it is, also when that occurrence is
the one named.
`this_and_future` is refused, as dividing the series would make the one who
answers the organizer of a new one; named with the first occurrence it means
the entire series.

A patch of Google replaces the guest list, so a response sends the whole list as
read right before the write, with only the owner's answer changed, on the
condition that the event is still the same. The owner's entry goes alone only
when Google says that it left guests out of what was read. If the event
afterwards lacks a guest it listed before, the response is `applied` with a
message (`last_error`) that names the event to check. Chronicle writes nothing
back, as that could send invitations.

### Creating events

Creates use a stable ID derived from the proposal (`proposals.NewID`:
`chr` + 32 hex characters), so a retried create finds what an earlier attempt
made instead of making a second event:

- Google: the ID is used as the event ID; a `409` on insert reads the
  existing event. A conference whose provider contains "meet" and has no URL
  requests a new Google Meet link.
- CalDAV: the object is written to `<calendar>/<id>.ics` with
  `If-None-Match: *`; UID `<id>@chronicle` unless the event has one.
