package calendar

import (
	"slices"
	"strings"
	"time"

	"github.com/aurimasniekis/go-x/ical"
)

// Holds reports whether cur has everything that a change from before to after
// writes. Fields the change leaves alone do not matter, so an edit of another
// field, before or after the change, does not hide it.
func Holds(cur, before, after *Event) bool {
	open := map[string]FieldChange{}
	for _, c := range Diff(cur, after) {
		open[c.Field] = c
	}
	for _, c := range Diff(before, after) {
		o, differs := open[c.Field]
		if !differs {
			continue
		}
		switch c.Field {
		case FieldStart:
			if !sameTime(cur.Start, before.Start, after.Start) {
				return false
			}
		case FieldEnd:
			if !sameTime(cur.End, before.End, after.End) {
				return false
			}
		case FieldAttendees:
			// Guests that the change did not touch may have answered since, and
			// so may the ones it added.
			missing := append(slices.Clone(o.Added), o.Responses...)
			if overlap(c.Added, o.Added) || overlap(c.Responses, missing) || overlap(c.Removed, o.Removed) {
				return false
			}
		case FieldConference:
			// A new call gets its address from the provider.
			if after.Conference == nil || after.Conference.URL != "" || cur.Conference == nil || cur.Conference.URL == "" ||
				before.Conference != nil && before.Conference.URL == cur.Conference.URL {
				return false
			}
		case FieldRecurrence:
			if !slices.Equal(ruleLines(cur.Recurrence), ruleLines(after.Recurrence)) {
				return false
			}
		case FieldReminders:
			if after.Reminders != nil || !cur.Reminders.UseDefault {
				return false
			}
		default:
			return false
		}
	}
	return true
}

// sameTime compares a time that a provider returns with the one written. It may
// name the zone differently, unless the zone is all that changed.
func sameTime(cur, before, after EventTime) bool {
	return cur.SameMoment(after) && !before.SameMoment(after)
}

func overlap(a, b []string) bool {
	return slices.ContainsFunc(a, func(x string) bool {
		return slices.ContainsFunc(b, func(y string) bool { return strings.EqualFold(x, y) })
	})
}

// ruleLines are recurrence lines in one order, also of the parts of a rule.
func ruleLines(lines []string) []string {
	out := make([]string, 0, len(lines))
	for _, l := range lines {
		l = strings.ToUpper(strings.TrimSpace(l))
		if name, rule, ok := strings.Cut(l, ":"); ok && name == "RRULE" {
			parts := strings.Split(rule, ";")
			slices.Sort(parts)
			l = name + ":" + strings.Join(parts, ";")
		}
		out = append(out, l)
	}
	slices.Sort(out)
	return out
}

// Excludes reports whether a series names the occurrence key as left out
// (EXDATE).
func Excludes(ev *Event, key string, loc *time.Location) bool {
	key, err := NormalizeRecurrenceKey(key)
	if err != nil {
		return false
	}
	master, _, err := icalEvent(ev, loc)
	return err == nil && slices.ContainsFunc(master.ExDates, func(x ical.EventTime) bool { return recurrenceKey(x, loc) == key })
}

// EndsBefore reports whether an event has no occurrence at or after the
// occurrence key.
func EndsBefore(ev *Event, key string, loc *time.Location) bool {
	at, err := ParseRecurrenceKey(key)
	if err != nil {
		return false
	}
	_, rules, err := icalEvent(ev, loc)
	if err != nil {
		return false
	}
	for _, r := range rules {
		if r = strings.ToUpper(r); r != "" && !strings.Contains(r, "UNTIL=") && !strings.Contains(r, "COUNT=") {
			return false
		}
	}
	cut := at.Instant(loc)
	occ, err := Expand(ev, nil, cut, endOfTime, loc)
	if err != nil {
		return false
	}
	return !slices.ContainsFunc(occ, func(o Occurrence) bool {
		start := o.StartAt
		if k, err := ParseRecurrenceKey(o.RecurrenceID); err == nil {
			start = k.Instant(loc)
		}
		return !start.Before(cut)
	})
}

// SameOccurrences reports whether two events with an end have the same
// occurrences.
func SameOccurrences(a, b *Event, loc *time.Location) bool {
	x, err := Expand(a, nil, time.Time{}, endOfTime, loc)
	if err != nil {
		return false
	}
	y, err := Expand(b, nil, time.Time{}, endOfTime, loc)
	return err == nil && slices.EqualFunc(x, y, func(p, q Occurrence) bool {
		return p.RecurrenceID == q.RecurrenceID && p.StartAt.Equal(q.StartAt) && p.EndAt.Equal(q.EndAt)
	})
}

var endOfTime = time.Date(9999, 1, 1, 0, 0, 0, 0, time.UTC) //nolint:gochecknoglobals // constant
