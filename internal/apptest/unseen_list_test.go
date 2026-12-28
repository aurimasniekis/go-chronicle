package apptest_test

import (
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"
)

// What a client that does not see the guests sends along with a guest list is
// answered the same whoever the list names, and, where the policy refuses the
// change, whether or not guests share an address.
func TestGuestListsWithOtherChanges(t *testing.T) {
	const provider = "Google"
	shared := []any{
		map[string]any{"email": sharedRoom, "displayName": "Ann"}, map[string]any{"email": sharedRoom, "displayName": "Bob"},
	}
	invite := func(e map[string]any) {
		now, _ := e["attendees"].([]any)
		e["attendees"] = append(slices.Clone(now), shared...)
	}
	guest := func(email, name string) any { return map[string]any{"email": email, "name": name} }
	lists := map[string][]any{
		"right":     {guest(sharedRoom, "Ann"), guest(sharedRoom, "Bob")},
		"wrong":     {guest(sharedRoom, "Ann"), guest(sharedRoom, "Cid")},
		"unrelated": {guest("eve@example.com", "Eve")},
	}
	for view, s := range sights("attendees") {
		if !s.unseen() {
			continue
		}
		// The event itself, a series named by one of its occurrences, and
		// shared guests only on the occurrence named.
		for _, target := range []string{"event", "series", "occurrence's guests"} {
			t.Run(view+"/"+target, func(t *testing.T) {
				a := newAgency(t, provider)
				busy := time.Now().Add(240 * time.Hour).UTC().Truncate(time.Hour)
				other := agentEvent(a.aliases[0])
				other["event"].(map[string]any)["start"] = map[string]any{"date_time": busy.Format(time.RFC3339)}
				other["event"].(map[string]any)["end"] = map[string]any{"date_time": busy.Add(time.Hour).Format(time.RFC3339)}
				if r := a.http(a.agent(), agentCall{"create_event", "POST", "/agent/v1/events", other}); r.status != http.StatusOK {
					t.Fatalf("%d %s", r.status, r.body)
				}
				if s.private {
					a.makePrivate(provider)
				}
				g := a.google.events
				ref, scope, instanceID := a.event, "", ""
				// The series is moved to the busy time by naming its second
				// occurrence a week after it.
				at := busy
				if target != "event" {
					a.onGoogle(func(e map[string]any) { e["recurrence"] = []any{"RRULE:FREQ=WEEKLY;COUNT=3"} })
					var start string
					g.set(func() { start = g.calendars[firstGoogle]["meeting"]["start"].(map[string]any)["dateTime"].(string) })
					first, err := time.Parse(time.RFC3339, start)
					if err != nil {
						t.Fatal(err)
					}
					key := first.AddDate(0, 0, 7).UTC().Format("20060102T150405Z")
					ref, scope, at = a.event+":"+key, "entire_series", busy.AddDate(0, 0, 7)
					if target != "series" {
						instanceID = "meeting_" + key
						g.set(func() {
							o := instance(maps.Clone(g.calendars[firstGoogle]["meeting"]), instanceID, key)
							o["summary"], o["etag"] = "Changed", "\"occurrence\""
							g.calendars[firstGoogle][instanceID] = o
						})
						a.sync(0)
					}
				}
				span := func(from, to time.Time) map[string]any {
					return map[string]any{"start": map[string]any{"date_time": from.Format(time.RFC3339)},
						"end": map[string]any{"date_time": to.Format(time.RFC3339)}}
				}
				date := func(d int) map[string]any { return map[string]any{"date": at.AddDate(0, 0, d).Format(time.DateOnly)} }
				changes := map[string]map[string]any{
					"an empty title":                {"title": ""},
					"an end before the start":       span(at, at.Add(-time.Hour)),
					"a date start and a timed end":  {"start": date(0), "end": span(at, at)["end"]},
					"all day":                       {"start": date(0), "end": date(1)},
					"a busy time":                   span(at, at.Add(time.Hour)),
					"a new start":                   {"start": span(at, at)["start"]},
					"more guests than an event has": {},
				}
				many := []any{}
				for i := range 200 {
					many = append(many, guest(fmt.Sprintf("guest%d@example.com", i), ""))
				}
				policies := []struct {
					name, policy    string
					attendeeChanges bool
					conflicts       string
					refuses         bool
				}{
					{"read only", "read_only", true, "warn", true},
					{"no guest changes", "approval_required", false, "warn", true},
					{"approval", "approval_required", true, "warn", false},
					{"rejecting conflicts", "approval_required", true, "reject", false},
				}
				ask := func(list []any, more map[string]any) [2]response {
					// A new one each time, as a client may ask only so often.
					by := a.agent()
					c := a.call("update")
					c.path = strings.Replace(c.path, a.event, ref, 1)
					ch := maps.Clone(more)
					ch["attendees"] = list
					c.args = map[string]any{"ref": ref, "changes": ch}
					if scope != "" {
						c.args["scope"] = scope
					}
					return [2]response{a.http(by, c), a.mcp(by, c)}
				}
				restrict := func(policy string, attendeeChanges bool, conflicts string) {
					a.configure(a.calendars[0], map[string]any{"policy": policy, "sync_enabled": true, "restrictions": map[string]any{
						"allow_create": true, "allow_update": true, "allow_delete": true, "allow_attendee_changes": attendeeChanges,
						"allow_series_changes": true, "allow_invitations": true, "allow_responses": true, "allow_move_out": true,
						"own_events_only": false, "approve_destructive": false, "conflicts": conflicts,
						"hidden_fields": append([]string{}, s.hidden...)}})
				}
				answers := func(list []any, change string) [2]response {
					if change == "more guests than an event has" {
						list = append(slices.Clone(list), many...)
					}
					return ask(list, changes[change])
				}
				absent := map[string][2]response{}
				for _, p := range policies {
					if !p.refuses {
						continue
					}
					restrict(p.policy, p.attendeeChanges, p.conflicts)
					for change := range changes {
						absent[p.name+change] = answers(lists["right"], change)
					}
				}
				g.set(func() {
					id := "meeting"
					if instanceID != "" {
						id = instanceID
					}
					e := maps.Clone(g.calendars[firstGoogle][id])
					invite(e)
					e["etag"] = "\"shared\""
					g.calendars[firstGoogle][id] = e
				})
				a.sync(0)
				for _, p := range policies {
					restrict(p.policy, p.attendeeChanges, p.conflicts)
					for change := range changes {
						right := answers(lists["right"], change)
						if right[0].status == http.StatusOK {
							t.Errorf("%s, %s: accepted %s", p.name, change, right[0].body)
						}
						for name, list := range lists {
							if got := answers(list, change); got != right {
								t.Errorf("%s, %s: %s list %v, right list %v", p.name, change, name, got, right)
							}
						}
						if p.refuses && right != absent[p.name+change] {
							t.Errorf("%s, %s: shared %v, absent %v", p.name, change, right, absent[p.name+change])
						}
					}
				}
			})
		}
	}
}
