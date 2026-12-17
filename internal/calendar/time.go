package calendar

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/aurimasniekis/go-x/ical"
)

// DateLayout is the layout of a civil date.
const DateLayout = "2006-01-02"

// EventTime is the start or end of an event: a civil date for an all-day
// event, otherwise an instant with the IANA zone it was defined in. A
// floating time (CalDAV without a zone) keeps its wall clock in DateTime's
// UTC fields and takes the calendar's zone when an instant is needed.
//
// The end of an all-day event is exclusive: a one-day event on 12 March ends
// on 13 March.
type EventTime struct {
	Date     string    `json:"date,omitempty"`
	DateTime time.Time `json:"date_time,omitzero"`
	TimeZone string    `json:"time_zone,omitempty"`
	Floating bool      `json:"floating,omitempty"`
}

// ErrInvalidTime is returned for times that cannot be read.
var ErrInvalidTime = errors.New("calendar: invalid time")

// DateOf returns an all-day time.
func DateOf(d string) EventTime { return EventTime{Date: d} }

// At returns a timed EventTime in zone tz (empty: the instant's own zone).
func At(t time.Time, tz string) EventTime {
	if tz == "" && t.Location() != time.UTC && t.Location() != time.Local {
		tz = t.Location().String()
	}
	return EventTime{DateTime: t, TimeZone: tz}
}

// IsDate reports whether this is an all-day date.
func (t EventTime) IsDate() bool { return t.Date != "" }

// IsZero reports whether the time is unset.
func (t EventTime) IsZero() bool { return t.Date == "" && t.DateTime.IsZero() }

// Location returns the zone of the time, falling back to def (and to UTC).
func (t EventTime) Location(def *time.Location) *time.Location {
	if t.TimeZone != "" {
		if loc, err := LoadLocation(t.TimeZone); err == nil {
			return loc
		}
	}
	if def != nil {
		return def
	}
	return time.UTC
}

// Instant returns the moment the time denotes. A date and a floating time
// are read in def (UTC when nil): an all-day event starts at local midnight.
// A wall clock a daylight-saving change skips or repeats is resolved as RFC
// 5545 says (see [ical.EventTime.Instant]).
func (t EventTime) Instant(def *time.Location) (time.Time, error) {
	if t.Date == "" && !t.DateTime.IsZero() && !t.Floating {
		return t.DateTime, nil
	}
	e, err := t.ICal(def)
	if err != nil {
		return time.Time{}, err
	}
	return e.Instant(def), nil
}

// ICal converts the time to an [ical.EventTime]: a date, a floating time,
// or an instant in its zone. An instant without a zone of its own takes def
// (UTC when nil), the zone a series of it repeats in.
func (t EventTime) ICal(def *time.Location) (ical.EventTime, error) {
	switch {
	case t.Date != "":
		d, err := time.Parse(DateLayout, t.Date)
		if err != nil {
			return ical.EventTime{}, fmt.Errorf("%w: date %q", ErrInvalidTime, t.Date)
		}
		return ical.NewDate(d.Year(), d.Month(), d.Day()), nil
	case t.DateTime.IsZero():
		return ical.EventTime{}, fmt.Errorf("%w: no date or time", ErrInvalidTime)
	case t.Floating:
		w := t.DateTime.UTC()
		return ical.NewFloating(w.Year(), w.Month(), w.Day(), w.Hour(), w.Minute(), w.Second()), nil
	}
	return ical.NewInstant(t.DateTime.In(t.Location(def))), nil
}

// FromICal converts an [ical.EventTime] to the model. tz is the zone name
// recorded for an instant; empty takes the instant's own TZID.
func FromICal(e ical.EventTime, tz string) EventTime {
	switch e.Kind() {
	case ical.KindDate:
		return DateOf(e.Wall().Format(DateLayout))
	case ical.KindFloating:
		return EventTime{DateTime: e.Wall(), Floating: true}
	case ical.KindInstant:
		if tz == "" {
			tz = e.TZID()
		}
		return EventTime{DateTime: e.Instant(nil), TimeZone: tz}
	default:
		return EventTime{}
	}
}

// Equal reports whether both denote the same date, or the same instant in
// the same zone.
func (t EventTime) Equal(o EventTime) bool {
	if t.Date != "" || o.Date != "" {
		return t.Date == o.Date
	}
	return t.DateTime.Equal(o.DateTime) && t.TimeZone == o.TimeZone && t.Floating == o.Floating
}

// SameMoment reports whether both denote the same date or instant, whatever
// their zones.
func (t EventTime) SameMoment(o EventTime) bool {
	if t.Date != "" || o.Date != "" {
		return t.Date == o.Date
	}
	return t.DateTime.Equal(o.DateTime) && t.Floating == o.Floating
}

// String formats the time for people and logs.
func (t EventTime) String() string {
	switch {
	case t.Date != "":
		return t.Date
	case t.DateTime.IsZero():
		return ""
	case t.Floating:
		return t.DateTime.UTC().Format("2006-01-02T15:04:05") + " (floating)"
	}
	loc := t.Location(time.UTC)
	return t.DateTime.In(loc).Format(time.RFC3339)
}

// Validate checks the time on its own.
func (t EventTime) Validate() error {
	if t.Date != "" {
		if !t.DateTime.IsZero() {
			return fmt.Errorf("%w: both a date and a date-time", ErrInvalidTime)
		}
		if _, err := time.Parse(DateLayout, t.Date); err != nil {
			return fmt.Errorf("%w: date %q is not YYYY-MM-DD", ErrInvalidTime, t.Date)
		}
		return nil
	}
	if t.DateTime.IsZero() {
		return fmt.Errorf("%w: no date or date-time", ErrInvalidTime)
	}
	if t.TimeZone != "" {
		if _, err := LoadLocation(t.TimeZone); err != nil {
			return fmt.Errorf("%w: unknown time zone %q", ErrInvalidTime, t.TimeZone)
		}
	}
	return nil
}

// AddDays returns the date n days after the all-day date d.
func AddDays(d string, n int) (string, error) {
	t, err := time.Parse(DateLayout, d)
	if err != nil {
		return "", fmt.Errorf("%w: date %q", ErrInvalidTime, d)
	}
	return t.AddDate(0, 0, n).Format(DateLayout), nil
}

var (
	locMu    sync.RWMutex
	locCache = map[string]*time.Location{}
)

// LoadLocation is time.LoadLocation with a cache. It accepts IANA names and
// a few Windows-style aliases providers send.
func LoadLocation(name string) (*time.Location, error) {
	name = strings.TrimSpace(name)
	if name == "" || name == "UTC" || name == "Etc/UTC" || name == "Z" {
		return time.UTC, nil
	}
	locMu.RLock()
	loc, ok := locCache[name]
	locMu.RUnlock()
	if ok {
		return loc, nil
	}
	loc, err := time.LoadLocation(name)
	if err != nil {
		if alias, ok := windowsZones[name]; ok {
			loc, err = time.LoadLocation(alias)
		}
	}
	if err != nil {
		return nil, fmt.Errorf("%w: unknown time zone %q", ErrInvalidTime, name)
	}
	locMu.Lock()
	locCache[name] = loc
	locMu.Unlock()
	return loc, nil
}

// windowsZones maps the Windows zone names some CalDAV servers (Exchange
// gateways) put in TZID to IANA names. Only common ones; others fail.
//
//nolint:gochecknoglobals // read-only table
var windowsZones = map[string]string{
	"FLE Standard Time":              "Europe/Vilnius",
	"GTB Standard Time":              "Europe/Bucharest",
	"W. Europe Standard Time":        "Europe/Berlin",
	"Central Europe Standard Time":   "Europe/Budapest",
	"Romance Standard Time":          "Europe/Paris",
	"GMT Standard Time":              "Europe/London",
	"Eastern Standard Time":          "America/New_York",
	"Central Standard Time":          "America/Chicago",
	"Mountain Standard Time":         "America/Denver",
	"Pacific Standard Time":          "America/Los_Angeles",
	"UTC":                            "UTC",
	"Russian Standard Time":          "Europe/Moscow",
	"Tokyo Standard Time":            "Asia/Tokyo",
	"China Standard Time":            "Asia/Shanghai",
	"India Standard Time":            "Asia/Kolkata",
	"AUS Eastern Standard Time":      "Australia/Sydney",
	"E. Europe Standard Time":        "Europe/Chisinau",
	"Central European Standard Time": "Europe/Warsaw",
}

// RecurrenceKey is the canonical recurrence ID of an occurrence starting at
// t: "20060102" for an all-day series, otherwise the UTC instant
// "20060102T150405Z". Providers' recurrence IDs are converted to it, so
// overrides find their occurrences.
func RecurrenceKey(t time.Time, allDay bool) string {
	if allDay {
		return ical.RecurrenceKey(ical.NewDate(t.Year(), t.Month(), t.Day()))
	}
	return ical.RecurrenceKey(ical.NewInstant(t.UTC()))
}

// RecurrenceKeyOf is RecurrenceKey for an EventTime; a floating time is read
// in def.
func RecurrenceKeyOf(t EventTime, def *time.Location) (string, error) {
	e, err := t.ICal(def)
	if err != nil {
		return "", err
	}
	return recurrenceKey(e, def), nil
}

// recurrenceKey is Chronicle's key of an ical time: a date, or the UTC
// instant (floating times read in def), never a floating key.
func recurrenceKey(e ical.EventTime, def *time.Location) string {
	if e.IsDate() {
		return ical.RecurrenceKey(e)
	}
	return ical.RecurrenceKey(ical.NewInstant(e.Instant(def).UTC()))
}

// ParseRecurrenceKey reads a canonical recurrence ID, as an all-day date or
// a UTC instant. It also accepts RFC 3339 instants and YYYY-MM-DD dates, the
// forms people and agents write.
func ParseRecurrenceKey(k string) (ical.EventTime, error) {
	switch {
	case len(k) == len(DateLayout):
		if d, err := time.Parse(DateLayout, k); err == nil {
			return ical.NewDate(d.Year(), d.Month(), d.Day()), nil
		}
	case len(k) == 8 || len(k) == 16 && strings.HasSuffix(k, "Z"):
		if e, err := ical.ParseRecurrenceKey(k); err == nil {
			return e, nil
		}
	default:
		if t, err := time.Parse(time.RFC3339, k); err == nil {
			return ical.NewInstant(t.UTC()), nil
		}
	}
	return ical.EventTime{}, fmt.Errorf("%w: recurrence ID %q", ErrInvalidTime, k)
}

// NormalizeRecurrenceKey converts any accepted form to the canonical one.
func NormalizeRecurrenceKey(k string) (string, error) {
	if k == "" {
		return "", nil
	}
	e, err := ParseRecurrenceKey(k)
	if err != nil {
		return "", err
	}
	return ical.RecurrenceKey(e), nil
}
