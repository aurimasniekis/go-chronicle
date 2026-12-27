package apptest_test

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"
)

const week = 7 * 24 * time.Hour

// endAt ends the series before at, as another calendar app does.
func (s *series) endAt(at time.Time) {
	s.t.Helper()
	s.change("meeting", "", "FREQ=WEEKLY;UNTIL="+at.Add(-time.Second).Format("20060102T150405Z"))
}

// theirs adds a weekly series of two that someone else made.
func (s *series) theirs(at time.Time) {
	s.t.Helper()
	const rule = "RRULE:FREQ=WEEKLY;COUNT=2"
	if s.provider == "Google" {
		g := s.google.events
		g.set(func() {
			g.calendars[firstGoogle]["theirs"] = map[string]any{"id": "theirs", "iCalUID": "theirs@google.com", "etag": "\"theirs\"", "status": "confirmed",
				"summary": "Theirs", "recurrence": []any{rule},
				"start": map[string]any{"dateTime": at.Format(time.RFC3339), "timeZone": "UTC"},
				"end":   map[string]any{"dateTime": at.Add(time.Hour).Format(time.RFC3339), "timeZone": "UTC"}}
		})
		return
	}
	event := strings.Replace(ics("theirs@test", "Theirs", at), "END:VEVENT", rule+"\r\nEND:VEVENT", 1)
	if st, b := dav(s.t, "PUT", s.at("theirs"), event, map[string]string{"Content-Type": "text/calendar"}); st/100 != 2 {
		s.t.Fatalf("PUT: %d %s", st, b)
	}
}

func (s *series) isEnded() string {
	return fmt.Sprintf("the series in %s already ends before %s, and nothing shows that this change ended it", s.aliases[0], s.cutText())
}

// A series that someone else ended is not taken for the first step of an update of
// this and future occurrences: nothing is added to it, also by a retry.
func TestSplitOfASeriesThatSomeoneElseEnded(t *testing.T) {
	start := shared(t)
	for provider := range providers {
		for _, tc := range []struct {
			name string
			// later is how many occurrences the update starts after theirs.
			later int
			own   bool
			holds string
		}{
			{"at the same occurrence", 0, false, half},
			{"at the same occurrence, with a new part", 0, true, "Meeting 1, Theirs 2"},
			{"earlier", 1, false, half},
			{"earlier, with a new part", 1, true, "Meeting 1, Theirs 2"},
		} {
			for _, how := range []string{"before the request", "after a lost request", "after a 502, synced"} {
				t.Run(provider+"/"+tc.name+"/"+how, func(t *testing.T) {
					s := start(t, provider)
					second := s.cut
					s.cut = s.cut.Add(time.Duration(tc.later) * week)
					call := s.call("update", "this_and_future")
					change := func() {
						s.endAt(second)
						if tc.own {
							s.theirs(second)
						}
					}
					var id string
					switch how {
					case "before the request":
						change()
						id = s.http(s.agent(), call).change(t).Proposal.ID
					case "after a lost request":
						_, id = s.lost(call, 1, false, 0)
						change()
						s.settle(id)
					default:
						_, id = s.lost(call, 1, false, 502)
						s.check(id, "failed", s.mayBeHalf(), whole)
						change()
						s.sync(0)
						s.retry(id)
					}
					s.check(id, "stale", s.isEnded(), tc.holds)
				})
			}
		}
		// The first step was made, then someone ended the series earlier.
		t.Run(provider+"/earlier, after the first step", func(t *testing.T) {
			s := start(t, provider)
			second := s.cut
			s.cut = s.cut.Add(week)
			_, id := s.lost(s.call("update", "this_and_future"), 1, true, 0)
			s.endAt(second)
			s.settle(id)
			s.check(id, "stale", "but not where this change ended it, so someone changed it", half)
		})
		// The occurrences are back, and are then deleted by another change.
		t.Run(provider+"/restored, then deleted by an agent", func(t *testing.T) {
			s := start(t, provider)
			_, id := s.lost(s.call("update", "this_and_future"), 2, false, 400)
			s.check(id, "failed", s.isHalf(), half)
			s.change("meeting", "", "FREQ=WEEKLY;COUNT=3")
			s.sync(0)
			if c := s.http(s.agent(), s.call("delete", "this_and_future")).change(t); c.Outcome != "applied" {
				t.Fatalf("%+v", c)
			}
			s.retry(id)
			s.check(id, "stale", s.isEnded(), half)
		})
	}
}

// waits checks that a change is approved and waits for another one.
func (s *series) waits(id string, writes int) {
	s.t.Helper()
	if p := s.stored(id); p.Status != "approved" || !strings.HasPrefix(p.LastError, "waits until change #") {
		s.t.Errorf("%+v, want it to wait", p)
	}
	if n := s.writes(); n != writes {
		s.t.Errorf("%d writes while it waits", n-writes)
	}
}

// A change of an event waits while another change of it is applying, and is then
// checked against what that one left.
func TestChangesOfOneEventWaitForEachOther(t *testing.T) {
	start := shared(t)
	for provider := range providers {
		for _, tc := range []struct {
			name, op, scope string
			later, synced   bool
			status, reason  string
			holds           string
		}{
			{name: "the same update again", op: "update", scope: "this_and_future", status: "stale", holds: divided},
			{name: "an update from a later occurrence", op: "update", scope: "this_and_future", later: true, status: "stale", holds: divided},
			{name: "a delete", op: "delete", scope: "this_and_future", status: "stale", holds: divided},
			{name: "a delete from a later occurrence", op: "delete", scope: "this_and_future", later: true, status: "stale", holds: divided},
			{name: "an update of the series", op: "update", status: "stale", reason: "the event changed after the proposal was made", holds: divided},
			{name: "an update of the old series, synced", op: "update", synced: true, status: "applied", holds: "Renamed 3"},
		} {
			t.Run(provider+"/"+tc.name, func(t *testing.T) {
				s := start(t, provider)
				_, one := s.lost(s.call("update", "this_and_future"), 1, true, 0)
				if tc.synced {
					s.sync(0)
				}
				if tc.later {
					s.cut = s.cut.Add(week)
				}
				call := s.agency.call(tc.op)
				if tc.scope != "" {
					call = s.call(tc.op, tc.scope)
				}
				writes := s.writes()
				c := s.http(s.agent(), call).change(t)
				if c.Outcome != "applying" || !strings.Contains(c.Message, "another change of the same event has to finish first") {
					t.Errorf("%+v", c)
				}
				two := c.Proposal.ID
				s.waits(two, writes)
				s.settle(one)
				if p := s.settle(two); p.Status != tc.status || !strings.Contains(p.LastError, tc.reason) {
					t.Errorf("second: %+v", p)
				}
				s.check(one, "applied", "", tc.holds)
			})
		}
		t.Run(provider+"/a person's retry", func(t *testing.T) {
			s := start(t, provider)
			_, one := s.lost(s.call("update", "this_and_future"), 1, false, 502)
			_, two := s.lost(s.agency.call("update"), 1, false, 0)
			writes := s.writes()
			s.retry(one)
			s.waits(one, writes)
			s.settle(two)
			s.settle(one)
			s.check(two, "applied", "", "Renamed 3")
			s.check(one, "stale", "the event changed after the proposal was made", "Renamed 3")
		})
		// The background work leaves a change alone that was just sent, so the
		// other one has waited for too long.
		t.Run(provider+"/for too long", func(t *testing.T) {
			s := start(t, provider)
			_, one := s.lost(s.call("update", "this_and_future"), 1, true, 0)
			two := s.http(s.agent(), s.agency.call("update")).change(t).Proposal.ID
			writes := s.writes()
			s.waits(two, writes)
			if p := s.settle(two); p.Status != "failed" || !strings.HasPrefix(p.LastError, "not written: change #") {
				t.Errorf("%+v", p)
			}
			if s.writes() != writes {
				t.Error("written although it waited")
			}
			s.settle(one)
			s.check(one, "applied", "", divided)
		})
	}
}

// A change of the original or of the copy waits for the move.
func TestChangesWaitForAMove(t *testing.T) {
	for provider := range providers {
		t.Run(provider+"/original", func(t *testing.T) {
			a := newAgency(t, provider)
			_, move := a.lostMove(http.MethodDelete, true)
			writes := a.writes()
			id := a.http(a.agent(), a.call("update")).change(t).Proposal.ID
			if p := a.stored(id); p.Status != "approved" || a.writes() != writes {
				t.Errorf("%+v", p)
			}
			if p := a.settle(move); p.Status != "applied" {
				t.Errorf("move %+v", p)
			}
			if p := a.settle(id); p.Status != "stale" {
				t.Errorf("%+v", p)
			}
			if got := a.events(); got != [2]int{0, 1} {
				t.Errorf("events %v", got)
			}
		})
		t.Run(provider+"/copy", func(t *testing.T) {
			a := newAgency(t, provider)
			_, move := a.lostMove(http.MethodDelete, false)
			a.sync(1)
			var copied string
			if err := a.Store.Read().QueryRowContext(t.Context(), `SELECT id FROM calendar_events WHERE calendar_id = ?`, a.calendars[1]).Scan(&copied); err != nil {
				t.Fatal(err)
			}
			call := a.call("delete")
			call.path, call.args["ref"] = strings.Replace(call.path, a.event, copied, 1), copied
			id := a.http(a.agent(), call).change(t).Proposal.ID
			if p := a.stored(id); p.Status != "approved" {
				t.Errorf("%+v", p)
			}
			if p := a.settle(move); p.Status != "applied" {
				t.Errorf("move %+v", p)
			}
			if p := a.settle(id); p.Status != "applied" {
				t.Errorf("%+v", p)
			}
			if got := a.events(); got != [2]int{0, 0} {
				t.Errorf("events %v", got)
			}
		})
	}
}

// Values that a provider returns in another form are recognized as written.
func TestUnansweredUpdateOfValuesStoredInAnotherForm(t *testing.T) {
	start := shared(t)
	for provider := range providers {
		for name, changes := range map[string]func(s *series) map[string]any{
			"fractions of a second": func(s *series) map[string]any {
				return map[string]any{"start": map[string]any{"date_time": s.cut.Add(-week + time.Hour + 500*time.Millisecond).Format(time.RFC3339Nano)}}
			},
			"no reminders": func(*series) map[string]any { return map[string]any{"reminders": map[string]any{"overrides": []any{}}} },
		} {
			t.Run(provider+"/"+name, func(t *testing.T) {
				s := start(t, provider)
				call := s.agency.call("update")
				call.args["changes"] = changes(s)
				_, id := s.lost(call, 1, true, 0)
				writes := s.writes()
				s.settle(id)
				s.check(id, "applied", "", whole)
				if s.writes() != writes {
					t.Error("written again")
				}
			})
		}
	}
}
