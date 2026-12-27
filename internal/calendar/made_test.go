package calendar

import (
	"testing"
	"time"
)

func TestHolds(t *testing.T) {
	at := time.Date(2026, 3, 12, 9, 0, 0, 0, time.UTC)
	base := func() *Event {
		return &Event{Title: "Review", Location: "Room 1", Status: StatusConfirmed, Start: At(at, "UTC"), End: At(at.Add(time.Hour), "UTC"),
			Attendees: []Attendee{{Email: "a@example.com"}, {Email: "b@example.com"}}}
	}
	type edit = func(e *Event)
	title := func(e *Event) { e.Title = "Planning" }
	later := func(e *Event) { e.Start, e.End = At(at.Add(time.Hour), "UTC"), At(at.Add(2*time.Hour), "UTC") }
	meet := func(e *Event) { e.Conference = &Conference{Provider: "Google Meet"} }
	for name, tc := range map[string]struct {
		change, current edit
		want            bool
	}{
		"made":                  {title, title, true},
		"not made":              {title, func(*Event) {}, false},
		"another field changed": {title, func(e *Event) { title(e); e.Location = "Room 2" }, true},
		"only another field":    {title, func(e *Event) { e.Location = "Room 2" }, false},
		"one of two fields":     {func(e *Event) { title(e); e.Location = "Room 2" }, title, false},
		"time in another zone":  {later, func(e *Event) { later(e); e.Start.TimeZone, e.End.TimeZone = "Etc/UTC", "Etc/UTC" }, true},
		"time not made":         {later, title, false},
		"zone only, not made":   {func(e *Event) { e.Start.TimeZone = "Europe/Vilnius" }, func(*Event) {}, false},
		"guest added, has answered": {func(e *Event) { e.Attendees = append(e.Attendees, Attendee{Email: "c@example.com"}) }, func(e *Event) {
			e.Attendees = append(e.Attendees, Attendee{Email: "C@example.com", Response: ResponseAccepted})
		}, true},
		"guest not added":          {func(e *Event) { e.Attendees = append(e.Attendees, Attendee{Email: "c@example.com"}) }, func(e *Event) { e.Attendees[0].Response = ResponseAccepted }, false},
		"guest removed":            {func(e *Event) { e.Attendees = e.Attendees[:1] }, func(e *Event) { e.Attendees = e.Attendees[:1]; e.Attendees[0].Response = ResponseAccepted }, true},
		"guest not removed":        {func(e *Event) { e.Attendees = e.Attendees[:1] }, func(*Event) {}, false},
		"response":                 {func(e *Event) { e.Attendees[0].Response = ResponseAccepted }, func(e *Event) { e.Attendees[0].Response = ResponseDeclined }, false},
		"new call":                 {meet, func(e *Event) { e.Conference = &Conference{Provider: "Google Meet", URL: "https://meet.example.com/x"} }, true},
		"no new call":              {meet, func(*Event) {}, false},
		"rule in another order":    {func(e *Event) { e.Recurrence = []string{"RRULE:FREQ=WEEKLY;COUNT=3"} }, func(e *Event) { e.Recurrence = []string{"RRULE:COUNT=3;FREQ=WEEKLY"} }, true},
		"another rule":             {func(e *Event) { e.Recurrence = []string{"RRULE:FREQ=WEEKLY;COUNT=3"} }, func(e *Event) { e.Recurrence = []string{"RRULE:FREQ=WEEKLY;COUNT=4"} }, false},
		"fractions of a second":    {func(e *Event) { e.Start = At(at.Add(90*time.Minute+time.Second/2), "UTC") }, func(e *Event) { e.Start = At(at.Add(90*time.Minute), "UTC") }, true},
		"no reminders":             {func(e *Event) { e.Reminders = &Reminders{} }, func(*Event) {}, true},
		"no reminders, not made":   {func(e *Event) { e.Reminders = &Reminders{} }, func(e *Event) { e.Reminders = &Reminders{UseDefault: true} }, false},
		"reminders, not made":      {func(e *Event) { e.Reminders = &Reminders{Overrides: []Reminder{{Method: "popup", Minutes: 5}}} }, func(*Event) {}, false},
		"reminders to the default": {func(e *Event) { e.Reminders = nil }, func(e *Event) { e.Reminders = &Reminders{UseDefault: true} }, true},
	} {
		before, after, cur := base(), base(), base()
		if name == "reminders to the default" {
			before.Reminders = &Reminders{Overrides: []Reminder{{Method: "popup", Minutes: 5}}}
		}
		tc.change(after)
		tc.current(cur)
		if got := Holds(cur, before, after); got != tc.want {
			t.Errorf("%s: %t", name, got)
		}
	}
}

func TestEndsAs(t *testing.T) {
	at := time.Date(2026, 3, 12, 9, 0, 0, 0, time.UTC)
	head := []string{"RRULE:FREQ=WEEKLY;UNTIL=20260326T085959Z"}
	for name, tc := range map[string]struct {
		lines []string
		want  bool
	}{
		"as it was left":            {head, true},
		"the same end by a count":   {[]string{"RRULE:FREQ=WEEKLY;COUNT=2"}, true},
		"one occurrence deleted":    {[]string{head[0], "EXDATE:20260319T090000Z"}, true},
		"earlier":                   {[]string{"RRULE:FREQ=WEEKLY;UNTIL=20260319T085959Z"}, false},
		"later":                     {[]string{"RRULE:FREQ=WEEKLY;COUNT=3"}, false},
		"the rule in another order": {[]string{"RRULE:UNTIL=20260326T085959Z;FREQ=WEEKLY"}, true},
		"not a series, it was one":  {nil, false},
	} {
		ev := &Event{Start: At(at, "UTC"), End: At(at.Add(time.Hour), "UTC"), Recurrence: tc.lines}
		if got := EndsAs(ev, head, time.UTC); got != tc.want {
			t.Errorf("%s: %t", name, got)
		}
	}
	// The rules decide where the occurrences are too many to compare.
	long := &Event{Start: At(at.AddDate(-20, 0, 0), "UTC"), End: At(at.AddDate(-20, 0, 0).Add(time.Hour), "UTC"), Recurrence: []string{"RRULE:FREQ=DAILY;UNTIL=20260326T085959Z"}}
	if !EndsAs(long, long.Recurrence, time.UTC) || !SameOccurrences(long, long.Clone(), time.UTC) {
		t.Error("long series")
	}
}

func TestEndsBefore(t *testing.T) {
	at := time.Date(2026, 3, 12, 9, 0, 0, 0, time.UTC)
	key := RecurrenceKey(at.AddDate(0, 0, 14), false)
	timed := func(lines ...string) *Event {
		return &Event{Start: At(at, "UTC"), End: At(at.Add(time.Hour), "UTC"), Recurrence: lines}
	}
	for name, tc := range map[string]struct {
		ev   *Event
		want bool
	}{
		"goes on":         {timed("RRULE:FREQ=WEEKLY;COUNT=5"), false},
		"no end":          {timed("RRULE:FREQ=WEEKLY"), false},
		"last before":     {timed("RRULE:FREQ=WEEKLY;COUNT=2"), true},
		"until before":    {timed("RRULE:FREQ=WEEKLY;UNTIL=20260326T085959Z"), true},
		"single":          {timed(), true},
		"a date after it": {timed("RRULE:FREQ=WEEKLY;COUNT=2", "RDATE:20260401T090000Z"), false},
		"gap at the key":  {timed("RRULE:FREQ=WEEKLY;COUNT=5", "EXDATE:20260326T090000Z"), false},
	} {
		if got := EndsBefore(tc.ev, key, time.UTC); got != tc.want {
			t.Errorf("%s: %t", name, got)
		}
	}
	day := &Event{Start: DateOf("2026-03-12"), End: DateOf("2026-03-13"), Recurrence: []string{"RRULE:FREQ=DAILY;UNTIL=20260313"}}
	if !EndsBefore(day, "20260314", time.UTC) || EndsBefore(day, "20260313", time.UTC) {
		t.Error("all-day series")
	}
	series := timed("RRULE:FREQ=WEEKLY;COUNT=5")
	head, _, err := SplitRecurrence(series, key, time.UTC)
	if err != nil {
		t.Fatal(err)
	}
	if !EndsBefore(timed(head...), key, time.UTC) || !SameOccurrences(timed(head...), timed("RRULE:FREQ=WEEKLY;COUNT=2"), time.UTC) ||
		SameOccurrences(timed(head...), timed("RRULE:FREQ=WEEKLY;COUNT=1"), time.UTC) || SameOccurrences(series, timed("RRULE:FREQ=WEEKLY"), time.UTC) {
		t.Errorf("head %v", head)
	}
	left := timed("RRULE:FREQ=WEEKLY;COUNT=5", "EXDATE:20260326T090000Z")
	if !Excludes(left, key, time.UTC) || Excludes(series, key, time.UTC) || Excludes(left, RecurrenceKey(at, false), time.UTC) {
		t.Error("left out occurrences")
	}
}
