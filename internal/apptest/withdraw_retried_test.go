package apptest_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/aurimasniekis/go-chronicle/internal/proposals"
)

// blocker is a change of the event that block can have applying, so that the next
// change of it waits.
func (a *agency) blocker() string {
	a.t.Helper()
	a.policy(0, "approval_required")
	c := a.http(a.agent(), a.call("update")).change(a.t)
	a.policy(0, "auto_approve")
	return c.Proposal.ID
}

func (a *agency) sql(query string, args ...any) {
	a.t.Helper()
	if _, err := a.Store.Write().ExecContext(a.t.Context(), query, args...); err != nil {
		a.t.Fatal(err)
	}
}

func (a *agency) withdraw(id string) proposalDoc {
	a.t.Helper()
	p := "/api/v1/proposals/" + id
	a.admin.Want(http.StatusOK, "POST", p+"/withdraw", nil, nil, a.etag(p))
	return a.stored(id)
}

// A retried change that waits may be in the calendar already. Ending it says so
// and leaves it to be retried, which writes nothing twice.
func TestEndingARetriedChangeThatWaits(t *testing.T) {
	for provider := range providers {
		for _, tc := range []struct {
			op   string
			made bool
			// there is what the reason says may be there.
			there string
			// after is the number of events in each calendar after the retry.
			after [2]int
		}{
			{"create", true, "the event may be in ", [2]int{2, 0}},
			{"update", true, "check the event in ", [2]int{1, 0}},
			{"move", false, "the event may be in both calendars", [2]int{0, 1}},
			{"delete", true, "check the event in ", [2]int{}},
		} {
			for _, end := range []string{"withdrawn", "waited too long"} {
				t.Run(provider+"/"+tc.op+"/"+end, func(t *testing.T) {
					a := newAgency(t, provider)
					blocker := a.blocker()
					lose := map[string]string{"create": a.post, "update": http.MethodPatch, "move": http.MethodDelete, "delete": http.MethodDelete}[tc.op]
					if provider == "CalDAV" && tc.op == "update" {
						lose = http.MethodPut
					}
					a.wire.set(func() { a.wire.lose, a.wire.made = lose, tc.made })
					c := a.http(a.agent(), a.call(tc.op)).change(t)
					id := c.Proposal.ID
					if c.Outcome != "applying" {
						t.Fatalf("%+v", c)
					}
					a.wire.set(func() { a.wire.lose, a.wire.down, a.wire.blind = "", true, true })
					a.age(id)
					first := a.settle(id)
					if first.Status != "failed" {
						t.Fatalf("%+v", first)
					}
					a.wire.set(func() { a.wire.down, a.wire.blind = false, false })

					a.sql(`UPDATE proposals SET status = 'applying', updated_at = unixepoch() * 1000 WHERE id = ?`, blocker)
					if tc.op == "create" {
						a.sql(`UPDATE proposals SET original = json_set(original, '$.uid', ?) WHERE id = ?`, proposals.NewID(id)+"@test", blocker)
					}
					a.admin.Want(http.StatusOK, "POST", "/api/v1/proposals/"+id+"/retry", nil, nil)
					if p := a.stored(id); p.Status != "approved" || !strings.HasPrefix(p.LastError, "waits until ") {
						t.Fatalf("%+v, want it to wait", p)
					}
					writes := a.writes()
					var p proposalDoc
					if end == "withdrawn" {
						p = a.withdraw(id)
					} else {
						p = a.settle(id)
					}
					// A create that is there is found, and applied.
					if tc.op == "create" && end == "waited too long" {
						if p.Status != "applied" || a.events() != tc.after {
							t.Errorf("%+v, events %v", p, a.events())
						}
						return
					}
					if p.Status != "failed" || strings.Contains(p.LastError, "not written") || !strings.Contains(p.LastError, tc.there) ||
						!strings.Contains(p.LastError, "an earlier attempt: "+first.LastError) {
						t.Errorf("%+v", p)
					}
					if a.writes() != writes {
						t.Errorf("%d writes", a.writes()-writes)
					}

					a.sql(`UPDATE proposals SET status = 'rejected' WHERE id = ?`, blocker)
					a.admin.Want(http.StatusOK, "POST", "/api/v1/proposals/"+id+"/retry", nil, nil)
					if p := a.stored(id); p.Status != "applied" {
						t.Errorf("retried: %+v", p)
					}
					if got := a.events(); got != tc.after {
						t.Errorf("events %v, want %v", got, tc.after)
					}
				})
			}
		}
	}
}

// Only a person who may review proposals withdraws one.
func TestWhoMayWithdraw(t *testing.T) {
	a := newAgency(t, "Google")
	blocker := a.blocker()
	a.sql(`UPDATE proposals SET status = 'applying', updated_at = unixepoch() * 1000 WHERE id = ?`, blocker)
	by := a.agent()
	id := a.http(by, a.call("update")).change(t).Proposal.ID
	a.create("/api/v1/users", map[string]any{"username": "erin", "password": bobPassword, "roles": []string{"viewer"}})
	p := "/api/v1/proposals/" + id
	match := a.etag(p)
	viewer := a.SignIn("erin", bobPassword)
	a.Anonymous().Want(http.StatusUnauthorized, "POST", p+"/withdraw", nil, nil, match)
	a.WithToken(by.token).Want(http.StatusUnauthorized, "POST", p+"/withdraw", nil, nil, match)
	viewer.Want(http.StatusForbidden, "POST", p+"/withdraw", nil, nil, match)
	a.admin.WithoutCSRF().Want(http.StatusForbidden, "POST", p+"/withdraw", nil, nil, match)
	if got := a.stored(id); got.Status != "approved" {
		t.Errorf("%+v", got)
	}
	if got := a.withdraw(id); got.Status != "withdrawn" {
		t.Errorf("%+v", got)
	}
}
