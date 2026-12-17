package calendar_test

import (
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/aurimasniekis/go-x/ical"

	"github.com/aurimasniekis/go-chronicle/internal/calendar"
)

func vilnius(t *testing.T) *time.Location {
	t.Helper()
	loc, err := calendar.LoadLocation("Europe/Vilnius")
	if err != nil {
		t.Fatal(err)
	}
	return loc
}

func at(loc *time.Location, y int, m time.Month, d, h, mi int) time.Time {
	return time.Date(y, m, d, h, mi, 0, 0, loc)
}

func TestWeeklySeriesKeepsLocalTimeAcrossDST(t *testing.T) {
	t.Parallel()
	loc := vilnius(t)
	// Every Thursday 09:00 Vilnius, from before the March DST change to after.
	ev := &calendar.Event{
		UID: "s1", Status: calendar.StatusConfirmed, Title: "Standup",
		Start:      calendar.At(at(loc, 2026, 3, 19, 9, 0), "Europe/Vilnius"),
		End:        calendar.At(at(loc, 2026, 3, 19, 9, 30), "Europe/Vilnius"),
		Recurrence: []string{"RRULE:FREQ=WEEKLY;BYDAY=TH;COUNT=4"},
	}
	occ, err := calendar.Expand(ev, nil, at(loc, 2026, 3, 1, 0, 0), at(loc, 2026, 5, 1, 0, 0), loc)
	if err != nil {
		t.Fatal(err)
	}
	if len(occ) != 4 {
		t.Fatalf("got %d occurrences, want 4", len(occ))
	}
	for _, o := range occ {
		local := o.StartAt.In(loc)
		if local.Hour() != 9 || local.Minute() != 0 {
			t.Errorf("occurrence %s starts at %s local, want 09:00", o.RecurrenceID, local)
		}
		if o.EndAt.Sub(o.StartAt) != 30*time.Minute {
			t.Errorf("occurrence %s lasts %s", o.RecurrenceID, o.EndAt.Sub(o.StartAt))
		}
	}
	// Offsets differ: +02:00 before 29 March, +03:00 after.
	_, off1 := occ[0].StartAt.In(loc).Zone()
	_, off4 := occ[3].StartAt.In(loc).Zone()
	if off1 == off4 {
		t.Errorf("expected different UTC offsets across DST, both %d", off1)
	}
}

func TestDSTFallBackSeries(t *testing.T) {
	t.Parallel()
	loc := vilnius(t)
	ev := &calendar.Event{
		UID: "s2", Start: calendar.At(at(loc, 2026, 10, 20, 8, 0), "Europe/Vilnius"),
		End:        calendar.At(at(loc, 2026, 10, 20, 9, 0), "Europe/Vilnius"),
		Recurrence: []string{"RRULE:FREQ=DAILY;COUNT=10"},
	}
	occ, err := calendar.Expand(ev, nil, at(loc, 2026, 10, 1, 0, 0), at(loc, 2026, 11, 1, 0, 0), loc)
	if err != nil {
		t.Fatal(err)
	}
	if len(occ) != 10 {
		t.Fatalf("got %d, want 10", len(occ))
	}
	for _, o := range occ {
		if o.StartAt.In(loc).Hour() != 8 {
			t.Errorf("%s starts at %s", o.RecurrenceID, o.StartAt.In(loc))
		}
	}
}

func TestAllDayEventIsDateEverywhere(t *testing.T) {
	t.Parallel()
	ev := &calendar.Event{UID: "a", Start: calendar.DateOf("2026-03-12"), End: calendar.DateOf("2026-03-13"), Status: calendar.StatusConfirmed}
	for _, tz := range []string{"Europe/Vilnius", "America/Los_Angeles", "Asia/Tokyo"} {
		loc, _ := calendar.LoadLocation(tz)
		occ, err := calendar.Expand(ev, nil, time.Date(2026, 3, 12, 0, 0, 0, 0, loc), time.Date(2026, 3, 13, 0, 0, 0, 0, loc), loc)
		if err != nil || len(occ) != 1 {
			t.Fatalf("%s: %v %d", tz, err, len(occ))
		}
		o := occ[0]
		if !o.AllDay || o.Start.Date != "2026-03-12" || o.End.Date != "2026-03-13" {
			t.Errorf("%s: %+v", tz, o)
		}
		if got := o.StartAt.In(loc); got.Hour() != 0 || got.Day() != 12 {
			t.Errorf("%s: starts %s", tz, got)
		}
	}
}

func TestMultiDayAllDaySeries(t *testing.T) {
	t.Parallel()
	ev := &calendar.Event{UID: "m", Start: calendar.DateOf("2026-01-05"), End: calendar.DateOf("2026-01-07"),
		Recurrence: []string{"RRULE:FREQ=WEEKLY;COUNT=3"}}
	occ, err := calendar.Expand(ev, nil, time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC), time.UTC)
	if err != nil || len(occ) != 3 {
		t.Fatalf("%v %d", err, len(occ))
	}
	if occ[1].Start.Date != "2026-01-12" || occ[1].End.Date != "2026-01-14" {
		t.Errorf("second occurrence %v-%v", occ[1].Start, occ[1].End)
	}
	if occ[1].RecurrenceID != "20260112" {
		t.Errorf("recurrence id %q", occ[1].RecurrenceID)
	}
}

func TestOverridesAndCancellations(t *testing.T) {
	t.Parallel()
	loc := vilnius(t)
	master := &calendar.Event{UID: "o", Status: calendar.StatusConfirmed, Title: "Sync",
		Start:      calendar.At(at(loc, 2026, 6, 1, 10, 0), "Europe/Vilnius"),
		End:        calendar.At(at(loc, 2026, 6, 1, 11, 0), "Europe/Vilnius"),
		Recurrence: []string{"RRULE:FREQ=DAILY;COUNT=5"}}
	moved := &calendar.Event{UID: "o", Title: "Sync (moved)", Status: calendar.StatusConfirmed,
		RecurrenceID: calendar.RecurrenceKey(at(loc, 2026, 6, 2, 10, 0), false),
		Start:        calendar.At(at(loc, 2026, 6, 2, 15, 0), "Europe/Vilnius"),
		End:          calendar.At(at(loc, 2026, 6, 2, 16, 0), "Europe/Vilnius")}
	cancelled := &calendar.Event{UID: "o", Status: calendar.StatusCancelled,
		RecurrenceID: calendar.RecurrenceKey(at(loc, 2026, 6, 3, 10, 0), false),
		Start:        calendar.At(at(loc, 2026, 6, 3, 10, 0), "Europe/Vilnius"),
		End:          calendar.At(at(loc, 2026, 6, 3, 11, 0), "Europe/Vilnius")}
	occ, err := calendar.Expand(master, []*calendar.Event{moved, cancelled}, at(loc, 2026, 6, 1, 0, 0), at(loc, 2026, 7, 1, 0, 0), loc)
	if err != nil {
		t.Fatal(err)
	}
	if len(occ) != 4 {
		t.Fatalf("got %d, want 4 (one cancelled)", len(occ))
	}
	if occ[1].Override == nil || occ[1].StartAt.In(loc).Hour() != 15 || occ[1].Event.Title != "Sync (moved)" {
		t.Errorf("moved occurrence: %+v", occ[1])
	}
	for _, o := range occ {
		if o.RecurrenceID == cancelled.RecurrenceID {
			t.Error("cancelled occurrence is listed")
		}
	}
}

func TestOverrideMovedIntoWindow(t *testing.T) {
	t.Parallel()
	master := &calendar.Event{UID: "w", Start: calendar.At(time.Date(2026, 6, 1, 10, 0, 0, 0, time.UTC), ""),
		End: calendar.At(time.Date(2026, 6, 1, 11, 0, 0, 0, time.UTC), ""), Recurrence: []string{"RRULE:FREQ=WEEKLY;COUNT=2"}}
	ov := &calendar.Event{UID: "w", RecurrenceID: "20260601T100000Z",
		Start: calendar.At(time.Date(2026, 6, 20, 10, 0, 0, 0, time.UTC), ""),
		End:   calendar.At(time.Date(2026, 6, 20, 11, 0, 0, 0, time.UTC), "")}
	occ, err := calendar.Expand(master, []*calendar.Event{ov}, time.Date(2026, 6, 15, 0, 0, 0, 0, time.UTC), time.Date(2026, 6, 30, 0, 0, 0, 0, time.UTC), time.UTC)
	if err != nil || len(occ) != 1 || occ[0].RecurrenceID != "20260601T100000Z" {
		t.Fatalf("%v %+v", err, occ)
	}
}

func TestExdate(t *testing.T) {
	t.Parallel()
	loc := vilnius(t)
	ev := &calendar.Event{UID: "x", Start: calendar.At(at(loc, 2026, 3, 9, 14, 0), "Europe/Vilnius"),
		End:        calendar.At(at(loc, 2026, 3, 9, 15, 0), "Europe/Vilnius"),
		Recurrence: []string{"RRULE:FREQ=DAILY;COUNT=5", "EXDATE;TZID=Europe/Vilnius:20260311T140000"}}
	occ, err := calendar.Expand(ev, nil, at(loc, 2026, 3, 1, 0, 0), at(loc, 2026, 4, 1, 0, 0), loc)
	if err != nil || len(occ) != 4 {
		t.Fatalf("%v, %d", err, len(occ))
	}
	for _, o := range occ {
		if o.StartAt.In(loc).Day() == 11 {
			t.Error("excluded date is listed")
		}
	}
}

func TestMonthlyLastWeekday(t *testing.T) {
	t.Parallel()
	ev := &calendar.Event{UID: "l", Start: calendar.At(time.Date(2026, 1, 30, 9, 0, 0, 0, time.UTC), ""),
		End: calendar.At(time.Date(2026, 1, 30, 10, 0, 0, 0, time.UTC), ""), Recurrence: []string{"RRULE:FREQ=MONTHLY;BYDAY=MO,TU,WE,TH,FR;BYSETPOS=-1;COUNT=4"}}
	occ, err := calendar.Expand(ev, nil, time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC), time.UTC)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"2026-01-30", "2026-02-27", "2026-03-31", "2026-04-30"}
	if len(occ) != len(want) {
		t.Fatalf("got %d", len(occ))
	}
	for i, w := range want {
		if got := occ[i].StartAt.Format(calendar.DateLayout); got != w {
			t.Errorf("occurrence %d: %s, want %s", i, got, w)
		}
	}
}

func TestLeapDayYearly(t *testing.T) {
	t.Parallel()
	ev := &calendar.Event{UID: "leap", Start: calendar.DateOf("2024-02-29"), End: calendar.DateOf("2024-03-01"),
		Recurrence: []string{"RRULE:FREQ=YEARLY"}}
	occ, err := calendar.Expand(ev, nil, time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC), time.Date(2033, 1, 1, 0, 0, 0, 0, time.UTC), time.UTC)
	if err != nil {
		t.Fatal(err)
	}
	// RFC 5545: invalid dates are skipped, so only leap years.
	want := []string{"2024-02-29", "2028-02-29", "2032-02-29"}
	if len(occ) != len(want) {
		t.Fatalf("got %d: %+v", len(occ), occ)
	}
	for i, w := range want {
		if occ[i].Start.Date != w {
			t.Errorf("%d: %s", i, occ[i].Start.Date)
		}
	}
}

func TestExpansionIsBounded(t *testing.T) {
	t.Parallel()
	ev := &calendar.Event{UID: "big", Start: calendar.At(time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC), ""),
		End: calendar.At(time.Date(2020, 1, 1, 0, 0, 1, 0, time.UTC), ""), Recurrence: []string{"RRULE:FREQ=SECONDLY"}}
	occ, err := calendar.Expand(ev, nil, time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC), time.UTC)
	if !errors.Is(err, calendar.ErrExpansionLimit) {
		t.Fatalf("err = %v, want limit", err)
	}
	if len(occ) > calendar.MaxOccurrences {
		t.Errorf("%d occurrences", len(occ))
	}
}

func TestFloatingTimeUsesCalendarZone(t *testing.T) {
	t.Parallel()
	loc := vilnius(t)
	ev := &calendar.Event{UID: "f", Start: calendar.EventTime{DateTime: time.Date(2026, 7, 1, 9, 0, 0, 0, time.UTC), Floating: true},
		End: calendar.EventTime{DateTime: time.Date(2026, 7, 1, 10, 0, 0, 0, time.UTC), Floating: true}}
	occ, err := calendar.Expand(ev, nil, at(loc, 2026, 7, 1, 0, 0), at(loc, 2026, 7, 2, 0, 0), loc)
	if err != nil || len(occ) != 1 {
		t.Fatal(err, len(occ))
	}
	if h := occ[0].StartAt.In(loc).Hour(); h != 9 {
		t.Errorf("floating 09:00 read as %d:00 in calendar zone", h)
	}
}

func TestEventCrossingMidnight(t *testing.T) {
	t.Parallel()
	loc := vilnius(t)
	ev := &calendar.Event{UID: "n", Start: calendar.At(at(loc, 2026, 5, 1, 22, 0), "Europe/Vilnius"), End: calendar.At(at(loc, 2026, 5, 2, 2, 0), "Europe/Vilnius")}
	// Overlaps the next day's window.
	occ, _ := calendar.Expand(ev, nil, at(loc, 2026, 5, 2, 0, 0), at(loc, 2026, 5, 3, 0, 0), loc)
	if len(occ) != 1 {
		t.Fatalf("got %d", len(occ))
	}
}

func TestSplitRecurrenceLines(t *testing.T) {
	t.Parallel()
	loc := vilnius(t)
	ev := &calendar.Event{UID: "s", Start: calendar.At(at(loc, 2026, 3, 5, 9, 0), "Europe/Vilnius"),
		End: calendar.At(at(loc, 2026, 3, 5, 10, 0), "Europe/Vilnius"),
		Recurrence: []string{"RRULE:FREQ=WEEKLY;COUNT=10;BYDAY=TH",
			"EXDATE;TZID=Europe/Vilnius:20260312T090000,20260409T090000", "EXRULE:FREQ=YEARLY"}}
	head, tail, err := calendar.SplitRecurrence(ev, calendar.RecurrenceKey(at(loc, 2026, 4, 2, 9, 0), false), loc)
	if err != nil {
		t.Fatal(err)
	}
	wantHead := []string{"RRULE:FREQ=WEEKLY;BYDAY=TH;UNTIL=20260402T055959Z",
		"EXDATE;TZID=Europe/Vilnius:20260312T090000", "EXRULE:FREQ=YEARLY"}
	wantTail := []string{"RRULE:FREQ=WEEKLY;BYDAY=TH;COUNT=6", "EXDATE;TZID=Europe/Vilnius:20260409T090000"}
	if !slices.Equal(head, wantHead) || !slices.Equal(tail, wantTail) {
		t.Errorf("head %q\ntail %q", head, tail)
	}
	if _, _, err := calendar.SplitRecurrence(ev, calendar.RecurrenceKey(at(loc, 2026, 3, 5, 9, 0), false), loc); !errors.Is(err, ical.ErrSplitAtStart) {
		t.Errorf("split at the first occurrence: %v", err)
	}
}

func TestDiffAndHash(t *testing.T) {
	t.Parallel()
	a := &calendar.Event{UID: "d", Title: "A", Start: calendar.DateOf("2026-01-01"), End: calendar.DateOf("2026-01-02"),
		Attendees: []calendar.Attendee{{Email: "x@example.com"}, {Email: "y@example.com", Response: "accepted"}}}
	b := a.Clone()
	b.Title = "B"
	b.Attendees = []calendar.Attendee{{Email: "y@example.com", Response: "declined"}, {Email: "z@example.com"}}
	b.Updated = time.Now()
	ch := calendar.Diff(a, b)
	if len(ch) != 2 || ch[0].Field != "title" || ch[1].Field != "attendees" {
		t.Fatalf("%+v", ch)
	}
	if ch[1].Added[0] != "z@example.com" || ch[1].Removed[0] != "x@example.com" || ch[1].Responses[0] != "y@example.com" {
		t.Errorf("%+v", ch[1])
	}
	c := a.Clone()
	c.Updated, c.Sequence = time.Now(), 7
	if calendar.ContentHash(a) != calendar.ContentHash(c) {
		t.Error("metadata-only change altered the hash")
	}
	if calendar.ContentHash(a) == calendar.ContentHash(b) {
		t.Error("content change kept the hash")
	}
}

// TestCountWithUntil: a rule with both COUNT and UNTIL, which RFC 5545
// forbids but some producers write, still expands, up to UNTIL.
func TestCountWithUntil(t *testing.T) {
	loc := time.UTC
	ev := &calendar.Event{
		Start:      calendar.EventTime{DateTime: time.Date(2026, 1, 5, 9, 0, 0, 0, loc), TimeZone: "UTC"},
		End:        calendar.EventTime{DateTime: time.Date(2026, 1, 5, 10, 0, 0, 0, loc), TimeZone: "UTC"},
		Recurrence: []string{"RRULE:FREQ=DAILY;COUNT=10;UNTIL=20260107T090000Z"},
	}
	occ, err := calendar.Expand(ev, nil, time.Date(2026, 1, 1, 0, 0, 0, 0, loc), time.Date(2026, 2, 1, 0, 0, 0, 0, loc), loc)
	if err != nil || len(occ) != 3 {
		t.Fatalf("%d occurrences (%v), want 3", len(occ), err)
	}
}
