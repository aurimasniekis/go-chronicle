package caldav

import (
	"fmt"
	"time"

	"github.com/emersion/go-ical"
)

// vtimezone describes a zone as a VTIMEZONE from Go's zone data. Zones with
// daylight saving get yearly rules derived from the transitions around
// `around` (the nth or last weekday of a month, which is how zones with DST
// define them); zones without get a single STANDARD.
func vtimezone(loc *time.Location, around time.Time) *ical.Component {
	tz := ical.NewComponent(ical.CompTimezone)
	tz.Props.SetText(ical.PropTimezoneID, loc.String())
	year := around.Year()
	trans := transitions(loc, year)
	if len(trans) < 2 {
		_, off := time.Date(year, 1, 1, 0, 0, 0, 0, loc).Zone()
		name, _ := time.Date(year, 1, 1, 0, 0, 0, 0, loc).Zone()
		tz.Children = append(tz.Children, tzPart(ical.CompTimezoneStandard, name, off, off, time.Date(1970, 1, 1, 0, 0, 0, 0, time.UTC), ""))
		return tz
	}
	for _, t := range trans[:2] {
		kind := ical.CompTimezoneStandard
		if t.isDST {
			kind = ical.CompTimezoneDaylight
		}
		local := t.at.In(time.FixedZone("", t.from))
		start := time.Date(1970, local.Month(), local.Day(), local.Hour(), local.Minute(), local.Second(), 0, time.UTC)
		tz.Children = append(tz.Children, tzPart(kind, t.name, t.from, t.to, start, rule(local)))
	}
	return tz
}

type transition struct {
	at       time.Time
	from, to int
	name     string
	isDST    bool
}

// transitions finds the offset changes of a year by bisection.
func transitions(loc *time.Location, year int) []transition {
	var out []transition
	t := time.Date(year, 1, 1, 0, 0, 0, 0, loc)
	end := t.AddDate(1, 0, 0)
	_, off := t.Zone()
	for t.Before(end) {
		next := t.Add(24 * time.Hour)
		_, noff := next.Zone()
		if noff != off {
			lo, hi := t, next
			for hi.Sub(lo) > time.Second {
				mid := lo.Add(hi.Sub(lo) / 2)
				if _, o := mid.Zone(); o == off {
					lo = mid
				} else {
					hi = mid
				}
			}
			name, _ := hi.Zone()
			out = append(out, transition{at: hi.Truncate(time.Second), from: off, to: noff, name: name, isDST: hi.IsDST()})
			off = noff
		}
		t = next
	}
	return out
}

// rule is the yearly RRULE of a transition at local wall time t.
func rule(t time.Time) string {
	wd := [...]string{"SU", "MO", "TU", "WE", "TH", "FR", "SA"}[t.Weekday()]
	n := (t.Day()-1)/7 + 1
	if t.AddDate(0, 0, 7).Month() != t.Month() {
		return fmt.Sprintf("FREQ=YEARLY;BYMONTH=%d;BYDAY=-1%s", int(t.Month()), wd)
	}
	return fmt.Sprintf("FREQ=YEARLY;BYMONTH=%d;BYDAY=%d%s", int(t.Month()), n, wd)
}

func tzPart(kind, name string, from, to int, start time.Time, rrule string) *ical.Component {
	c := ical.NewComponent(kind)
	p := ical.NewProp(ical.PropDateTimeStart)
	p.Value = start.Format("20060102T150405")
	c.Props.Set(p)
	setRaw(c, ical.PropTimezoneOffsetFrom, offset(from))
	setRaw(c, ical.PropTimezoneOffsetTo, offset(to))
	if name != "" {
		c.Props.SetText(ical.PropTimezoneName, name)
	}
	if rrule != "" {
		r := ical.NewProp(ical.PropRecurrenceRule)
		r.Value = rrule
		c.Props.Set(r)
	}
	return c
}

func offset(sec int) string {
	sign := "+"
	if sec < 0 {
		sign, sec = "-", -sec
	}
	return fmt.Sprintf("%s%02d%02d", sign, sec/3600, sec%3600/60)
}

// setRaw sets a property's value as it is: SetText would mark non-text
// properties VALUE=TEXT, which servers reject.
func setRaw(c *ical.Component, name, value string) {
	p := ical.NewProp(name)
	p.Value = value
	c.Props.Set(p)
}
