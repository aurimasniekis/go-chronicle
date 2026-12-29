package apptest_test

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/aurimasniekis/go-x/sqlitedb"

	"github.com/aurimasniekis/go-chronicle/internal/apptest"
)

// narrow is an API token that reviews changes and reads the audit log without
// events:private.
func (a *agency) narrow() *apptest.Client { return a.token() }

// decideAs decides on the proposal at path as c does who just read it.
func (a *agency) decideAs(c *apptest.Client, path, action string, body any) response {
	a.t.Helper()
	etag := http.Header{"If-Match": {c.Want(http.StatusOK, "GET", path, nil, nil).Get("ETag")}}
	return send(a.t.Context(), c, request{"POST", path + "/" + action, body, etag})
}

// proposed is the path of the proposal that changes to the agency's event make.
func (a *agency) proposed(changes map[string]any) string {
	a.t.Helper()
	c := a.call("update")
	c.args["changes"] = changes
	return "/api/v1/proposals/" + a.asked(a.agent(), c).Proposal.ID
}

// privacyCase is a change that a client asks for, and whether an event that it is
// about or writes is private.
type privacyCase struct {
	name    string
	call    agentCall
	private bool
	// refused: only the refusals are looked at, as writing it would leave the
	// next ones without their event.
	refused bool
}

// token is an API token that reads and reviews changes, with more permissions.
func (a *agency) token(more ...string) *apptest.Client {
	a.t.Helper()
	permissions := []map[string]string{}
	for _, p := range append([]string{"proposals:read", "proposals:review", "audit:read"}, more...) {
		object, action, _ := strings.Cut(p, ":")
		permissions = append(permissions, map[string]string{"object": object, "action": action})
	}
	var issued struct {
		Token string `json:"token"`
	}
	a.callers++
	a.admin.Want(http.StatusCreated, "POST", "/api/v1/auth/tokens",
		map[string]any{"name": fmt.Sprintf("token%d", a.callers), "permissions": permissions}, &issued)
	return a.WithToken(issued.Token)
}

// fails makes a stored proposal one that the provider refused.
func (a *agency) fails(id string) {
	a.t.Helper()
	a.onStored(`UPDATE proposals SET status = 'failed', last_error = 'refused', version = version + 1 WHERE id = ?`, id)
}

func (a *agency) onStored(statement, id string) {
	a.t.Helper()
	err := a.Store.DB.Tx(a.t.Context(), "test.change", func(tx *sqlitedb.Tx) error {
		_, err := tx.ExecContext(a.t.Context(), statement, id)
		return err
	})
	if err != nil {
		a.t.Fatal(err)
	}
}

// readsAsBusy checks that everything c reads of a proposal is about busy time, or
// that nothing is.
func (a *agency) readsAsBusy(c *apptest.Client, id string, want bool) {
	a.t.Helper()
	type row struct{ ID, Title string }
	var one row
	c.Want(http.StatusOK, "GET", "/api/v1/proposals/"+id, nil, &one)
	var all, found struct{ Items []row }
	c.Want(http.StatusOK, "GET", "/api/v1/proposals", nil, &all)
	// In the title of every event of these tests.
	c.Want(http.StatusOK, "GET", "/api/v1/proposals?q=e", nil, &found)
	var history struct {
		Items []struct{ Details map[string]any }
	}
	c.Want(http.StatusOK, "GET", "/api/v1/proposals/"+id+"/history", nil, &history)
	var log struct {
		Items []struct{ Target struct{ Name string } }
	}
	c.Want(http.StatusOK, "GET", "/api/v1/audit-events?target_kind=proposal&target_id="+id, nil, &log)
	of := func(r row) bool { return r.ID == id }
	listed := slices.IndexFunc(all.Items, of)
	if listed < 0 || len(history.Items) == 0 || len(log.Items) == 0 {
		a.t.Fatalf("listed at %d, %d entries of history, %d of the audit log", listed, len(history.Items), len(log.Items))
	}
	_, fields := history.Items[0].Details["fields"]
	for what, busy := range map[string]bool{
		"get": one.Title == "Busy", "list": all.Items[listed].Title == "Busy", "search": !slices.ContainsFunc(found.Items, of),
		"history": !fields, "audit log": log.Items[0].Target.Name == "Busy",
	} {
		if busy != want {
			a.t.Errorf("%s: busy %v, want %v", what, busy, want)
		}
	}
}

// decisions runs the changes: without events:private a proposal about a private
// event reads as busy time and is only rejected. Everything else is decided by
// whoever reviews.
func (a *agency) decisions(cases []privacyCase) {
	a.restrictions(0, "approval_required", nil)
	narrow, wide, by := a.token(), a.token("events:private"), a.agent()
	t := a.t
	propose := func(t *testing.T, c privacyCase) (id, path string) {
		t.Helper()
		got := a.http(by, c.call)
		if got.status != http.StatusOK || got.change(t).Outcome != "pending_approval" {
			t.Fatalf("%d %s", got.status, got.body)
		}
		id = got.change(t).Proposal.ID
		return id, "/api/v1/proposals/" + id
	}
	edit := map[string]any{"patch": map[string]any{"description": "Agenda"}}
	run := func(name string, do func(t *testing.T)) {
		t.Run(name, func(sub *testing.T) {
			a.For(sub)
			a.t = sub
			defer func() { a.t = t }()
			do(sub)
		})
	}
	for _, c := range cases {
		run(c.name, func(t *testing.T) {
			id, path := propose(t, c)
			a.readsAsBusy(narrow, id, c.private)
			a.readsAsBusy(wide, id, false)
			if !c.private {
				if got := a.decideAs(narrow, path, "reject", map[string]any{}); got.status != http.StatusOK {
					t.Errorf("reject: %d %s", got.status, got.body)
				}
				return
			}
			version := func() string { return a.admin.Want(http.StatusOK, "GET", path, nil, nil).Get("ETag") }
			writes, before := a.writes(), version()
			refused := func(what string, got response) {
				t.Helper()
				if got.status != http.StatusForbidden || !strings.Contains(got.body, "needs events:private") {
					t.Errorf("%s: %d %s", what, got.status, got.body)
				}
				if n := a.writes() - writes; n != 0 || version() != before {
					t.Errorf("after %s: %d writes, version %s, was %s", what, n, version(), before)
				}
			}
			refused("approve", a.decideAs(narrow, path, "approve", map[string]any{}))
			refused("edit and approve", a.decideAs(narrow, path, "edit-approve", edit))
			refused("an edit that changes nothing", a.decideAs(narrow, path, "edit-approve", map[string]any{"patch": map[string]any{}}))
			a.fails(id)
			before = version()
			refused("retry", send(t.Context(), narrow, request{"POST", path + "/retry", nil, nil}))
			_, path = propose(t, c)
			got := a.decideAs(narrow, path, "reject", map[string]any{})
			if got.status != http.StatusOK || !strings.Contains(got.body, `"status":"rejected"`) || !strings.Contains(got.body, `"title":"Busy"`) {
				t.Errorf("reject: %d %s", got.status, got.body)
			}
		})
	}
	for i, c := range cases {
		if c.refused {
			continue
		}
		run(c.name+", approved", func(t *testing.T) {
			_, path := propose(t, c)
			who := narrow
			if c.private {
				who = []*apptest.Client{a.admin, wide}[i%2]
			}
			action, body := "approve", map[string]any{}
			if c.call.tool == "update_event" || c.call.tool == "create_event" {
				action, body = "edit-approve", edit
			}
			if got := a.decideAs(who, path, action, body); got.status != http.StatusOK || !strings.Contains(got.body, `"status":"applied"`) {
				t.Errorf("%s: %d %s", action, got.status, got.body)
			}
		})
	}
}

// filled is a call with these fields of its event or its changes set.
func (c agentCall) filled(part string, fields map[string]any) agentCall {
	c.args = maps.Clone(c.args)
	of, _ := c.args[part].(map[string]any)
	of = maps.Clone(of)
	maps.Copy(of, fields)
	c.args[part] = of
	return c
}

// Without events:private, a proposal about a private event is only read as busy
// time and rejected, whatever it asks for.
func TestDecisionsOnAnEventWithoutThePermission(t *testing.T) {
	for provider, me := range map[string]string{"Google": firstGoogle, "CalDAV": ownerDAV} {
		guests := map[string]any{"attendees": []map[string]any{{"email": me}, {"email": "guest@example.com"}}}
		for _, private := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s/private %v", provider, private), func(t *testing.T) {
				a := newAgency(t, provider)
				kept := "default"
				if private {
					a.makePrivate(provider)
					kept = "confidential"
				}
				update := func(changes map[string]any) agentCall {
					c := a.call("update")
					c.args["changes"] = changes
					return c
				}
				a.decisions([]privacyCase{
					{name: "update", call: update(map[string]any{"location": "elsewhere"}), private: private},
					{name: "guests", call: update(guests), private: private},
					{name: "visibility kept", call: update(map[string]any{"visibility": kept, "location": "there"}), private: private},
					{name: "visibility public", call: update(map[string]any{"visibility": "public"}), private: private, refused: true},
					{name: "made private", call: update(map[string]any{"visibility": "private", "location": "here"}), private: true, refused: true},
					{name: "respond", call: a.call("respond"), private: private},
					{name: "create open", call: a.call("create")},
					{name: "create private", call: a.call("create").filled("event", map[string]any{"visibility": "private"}), private: true},
					{name: "delete", call: a.call("delete"), private: private, refused: true},
					{name: "move", call: a.call("move"), private: private},
				})
			})
		}
	}
}

// conceal makes the series, its changed third occurrence or both private.
func (s *series) conceal(master, changed bool) {
	s.t.Helper()
	if s.provider == "Google" {
		g := s.google.events
		g.set(func() {
			for id, e := range g.calendars[firstGoogle] {
				if is := strings.Contains(id, "_"); is && changed || !is && master {
					e["visibility"], e["etag"] = "private", "\"private "+id+"\""
				}
			}
		})
	} else {
		st, body := dav(s.t, "GET", s.at("meeting"), "", nil)
		if st != http.StatusOK {
			s.t.Fatalf("GET: %d %s", st, body)
		}
		const begin = "BEGIN:VEVENT\r\n"
		parts := strings.Split(body, begin)
		for i, part := range parts[1:] {
			if is := strings.Contains(part, "RECURRENCE-ID"); is && changed || !is && master {
				parts[i+1] = "CLASS:PRIVATE\r\n" + part
			}
		}
		if st, b := dav(s.t, "PUT", s.at("meeting"), strings.Join(parts, begin), map[string]string{"Content-Type": "text/calendar"}); st/100 != 2 {
			s.t.Fatalf("PUT: %d %s", st, b)
		}
	}
	s.sync(0)
}

// A change of an occurrence is also about its series, and one of a series also
// about the occurrences that were changed on their own.
func TestDecisionsOnASeriesWithoutThePermission(t *testing.T) {
	for provider, me := range map[string]string{"Google": firstGoogle, "CalDAV": ownerDAV} {
		guests := map[string]any{"attendees": []map[string]any{{"email": me}, {"email": "guest@example.com"}}}
		for _, hidden := range []struct {
			name            string
			master, changed bool
		}{
			{"all open", false, false}, {"a private series with an open occurrence", true, false}, {"an open series with a private occurrence", false, true},
		} {
			t.Run(provider+"/"+hidden.name, func(t *testing.T) {
				k := seriesKinds[0]
				s := invited(t, provider, k, thirdMoved)
				s.conceal(hidden.master, hidden.changed)
				const one, future, entire = "this_occurrence", "this_and_future", "entire_series"
				on := func(op string, n int, scope string, changes map[string]any) agentCall {
					return s.on(op, k.key(k.starts(t)[n]), scope, changes)
				}
				location := func(v string) map[string]any { return map[string]any{"location": v} }
				var occurrence string
				if err := s.Store.Read().QueryRowContext(t.Context(), `SELECT id FROM calendar_events WHERE calendar_id = ? AND recurrence_id != ''`,
					s.calendars[0]).Scan(&occurrence); err != nil {
					t.Fatal(err)
				}
				series, some := hidden.master, hidden.master || hidden.changed
				s.decisions([]privacyCase{
					{name: "update an occurrence", call: on("update", 1, one, location("a")), private: series},
					{name: "update the changed occurrence", call: on("update", 2, one, location("b")), private: some},
					{name: "update the changed occurrence by its own ID", call: s.agency.call("update").of(s.event, occurrence), private: some, refused: true},
					{name: "update the series", call: on("update", 0, entire, location("c")), private: some},
					{name: "respond for an occurrence", call: on("respond", 1, one, nil), private: series},
					{name: "respond for the changed occurrence", call: on("respond", 2, one, nil), private: some},
					{name: "respond for the series", call: on("respond", 0, entire, nil), private: some},
					{name: "guests from an occurrence on", call: on("update", 1, future, guests), private: some, refused: true},
					{name: "guests from the changed occurrence on", call: on("update", 2, future, guests), private: some, refused: true},
					{name: "visibility from the changed occurrence on", call: on("update", 2, future, map[string]any{"visibility": "default", "location": "d"}), private: some, refused: true},
					{name: "delete the changed occurrence", call: on("delete", 2, one, nil), private: some, refused: true},
					{name: "delete from an occurrence on", call: on("delete", 1, future, nil), private: some, refused: true},
					{name: "delete the series", call: on("delete", 0, entire, nil), private: some, refused: true},
					{name: "delete an occurrence", call: on("delete", 1, one, nil), private: series},
					{name: "update from the changed occurrence on", call: on("update", 2, future, location("e")), private: some},
				})
			})
		}
	}
}

// A proposal stored without the note of what is private: a change of a series or
// an occurrence counts as private, and whoever may see private events decides on
// it as on any other.
func TestDecisionsOnProposalsStoredWithoutTheNote(t *testing.T) {
	for provider := range providers {
		t.Run(provider, func(t *testing.T) {
			k := seriesKinds[0]
			s := invited(t, provider, k, thirdMoved)
			s.restrictions(0, "approval_required", nil)
			narrow, wide, by := s.token(), s.token("events:private"), s.agent()
			stored := func(c agentCall) (id, path string) {
				t.Helper()
				id = s.asked(by, c).Proposal.ID
				s.onStored(`UPDATE proposals SET proposed = iif(operation = 'delete', NULL, json_remove(proposed, '$.private')) WHERE id = ?`, id)
				return id, "/api/v1/proposals/" + id
			}
			on := func(op string, n int, scope string, changes map[string]any) agentCall {
				return s.on(op, k.key(k.starts(t)[n]), scope, changes)
			}
			applied := func(who *apptest.Client, path, action string, body any) {
				t.Helper()
				if got := s.decideAs(who, path, action, body); got.status != http.StatusOK || !strings.Contains(got.body, `"status":"applied"`) {
					t.Errorf("%s: %d %s", action, got.status, got.body)
				}
			}
			edit := map[string]any{"patch": map[string]any{"description": "Agenda"}}
			for i, c := range []agentCall{
				on("update", 1, "this_occurrence", map[string]any{"location": "a"}),
				on("update", 0, "entire_series", map[string]any{"location": "b"}),
				on("respond", 2, "this_occurrence", nil),
				on("delete", 1, "this_occurrence", nil),
				on("update", 2, "this_and_future", map[string]any{"location": "c"}),
			} {
				id, path := stored(c)
				s.readsAsBusy(narrow, id, true)
				if got := s.decideAs(narrow, path, "approve", map[string]any{}); got.status != http.StatusForbidden {
					t.Errorf("%s approved: %d %s", c.tool, got.status, got.body)
				}
				who := []*apptest.Client{s.admin, wide}[i%2]
				s.readsAsBusy(who, id, false)
				if i == 1 {
					applied(who, path, "edit-approve", edit)
					s.readsAsBusy(narrow, id, true)
				} else {
					applied(who, path, "approve", map[string]any{})
				}
			}
			// This one holds the only event it is about.
			id, path := stored(s.agency.call("create"))
			s.readsAsBusy(narrow, id, false)
			applied(narrow, path, "approve", map[string]any{})
			id, path = stored(s.agency.call("create").filled("event", map[string]any{"visibility": "private"}))
			s.readsAsBusy(narrow, id, true)
			applied(s.admin, path, "approve", map[string]any{})
		})
	}
}

// Without events:private, the audit log does not name private events.
func TestAuditLogNamesOfPrivateEvents(t *testing.T) {
	a := newAgency(t, "Google")
	a.restrictions(0, "approval_required", nil)
	narrow := a.narrow()
	log := func(c *apptest.Client) string {
		t.Helper()
		got := send(t.Context(), c, request{"GET", "/api/v1/audit-events?target_kind=proposal", nil, nil})
		if got.status != http.StatusOK {
			t.Fatalf("%d %s", got.status, got.body)
		}
		return got.body
	}

	a.onGoogle(func(e map[string]any) { e["summary"] = "open title" })
	open := a.proposed(map[string]any{"location": "elsewhere"})
	a.onGoogle(func(e map[string]any) { e["visibility"], e["summary"] = "private", secret+" title" })
	private := a.proposed(map[string]any{"location": "elsewhere"})
	if got := a.decideAs(a.admin, private, "reject", map[string]any{}); got.status != http.StatusOK {
		t.Fatalf("reject: %d %s", got.status, got.body)
	}

	if got := log(narrow); strings.Contains(got, secret) || !strings.Contains(got, "open title") || !strings.Contains(got, `"name":"Busy"`) {
		t.Errorf("the narrow token reads %s", got)
	}
	if got := log(a.admin); !strings.Contains(got, secret) {
		t.Errorf("the administrator reads %s", got)
	}

	// Of a proposal that is gone, nothing tells whether its event was private.
	err := a.Store.DB.Tx(t.Context(), "test.drop", func(tx *sqlitedb.Tx) error {
		_, err := tx.ExecContext(t.Context(), `DELETE FROM proposals WHERE id = ?`, open[strings.LastIndex(open, "/")+1:])
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := log(narrow); strings.Contains(got, "open title") {
		t.Errorf("after the proposal is gone, the narrow token reads %s", got)
	}
}

// The changes of an edited proposal are those from its original to its result.
func TestChangesOfAnEditedProposal(t *testing.T) {
	for provider := range providers {
		t.Run(provider, func(t *testing.T) {
			a := newAgency(t, provider)
			a.restrictions(0, "approval_required", nil)
			narrow := a.narrow()
			want := func(what, path, location, status string, fields ...string) {
				t.Helper()
				edit := map[string]any{"patch": map[string]any{"location": location}}
				got := a.decideAs(narrow, path, "edit-approve", edit)
				later := send(t.Context(), narrow, request{"GET", path, nil, nil})
				for _, r := range []response{got, later} {
					var p struct {
						Status  string
						Changes []struct{ Field string }
					}
					if err := json.Unmarshal([]byte(r.body), &p); err != nil {
						t.Fatal(err)
					}
					var names []string
					for _, c := range p.Changes {
						names = append(names, c.Field)
					}
					if p.Status != status || !slices.Equal(names, fields) {
						t.Errorf("%s: %d %s", what, r.status, r.body)
					}
				}
			}
			want("an unchanged event", a.proposed(map[string]any{"title": "Renamed"}), "there", "applied", "title", "location")

			p := a.proposed(map[string]any{"title": "Renamed again"})
			if provider == "Google" {
				a.onGoogle(func(e map[string]any) { e["description"] = "Another agenda" })
			} else {
				a.guestsOnEvent("DESCRIPTION:Another agenda\r\n")
				a.sync(0)
			}
			want("a changed event", p, "elsewhere", "stale", "title", "location")
		})
	}
}

// A proposal to create has no event to compare with: all of it is new.
func TestChangesOfAnEditedCreate(t *testing.T) {
	a := newAgency(t, "Google")
	a.restrictions(0, "approval_required", nil)
	p := "/api/v1/proposals/" + a.asked(a.agent(), a.call("create")).Proposal.ID
	got := a.decideAs(a.admin, p, "edit-approve", map[string]any{"patch": map[string]any{"location": "there"}})
	for _, part := range []string{`"status":"applied"`, `{"field":"title","before":""`, `{"field":"location","before":"","after":"there"}`} {
		if !strings.Contains(got.body, part) {
			t.Errorf("no %s in %d %s", part, got.status, got.body)
		}
	}
}
