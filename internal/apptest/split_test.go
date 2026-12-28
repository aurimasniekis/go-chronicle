package apptest_test

import (
	"fmt"
	"maps"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/aurimasniekis/go-chronicle/internal/proposals"
)

// series is an agency whose event is a weekly series of three. Updates ask to
// rename it from the second occurrence on.
type series struct {
	*agency
	provider string
	cut      time.Time
}

func newSeries(t *testing.T, provider string) *series {
	t.Helper()
	s := &series{agency: newAgency(t, provider), provider: provider}
	s.start()
	return s
}

// start turns the event into the series and reads it.
func (s *series) start() {
	s.t.Helper()
	s.repeat()
	s.sync(0)
	var start int64
	if err := s.Store.Read().QueryRowContext(s.t.Context(), `SELECT id, start_at FROM calendar_events WHERE calendar_id = ?`, s.calendars[0]).Scan(&s.event, &start); err != nil {
		s.t.Fatal(err)
	}
	s.cut = time.UnixMilli(start).UTC().Add(7 * 24 * time.Hour)
}

// shared gives the subtests of t one server for each provider, as starting one
// takes longer than most of them. Each finds the series as newSeries leaves it.
func shared(t *testing.T) func(t *testing.T, provider string) *series {
	servers, meeting := map[string]*series{}, map[string]any{}
	return func(sub *testing.T, provider string) *series {
		sub.Helper()
		if provider == "CalDAV" {
			// The server below is started on t, which a subtest cannot skip.
			caldavURL(sub)
		}
		s := servers[provider]
		fresh := s == nil
		if fresh {
			s = newSeries(t, provider)
			servers[provider] = s
			if provider == "Google" {
				maps.Copy(meeting, s.google.events.calendars[firstGoogle]["meeting"])
			}
		}
		s.For(sub)
		s.t = sub
		sub.Cleanup(func() { s.t = t })
		if fresh {
			return s
		}
		s.wire.set(func() {
			f := s.wire
			f.refuse, f.lose, f.made, f.passed, f.late, f.status = false, "", false, 0, nil, 0
			f.blind, f.down, f.hidden, f.hides, f.hold = false, false, nil, nil, ""
		})
		s.policy(0, "auto_approve")
		if provider == "Google" {
			g := s.google.events
			g.set(func() {
				for _, e := range g.calendars[firstGoogle] {
					e["status"] = "cancelled"
				}
			})
			s.sync(0)
			g.set(func() { g.calendars[firstGoogle] = map[string]map[string]any{"meeting": maps.Clone(meeting)} })
		} else {
			s.drop(0)
			s.sync(0)
		}
		s.start()
		return s
	}
}

// call is an update or a delete with a scope, of the second occurrence.
func (s *series) call(op, scope string) agentCall {
	c := s.agency.call(op)
	ref := s.event + ":" + s.cut.Format("20060102T150405Z")
	c.path = strings.Replace(c.path, s.event, ref, 1)
	c.args["ref"], c.args["scope"] = ref, scope
	return c
}

// steps are the methods that end the old series and make its new part, and how
// many changes with that method come before.
func (s *series) step(n int) (method string, passed int) {
	switch {
	case s.provider == "CalDAV":
		return http.MethodPut, n - 1
	case n == 1:
		return http.MethodPatch, 0
	}
	return http.MethodPost, 0
}

// lost asks for a change while the answer to its nth step is lost, or is
// status.
func (s *series) lost(c agentCall, n int, made bool, status int) (agent, string) {
	s.t.Helper()
	s.wire.set(func() {
		s.wire.lose, s.wire.passed = s.step(n)
		s.wire.made, s.wire.status = made, status
	})
	by := s.agent()
	got := s.http(by, c).change(s.t)
	if status == 0 && got.Outcome != "applying" {
		s.t.Fatalf("%+v", got)
	}
	s.wire.set(func() { s.wire.lose, s.wire.status = "", 0 })
	return by, got.Proposal.ID
}

// at is an object at the CalDAV server.
func (s *series) at(ref string) string {
	return caldavURL(s.t) + "/" + davUser + "/" + s.names[0] + "/" + ref + ".ics"
}

// change edits an event at the provider: its title or, when rule is set, its
// recurrence.
func (s *series) change(ref, title, rule string) {
	s.t.Helper()
	if s.provider == "Google" {
		g := s.google.events
		g.set(func() {
			e := g.calendars[firstGoogle][ref]
			e["etag"] = fmt.Sprintf("%q", title+rule)
			if title != "" {
				e["summary"] = title
			}
			if rule != "" {
				e["recurrence"] = []any{"RRULE:" + rule}
			}
		})
		return
	}
	st, b := dav(s.t, "GET", s.at(ref), "", nil)
	if st != http.StatusOK {
		s.t.Fatalf("GET: %d %s", st, b)
	}
	if title != "" {
		b = regexp.MustCompile(`SUMMARY:[^\r\n]*`).ReplaceAllString(b, "SUMMARY:"+title)
	}
	if rule != "" {
		b = regexp.MustCompile(`RRULE:[^\r\n]*`).ReplaceAllString(b, "RRULE:"+rule)
	}
	if st, b := dav(s.t, "PUT", s.at(ref), b, map[string]string{"Content-Type": "text/calendar"}); st/100 != 2 {
		s.t.Fatalf("PUT: %d %s", st, b)
	}
}

// remove deletes an event at the provider.
func (s *series) remove(ref string) {
	s.t.Helper()
	if s.provider == "Google" {
		g := s.google.events
		g.set(func() { g.calendars[firstGoogle][ref]["status"] = "cancelled" })
		return
	}
	if st, b := dav(s.t, "DELETE", s.at(ref), "", nil); st/100 != 2 {
		s.t.Fatalf("DELETE: %d %s", st, b)
	}
}

// holds is what the provider has after a sync: the titles with the number of
// their occurrences.
func (s *series) holds() string {
	s.t.Helper()
	s.sync(0)
	rows, err := s.Store.Read().QueryContext(s.t.Context(), `SELECT coalesce(v.data, e.data) ->> '$.title' FROM calendar_occurrences o
		JOIN calendar_events e ON e.id = o.event_id LEFT JOIN calendar_events v ON v.id = o.override_id WHERE o.calendar_id = ?`, s.calendars[0])
	if err != nil {
		s.t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	n := map[string]int{}
	for rows.Next() {
		var title string
		if err := rows.Scan(&title); err != nil {
			s.t.Fatal(err)
		}
		n[title]++
	}
	if err := rows.Err(); err != nil {
		s.t.Fatal(err)
	}
	var out []string
	for _, title := range slices.Sorted(maps.Keys(n)) {
		out = append(out, fmt.Sprintf("%s %d", title, n[title]))
	}
	return strings.Join(out, ", ")
}

// retryMakes follows what is there of a half-made split, when it can be retried.
const retryMakes = "; a retry creates the missing part, so do not also create it by hand"

const (
	whole, half, divided = "Meeting 3", "Meeting 1", "Meeting 1, Renamed 2"
)

func (s *series) check(id, status, reason, holds string) {
	s.t.Helper()
	if p := s.stored(id); p.Status != status || !strings.Contains(p.LastError, reason) || reason == "" && p.LastError != "" {
		s.t.Errorf("stored %+v, want %s %q", p, status, reason)
	}
	if got := s.holds(); got != holds {
		s.t.Errorf("the calendar holds %q, want %q", got, holds)
	}
}

func (s *series) retry(id string) {
	s.t.Helper()
	s.admin.Want(http.StatusOK, "POST", "/api/v1/proposals/"+id+"/retry", nil, nil)
}

// What the messages say is there.
func (s *series) cutText() string { return s.cut.Format("2006-01-02 15:04 MST") }

func (s *series) isHalf() string {
	return fmt.Sprintf("the series in %s ends before %s and its new part is missing", s.aliases[0], s.cutText())
}

func (s *series) mayBeHalf() string {
	return fmt.Sprintf("the series in %s may end before %s without its new part: check the calendar", s.aliases[0], s.cutText())
}

func (s *series) notDivided() string {
	return fmt.Sprintf("the series in %s is not divided and has no new part", s.aliases[0])
}

// madeOrNot is why a change in one step is stopped after an unanswered attempt.
func (s *series) madeOrNot() string {
	return "the MCP client is turned off; the change may have been made: check the event in " + s.aliases[0]
}

// points are the moments an update of this and future occurrences can be
// interrupted at, with what the calendar holds then.
var points = []struct {
	name  string
	step  int
	made  bool
	holds string
}{
	{"before the first step", 1, false, whole},
	{"after the first step", 1, true, half},
	{"before the second step", 2, false, half},
	{"after the second step", 2, true, divided},
}

// Wherever an update of this and future occurrences is interrupted, it is
// finished once, or ends with what is there and can be finished by a person.
func TestInterruptedSplit(t *testing.T) {
	start := shared(t)
	for provider := range providers {
		for _, at := range points {
			hows := []string{"unanswered", "synced", "client off"}
			if at.step == 1 && at.made {
				hows = append(hows, "restart", "client off, synced", "approved by a person, client off", "answer to the invitation")
			}
			for _, how := range hows {
				t.Run(provider+"/"+at.name+"/"+how, func(t *testing.T) {
					s := start(t, provider)
					call, want := s.call("update", "this_and_future"), divided
					before := at.holds
					var by agent
					var id string
					if how == "approved by a person, client off" {
						s.policy(0, "approval_required")
						by = s.agent()
						id = s.http(by, call).change(t).Proposal.ID
						s.disable(by)
						s.wire.set(func() {
							s.wire.lose, s.wire.passed = s.step(at.step)
							s.wire.made = at.made
						})
						p := "/api/v1/proposals/" + id
						s.admin.Want(http.StatusOK, "POST", p+"/approve", map[string]any{}, nil, s.etag(p))
						s.wire.set(func() { s.wire.lose = "" })
					} else {
						by, id = s.lost(call, at.step, at.made, 0)
					}
					if how == "answer to the invitation" {
						// Stored before such a response was refused: what is half
						// made is finished.
						s.sqlDo(`UPDATE proposals SET operation = 'respond', request = json_set(request, '$.operation', 'respond') WHERE id = ?`, id)
					}
					if strings.HasPrefix(how, "client off") {
						s.disable(by)
					}
					if strings.HasSuffix(how, "synced") {
						s.sync(0)
					}
					if how == "restart" {
						if _, err := s.Store.Write().ExecContext(t.Context(), `UPDATE change_executions SET state = 'running', finished_at = 0 WHERE proposal_id = ?`, id); err != nil {
							t.Fatal(err)
						}
					}
					s.settle(id)
					if !strings.HasPrefix(how, "client off") || before == divided {
						s.check(id, "applied", "", want)
						if got := s.events(); got != [2]int{2, 0} {
							t.Errorf("events %v", got)
						}
						return
					}
					if before == whole {
						// The unanswered attempt can still be carried out.
						s.check(id, "failed", "the MCP client is turned off; "+s.mayBeHalf()+retryMakes, whole)
					} else {
						s.check(id, "failed", "the MCP client is turned off; "+s.isHalf(), half)
					}
					s.retry(id)
					s.check(id, "applied", "", divided)
				})
			}
		}
	}
}

// Someone who changes, restores or deletes a part of the series in between keeps
// that change.
func TestInterruptedSplitOfAChangedSeries(t *testing.T) {
	start := shared(t)
	const rule = "FREQ=WEEKLY;COUNT=3"
	for provider := range providers {
		for _, tc := range []struct {
			name, status string
			step         int
			made         bool
			change       func(s *series, part string)
			says         func(s *series) string
			holds        string
			// retried is what the calendar holds after a person's retry.
			retried string
		}{
			{name: "series renamed, nothing made", status: "stale", step: 1,
				change: func(s *series, _ string) { s.change("meeting", "Theirs", "") }, says: (*series).notDivided, holds: "Theirs 3"},
			{name: "old series renamed, no new part", status: "failed", step: 1, made: true,
				change: func(s *series, _ string) { s.change("meeting", "Theirs", "") }, says: (*series).isHalf, holds: "Theirs 1", retried: "Renamed 2, Theirs 1"},
			{name: "old series restored, no new part", status: "stale", step: 1, made: true,
				change: func(s *series, _ string) { s.change("meeting", "", rule) }, says: (*series).notDivided, holds: whole},
			{name: "old series deleted, no new part", status: "stale", step: 1, made: true,
				change: func(s *series, _ string) { s.remove("meeting") },
				says: func(s *series) string {
					return "the series is no longer in " + s.aliases[0] + " and its new part is missing"
				}},
			{name: "old series renamed", status: "applied", step: 2, made: true,
				change: func(s *series, _ string) { s.change("meeting", "Theirs", "") }, holds: "Renamed 2, Theirs 1"},
			{name: "new part renamed", status: "applied", step: 2, made: true,
				change: func(s *series, part string) { s.change(part, "Theirs", "") }, holds: "Meeting 1, Theirs 2"},
			{name: "old series deleted", status: "applied", step: 2, made: true,
				change: func(s *series, _ string) { s.remove("meeting") }, holds: "Renamed 2"},
			{name: "old series restored", status: "stale", step: 2, made: true,
				change: func(s *series, _ string) { s.change("meeting", "", rule) },
				says: func(s *series) string {
					return fmt.Sprintf("the old series in %s goes on after %s beside its new part: someone changed it", s.aliases[0], s.cutText())
				}, holds: "Meeting 3, Renamed 2"},
		} {
			for _, synced := range []bool{false, true} {
				if synced && (tc.step != 1 || !tc.made) {
					continue
				}
				t.Run(fmt.Sprintf("%s/%s, synced %t", provider, tc.name, synced), func(t *testing.T) {
					s := start(t, provider)
					_, id := s.lost(s.call("update", "this_and_future"), tc.step, tc.made, 0)
					tc.change(s, proposals.NewID(id))
					if synced {
						s.sync(0)
					}
					s.settle(id)
					reason := ""
					if tc.says != nil {
						reason = tc.says(s)
					}
					s.check(id, tc.status, reason, tc.holds)
					if tc.retried != "" {
						s.retry(id)
						s.check(id, "applied", "", tc.retried)
					}
				})
			}
		}
		// Google keeps the ID of a deleted event taken; a CalDAV server has no
		// trace of it.
		t.Run(provider+"/new part deleted", func(t *testing.T) {
			s := start(t, provider)
			_, id := s.lost(s.call("update", "this_and_future"), 2, true, 0)
			s.remove(proposals.NewID(id))
			s.settle(id)
			if provider == "CalDAV" {
				s.check(id, "applied", "", divided)
				return
			}
			deleted := fmt.Sprintf("the series in %s ends before %s, and its new part was created and then deleted; a retry cannot create it again", s.aliases[0], s.cutText())
			s.check(id, "failed", deleted, half)
			s.retry(id)
			s.check(id, "failed", deleted, half)
		})
	}
}

// A provider may carry out a step and answer with an error.
func TestSplitAnsweredWithAnError(t *testing.T) {
	start := shared(t)
	for provider := range providers {
		for _, at := range points {
			statuses := []int{400, 412, 502}
			if at.made {
				statuses = []int{412, 504}
			} else if at.step == 1 {
				statuses = append(statuses, 404)
			}
			for _, status := range statuses {
				t.Run(fmt.Sprintf("%s/%s/%d", provider, at.name, status), func(t *testing.T) {
					s := start(t, provider)
					_, id := s.lost(s.call("update", "this_and_future"), at.step, at.made, status)
					if at.made {
						s.settle(id)
						s.check(id, "applied", "", divided)
						return
					}
					want, reason := "failed", s.notDivided()
					switch {
					case status > 500:
						reason = s.mayBeHalf()
					case at.step == 2:
						reason = s.isHalf()
					case status == 412:
						want = "stale"
					}
					s.check(id, want, reason, at.holds)
					if want == "failed" {
						s.retry(id)
						s.check(id, "applied", "", divided)
					}
				})
			}
		}
	}
}

// While the calendar cannot be read, nothing is written and nothing is taken as
// gone.
func TestSplitWithAnUnreadableCalendar(t *testing.T) {
	start := shared(t)
	for provider := range providers {
		for _, at := range points {
			t.Run(provider+"/"+at.name, func(t *testing.T) {
				s := start(t, provider)
				_, id := s.lost(s.call("update", "this_and_future"), at.step, at.made, 0)
				writes := s.writes()
				s.hide(0)
				s.look(id)
				if p := s.stored(id); p.Status != "applying" {
					t.Fatalf("%+v", p)
				}
				s.age(id)
				if p := s.settle(id); p.Status != "failed" || !strings.HasSuffix(p.LastError, "; "+s.mayBeHalf()+retryMakes) {
					t.Errorf("%+v", p)
				}
				s.retry(id)
				if p := s.stored(id); p.Status != "failed" || !strings.HasSuffix(p.LastError, "; "+s.mayBeHalf()+retryMakes) {
					t.Errorf("retried: %+v", p)
				}
				if s.writes() != writes {
					t.Error("written while the calendar cannot be read")
				}
				s.reveal()
				s.retry(id)
				s.check(id, "applied", "", divided)
			})
		}
		t.Run(provider+"/from the start", func(t *testing.T) {
			s := start(t, provider)
			s.hide(0)
			id := s.http(s.agent(), s.call("update", "this_and_future")).change(t).Proposal.ID
			if p := s.stored(id); p.Status != "applying" {
				t.Fatalf("%+v", p)
			}
			s.reveal()
			s.settle(id)
			s.check(id, "applied", "", divided)
		})
		t.Run(provider+"/no reads after the first step", func(t *testing.T) {
			s := start(t, provider)
			s.wire.set(func() { s.wire.blind = true })
			_, id := s.lost(s.call("update", "this_and_future"), 1, true, 502)
			if p := s.stored(id); p.Status != "applying" {
				t.Fatalf("%+v", p)
			}
			s.wire.set(func() { s.wire.down = false })
			s.settle(id)
			s.check(id, "applied", "", divided)
		})
	}
}

// A step that is carried out after Chronicle has looked is neither lost nor made
// twice.
func TestSplitCarriedOutLate(t *testing.T) {
	start := shared(t)
	for provider := range providers {
		for _, tc := range []struct {
			name         string
			step, status int
		}{
			{"first step, unanswered", 1, 0}, {"first step, 504", 1, 504}, {"second step, unanswered", 2, 0}, {"second step, 504", 2, 504},
		} {
			t.Run(provider+"/"+tc.name, func(t *testing.T) {
				s := start(t, provider)
				var late func()
				s.wire.set(func() { s.wire.late = func(send func()) { late = send } })
				_, id := s.lost(s.call("update", "this_and_future"), tc.step, false, tc.status)
				if tc.status != 0 {
					if p := s.stored(id); p.Status != "failed" || !strings.HasSuffix(p.LastError, "; "+s.mayBeHalf()+retryMakes) {
						t.Errorf("%+v", p)
					}
					late()
					s.retry(id)
				} else {
					s.settle(id)
					late()
				}
				s.check(id, "applied", "", divided)
			})
		}
	}
}

// A split that finishes while the background work waits for the calendar stays as
// it is.
func TestReconcilerLeavesAFinishedSplit(t *testing.T) {
	for provider := range providers {
		t.Run(provider, func(t *testing.T) {
			s := newSeries(t, provider)
			held, release := make(chan struct{}), make(chan struct{})
			s.wire.set(func() {
				s.wire.held, s.wire.release = held, release
				s.wire.hold, _ = s.step(1)
			})
			by, answered := s.agent(), make(chan response, 1)
			go func() { answered <- s.http(by, s.call("update", "this_and_future")) }()
			<-held
			settled := make(chan struct{})
			var id string
			if err := s.Store.Read().QueryRowContext(t.Context(), `SELECT id FROM proposals WHERE status = 'applying'`).Scan(&id); err != nil {
				t.Fatal(err)
			}
			go func() {
				defer close(settled)
				s.settle(id)
			}()
			time.Sleep(300 * time.Millisecond)
			close(release)
			<-answered
			<-settled
			s.check(id, "applied", "", divided)
			if n := s.writes(); n != 2 {
				t.Errorf("%d writes", n)
			}
		})
	}
}

// A half-made split of a calendar that takes no more changes says so.
func TestHalfSplitOfAReadOnlyCalendar(t *testing.T) {
	start := shared(t)
	for provider := range providers {
		t.Run(provider, func(t *testing.T) {
			s := start(t, provider)
			_, id := s.lost(s.call("update", "this_and_future"), 1, true, 0)
			set := func(write string) {
				if _, err := s.Store.Write().ExecContext(t.Context(), `UPDATE calendars SET capabilities = json_set(capabilities, '$.write', json(?)) WHERE id = ?`,
					write, s.calendars[0]); err != nil {
					t.Fatal(err)
				}
			}
			set("false")
			if p := s.settle(id); p.Status != "failed" || p.LastError != "Chronicle cannot write to this calendar; "+s.isHalf()+retryMakes {
				t.Errorf("%+v", p)
			}
			set("true")
			s.retry(id)
			s.check(id, "applied", "", divided)
		})
	}
}

// Changes in one step end as applied only when the event has what they write.
func TestInterruptedChangeInPlace(t *testing.T) {
	start := shared(t)
	type op struct {
		name  string
		call  func(s *series) agentCall
		wants string
		// only names the provider that keeps occurrences in the series' object.
		only string
	}
	for provider := range providers {
		for _, op := range []op{
			{name: "delete this and future", call: func(s *series) agentCall { return s.call("delete", "this_and_future") }, wants: half},
			{name: "update", call: func(s *series) agentCall { return s.agency.call("update") }, wants: "Renamed 3"},
			{name: "delete an occurrence", call: func(s *series) agentCall { return s.call("delete", "this_occurrence") }, wants: "Meeting 2", only: "CalDAV"},
			{name: "update an occurrence", call: func(s *series) agentCall { return s.call("update", "this_occurrence") }, wants: "Meeting 2, Renamed 1", only: "CalDAV"},
		} {
			if op.only != "" && op.only != provider {
				continue
			}
			run := func(name string, do func(t *testing.T, s *series)) {
				t.Run(provider+"/"+op.name+"/"+name, func(t *testing.T) { do(t, start(t, provider)) })
			}
			for _, made := range []bool{false, true} {
				for _, how := range []string{"unanswered", "synced", "client off"} {
					if how != "unanswered" && made != (how == "synced") {
						continue
					}
					run(fmt.Sprintf("%s, made %t", how, made), func(_ *testing.T, s *series) {
						by, id := s.lost(op.call(s), 1, made, 0)
						switch how {
						case "synced":
							s.sync(0)
						case "client off":
							s.disable(by)
						}
						s.settle(id)
						if how == "client off" && !made {
							s.check(id, "failed", s.madeOrNot(), whole)
							s.retry(id)
						}
						s.check(id, "applied", "", op.wants)
					})
				}
			}
			for _, synced := range []bool{false, true} {
				run(fmt.Sprintf("changed by someone, not made, synced %t", synced), func(_ *testing.T, s *series) {
					_, id := s.lost(op.call(s), 1, false, 0)
					s.change("meeting", "Theirs", "")
					if synced {
						s.sync(0)
					}
					s.settle(id)
					s.check(id, "stale", "the event has changed since", "Theirs 3")
				})
			}
			for _, status := range []int{412, 502} {
				run(fmt.Sprintf("made, %d", status), func(_ *testing.T, s *series) {
					_, id := s.lost(op.call(s), 1, true, status)
					s.check(id, "applied", "", op.wants)
				})
			}
			run("late after 504", func(_ *testing.T, s *series) {
				var late func()
				s.wire.set(func() { s.wire.late = func(send func()) { late = send } })
				_, id := s.lost(op.call(s), 1, false, 504)
				s.check(id, "failed", "the change may have been made: check the event in "+s.aliases[0], whole)
				late()
				s.sync(0)
				s.retry(id)
				s.check(id, "applied", "", op.wants)
			})
		}
		t.Run(provider+"/update made, then the time changed by someone", func(t *testing.T) {
			s := start(t, provider)
			_, id := s.lost(s.agency.call("update"), 1, true, 0)
			s.change("meeting", "", "FREQ=WEEKLY;COUNT=5")
			s.settle(id)
			s.check(id, "applied", "", "Renamed 5")
		})
		t.Run(provider+"/update made, then undone by someone", func(t *testing.T) {
			s := start(t, provider)
			_, id := s.lost(s.agency.call("update"), 1, true, 0)
			s.change("meeting", "Theirs", "")
			s.settle(id)
			s.check(id, "stale", "the event has changed since", "Theirs 3")
		})
		t.Run(provider+"/update of a deleted event", func(t *testing.T) {
			s := start(t, provider)
			_, id := s.lost(s.agency.call("update"), 1, false, 0)
			s.remove("meeting")
			s.settle(id)
			s.check(id, "stale", "the event is no longer in "+s.aliases[0], "")
		})
	}
}
