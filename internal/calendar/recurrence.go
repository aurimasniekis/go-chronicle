package calendar

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/aurimasniekis/go-x/ical"
)

// MaxOccurrences bounds the occurrences returned for one series in a window.
// The work of reaching the window is bounded by [ical.MaxIterations].
const MaxOccurrences = 5_000

// ErrExpansionLimit is returned when a series has more occurrences in the
// window than [MaxOccurrences] (with the first ones), or its rule needs more
// steps than [ical.MaxIterations] to reach the window (with none; the error
// then also wraps [ical.ErrTooManyInstances]).
var ErrExpansionLimit = errors.New("calendar: recurrence expansion limit reached")

// Occurrence is one instance of an event within a window.
type Occurrence struct {
	// RecurrenceID is the canonical original start; "" for a single event.
	RecurrenceID string
	Start, End   EventTime
	// StartAt and EndAt are the instants, all-day dates read in the
	// expansion's zone.
	StartAt, EndAt time.Time
	AllDay         bool
	// Override is the modified instance replacing this occurrence, if any.
	Override *Event
	// Event is what this occurrence shows: the override or the master.
	Event *Event
}

// Status is the occurrence's status.
func (o Occurrence) Status() string {
	if o.Event == nil {
		return StatusConfirmed
	}
	return o.Event.Status
}

// Expand returns the occurrences of an event that overlap [from, to), in
// start order. For a series, overrides are the modified instances (same UID,
// RecurrenceID set): they replace their occurrence (cancelled ones remove
// it), and an override moved into the window appears even when its original
// start is outside it. loc is the calendar's zone, for dates and floating
// times, and for timed series without a zone of their own. The recurrence
// itself is expanded by [ical.Expand].
func Expand(ev *Event, overrides []*Event, from, to time.Time, loc *time.Location) ([]Occurrence, error) {
	if loc == nil {
		loc = time.UTC
	}
	if !ev.IsRecurring() {
		o, err := single(ev, loc)
		if err != nil {
			return nil, err
		}
		if overlaps(o, from, to) && ev.Status != StatusCancelled {
			return []Occurrence{o}, nil
		}
		return nil, nil
	}
	master, rules, err := icalEvent(ev, loc)
	if err != nil {
		return nil, err
	}

	ovs := make([]ical.Override, 0, len(overrides))
	src := make([]*Event, 0, len(overrides))
	for _, ov := range overrides {
		rid, err := ParseRecurrenceKey(ov.RecurrenceID)
		if err != nil {
			continue
		}
		o := ical.Override{RecurrenceID: rid, Canceled: ov.Status == StatusCancelled}
		o.Start, _ = ov.Start.ICal(loc)
		o.End, _ = ov.End.ICal(loc)
		ovs = append(ovs, o)
		src = append(src, ov)
	}
	source := make(map[*ical.Override]*Event, len(ovs))
	for i := range ovs {
		source[&ovs[i]] = src[i]
	}

	// RFC 5545 allows one RRULE; several are expanded one by one and merged.
	var out []Occurrence
	seen := map[string]bool{}
	for _, rule := range rules {
		master.RRule = rule
		occ, err := ical.Expand(master, ovs, from, to, loc)
		if errors.Is(err, ical.ErrTooManyInstances) {
			return nil, fmt.Errorf("%w: %w", ErrExpansionLimit, err)
		}
		if err != nil {
			return nil, fmt.Errorf("calendar: %w", err)
		}
		for _, o := range occ {
			key := recurrenceKey(o.RecurrenceID, loc)
			if seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, occurrence(ev, o, source[o.Override], key, loc))
		}
	}
	slices.SortStableFunc(out, func(a, b Occurrence) int { return a.StartAt.Compare(b.StartAt) })
	if len(out) > MaxOccurrences {
		return out[:MaxOccurrences], ErrExpansionLimit
	}
	return out, nil
}

// occurrence converts an expanded instance; ov is the override it shows.
func occurrence(ev *Event, o ical.Occurrence, ov *Event, key string, loc *time.Location) Occurrence {
	out := Occurrence{
		RecurrenceID: key,
		Start:        FromICal(o.Start, ""),
		End:          FromICal(o.End, ""),
		StartAt:      o.Start.Instant(loc),
		EndAt:        o.End.Instant(loc),
		Event:        ev,
	}
	// Instances are in the master's zone: record it as the master does.
	if o.Start.Kind() == ical.KindInstant {
		out.Start.TimeZone = ev.Start.TimeZone
	}
	if o.End.Kind() == ical.KindInstant {
		out.End.TimeZone = ev.End.TimeZone
	}
	if ov != nil {
		out.Override, out.Event = ov, ov
		if !o.Override.Start.IsZero() {
			out.Start = ov.Start
		}
		if !o.Override.End.IsZero() {
			out.End = ov.End
		}
	}
	out.AllDay = out.Start.IsDate()
	return out
}

// icalEvent converts a series master, with its RRULE values apart (none
// gives one empty rule).
func icalEvent(ev *Event, loc *time.Location) (ical.Event, []string, error) {
	start, err := ev.Start.ICal(loc)
	if err != nil {
		return ical.Event{}, nil, err
	}
	end, _ := ev.End.ICal(loc) // none: the length is the rule's default
	master := ical.Event{Start: start, End: end}
	var rules []string
	for _, line := range ev.Recurrence {
		name, params, values, err := recurrenceLine(line)
		if err != nil {
			return ical.Event{}, nil, err
		}
		switch name {
		case "RRULE":
			rules = append(rules, lenientRule(values))
		case "RDATE", "EXDATE":
			times, err := lineTimes(params, values, start.Location())
			if err != nil {
				return ical.Event{}, nil, fmt.Errorf("calendar: %s %q: %w", name, values, err)
			}
			if name == "RDATE" {
				master.RDates = append(master.RDates, times...)
			} else {
				master.ExDates = append(master.ExDates, times...)
			}
		}
	}
	if len(rules) == 0 {
		rules = []string{""}
	}
	return master, rules, nil
}

// lenientRule drops COUNT from a rule that also has UNTIL. RFC 5545 forbids
// both, and ical refuses such a rule, but some producers write them, mostly
// with UNTIL computed from COUNT: keeping UNTIL keeps the series rather than
// losing every occurrence of it.
func lenientRule(rule string) string {
	parts := strings.Split(rule, ";")
	var until, count bool
	for _, p := range parts {
		k, _, _ := strings.Cut(strings.ToUpper(strings.TrimSpace(p)), "=")
		until = until || k == "UNTIL"
		count = count || k == "COUNT"
	}
	if !until || !count {
		return rule
	}
	return strings.Join(slices.DeleteFunc(parts, func(p string) bool {
		k, _, _ := strings.Cut(strings.ToUpper(strings.TrimSpace(p)), "=")
		return k == "COUNT"
	}), ";")
}

// recurrenceLine splits an RRULE, RDATE or EXDATE line into its upper-case
// name, its parameters and its value.
func recurrenceLine(line string) (name string, params []string, value string, err error) {
	head, value, ok := strings.Cut(strings.TrimSpace(line), ":")
	if !ok {
		return "", nil, "", fmt.Errorf("calendar: recurrence line %q has no value", line)
	}
	parts := strings.Split(head, ";")
	return strings.ToUpper(parts[0]), parts[1:], value, nil
}

// lineTimes reads the values of an RDATE or EXDATE line. A value without a
// TZID is in zone, the zone of the series (floating when nil). Periods are
// skipped: they are rare and their start alone would be wrong.
func lineTimes(params []string, values string, zone *time.Location) ([]ical.EventTime, error) {
	loc := zone
	for _, p := range params {
		k, v, _ := strings.Cut(p, "=")
		switch strings.ToUpper(k) {
		case "VALUE":
			if strings.EqualFold(v, "PERIOD") {
				return nil, nil
			}
		case "TZID":
			if l, err := LoadLocation(strings.Trim(v, `"`)); err == nil {
				loc = l
			}
		}
	}
	var out []ical.EventTime
	for v := range strings.SplitSeq(values, ",") {
		e, err := ical.ParseEventTimeIn(strings.TrimSpace(v), loc)
		if err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, nil
}

func single(ev *Event, loc *time.Location) (Occurrence, error) {
	s, err := ev.Start.Instant(loc)
	if err != nil {
		return Occurrence{}, err
	}
	e, err := ev.End.Instant(loc)
	if err != nil || ev.End.IsZero() {
		e = s
		if ev.AllDay() {
			e = s.AddDate(0, 0, 1)
		}
	}
	end := ev.End
	if end.IsZero() {
		end = ev.Start
		if ev.AllDay() {
			end.Date, _ = AddDays(ev.Start.Date, 1)
		}
	}
	return Occurrence{Start: ev.Start, End: end, StartAt: s, EndAt: e, AllDay: ev.AllDay(), Event: ev}, nil
}

// overlaps reports whether the occurrence overlaps [from, to). A zero-length
// event overlaps when it starts inside.
func overlaps(o Occurrence, from, to time.Time) bool {
	if o.EndAt.Equal(o.StartAt) {
		return !o.StartAt.Before(from) && o.StartAt.Before(to)
	}
	return o.StartAt.Before(to) && o.EndAt.After(from)
}

// SplitRecurrence divides the recurrence of a series at the occurrence with
// the recurrence ID key, for a "this and future" change: head ends the
// series before it, tail continues it from it ([ical.SplitRecurrence]). A
// COUNT rule's tail keeps only the occurrences that were left; RDATE and
// EXDATE values go to the part they fall in, other lines stay with the head.
// The occurrence must not be the first of the series
// ([ical.ErrSplitAtStart]): that change is to the entire series.
func SplitRecurrence(ev *Event, key string, loc *time.Location) (head, tail []string, err error) {
	if loc == nil {
		loc = time.UTC
	}
	at, err := ParseRecurrenceKey(key)
	if err != nil {
		return nil, nil, err
	}
	master, rules, err := icalEvent(ev, loc)
	if err != nil {
		return nil, nil, err
	}
	if len(rules) > 1 {
		return nil, nil, errors.New("calendar: a series with more than one RRULE cannot be split")
	}
	master.RRule = rules[0]
	if master.Start.IsFloating() && !at.IsDate() {
		// Keys are instants; the series runs on floating wall clocks.
		w := at.Instant(nil).In(loc)
		at = ical.NewFloating(w.Year(), w.Month(), w.Day(), w.Hour(), w.Minute(), w.Second())
	}
	h, t, err := ical.SplitRecurrence(master, at, loc)
	if err != nil {
		return nil, nil, fmt.Errorf("calendar: %w", err)
	}

	keys := func(times []ical.EventTime) map[string]bool {
		m := make(map[string]bool, len(times))
		for _, x := range times {
			m[ical.RecurrenceKey(x)] = true
		}
		return m
	}
	side := map[string][2]map[string]bool{
		"RDATE":  {keys(h.RDates), keys(t.RDates)},
		"EXDATE": {keys(h.ExDates), keys(t.ExDates)},
	}
	had := map[string]bool{}
	for _, line := range ev.Recurrence {
		name, params, value, _ := recurrenceLine(line)
		prefix, _, _ := strings.Cut(strings.TrimSpace(line), ":")
		switch name {
		case "RRULE":
			head = append(head, prefix+":"+h.RRule)
			if t.RRule != "" {
				tail = append(tail, prefix+":"+t.RRule)
			}
		case "RDATE", "EXDATE":
			times, _ := lineTimes(params, value, master.Start.Location())
			if times == nil {
				head = append(head, line) // a period: kept as it was
				continue
			}
			var hv, tv []string
			for i, v := range strings.Split(value, ",") {
				k := ical.RecurrenceKey(times[i])
				had[k] = had[k] || name == "RDATE"
				if side[name][0][k] {
					hv = append(hv, v)
				}
				if side[name][1][k] {
					tv = append(tv, v)
				}
			}
			if len(hv) > 0 {
				head = append(head, prefix+":"+strings.Join(hv, ","))
			}
			if len(tv) > 0 {
				tail = append(tail, prefix+":"+strings.Join(tv, ","))
			}
		default:
			head = append(head, line)
		}
	}
	// Instances the tail carries as RDATEs because its rule starts later
	// (the split was at an RDATE, or at a time a DST change skips).
	for _, r := range t.RDates {
		if !had[ical.RecurrenceKey(r)] {
			tail = append(tail, timeLine("RDATE", r))
		}
	}
	return head, tail, nil
}

// MovedException returns the recurrence key of a changed or cancelled
// occurrence of the series before whose original start after does not have in the
// same way, "" when there is none. A stored occurrence whose original start
// before does not have counts for nothing: it stands on its own either way.
// changed are the keys of the occurrences stored
// on their own, changed or cancelled; those that EXDATE lines of before leave out
// are cancelled too. Without its original start, a changed occurrence stands beside
// the series and a cancelled one comes back.
func MovedException(before, after *Event, changed []string, loc *time.Location) (string, error) {
	if before.Start.Equal(after.Start) && slices.Equal(before.Recurrence, after.Recurrence) {
		return "", nil
	}
	left, err := leftOut(before, loc)
	if err != nil {
		return "", err
	}
	for _, key := range append(slices.Clone(changed), left...) {
		was, err := startsAt(before, key, loc)
		if err != nil {
			return "", err
		}
		is, err := startsAt(after, key, loc)
		if err != nil {
			return "", err
		}
		if was != "" && is != was {
			return key, nil
		}
	}
	return "", nil
}

// Whether a series has an occurrence with an original start: not at all (""),
// left out by an EXDATE line, or shown.
const (
	startLeftOut = "left out"
	startShown   = "shown"
)

func startsAt(ev *Event, key string, loc *time.Location) (string, error) {
	at, err := ParseRecurrenceKey(key)
	if err != nil {
		return "", err
	}
	from := at.Instant(loc)
	all, shown, err := starts(ev, from, from.Add(time.Second), loc)
	switch {
	case err != nil:
		return "", err
	case shown[key]:
		return startShown, nil
	case all[key]:
		return startLeftOut, nil
	}
	return "", nil
}

// starts are the keys of the occurrences of a series in [from, to): all of them,
// and those that no EXDATE line leaves out.
func starts(ev *Event, from, to time.Time, loc *time.Location) (all, shown map[string]bool, err error) {
	keys := func(ev *Event) (map[string]bool, error) {
		occ, err := Expand(ev, nil, from, to, loc)
		m := make(map[string]bool, len(occ))
		for _, o := range occ {
			m[o.RecurrenceID] = true
		}
		return m, err
	}
	if shown, err = keys(ev); err != nil {
		return nil, nil, err
	}
	whole := ev.Clone()
	whole.Recurrence = slices.DeleteFunc(whole.Recurrence, func(line string) bool {
		name, _, _, err := recurrenceLine(line)
		return err == nil && name == "EXDATE"
	})
	all, err = keys(whole)
	return all, shown, err
}

// leftOut lists the keys of the occurrences that EXDATE lines leave out.
func leftOut(ev *Event, loc *time.Location) ([]string, error) {
	master, _, err := icalEvent(ev, loc)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, x := range master.ExDates {
		from := x.Instant(loc)
		to := from.Add(time.Second)
		if x.IsDate() {
			// A date leaves out what starts on it, in the zone of the series.
			from, to = from.Add(-24*time.Hour), from.Add(48*time.Hour)
		}
		all, shown, err := starts(ev, from, to, loc)
		if err != nil {
			return nil, err
		}
		for _, key := range slices.Sorted(maps.Keys(all)) {
			if !shown[key] {
				out = append(out, key)
			}
		}
	}
	return out, nil
}

// timeLine formats an RDATE or EXDATE line with one value.
func timeLine(name string, e ical.EventTime) string {
	switch {
	case e.IsDate():
		return name + ";VALUE=DATE:" + e.Value()
	case e.TZID() != "":
		return name + ";TZID=" + e.TZID() + ":" + e.Value()
	}
	return name + ":" + e.Value()
}
