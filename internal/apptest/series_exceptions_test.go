package apptest_test

import (
	"maps"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"
)

const occurrenceMoves = "was changed or cancelled on its own"

// exceptions are the ways the third occurrence of a series is changed or
// cancelled.
var exceptions = map[string]func(s *series, k kindOfSeries){
	"changed": func(s *series, k kindOfSeries) {
		s.apply(s.on("update", k.key(k.starts(s.t)[2]), "this_occurrence", map[string]any{"title": "Changed"}))
	},
	"cancelled": func(s *series, k kindOfSeries) {
		s.apply(s.on("delete", k.key(k.starts(s.t)[2]), "this_occurrence", nil))
	},
}

// startOf is the start of an update.
func startOf(at time.Time, zone string) map[string]any {
	return map[string]any{"date_time": at.Format(time.RFC3339), "time_zone": zone}
}

// recurrence is the stored recurrence of the series.
func (s *series) recurrence() []string {
	s.t.Helper()
	rec, err := s.Agenda.Event(s.t.Context(), s.event)
	if err != nil {
		s.t.Fatal(err)
	}
	return rec.Event.Recurrence
}

// An update of the entire series that would move or remove the original start of
// a changed or cancelled occurrence is refused, and nothing is written. Other
// updates leave the occurrence as it is.
func TestSeriesKeepsItsChangedOccurrences(t *testing.T) {
	for provider := range providers {
		for name, except := range exceptions {
			t.Run(provider+"/"+name, func(t *testing.T) {
				k := utc
				s := invited(t, provider, k, noneChanged)
				except(s, k)
				want, at := s.occurrences(), k.starts(t)
				update := func(changes map[string]any) agentCall { return s.on("update", k.key(at[0]), "entire_series", changes) }
				repeats := func(rule string) []string {
					lines := slices.Clone(s.recurrence())
					lines[slices.IndexFunc(lines, func(l string) bool { return strings.HasPrefix(l, "RRULE") })] = "RRULE:" + rule
					return lines
				}
				for what, changes := range map[string]map[string]any{
					"time":      {"start": startOf(at[0].Add(time.Hour), "UTC")},
					"time zone": {"start": startOf(at[0], "Europe/Vilnius")},
					"rule":      {"recurrence": repeats("FREQ=WEEKLY;COUNT=2")},
				} {
					t.Log(what)
					s.refused(update(changes), occurrenceMoves)
				}
				whole := s.call("update", "entire_series")
				whole.path = strings.Replace(whole.path, whole.args["ref"].(string), s.event, 1)
				whole.args["changes"] = map[string]any{"start": map[string]any{"date": at[0].Format(time.DateOnly)},
					"end": map[string]any{"date": at[0].AddDate(0, 0, 1).Format(time.DateOnly)}}
				s.refused(whole, occurrenceMoves)
				if len(s.recurrence()) > 1 {
					s.refused(update(map[string]any{"recurrence": []string{"RRULE:FREQ=WEEKLY;COUNT=4"}}), occurrenceMoves)
				}
				wantOccurrences(t, s.occurrences(), want)

				s.apply(update(map[string]any{"description": "Notes", "end": startOf(at[0].Add(30*time.Minute), "UTC")}))
				s.apply(update(map[string]any{"recurrence": repeats("FREQ=WEEKLY;COUNT=5")}))
				got := s.occurrences()
				if len(got) != len(want)+1 {
					t.Fatalf("the calendar holds\n%s", lines(got))
				}
				for i := range want {
					if got[i].Start != want[i].Start || got[i].Title != want[i].Title {
						t.Errorf("the calendar holds\n%s\nbefore\n%s", lines(got), lines(want))
						break
					}
				}

				// What the refusal suggests: from a later occurrence on.
				s.apply(s.on("update", k.key(at[3]), "this_and_future", map[string]any{"start": startOf(at[3].Add(time.Hour), "UTC")}))
				after := s.occurrences()
				for i := range got {
					want := got[i].Start
					if v, _ := time.Parse(time.RFC3339, want); !v.Before(at[3]) {
						want = v.Add(time.Hour).Format(time.RFC3339)
					}
					if len(after) != len(got) || after[i].Start != want || after[i].Title != got[i].Title {
						t.Fatalf("the calendar holds\n%s\nbefore\n%s", lines(after), lines(got))
					}
				}
			})
		}
	}
}

// A CalDAV calendar can hold a cancelled occurrence as one of its own.
func TestSeriesKeepsAnOccurrenceCancelledInTheCalendarApp(t *testing.T) {
	a := newAgency(t, "CalDAV")
	at := soon()
	a.put(inICal(at, "RRULE:FREQ=WEEKLY;COUNT=3\r\n", changedAt(at.AddDate(0, 0, 7), "STATUS:CANCELLED\r\n")))
	c := a.call("update")
	c.args["changes"] = map[string]any{"start": startOf(at.Add(time.Hour), "UTC")}
	a.refused(c, occurrenceMoves)
}

// A stored occurrence that the series has no date for stands beside it whatever
// the update: it refuses nothing.
func TestSeriesIgnoresAnOccurrenceItDoesNotHave(t *testing.T) {
	at := soon()
	later := at.AddDate(0, 0, 35)
	applies := func(a *agency, changes map[string]any) {
		a.t.Helper()
		c := a.call("update")
		c.args["changes"] = changes
		if got := a.http(a.agent(), c).change(a.t); got.Outcome != "applied" {
			a.t.Fatalf("%+v", got)
		}
	}
	updates := []map[string]any{
		{"recurrence": []string{"RRULE:FREQ=WEEKLY;COUNT=4"}},
		{"start": startOf(at.Add(time.Hour), "UTC"), "end": startOf(at.Add(2*time.Hour), "UTC")},
	}
	for name, more := range map[string]string{"changed": "", "cancelled": "STATUS:CANCELLED\r\n"} {
		t.Run("CalDAV/"+name, func(t *testing.T) {
			a := newAgency(t, "CalDAV")
			a.put(inICal(at, "RRULE:FREQ=WEEKLY;COUNT=3\r\n", changedAt(later, more)))
			for _, changes := range updates {
				applies(a, changes)
				a.find()
			}
		})
	}
	// Google keeps the ID of each series apart from that of its second part.
	for name, id := range map[string]string{
		"ended before it":    "meeting_" + later.Format("20060102T150405Z"),
		"of the second part": "meeting_R" + at.Format("20060102T150405") + "_" + at.AddDate(0, 0, 7).Format("20060102T150405Z"),
	} {
		t.Run("Google/"+name, func(t *testing.T) {
			a := newAgency(t, "Google")
			key := id[strings.LastIndex(id, "_")+1:]
			g := a.google.events
			g.set(func() {
				master := g.calendars[firstGoogle]["meeting"]
				master["recurrence"], master["etag"] = []any{"RRULE:FREQ=WEEKLY;COUNT=3"}, "\"series\""
				o := instance(maps.Clone(master), id, key)
				o["status"], o["etag"] = "cancelled", "\"other\""
				if name == "of the second part" {
					o["iCalUID"] = "second-part@google.com"
				}
				g.calendars[firstGoogle][id] = o
			})
			a.find()
			applies(a, updates[1])
		})
	}
}

// It is checked again before the write, and when a person edits the update.
func TestWaitingUpdateKeepsChangedOccurrences(t *testing.T) {
	for provider := range providers {
		for name, except := range exceptions {
			t.Run(provider+"/"+name, func(t *testing.T) {
				k := utc
				s := invited(t, provider, k, noneChanged)
				at := k.starts(t)
				propose := func(changes map[string]any) string {
					s.policy(0, "approval_required")
					c := s.http(s.agent(), s.on("update", k.key(at[0]), "entire_series", changes)).change(t)
					if c.Outcome != "pending_approval" {
						t.Fatalf("%+v", c)
					}
					s.policy(0, "auto_approve")
					return "/api/v1/proposals/" + c.Proposal.ID
				}
				later := map[string]any{"start": startOf(at[0].Add(time.Hour), "UTC")}
				moves := propose(later)
				except(s, k)
				before := s.state()
				s.admin.Want(http.StatusOK, "POST", moves+"/approve", map[string]any{}, nil, s.etag(moves))
				status, says := "failed", occurrenceMoves
				if provider == "CalDAV" && name == "cancelled" {
					// The series itself says which dates it leaves out.
					status, says = "stale", "the event changed after the proposal was made"
				}
				if p := s.stored(strings.TrimPrefix(moves, "/api/v1/proposals/")); p.Status != status || !strings.Contains(p.LastError, says) {
					t.Errorf("%+v", p)
				}
				renames := propose(map[string]any{"title": "Renamed"})
				s.admin.Want(http.StatusUnprocessableEntity, "POST", renames+"/edit-approve", map[string]any{"patch": later}, nil, s.etag(renames))
				if p := s.stored(strings.TrimPrefix(renames, "/api/v1/proposals/")); p.Status != "pending" {
					t.Errorf("%+v", p)
				}
				if after := s.state(); after != before {
					t.Errorf("the provider holds\n%s\nbefore\n%s", after, before)
				}
			})
		}
	}
}
