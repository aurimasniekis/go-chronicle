package apptest_test

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"
)

// Which occurrences of a repeated series are changed at the provider.
const (
	noneChanged = false
	thirdMoved  = true
)

// kindOfSeries is a kind of weekly series of four that the calendar's owner is
// invited to.
type kindOfSeries struct {
	name, zone string
	allDay     bool
}

var seriesKinds = []kindOfSeries{
	{name: "in UTC", zone: "UTC"},
	{name: "in a time zone", zone: "Europe/Vilnius"},
	{name: "all day", allDay: true},
}

// starts are the original starts of the series. A series in a time zone
// crosses the change to summer time.
func (k kindOfSeries) starts(t *testing.T) []time.Time {
	t.Helper()
	loc := time.UTC
	if k.zone != "" {
		var err error
		if loc, err = time.LoadLocation(k.zone); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now()
	first := time.Date(now.Year(), time.March, 17, 10, 0, 0, 0, loc)
	if first.Before(now.Add(72 * time.Hour)) {
		first = first.AddDate(1, 0, 0)
	}
	if k.allDay {
		first = time.Date(first.Year(), first.Month(), first.Day(), 0, 0, 0, 0, time.UTC)
	}
	return []time.Time{first, first.AddDate(0, 0, 7), first.AddDate(0, 0, 14), first.AddDate(0, 0, 21)}
}

func (k kindOfSeries) key(at time.Time) string {
	if k.allDay {
		return at.Format("20060102")
	}
	return at.UTC().Format("20060102T150405Z")
}

func (k kindOfSeries) end(at time.Time) time.Time {
	if k.allDay {
		return at.AddDate(0, 0, 1)
	}
	return at.Add(time.Hour)
}

// moved is where the changed occurrence is.
func (k kindOfSeries) moved(at time.Time) time.Time {
	if k.allDay {
		return at.AddDate(0, 0, 1)
	}
	return at.Add(2 * time.Hour)
}

func (k kindOfSeries) google(at time.Time) map[string]any {
	if k.allDay {
		return map[string]any{"date": at.Format(time.DateOnly)}
	}
	return map[string]any{"dateTime": at.Format(time.RFC3339), "timeZone": k.zone}
}

func (k kindOfSeries) ics(name string, at time.Time) string {
	switch {
	case k.allDay:
		return name + ";VALUE=DATE:" + at.Format("20060102")
	case k.zone == "UTC":
		return name + ":" + at.UTC().Format("20060102T150405Z")
	}
	return name + ";TZID=" + k.zone + ":" + at.Format("20060102T150405")
}

// invited replaces the agency's event with a series of kind k, with its third
// occurrence renamed and moved when changed is set.
func invited(t *testing.T, provider string, k kindOfSeries, changed bool) *series {
	t.Helper()
	s := &series{agency: newAgency(t, provider), provider: provider}
	at := k.starts(t)
	const rule = "RRULE:FREQ=WEEKLY;COUNT=4"
	if provider == "Google" {
		g := s.google.events
		g.set(func() {
			master := g.calendars[firstGoogle]["meeting"]
			master["start"], master["end"] = k.google(at[0]), k.google(k.end(at[0]))
			master["recurrence"], master["etag"] = []any{rule}, "\"series\""
			if changed {
				o := maps.Clone(master)
				delete(o, "recurrence")
				o["id"], o["recurringEventId"], o["summary"] = "meeting_"+k.key(at[2]), "meeting", "Changed"
				o["originalStartTime"] = k.google(at[2])
				o["start"], o["end"] = k.google(k.moved(at[2])), k.google(k.end(k.moved(at[2])))
				g.calendars[firstGoogle]["meeting_"+k.key(at[2])] = o
			}
		})
	} else {
		event := func(title string, start time.Time, more string) string {
			return "BEGIN:VEVENT\r\nUID:meeting@test\r\nDTSTAMP:20260101T000000Z\r\n" + k.ics("DTSTART", start) + "\r\n" + k.ics("DTEND", k.end(start)) +
				"\r\nSUMMARY:" + title + "\r\nORGANIZER:mailto:boss@example.com\r\nATTENDEE;PARTSTAT=NEEDS-ACTION:mailto:other@example.com\r\n" + more + "\r\nEND:VEVENT\r\n"
		}
		body := "BEGIN:VCALENDAR\r\nVERSION:2.0\r\nPRODID:-//test//EN\r\n" + event("Meeting", at[0], rule)
		if changed {
			body += event("Changed", k.moved(at[2]), k.ics("RECURRENCE-ID", at[2]))
		}
		if st, b := dav(t, "PUT", s.at("meeting"), body+"END:VCALENDAR\r\n", map[string]string{"Content-Type": "text/calendar"}); st/100 != 2 {
			t.Fatalf("PUT: %d %s", st, b)
		}
	}
	s.sync(0)
	if err := s.Store.Read().QueryRowContext(t.Context(), `SELECT id FROM calendar_events WHERE calendar_id = ? AND recurrence_id = ''`,
		s.calendars[0]).Scan(&s.event); err != nil {
		t.Fatal(err)
	}
	return s
}

// shown is an occurrence as a sync reads it from the provider.
type shown struct {
	Start, End, Title, Description, Response string
}

// occurrences syncs and lists what the calendar holds, in the order of time.
func (s *series) occurrences() []shown {
	s.t.Helper()
	s.sync(0)
	rows, err := s.Store.Read().QueryContext(s.t.Context(), `SELECT o.start_at, o.end_at, coalesce(v.data, e.data) FROM calendar_occurrences o
		JOIN calendar_events e ON e.id = o.event_id LEFT JOIN calendar_events v ON v.id = o.override_id WHERE o.calendar_id = ? ORDER BY o.start_at`,
		s.calendars[0])
	if err != nil {
		s.t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var out []shown
	for rows.Next() {
		var start, end int64
		var data string
		if err := rows.Scan(&start, &end, &data); err != nil {
			s.t.Fatal(err)
		}
		var ev struct {
			Title, Description string
			Attendees          []struct {
				Self     bool
				Response string
			}
		}
		if err := json.Unmarshal([]byte(data), &ev); err != nil {
			s.t.Fatal(err)
		}
		o := shown{Start: time.UnixMilli(start).UTC().Format(time.RFC3339), End: time.UnixMilli(end).UTC().Format(time.RFC3339),
			Title: ev.Title, Description: ev.Description}
		for _, a := range ev.Attendees {
			if a.Self {
				o.Response = a.Response
			}
		}
		out = append(out, o)
	}
	if err := rows.Err(); err != nil {
		s.t.Fatal(err)
	}
	return out
}

// on is a change of the occurrence starting at key with a scope.
func (s *series) on(op, key, scope string, changes map[string]any) agentCall {
	c := s.agency.call(op)
	ref := s.event + ":" + key
	c.path = strings.Replace(c.path, s.event, ref, 1)
	c.args["ref"], c.args["scope"] = ref, scope
	if changes != nil {
		c.args["changes"] = changes
	}
	return c
}

func (s *series) apply(c agentCall) {
	s.t.Helper()
	if got := s.http(s.agent(), c).change(s.t); got.Outcome != "applied" {
		s.t.Fatalf("%+v", got)
	}
}

func wantOccurrences(t *testing.T, got, want []shown) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Errorf("the calendar holds\n%s\nwant\n%s", lines(got), lines(want))
	}
}

func lines(o []shown) string {
	var b strings.Builder
	for _, v := range o {
		fmt.Fprintf(&b, "  %+v\n", v)
	}
	return b.String()
}

// pick is a kind of series and which of its occurrences a change names. Every
// set-up starts a server, so the tests take each kind and each occurrence, not
// every pair of them.
type pick struct {
	k    kindOfSeries
	name string
	n    int
}

func (p pick) String() string { return p.k.name + "/" + p.name }

var (
	utc, zoned, allDay = seriesKinds[0], seriesKinds[1], seriesKinds[2]
	first              = pick{utc, "first", 0}
	middle             = pick{utc, "middle", 1}
	changedOne         = pick{utc, "changed", 2}
	afterSummerTime    = pick{zoned, "after summer time", 3}
)

func (p pick) of(k kindOfSeries) pick {
	p.k = k
	return p
}

// An answer to an invitation changes the owner's participation and nothing else:
// the series keeps its times, its titles and its changed occurrences.
func TestResponseChangesOnlyParticipation(t *testing.T) {
	scopes := map[string][]pick{
		"entire_series":   {first, middle, changedOne, changedOne.of(zoned), first.of(allDay)},
		"this_occurrence": {middle, changedOne.of(zoned), first.of(allDay)},
	}
	for provider := range providers {
		for scope, picks := range scopes {
			for _, p := range picks {
				t.Run(provider+"/"+scope+"/"+p.String(), func(t *testing.T) {
					s := invited(t, provider, p.k, thirdMoved)
					want := s.occurrences()
					if len(want) != 4 {
						t.Fatalf("set up %s", lines(want))
					}
					for i := range want {
						// The changed occurrence has its own participation.
						if scope == "this_occurrence" && i == p.n || scope == "entire_series" && i != 2 {
							want[i].Response = "accepted"
						}
					}
					s.apply(s.on("respond", p.k.key(p.k.starts(t)[p.n]), scope, nil))
					wantOccurrences(t, s.occurrences(), want)
				})
			}
		}
		// From the first occurrence on is the entire series.
		t.Run(provider+"/this_and_future/first", func(t *testing.T) {
			s := invited(t, provider, zoned, noneChanged)
			want := s.occurrences()
			for i := range want {
				want[i].Response = "accepted"
			}
			s.apply(s.on("respond", zoned.key(zoned.starts(t)[0]), "this_and_future", nil))
			wantOccurrences(t, s.occurrences(), want)
		})
		// From a later one on, the series would have to be divided.
		for _, p := range []pick{middle, changedOne.of(allDay)} {
			t.Run(provider+"/this_and_future/"+p.String(), func(t *testing.T) {
				s := invited(t, provider, p.k, thirdMoved)
				want, writes := s.occurrences(), s.writes()
				c := s.on("respond", p.k.key(p.k.starts(t)[p.n]), "this_and_future", nil)
				by := s.agent()
				for how, got := range map[string]response{"HTTP": s.http(by, c), "MCP": s.mcp(by, c)} {
					if got.status == http.StatusOK || !strings.Contains(got.body, refusedFuture) {
						t.Errorf("%s: %d %s", how, got.status, got.body)
					}
				}
				if s.writes() != writes || s.count("proposals") != 0 {
					t.Error("stored or written")
				}
				wantOccurrences(t, s.occurrences(), want)
			})
		}
	}
}

const refusedFuture = "a response cannot be given for this and future occurrences: use this_occurrence for single dates, or entire_series"

// answerFromHereOn makes a stored response what Chronicle stored before it
// refused responses to this and future occurrences.
func (s *series) answerFromHereOn(id string) {
	s.t.Helper()
	s.sqlDo(`UPDATE proposals SET scope = 'this_and_future', request = json_set(request, '$.scope', 'this_and_future') WHERE id = ?`, id)
}

// Such a response that still waits is not written.
func TestStoredResponseFromAnOccurrenceOn(t *testing.T) {
	for provider := range providers {
		t.Run(provider, func(t *testing.T) {
			k := seriesKinds[0]
			s := invited(t, provider, k, noneChanged)
			want, writes := s.occurrences(), s.writes()
			s.policy(0, "approval_required")
			id := s.http(s.agent(), s.on("respond", k.key(k.starts(t)[1]), "entire_series", nil)).change(t).Proposal.ID
			s.answerFromHereOn(id)
			p := "/api/v1/proposals/" + id
			s.admin.Want(http.StatusOK, "POST", p+"/approve", map[string]any{}, nil, s.etag(p))
			for _, how := range []string{"approved", "retried"} {
				if got := s.stored(id); got.Status != "failed" || got.LastError != refusedFuture {
					t.Errorf("%s: %+v", how, got)
				}
				s.retry(id)
			}
			if s.writes() != writes {
				t.Error("written")
			}
			wantOccurrences(t, s.occurrences(), want)
		})
	}
}

// An update of the entire series that names an occurrence changes the asked
// fields of the series; a delete removes all of it.
func TestEntireSeriesByAnOccurrence(t *testing.T) {
	for provider := range providers {
		for _, p := range []pick{first, changedOne.of(zoned), middle.of(allDay)} {
			t.Run(provider+"/description/"+p.String(), func(t *testing.T) {
				s := invited(t, provider, p.k, thirdMoved)
				want := s.occurrences()
				for i := range want {
					if i != 2 {
						want[i].Description = "Notes"
					}
				}
				s.apply(s.on("update", p.k.key(p.k.starts(t)[p.n]), "entire_series", map[string]any{"description": "Notes"}))
				wantOccurrences(t, s.occurrences(), want)
			})
		}
		for _, p := range []pick{first, changedOne} {
			t.Run(provider+"/delete/"+p.String(), func(t *testing.T) {
				s := invited(t, provider, p.k, thirdMoved)
				s.apply(s.on("delete", p.k.key(p.k.starts(t)[p.n]), "entire_series", nil))
				// The fake Google keeps the changed occurrence of a deleted series.
				if got := s.occurrences(); len(got) != 0 && (provider != "Google" || len(got) != 1) {
					t.Errorf("the calendar holds\n%s", lines(got))
				}
			})
		}
		// A new time of an occurrence moves the series by as much.
		for _, p := range []pick{first, middle.of(zoned), middle.of(allDay), afterSummerTime} {
			t.Run(provider+"/time/"+p.String(), func(t *testing.T) {
				k := p.k
				s := invited(t, provider, k, noneChanged)
				later := func(at time.Time) time.Time {
					if k.allDay {
						return at.AddDate(0, 0, 1)
					}
					return at.Add(time.Hour)
				}
				want := s.occurrences()
				for i := range want {
					for _, v := range []*string{&want[i].Start, &want[i].End} {
						at, err := time.Parse(time.RFC3339, *v)
						if err != nil {
							t.Fatal(err)
						}
						*v = later(at).Format(time.RFC3339)
					}
				}
				start := map[string]any{"date": later(k.starts(t)[p.n]).Format(time.DateOnly)}
				if !k.allDay {
					start = map[string]any{"date_time": later(k.starts(t)[p.n]).Format(time.RFC3339), "time_zone": k.zone}
				}
				s.apply(s.on("update", k.key(k.starts(t)[p.n]), "entire_series", map[string]any{"start": start}))
				wantOccurrences(t, s.occurrences(), want)
			})
		}
	}
}
