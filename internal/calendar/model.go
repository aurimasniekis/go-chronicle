// Package calendar is Chronicle's provider-neutral calendar model: event
// times with their zones, events, attendees, recurrence, occurrences and the
// differences between two versions of an event.
//
// The model keeps calendar semantics: an all-day event is a date, never an
// instant; a timed event keeps the IANA zone it was defined in, so a series
// at 09:00 Europe/Vilnius stays at 09:00 local time across daylight-saving
// changes; a CalDAV floating time stays floating.
package calendar

import (
	"time"
)

// Event statuses.
const (
	StatusConfirmed = "confirmed"
	StatusTentative = "tentative"
	StatusCancelled = "cancelled"
)

// Transparency values: whether an event makes its owner busy.
const (
	Opaque      = "opaque"
	Transparent = "transparent"
)

// Visibility values.
const (
	VisibilityDefault      = "default"
	VisibilityPublic       = "public"
	VisibilityPrivate      = "private"
	VisibilityConfidential = "confidential"
)

// Attendee responses.
const (
	ResponseNeedsAction = "needs_action"
	ResponseAccepted    = "accepted"
	ResponseDeclined    = "declined"
	ResponseTentative   = "tentative"
)

// Recurrence scopes of a change to a recurring event.
const (
	ScopeThisOccurrence = "this_occurrence"
	ScopeThisAndFuture  = "this_and_future"
	ScopeEntireSeries   = "entire_series"
)

// Event is one event component: a single event, the master of a series, or
// a modified occurrence of a series (RecurrenceID set).
type Event struct {
	// UID is the iCalendar UID, shared by a series and its modified
	// occurrences.
	UID string `json:"uid"`
	// RecurrenceID is set on a modified occurrence: the original start of
	// the occurrence it replaces, in the canonical form of [RecurrenceKey].
	RecurrenceID string `json:"recurrence_id,omitempty"`
	// ProviderID is the provider's identifier of this component: a Google
	// event ID, or a CalDAV object path (with "#" and the recurrence ID for
	// an override).
	ProviderID string `json:"provider_id,omitempty"`

	Status      string `json:"status"`
	Title       string `json:"title"`
	Description string `json:"description,omitempty"`
	Location    string `json:"location,omitempty"`

	Start EventTime `json:"start"`
	End   EventTime `json:"end"`

	Organizer  *Person     `json:"organizer,omitempty"`
	Attendees  []Attendee  `json:"attendees,omitempty"`
	Conference *Conference `json:"conference,omitempty"`

	Visibility   string `json:"visibility,omitempty"`
	Transparency string `json:"transparency,omitempty"`

	// Recurrence holds RRULE, RDATE and EXDATE lines of a series master,
	// such as "RRULE:FREQ=WEEKLY;BYDAY=TH" or
	// "EXDATE;TZID=Europe/Vilnius:20260312T140000".
	Recurrence []string `json:"recurrence,omitempty"`

	Reminders *Reminders `json:"reminders,omitempty"`

	// URL is where the event opens at the provider (Google's htmlLink).
	URL      string `json:"url,omitempty"`
	Sequence int    `json:"sequence,omitempty"`

	Created time.Time `json:"created,omitzero"`
	Updated time.Time `json:"updated,omitzero"`
}

// Person is an organizer or attendee.
type Person struct {
	Email string `json:"email,omitempty"`
	Name  string `json:"name,omitempty"`
	Self  bool   `json:"self,omitempty"`
}

// Attendee is a guest of an event.
type Attendee struct {
	Email     string `json:"email"`
	Name      string `json:"name,omitempty"`
	Response  string `json:"response,omitempty"`
	Optional  bool   `json:"optional,omitempty"`
	Organizer bool   `json:"organizer,omitempty"`
	Self      bool   `json:"self,omitempty"`
	Resource  bool   `json:"resource,omitempty"`
}

// Conference is the video call of an event.
type Conference struct {
	Provider string `json:"provider,omitempty"`
	URL      string `json:"url,omitempty"`
	ID       string `json:"id,omitempty"`
	Phone    string `json:"phone,omitempty"`
}

// Reminders are the alarms of an event.
type Reminders struct {
	UseDefault bool       `json:"use_default,omitempty"`
	Overrides  []Reminder `json:"overrides,omitempty"`
}

// Reminder is one alarm.
type Reminder struct {
	Method  string `json:"method"`
	Minutes int    `json:"minutes"`
}

// AllDay reports whether the event is all-day.
func (e *Event) AllDay() bool { return e.Start.IsDate() }

// IsRecurring reports whether the event is the master of a series.
func (e *Event) IsRecurring() bool { return len(e.Recurrence) > 0 && e.RecurrenceID == "" }

// Busy reports whether the event makes its attendees busy.
func (e *Event) Busy() bool {
	return e.Status != StatusCancelled && e.Transparency != Transparent
}

// Clone returns a deep copy.
func (e *Event) Clone() *Event {
	if e == nil {
		return nil
	}
	c := *e
	if e.Organizer != nil {
		o := *e.Organizer
		c.Organizer = &o
	}
	c.Attendees = append([]Attendee(nil), e.Attendees...)
	if e.Conference != nil {
		cf := *e.Conference
		c.Conference = &cf
	}
	c.Recurrence = append([]string(nil), e.Recurrence...)
	if e.Reminders != nil {
		r := *e.Reminders
		r.Overrides = append([]Reminder(nil), e.Reminders.Overrides...)
		c.Reminders = &r
	}
	return &c
}

// Duration is the length of the event, in days for an all-day event
// (as a duration of whole days) and as an exact duration otherwise.
func (e *Event) Duration(loc *time.Location) time.Duration {
	s, err1 := e.Start.Instant(loc)
	en, err2 := e.End.Instant(loc)
	if err1 != nil || err2 != nil || !en.After(s) {
		return 0
	}
	return en.Sub(s)
}

// Private reports whether the event's details are for its calendar's owner
// only (private or confidential); others see it as busy time.
func (e *Event) Private() bool {
	return e != nil && (e.Visibility == VisibilityPrivate || e.Visibility == VisibilityConfidential)
}
