package calendar_test

import (
	"testing"
	"time"

	"github.com/aurimasniekis/go-chronicle/internal/calendar"
)

func TestMovedException(t *testing.T) {
	vilnius, err := calendar.LoadLocation("Europe/Vilnius")
	if err != nil {
		t.Fatal(err)
	}
	series := func(start calendar.EventTime, lines ...string) *calendar.Event {
		return &calendar.Event{UID: "s", Start: start, End: start, Recurrence: lines}
	}
	timed := func(hour int, zone string) calendar.EventTime {
		return calendar.At(time.Date(2026, 6, 1, hour, 0, 0, 0, vilnius), zone)
	}
	floating := func(hour int) calendar.EventTime {
		return calendar.EventTime{DateTime: time.Date(2026, 6, 1, hour, 0, 0, 0, time.UTC), Floating: true}
	}
	const (
		zone   = "Europe/Vilnius"
		weekly = "RRULE:FREQ=WEEKLY;COUNT=4"
		// 8 June, 10:00 in Vilnius.
		second = "20260608T070000Z"
	)
	for name, tc := range map[string]struct {
		before, after *calendar.Event
		changed       []string
		want          string
	}{
		"nothing changed on its own": {series(timed(10, zone), weekly), series(timed(11, zone), weekly), nil, ""},
		"same times":                 {series(timed(10, zone), weekly), series(timed(10, zone), weekly), []string{second}, ""},
		"later":                      {series(timed(10, zone), weekly), series(timed(11, zone), weekly), []string{second}, second},
		"longer":                     {series(timed(10, zone), weekly), series(timed(10, zone), "RRULE:FREQ=WEEKLY"), []string{second}, ""},
		"shorter":                    {series(timed(10, zone), weekly), series(timed(10, zone), "RRULE:FREQ=WEEKLY;COUNT=1"), []string{second}, second},
		"without a rule":             {series(timed(10, zone), weekly), series(timed(10, zone)), []string{second}, second},
		"all day":                    {series(timed(10, zone), weekly), series(calendar.DateOf("2026-06-01"), weekly), []string{second}, second},
		"left out by after":          {series(timed(10, zone), weekly), series(timed(10, zone), weekly, "EXDATE:"+second), []string{second}, second},
		"left out, later":            {series(timed(10, zone), weekly, "EXDATE:"+second), series(timed(11, zone), weekly, "EXDATE:"+second), nil, second},
		"left out, longer": {series(timed(10, zone), weekly, "EXDATE;TZID=Europe/Vilnius:20260608T100000"),
			series(timed(10, zone), "RRULE:FREQ=WEEKLY", "EXDATE:"+second), nil, ""},
		"left out, line dropped":               {series(timed(10, zone), weekly, "EXDATE:"+second), series(timed(10, zone), weekly), nil, second},
		"changed where the series has no date": {series(timed(10, zone), weekly), series(timed(11, zone), weekly), []string{"20260609T070000Z"}, ""},
		"ended before the changed one":         {series(timed(10, zone), "RRULE:FREQ=WEEKLY;COUNT=1"), series(timed(11, zone), "RRULE:FREQ=WEEKLY;COUNT=1"), []string{second}, ""},
		"first part of a divided series": {series(timed(10, zone), "RRULE:FREQ=WEEKLY;UNTIL=20260608T065959Z"),
			series(timed(11, zone), "RRULE:FREQ=WEEKLY;UNTIL=20260608T065959Z"), []string{second}, ""},
		"longer, past the changed one": {series(timed(10, zone), "RRULE:FREQ=WEEKLY;COUNT=1"), series(timed(10, zone), weekly), []string{second}, ""},
		"left out by date, later":      {series(timed(10, zone), weekly, "EXDATE;VALUE=DATE:20260608"), series(timed(11, zone), weekly, "EXDATE;VALUE=DATE:20260608"), nil, second},
		"leaves out nothing":           {series(timed(10, zone), weekly, "EXDATE:20260609T070000Z"), series(timed(11, zone), weekly), nil, ""},
		"all-day dates, moved": {series(calendar.DateOf("2026-06-01"), weekly, "EXDATE;VALUE=DATE:20260608"),
			series(calendar.DateOf("2026-06-02"), weekly, "EXDATE;VALUE=DATE:20260608"), nil, "20260608"},
		"floating, left out, later": {series(floating(10), weekly, "EXDATE:20260608T100000"), series(floating(11), weekly, "EXDATE:20260608T100000"), nil, second},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := calendar.MovedException(tc.before, tc.after, tc.changed, vilnius)
			if err != nil || got != tc.want {
				t.Errorf("got %q %v, want %q", got, err, tc.want)
			}
		})
	}
}
