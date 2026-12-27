package apptest_test

import (
	"net/http"
	"strings"
	"testing"
	"time"
)

// An update or a delete of an occurrence whose answer was lost is asked about
// while its calendar cannot be read, for an hour after the last attempt. A
// retry by a person does not make the change a second time.
func TestUnfinishedChangeWithAnUnreadableCalendar(t *testing.T) {
	for _, tc := range []struct {
		provider, op, method string
	}{
		{"Google", "update", http.MethodPatch},
		{"CalDAV", "update", http.MethodPut},
		{"CalDAV", "delete an occurrence", http.MethodPut},
	} {
		for _, made := range []bool{false, true} {
			name := tc.provider + "/" + tc.op + "/not made"
			if made {
				name = tc.provider + "/" + tc.op + "/made"
			}
			t.Run(name, func(t *testing.T) {
				a := newAgency(t, tc.provider)
				call := a.call("update")
				changed := "Renamed"
				if tc.op == "delete an occurrence" {
					a.repeat()
					a.sync(0)
					var start int64
					if err := a.Store.Read().QueryRowContext(t.Context(), `SELECT start_at FROM calendar_events WHERE id = ?`, a.event).Scan(&start); err != nil {
						t.Fatal(err)
					}
					call = a.call("delete")
					ref := a.event + ":" + time.UnixMilli(start).UTC().Add(7*24*time.Hour).Format("20060102T150405Z")
					call.path = "/agent/v1/events/" + ref + "/delete"
					changed = "EXDATE"
				}
				a.wire.set(func() { a.wire.lose, a.wire.made = tc.method, made })
				c := a.http(a.agent(), call).change(t)
				if c.Outcome != "applying" {
					t.Fatalf("%+v", c)
				}
				id := c.Proposal.ID
				a.wire.set(func() { a.wire.lose = "" })
				writes := a.writes()
				a.hide(0)
				a.look(id)
				if p := a.stored(id); p.Status != "applying" {
					t.Fatalf("%+v", p)
				}
				a.age(id)
				if p := a.settle(id); p.Status != "failed" || !strings.HasPrefix(p.LastError, "the outcome could not be confirmed: ") {
					t.Errorf("%+v", p)
				}
				if a.writes() != writes {
					t.Error("written while the calendar cannot be read")
				}
				a.reveal()
				a.admin.Want(http.StatusOK, "POST", "/api/v1/proposals/"+id+"/retry", nil, nil)
				// The change of a calendar that was not synchronized is
				// refused by the provider when it is there already.
				want := "applied"
				if made && tc.provider == "CalDAV" {
					want = "stale"
				}
				if p := a.stored(id); p.Status != want {
					t.Errorf("retried: %+v", p)
				}
				if n := strings.Count(a.state(), changed); n != 1 {
					t.Errorf("%q %d times in %s", changed, n, a.state())
				}
				if got := a.events(); tc.op == "update" && got != [2]int{1, 0} {
					t.Errorf("events %v", got)
				}
			})
		}
	}
}
