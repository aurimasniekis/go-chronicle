package apptest_test

import (
	"encoding/json"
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
func (a *agency) narrow() *apptest.Client {
	a.t.Helper()
	var issued struct {
		Token string `json:"token"`
	}
	a.admin.Want(http.StatusCreated, "POST", "/api/v1/auth/tokens", map[string]any{"name": "narrow", "permissions": []map[string]string{
		{"object": "proposals", "action": "read"}, {"object": "proposals", "action": "review"}, {"object": "audit", "action": "read"}}}, &issued)
	return a.WithToken(issued.Token)
}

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

// Without events:private, nobody approves a change whose result would show a
// private event.
func TestApprovalThatShowsAPrivateEventNeedsThePermission(t *testing.T) {
	a := newAgency(t, "Google")
	a.restrictions(0, "approval_required", nil)
	a.makePrivate("Google")
	narrow := a.narrow()
	public := func(v string) map[string]any { return map[string]any{"patch": map[string]any{"visibility": v}} }

	refused := func(what, path, action string, body any) {
		t.Helper()
		got := a.decideAs(narrow, path, action, body)
		if got.status != http.StatusForbidden || !strings.Contains(got.body, "events:private") {
			t.Errorf("%s: %d %s", what, got.status, got.body)
		}
	}
	shows := a.proposed(map[string]any{"visibility": "default"})
	refused("approve", shows, "approve", map[string]any{})
	refused("edit and approve", shows, "edit-approve", map[string]any{"patch": map[string]any{"location": "there"}})
	refused("edit without changes", shows, "edit-approve", map[string]any{"patch": map[string]any{}})
	keeps := a.proposed(map[string]any{"location": "elsewhere"})
	refused("edit to default", keeps, "edit-approve", public("default"))
	refused("edit to public", keeps, "edit-approve", public("public"))
	if v := a.atGoogle(firstGoogle, "meeting", "visibility"); v != "private" {
		t.Fatalf("visibility %v after refused approvals", v)
	}

	// What is wrong with the reviewer's own change is not told.
	got := a.decideAs(narrow, keeps, "edit-approve", map[string]any{"patch": map[string]any{"end": map[string]any{"date": "soon"}}})
	if got.status != http.StatusBadRequest && got.status != http.StatusUnprocessableEntity ||
		!strings.Contains(got.body, "the change was not accepted") {
		t.Errorf("a wrong edit: %d %s", got.status, got.body)
	}

	// A result that stays private needs no more than the review.
	if got := a.decideAs(narrow, shows, "edit-approve", public("confidential")); got.status != http.StatusOK {
		t.Errorf("edit to confidential: %d %s", got.status, got.body)
	}
	p := a.proposed(map[string]any{"visibility": "default"})
	if got := a.decideAs(a.admin, p, "approve", map[string]any{}); got.status != http.StatusOK {
		t.Errorf("the administrator approves: %d %s", got.status, got.body)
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

// Without events:private, nobody retries a change whose result would show a
// private event.
func TestRetryThatShowsAPrivateEventNeedsThePermission(t *testing.T) {
	for provider := range providers {
		t.Run(provider, func(t *testing.T) {
			a := newAgency(t, provider)
			a.restrictions(0, "approval_required", nil)
			a.makePrivate(provider)
			narrow := a.narrow()
			// failed is a proposal that the provider refused to apply.
			failed := func(changes map[string]any) string {
				t.Helper()
				p := a.proposed(changes)
				a.wire.set(func() { a.wire.refuse = true })
				got := a.decideAs(a.admin, p, "approve", map[string]any{})
				a.wire.set(func() { a.wire.refuse = false })
				if got.status != http.StatusOK || !strings.Contains(got.body, `"status":"failed"`) {
					t.Fatalf("approve: %d %s", got.status, got.body)
				}
				return p
			}
			retry := func(p string) response { return send(t.Context(), narrow, request{"POST", p + "/retry", nil, nil}) }
			read := func(p string) string {
				return a.admin.Want(http.StatusOK, "GET", p, nil, nil).Get("ETag")
			}
			shows := failed(map[string]any{"visibility": "default"})
			keeps := failed(map[string]any{"location": "elsewhere"})

			writes, before := a.writes(), read(shows)
			if got := retry(shows); got.status != http.StatusForbidden || !strings.Contains(got.body, "retrying it needs events:private") {
				t.Errorf("retry: %d %s", got.status, got.body)
			}
			if n := a.writes() - writes; n != 0 || read(shows) != before {
				t.Errorf("after the refused retry: %d writes, version %s, was %s", n, read(shows), before)
			}

			// A result that stays private needs no more than the review.
			if got := retry(keeps); got.status != http.StatusOK || !strings.Contains(got.body, `"status":"applied"`) {
				t.Errorf("retry of a change that stays private: %d %s", got.status, got.body)
			}
		})
	}
}

// Without events:private, nobody changes the guests of a private event while
// approving: a guest reads it in their own calendar.
func TestGuestsOfAPrivateEventNeedThePermission(t *testing.T) {
	for provider := range providers {
		t.Run(provider, func(t *testing.T) {
			a := newAgency(t, provider)
			a.restrictions(0, "approval_required", nil)
			a.makePrivate(provider)
			narrow := a.narrow()
			patch := func(changes map[string]any) map[string]any { return map[string]any{"patch": changes} }
			guests := []map[string]any{{"email": "guest@example.com"}}

			p := a.proposed(map[string]any{"location": "elsewhere"})
			writes := a.writes()
			for what, changes := range map[string]map[string]any{
				"a guest":                    {"attendees": guests},
				"a guest, kept confidential": {"attendees": guests, "visibility": "confidential"},
				"an empty guest list":        {"attendees": []map[string]any{}},
			} {
				got := a.decideAs(narrow, p, "edit-approve", patch(changes))
				if got.status != http.StatusForbidden || !strings.Contains(got.body, "the change is to the guests of a private event: approving it needs events:private") {
					t.Errorf("%s: %d %s", what, got.status, got.body)
				}
			}
			if n := a.writes() - writes; n != 0 {
				t.Errorf("%d writes after refused edits", n)
			}
			got := a.decideAs(a.admin, p, "edit-approve", patch(map[string]any{"attendees": guests}))
			if got.status != http.StatusOK || !strings.Contains(got.body, `"status":"applied"`) {
				t.Errorf("the administrator adds a guest: %d %s", got.status, got.body)
			}
		})
	}
}

// The guests of an open event need no more than the review.
func TestGuestsOfAnOpenEventNeedNoMoreThanTheReview(t *testing.T) {
	a := newAgency(t, "Google")
	a.restrictions(0, "approval_required", nil)
	p := a.proposed(map[string]any{"location": "elsewhere"})
	got := a.decideAs(a.narrow(), p, "edit-approve", map[string]any{"patch": map[string]any{"attendees": []map[string]any{{"email": "guest@example.com"}}}})
	if got.status != http.StatusOK || !strings.Contains(got.body, `"status":"applied"`) {
		t.Errorf("edit and approve: %d %s", got.status, got.body)
	}
}

// Without events:private, nobody approves or retries a client's change to the
// guests of a private event, and anyone who reviews may still reject it.
func TestAClientsGuestsOfAPrivateEventNeedThePermission(t *testing.T) {
	for provider := range providers {
		t.Run(provider, func(t *testing.T) {
			a := newAgency(t, provider)
			a.restrictions(0, "approval_required", nil)
			a.makePrivate(provider)
			narrow := a.narrow()
			guests := []map[string]any{{"email": "guest@example.com"}}
			refused := func(what, verb string, got response) {
				t.Helper()
				if got.status != http.StatusForbidden || !strings.Contains(got.body, verb+" it needs events:private") {
					t.Errorf("%s: %d %s", what, got.status, got.body)
				}
			}
			create := func(changes map[string]any) string {
				c := a.call("create")
				maps.Copy(c.args["event"].(map[string]any), changes)
				return "/api/v1/proposals/" + a.asked(a.agent(), c).Proposal.ID
			}
			invite := a.proposed(map[string]any{"attendees": guests})
			created := create(map[string]any{"visibility": "private", "attendees": guests})

			writes := a.writes()
			for what, p := range map[string]string{"an update": invite, "a create": created} {
				refused("approve "+what, "approving", a.decideAs(narrow, p, "approve", map[string]any{}))
				refused("edit and approve "+what, "approving",
					a.decideAs(narrow, p, "edit-approve", map[string]any{"patch": map[string]any{"location": "there"}}))
			}
			if n := a.writes() - writes; n != 0 {
				t.Errorf("%d writes after refused approvals", n)
			}
			if got := a.decideAs(narrow, created, "reject", map[string]any{}); got.status != http.StatusOK {
				t.Errorf("reject: %d %s", got.status, got.body)
			}

			a.wire.set(func() { a.wire.refuse = true })
			got := a.decideAs(a.admin, invite, "approve", map[string]any{})
			a.wire.set(func() { a.wire.refuse = false })
			if got.status != http.StatusOK || !strings.Contains(got.body, `"status":"failed"`) {
				t.Fatalf("approve: %d %s", got.status, got.body)
			}
			writes = a.writes()
			refused("retry", "retrying", send(t.Context(), narrow, request{"POST", invite + "/retry", nil, nil}))
			if n := a.writes() - writes; n != 0 {
				t.Errorf("%d writes after the refused retry", n)
			}

			// A private event without guests needs no more than the review.
			got = a.decideAs(narrow, create(map[string]any{"visibility": "private"}), "approve", map[string]any{})
			if got.status != http.StatusOK || !strings.Contains(got.body, `"status":"applied"`) {
				t.Errorf("approve a create without guests: %d %s", got.status, got.body)
			}
		})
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
