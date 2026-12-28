package apptest_test

import (
	"fmt"
	"maps"
	"net/http"
	"strings"
	"testing"

	"github.com/aurimasniekis/go-x/sqlitedb"

	"github.com/aurimasniekis/go-chronicle/internal/proposals"
)

// ownOnly lets clients change only the events they created, in both calendars.
func (a *agency) ownOnly(on bool) {
	a.t.Helper()
	a.sqlDo(`UPDATE calendars SET restrictions = json_set(restrictions, '$.own_events_only', json(?))`, fmt.Sprint(on))
}

// belongs checks whether an event counts as created by a client: in what the
// client reads, and in what own_events_only lets it change.
func (a *agency) belongs(what string, by agent, ref string, want bool) {
	a.t.Helper()
	var got struct {
		Event struct {
			CreatedByYou bool `json:"created_by_you"`
		} `json:"event"`
	}
	a.WithToken(by.token).Want(http.StatusOK, "GET", "/agent/v1/events/"+ref, nil, &got)
	if got.Event.CreatedByYou != want {
		a.t.Errorf("%s: created_by_you is %v, want %v", what, got.Event.CreatedByYou, want)
	}
	a.ownOnly(true)
	defer a.ownOnly(false)
	a.updates++
	state := a.state()
	res := a.http(by, agentCall{"update_event", "PATCH", "/agent/v1/events/" + ref,
		map[string]any{"changes": map[string]any{"location": fmt.Sprintf("Room %d", a.updates)}}})
	switch {
	case want && (res.status != http.StatusOK || res.change(a.t).Outcome != "applied"):
		a.t.Errorf("%s: the creator may not change it: %d %.200s", what, res.status, res.body)
	case !want && (res.status != http.StatusForbidden || !strings.Contains(res.body, "only change events it created") || a.state() != state):
		a.t.Errorf("%s: a client that did not create it may change it: %d %.200s", what, res.status, res.body)
	}
}

// does asks for a change that ends as want, and returns the proposal and the
// event it made or changed.
func (a *agency) does(by agent, c agentCall, want string) (id, event string) {
	a.t.Helper()
	res := a.http(by, c)
	if res.status != http.StatusOK && res.status != http.StatusCreated {
		a.t.Fatalf("%s: %d %s", c.tool, res.status, res.body)
	}
	got := res.change(a.t)
	if got.Outcome != want {
		a.t.Fatalf("%s: %+v, want %s", c.tool, got, want)
	}
	return got.Proposal.ID, a.made(got.Proposal.ID)
}

// made is the event a proposal made or changed.
func (a *agency) made(id string) (event string) {
	a.t.Helper()
	if err := a.Store.Read().QueryRowContext(a.t.Context(), `SELECT result_event_id FROM proposals WHERE id = ?`, id).Scan(&event); err != nil {
		a.t.Fatal(err)
	}
	return event
}

// creates is the call that creates an event, a weekly series of three when it
// repeats.
func (a *agency) creates(repeats bool) agentCall {
	c := a.call("create")
	if repeats {
		ev := maps.Clone(c.args["event"].(map[string]any))
		ev["recurrence"] = []string{"RRULE:FREQ=WEEKLY;COUNT=3"}
		c.args["event"] = ev
	}
	return c
}

// occurrences are the refs of a series' occurrences.
func (a *agency) occurrences(event string) (refs []string) {
	a.t.Helper()
	return column(a.t, openSQLite(a.t, a.Store.Path()), `SELECT event_id || ':' || recurrence_id FROM calendar_occurrences WHERE event_id = '`+event+`' ORDER BY start_at`)
}

// on is call for another event than the first calendar's.
func (a *agency) on(op, ref, scope string) agentCall {
	c := a.call(op)
	c.path = strings.Replace(c.path, a.event, ref, 1)
	c.args["ref"] = ref
	if scope != "" {
		c.args["scope"] = scope
	}
	return c
}

// A change does not make an event the client's own, whatever becomes of the
// change.
func TestAChangedEventStaysSomeoneElses(t *testing.T) {
	for provider := range providers {
		t.Run(provider+"/event", func(t *testing.T) {
			a := newAgency(t, provider)
			by := a.agent()
			a.belongs("untouched", by, a.event, false)
			for _, op := range []string{"respond", "update"} {
				a.does(by, a.call(op), "applied")
				a.belongs(op, by, a.event, false)
			}
			a.wire.set(func() { a.wire.refuse = true })
			c := a.call("update")
			c.args["changes"] = map[string]any{"title": "Refused"}
			got := a.http(by, c).change(t)
			a.wire.set(func() { a.wire.refuse = false })
			if got.Outcome == "applied" {
				t.Fatalf("%+v", got)
			}
			a.belongs("failed update", by, a.event, false)
			_, copied := a.does(by, a.call("move"), "applied")
			a.belongs("move", by, copied, false)
		})
		t.Run(provider+"/unfinished move", func(t *testing.T) {
			a := newAgency(t, provider)
			by, id := a.lostMove(http.MethodDelete, false)
			a.retitle()
			a.sync(0)
			if p := a.settle(id); p.Status != "stale" {
				t.Fatalf("%+v", p)
			}
			a.belongs("original", by, a.event, false)
			a.belongs("extra copy", by, column(t, openSQLite(t, a.Store.Path()), `SELECT id FROM calendar_events WHERE calendar_id = '`+a.calendars[1]+`'`)[0], false)
		})
	}
	start := shared(t)
	for provider := range providers {
		t.Run(provider+"/split", func(t *testing.T) {
			s := start(t, provider)
			by := s.agent()
			_, part := s.does(by, s.call("update", "this_and_future"), "applied")
			if part == s.event {
				t.Fatal("no new part")
			}
			s.belongs("new part", by, part, false)
			s.belongs("old series", by, s.event, false)
		})
		t.Run(provider+"/failed split", func(t *testing.T) {
			s := start(t, provider)
			by, id := s.lost(s.call("update", "this_and_future"), 2, false, http.StatusBadRequest)
			s.check(id, "failed", s.isHalf(), half)
			s.belongs("old series", by, s.event, false)
			s.retry(id)
			s.check(id, "applied", "", divided)
			s.belongs("new part", by, s.made(id), false)
		})
		t.Run(provider+"/stale split", func(t *testing.T) {
			s := start(t, provider)
			by, id := s.lost(s.call("update", "this_and_future"), 1, false, 0)
			s.endAt(s.cut)
			if p := s.settle(id); p.Status != "stale" {
				t.Fatalf("%+v", p)
			}
			s.belongs("series someone else ended", by, s.event, false)
		})
		// Last, as it leaves a changed occurrence behind.
		t.Run(provider+"/response to an occurrence", func(t *testing.T) {
			s := start(t, provider)
			by, c := s.agent(), s.call("respond", "this_occurrence")
			s.does(by, c, "applied")
			s.belongs("occurrence", by, c.args["ref"].(string), false)
			s.belongs("series", by, s.event, false)
		})
	}
}

// An event stays its creator's when others change, divide or move it, also when
// an answer is lost and a sync comes first.
func TestAnEventStaysItsCreators(t *testing.T) {
	for provider := range providers {
		t.Run(provider, func(t *testing.T) {
			a := newAgency(t, provider)
			creator, other := a.agent(), a.agent()
			both := func(what, ref string) {
				t.Helper()
				a.belongs(what+", creator", creator, ref, true)
				a.belongs(what+", other", other, ref, false)
			}
			_, event := a.does(creator, a.creates(false), "applied")
			both("created", event)
			a.does(other, a.on("update", event, ""), "applied")
			both("updated by another client", event)

			// An ordinary sync and a full one.
			a.sync(0)
			a.sqlDo(`UPDATE calendar_sync_state SET sync_token = ''`)
			a.sync(0)
			both("synchronized", event)

			_, copied := a.does(other, a.on("move", event, ""), "applied")
			both("moved by another client", copied)

			// The sync removes the original before the move is found out.
			_, event = a.does(creator, a.creates(false), "applied")
			a.wire.set(func() { a.wire.lose, a.wire.made = http.MethodDelete, true })
			id, _ := a.does(other, a.on("move", event, ""), "applying")
			a.wire.set(func() { a.wire.lose = "" })
			a.sync(0)
			a.sync(1)
			if p := a.settle(id); p.Status != "applied" {
				t.Fatalf("%+v", p)
			}
			both("moved, synchronized before", a.made(id))

			_, series := a.does(creator, a.creates(true), "applied")
			refs := a.occurrences(series)
			a.does(other, a.on("update", refs[0], "this_occurrence"), "applied")
			both("changed occurrence", refs[0])
			both("unchanged occurrence", refs[1])
			_, part := a.does(other, a.on("update", refs[1], "this_and_future"), "applied")
			if part == series {
				t.Fatal("no new part")
			}
			both("series divided by another client", series)
			both("new part", part)

			// The sync stores a new event before the create is found out.
			a.wire.set(func() { a.wire.lose, a.wire.made = a.post, true })
			id, _ = a.does(creator, a.creates(false), "applying")
			a.wire.set(func() { a.wire.lose = "" })
			a.sync(0)
			if p := a.settle(id); p.Status != "applied" {
				t.Fatalf("%+v", p)
			}
			both("created without an answer", a.made(id))

			// Someone deletes it, a sync notices, and it is restored.
			ref := proposals.NewID(id)
			restore := a.takeOut(ref)
			a.sync(0)
			restore()
			a.sync(0)
			var event2 string
			if err := a.Store.Read().QueryRowContext(t.Context(), `SELECT id FROM calendar_events WHERE uid LIKE ? || '@%'`, ref).Scan(&event2); err != nil {
				t.Fatal(err)
			}
			a.belongs("deleted and restored", creator, event2, false)
		})
	}
}

// takeOut deletes an event of the first calendar at the provider and returns how
// to put it back.
func (a *agency) takeOut(ref string) (restore func()) {
	a.t.Helper()
	if g := a.google.events; g != nil {
		var kept map[string]any
		g.set(func() {
			kept = maps.Clone(g.calendars[firstGoogle][ref])
			g.calendars[firstGoogle][ref]["status"] = "cancelled"
		})
		return func() { g.set(func() { g.calendars[firstGoogle][ref] = kept }) }
	}
	u := caldavURL(a.t) + "/" + davUser + "/" + a.names[0] + "/" + ref + ".ics"
	_, body := dav(a.t, "GET", u, "", nil)
	if st, b := dav(a.t, "DELETE", u, "", nil); st/100 != 2 {
		a.t.Fatalf("DELETE: %d %s", st, b)
	}
	return func() {
		if st, b := dav(a.t, "PUT", u, body, map[string]string{"Content-Type": "text/calendar"}); st/100 != 2 {
			a.t.Fatalf("PUT: %d %s", st, b)
		}
	}
}

// With own_events_only, whose event it is counts as stored when the change is
// stored, and again right before it is written.
func TestOwnEventsOnlyAtTheWrite(t *testing.T) {
	for provider := range providers {
		t.Run(provider, func(t *testing.T) {
			a := newAgency(t, provider)
			by := a.agent()
			_, event := a.does(by, a.creates(false), "applied")
			a.ownOnly(true)
			state, call := a.state(), a.on("update", event, "")
			disown := func(tx *sqlitedb.Tx) error {
				_, err := tx.ExecContext(t.Context(), `UPDATE calendar_events SET owner = ''`)
				return err
			}
			own := func() { a.sqlDo(`UPDATE calendar_events SET owner = ? WHERE id = ?`, by.id, event) }

			stored := a.count("proposals")
			got := a.beforeWrite(storesProposal, func() response { return a.http(by, call) }, disown)
			if got.status != http.StatusForbidden || a.count("proposals") != stored || a.state() != state {
				t.Errorf("when stored: %d %s", got.status, got.body)
			}
			own()
			c := a.beforeWrite(startsWriting, func() response { return a.http(by, call) }, disown).change(t)
			if c.Outcome != "withdrawn" || !strings.Contains(c.Message, "only change events it created; nothing changed") || a.state() != state {
				t.Errorf("before it is written: %+v", c)
			}
			own()
			a.does(by, call, "applied")
		})
	}
}
