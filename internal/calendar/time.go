package calendar

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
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
func (t EventTime) Instant(def *time.Location) (time.Time, error) {
	if def == nil {
		def = time.UTC
	}
	switch {
	case t.Date != "":
		d, err := time.ParseInLocation(DateLayout, t.Date, def)
		if err != nil {
			return time.Time{}, fmt.Errorf("%w: date %q", ErrInvalidTime, t.Date)
		}
		return d, nil
	case t.DateTime.IsZero():
		return time.Time{}, fmt.Errorf("%w: no date or time", ErrInvalidTime)
	case t.Floating:
		w := t.DateTime.UTC()
		return time.Date(w.Year(), w.Month(), w.Day(), w.Hour(), w.Minute(), w.Second(), 0, t.Location(def)), nil
	}
	return t.DateTime, nil
}

// Local returns the instant in the time's own zone (def for floating times).
func (t EventTime) Local(def *time.Location) (time.Time, error) {
	i, err := t.Instant(def)
	if err != nil {
		return i, err
	}
	return i.In(t.Location(def)), nil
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

// ErrNonexistentTime is returned for a local time that a daylight-saving
// change skips, such as 03:30 on the night clocks go from 03:00 to 04:00.
var ErrNonexistentTime = errors.New("calendar: the local time does not exist in that time zone")

// ParseLocal reads "2006-01-02T15:04[:05]" as a wall-clock time in loc. A
// time skipped by a daylight-saving change is refused with
// [ErrNonexistentTime]; a time that occurs twice (when clocks go back) is
// the first, earlier one.
func ParseLocal(s string, loc *time.Location) (time.Time, error) {
	var w time.Time
	var err error
	for _, layout := range []string{"2006-01-02T15:04:05", "2006-01-02T15:04", "2006-01-02 15:04:05", "2006-01-02 15:04"} {
		if w, err = time.Parse(layout, s); err == nil {
			break
		}
	}
	if err != nil {
		return time.Time{}, fmt.Errorf("%w: %q is not a local date-time", ErrInvalidTime, s)
	}
	return Wall(w.Year(), w.Month(), w.Day(), w.Hour(), w.Minute(), w.Second(), loc)
}

// Wall returns the wall-clock time in loc, refusing a time a daylight-saving
// change skips and choosing the earlier of two that occur twice.
func Wall(y int, mo time.Month, d, h, mi, s int, loc *time.Location) (time.Time, error) {
	t := time.Date(y, mo, d, h, mi, s, 0, loc)
	if t.Hour() != h || t.Minute() != mi || t.Day() != d {
		return time.Time{}, fmt.Errorf("%w: %04d-%02d-%02d %02d:%02d in %s", ErrNonexistentTime, y, mo, d, h, mi, loc)
	}
	// An earlier instant an hour (or the zone's offset change) before may
	// show the same wall clock: then the time is ambiguous; take the first.
	for _, back := range []time.Duration{time.Hour, 30 * time.Minute, 2 * time.Hour} {
		e := t.Add(-back)
		if e.Hour() == h && e.Minute() == mi && e.Day() == d {
			return e, nil
		}
	}
	return t, nil
}

// RecurrenceKey is the canonical recurrence ID of an occurrence starting at
// t: "20060102" for an all-day series, otherwise the UTC instant
// "20060102T150405Z". Providers' recurrence IDs are converted to it, so
// overrides find their occurrences.
func RecurrenceKey(t time.Time, allDay bool) string {
	if allDay {
		return t.Format("20060102")
	}
	return t.UTC().Format("20060102T150405Z")
}

// RecurrenceKeyOf is RecurrenceKey for an EventTime.
func RecurrenceKeyOf(t EventTime, def *time.Location) (string, error) {
	if t.IsDate() {
		d, err := time.Parse(DateLayout, t.Date)
		if err != nil {
			return "", fmt.Errorf("%w: date %q", ErrInvalidTime, t.Date)
		}
		return d.Format("20060102"), nil
	}
	i, err := t.Instant(def)
	if err != nil {
		return "", err
	}
	return RecurrenceKey(i, false), nil
}

// ParseRecurrenceKey reads a canonical recurrence ID, as an all-day date or
// an instant. It also accepts RFC 3339 instants and YYYY-MM-DD dates, the
// forms people and agents write.
func ParseRecurrenceKey(k string) (t time.Time, allDay bool, err error) {
	switch {
	case len(k) == 8:
		t, err = time.Parse("20060102", k)
		return t, true, err
	case len(k) == len(DateLayout):
		t, err = time.Parse(DateLayout, k)
		return t, true, err
	case strings.HasSuffix(k, "Z") && len(k) == 16:
		t, err = time.Parse("20060102T150405Z", k)
		return t, false, err
	}
	t, err = time.Parse(time.RFC3339, k)
	if err != nil {
		return t, false, fmt.Errorf("%w: recurrence ID %q", ErrInvalidTime, k)
	}
	return t.UTC(), false, nil
}

// NormalizeRecurrenceKey converts any accepted form to the canonical one.
func NormalizeRecurrenceKey(k string) (string, error) {
	if k == "" {
		return "", nil
	}
	t, allDay, err := ParseRecurrenceKey(k)
	if err != nil {
		return "", err
	}
	return RecurrenceKey(t, allDay), nil
}
