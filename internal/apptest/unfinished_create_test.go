package apptest_test

import (
	"net/http"
	"strings"
	"testing"
)

// A calendar that cannot be read answers 404 to a create and for its events, so
// an unfinished create is not taken for one that was never made: it is asked
// about for an hour, and nothing says that nothing changed.
func TestUnfinishedCreateWithAnUnreadableCalendar(t *testing.T) {
	for provider := range providers {
		for _, made := range []bool{false, true} {
			for _, off := range []bool{false, true} {
				name := provider + map[bool]string{true: "/made", false: "/not made"}[made] + map[bool]string{true: "/client off", false: ""}[off]
				t.Run(name, func(t *testing.T) {
					a := newAgency(t, provider)
					a.wire.set(func() { a.wire.lose, a.wire.made = a.post, made })
					by := a.agent()
					c := a.http(by, a.call("create")).change(t)
					if c.Outcome != "applying" {
						t.Fatalf("%+v", c)
					}
					id := c.Proposal.ID
					a.wire.set(func() { a.wire.lose = "" })
					if off {
						a.disable(by)
					}
					writes := a.writes()
					a.hide(0)
					a.look(id)
					if p := a.stored(id); p.Status != "applying" {
						t.Fatalf("%+v", p)
					}
					a.age(id)
					p := a.settle(id)
					if p.Status != "failed" || !strings.HasSuffix(p.LastError, "; the event may be in "+a.aliases[0]) {
						t.Errorf("%+v", p)
					}
					if a.writes() != writes {
						t.Error("written while the calendar cannot be read")
					}
					// Retried while the calendar is still out of reach.
					a.admin.Want(http.StatusOK, "POST", "/api/v1/proposals/"+id+"/retry", nil, nil)
					if p := a.stored(id); p.Status != "applying" {
						t.Fatalf("retried out of reach: %+v", p)
					}
					a.reveal()
					a.unfinished(id)
					if p := a.settle(id); p.Status != "applied" {
						t.Errorf("readable again: %+v", p)
					}
					// The same ID: one event, whatever was made before.
					if got := a.events(); got != [2]int{2, 0} {
						t.Errorf("events %v", got)
					}
				})
			}
		}
	}
}
