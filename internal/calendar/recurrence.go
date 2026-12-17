package calendar

import (
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/teambition/rrule-go"
)

// Limits of recurrence expansion: a hostile or broken rule (FREQ=SECONDLY
// since 1970) must not hold the server.
const (
	// MaxIterations bounds the rule steps taken to reach and walk a window.
	MaxIterations = 200_000
	// MaxOccurrences bounds the occurrences returned for one series.
	MaxOccurrences = 5_000
)

// ErrExpansionLimit is returned (with the occurrences found so far) when a
// series has more occurrences in the window than [MaxOccurrences], or its
// rule needs more than [MaxIterations] steps.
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
// times.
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

	byKey := map[string]*Event{}
	for _, ov := range overrides {
		if k, err := NormalizeRecurrenceKey(ov.RecurrenceID); err == nil {
			byKey[k] = ov
		}
	}
	allDay := ev.AllDay()
	start, err := ev.Start.Local(loc)
	if err != nil {
		return nil, err
	}
	days := 0
	var dur time.Duration
	if allDay {
		s, _ := time.Parse(DateLayout, ev.Start.Date)
		e, err := time.Parse(DateLayout, ev.End.Date)
		if err != nil || !e.After(s) {
			days = 1
		} else {
			days = int(e.Sub(s).Hours()/24 + 0.5)
		}
		// Rules of all-day series run on dates; UTC has no DST to skew them.
		start = time.Date(start.Year(), start.Month(), start.Day(), 0, 0, 0, 0, time.UTC)
	} else {
		end, err := ev.End.Instant(loc)
		if err != nil {
			return nil, err
		}
		dur = end.Sub(start)
		if dur < 0 {
			dur = 0
		}
	}

	set, err := ruleSet(ev.Recurrence, start)
	if err != nil {
		return nil, err
	}

	// The window in the rule's frame: an all-day occurrence may overlap the
	// window through its zone offset, so widen by a day each side and filter
	// exactly afterwards.
	var out []Occurrence
	seen := map[string]bool{}
	next := set.Iterator()
	var limitErr error
	maxDur := dur + 48*time.Hour + time.Duration(days)*24*time.Hour
	for i := 0; ; i++ {
		if i >= MaxIterations {
			limitErr = ErrExpansionLimit
			break
		}
		t, ok := next()
		if !ok {
			break
		}
		if !t.Before(to.Add(48 * time.Hour)) {
			break
		}
		if t.Add(maxDur).Before(from) {
			continue
		}
		key := RecurrenceKey(t, allDay)
		seen[key] = true
		o := Occurrence{RecurrenceID: key, AllDay: allDay, Event: ev}
		if allDay {
			d := t.Format(DateLayout)
			e := t.AddDate(0, 0, days).Format(DateLayout)
			o.Start, o.End = DateOf(d), DateOf(e)
			o.StartAt, _ = o.Start.Instant(loc)
			o.EndAt, _ = o.End.Instant(loc)
		} else {
			o.StartAt, o.EndAt = t, t.Add(dur)
			o.Start = EventTime{DateTime: t, TimeZone: ev.Start.TimeZone, Floating: ev.Start.Floating}
			o.End = EventTime{DateTime: t.Add(dur), TimeZone: ev.End.TimeZone, Floating: ev.End.Floating}
			if ev.Start.Floating {
				o.Start.DateTime = floatingWall(t)
				o.End.DateTime = floatingWall(t.Add(dur))
			}
		}
		if ov, ok := byKey[key]; ok {
			if ov.Status == StatusCancelled {
				continue
			}
			oo, err := single(ov, loc)
			if err != nil {
				continue
			}
			oo.RecurrenceID, oo.Override = key, ov
			o = oo
		}
		if overlaps(o, from, to) {
			out = append(out, o)
			if len(out) >= MaxOccurrences {
				limitErr = ErrExpansionLimit
				break
			}
		}
	}
	// Overrides moved into the window from an original start outside it, and
	// overrides of RDATE-like instances the rule did not produce.
	for key, ov := range byKey {
		if seen[key] || ov.Status == StatusCancelled {
			continue
		}
		oo, err := single(ov, loc)
		if err != nil {
			continue
		}
		oo.RecurrenceID, oo.Override = key, ov
		if overlaps(oo, from, to) {
			out = append(out, oo)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].StartAt.Before(out[j].StartAt) })
	return out, limitErr
}

func floatingWall(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), t.Day(), t.Hour(), t.Minute(), t.Second(), 0, time.UTC)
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

// ruleSet builds the rule set of the recurrence lines with dtstart.
func ruleSet(lines []string, dtstart time.Time) (*rrule.Set, error) {
	set := &rrule.Set{}
	set.DTStart(dtstart)
	loc := dtstart.Location()
	hasRule := false
	for _, line := range lines {
		line = strings.TrimSpace(line)
		name, value, ok := strings.Cut(line, ":")
		if !ok {
			return nil, fmt.Errorf("calendar: recurrence line %q has no value", line)
		}
		params := ""
		if i := strings.IndexByte(name, ';'); i >= 0 {
			name, params = name[:i], name[i+1:]
		}
		switch strings.ToUpper(name) {
		case "RRULE":
			opt, err := rrule.StrToROptionInLocation(value, loc)
			if err != nil {
				return nil, fmt.Errorf("calendar: rule %q: %w", value, err)
			}
			opt.Dtstart = dtstart
			r, err := rrule.NewRRule(*opt)
			if err != nil {
				return nil, fmt.Errorf("calendar: rule %q: %w", value, err)
			}
			set.RRule(r)
			hasRule = true
		case "RDATE", "EXDATE":
			if strings.Contains(strings.ToUpper(params), "VALUE=PERIOD") {
				continue // periods are rare; their start would be enough but skip safely
			}
			raw := value
			if params != "" {
				raw = cleanParams(params) + ":" + value
			}
			ts, err := rrule.StrToDatesInLoc(raw, loc)
			if err != nil {
				return nil, fmt.Errorf("calendar: %s %q: %w", name, value, err)
			}
			for _, t := range ts {
				if loc == time.UTC && len(strings.TrimSpace(value)) == 8 {
					t = time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
				}
				if strings.EqualFold(name, "RDATE") {
					set.RDate(t)
					hasRule = true
				} else {
					set.ExDate(t)
				}
			}
		}
	}
	if !hasRule {
		// A master with only EXDATEs still has its first occurrence.
		set.RDate(dtstart)
	}
	return set, nil
}

// cleanParams keeps the parameters rrule-go understands.
func cleanParams(params string) string {
	var keep []string
	for p := range strings.SplitSeq(params, ";") {
		up := strings.ToUpper(p)
		if strings.HasPrefix(up, "TZID=") || up == "VALUE=DATE" || up == "VALUE=DATE-TIME" {
			if strings.HasPrefix(up, "TZID=") {
				// Map Windows zone names to IANA ones, as LoadLocation does.
				tz := strings.Trim(p[5:], `"`)
				if loc, err := LoadLocation(tz); err == nil {
					p = "TZID=" + loc.String()
				}
			}
			keep = append(keep, p)
		}
	}
	return strings.Join(keep, ";")
}

// RuleWithUntil returns the recurrence lines with every RRULE ending before
// the occurrence at cut (exclusive): how "this and future" splits a series.
// COUNT is replaced by UNTIL.
func RuleWithUntil(lines []string, cut time.Time, allDay bool) []string {
	until := cut.Add(-time.Second).UTC().Format("20060102T150405Z")
	if allDay {
		until = cut.AddDate(0, 0, -1).Format("20060102")
	}
	out := make([]string, 0, len(lines))
	for _, line := range lines {
		name, value, ok := strings.Cut(line, ":")
		if !ok || !strings.EqualFold(strings.SplitN(name, ";", 2)[0], "RRULE") {
			out = append(out, line)
			continue
		}
		var parts []string
		for p := range strings.SplitSeq(value, ";") {
			up := strings.ToUpper(p)
			if strings.HasPrefix(up, "UNTIL=") || strings.HasPrefix(up, "COUNT=") {
				continue
			}
			parts = append(parts, p)
		}
		parts = append(parts, "UNTIL="+until)
		out = append(out, name+":"+strings.Join(parts, ";"))
	}
	return out
}

// SplitRecurrence divides the recurrence of a series at the occurrence
// starting at cut, for a "this and future" change: head ends the series
// before cut, tail continues it from cut. A COUNT rule's tail keeps only the
// occurrences that were left; exception dates go to the part they fall in.
func SplitRecurrence(ev *Event, cut time.Time, loc *time.Location) (head, tail []string, err error) {
	if loc == nil {
		loc = time.UTC
	}
	allDay := ev.AllDay()
	head = RuleWithUntil(ev.Recurrence, cut, allDay)
	start, err := ev.Start.Instant(loc)
	if err != nil {
		return nil, nil, err
	}
	if allDay {
		d, _ := time.Parse(DateLayout, ev.Start.Date)
		start = d
	} else {
		start = start.In(ev.Start.Location(loc))
	}
	for _, line := range ev.Recurrence {
		name, value, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		switch strings.ToUpper(strings.SplitN(name, ";", 2)[0]) {
		case "RRULE":
			var parts []string
			count := -1
			for p := range strings.SplitSeq(value, ";") {
				up := strings.ToUpper(p)
				if c, ok := strings.CutPrefix(up, "COUNT="); ok {
					count, _ = strconv.Atoi(c)
					continue
				}
				parts = append(parts, p)
			}
			if count >= 0 {
				opt, err := rrule.StrToROptionInLocation(value, start.Location())
				if err != nil {
					return nil, nil, fmt.Errorf("calendar: rule %q: %w", value, err)
				}
				opt.Dtstart = start
				r, err := rrule.NewRRule(*opt)
				if err != nil {
					return nil, nil, fmt.Errorf("calendar: rule %q: %w", value, err)
				}
				before := len(r.Between(start, cut, true))
				if ts := r.Between(cut, cut, true); len(ts) > 0 {
					before-- // the cut itself belongs to the tail
				}
				left := count - before
				if left <= 0 {
					continue
				}
				parts = append(parts, "COUNT="+strconv.Itoa(left))
			}
			tail = append(tail, name+":"+strings.Join(parts, ";"))
		case "EXDATE", "RDATE":
			params := ""
			if i := strings.IndexByte(name, ';'); i >= 0 {
				params = name[i+1:]
			}
			raw := value
			if params != "" {
				raw = cleanParams(params) + ":" + value
			}
			ts, err := rrule.StrToDatesInLoc(raw, start.Location())
			if err != nil {
				continue
			}
			var keep []string
			vals := strings.Split(value, ",")
			for i, t := range ts {
				if i < len(vals) && !t.Before(cut) {
					keep = append(keep, vals[i])
				}
			}
			if len(keep) > 0 {
				tail = append(tail, name+":"+strings.Join(keep, ","))
			}
		}
	}
	return head, tail, nil
}
