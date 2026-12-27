package apptest_test

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"
)

func (a *agency) deleted(calendar int) string {
	return "the event may still be in " + a.aliases[calendar]
}

// age makes the last attempt of a proposal an hour older.
func (a *agency) age(id string) {
	a.t.Helper()
	if _, err := a.Store.Write().ExecContext(a.t.Context(), `UPDATE change_executions SET started_at = started_at - 3600000 WHERE proposal_id = ?`, id); err != nil {
		a.t.Fatal(err)
	}
}

// retryDelete has a person retry a delete once the calendar can be read: the
// event is gone then, at the provider and as stored.
func (a *agency) retryDelete(id string) {
	a.t.Helper()
	a.admin.Want(http.StatusOK, "POST", "/api/v1/proposals/"+id+"/retry", nil, nil)
	a.isDeleted(id)
}

func (a *agency) isDeleted(id string) {
	a.t.Helper()
	if p := a.stored(id); p.Status != "applied" || p.LastError != "" {
		a.t.Errorf("%+v", p)
	}
	if got, n := a.events(), a.originals(); got != [2]int{} || n != 0 {
		a.t.Errorf("events %v, %d stored", got, n)
	}
}

// kept checks that the event is at the provider and in the store.
func (a *agency) kept() {
	a.t.Helper()
	if got, n := a.events(), a.originals(); got != [2]int{1, 0} || n != 1 {
		a.t.Errorf("events %v, %d stored", got, n)
	}
}

// A provider answers 404 to a delete in a calendar that cannot be read, too, so
// the event is gone only when its calendar can be read without it.
func TestDeleteAnsweredNotFound(t *testing.T) {
	for provider := range providers {
		t.Run(provider+"/unreadable calendar", func(t *testing.T) {
			a := newAgency(t, provider)
			a.hide(0)
			id := a.http(a.agent(), a.call("delete")).change(t).Proposal.ID
			if p := a.stored(id); p.Status != "applying" || a.originals() != 1 {
				t.Fatalf("%+v, %d stored", p, a.originals())
			}
			a.look(id)
			if p := a.stored(id); p.Status != "applying" {
				t.Fatalf("%+v", p)
			}
			a.age(id)
			writes := a.writes()
			if p := a.settle(id); p.Status != "failed" || !strings.HasSuffix(p.LastError, "; "+a.deleted(0)) {
				t.Errorf("%+v", p)
			}
			if a.writes() != writes {
				t.Error("written while the calendar cannot be read")
			}
			// Retried while the calendar is still out of reach.
			a.admin.Want(http.StatusOK, "POST", "/api/v1/proposals/"+id+"/retry", nil, nil)
			if p := a.stored(id); p.Status != "applying" || a.originals() != 1 {
				t.Fatalf("%+v, %d stored", p, a.originals())
			}
			a.age(id)
			a.settle(id)
			a.reveal()
			a.kept()
			a.retryDelete(id)
		})
		t.Run(provider+"/readable again", func(t *testing.T) {
			a := newAgency(t, provider)
			a.hide(0)
			id := a.http(a.agent(), a.call("delete")).change(t).Proposal.ID
			a.reveal()
			a.unfinished(id)
			a.settle(id)
			a.isDeleted(id)
		})
		t.Run(provider+"/gone", func(t *testing.T) {
			a := newAgency(t, provider)
			a.drop(0)
			id := a.http(a.agent(), a.call("delete")).change(t).Proposal.ID
			a.isDeleted(id)
		})
		t.Run(provider+"/still there", func(t *testing.T) {
			a := newAgency(t, provider)
			a.wire.set(func() { a.wire.lose, a.wire.status = http.MethodDelete, http.StatusNotFound })
			id := a.http(a.agent(), a.call("delete")).change(t).Proposal.ID
			if p := a.stored(id); p.Status != "failed" || !strings.HasSuffix(p.LastError, "the event is still in "+a.aliases[0]) {
				t.Errorf("%+v", p)
			}
			a.kept()
			a.reveal()
			a.retryDelete(id)
		})
	}
}

// lostDelete deletes the event and loses the answer.
func (a *agency) lostDelete(made bool) (agent, string) {
	a.t.Helper()
	a.wire.set(func() { a.wire.lose, a.wire.made = http.MethodDelete, made })
	by := a.agent()
	c := a.http(by, a.call("delete")).change(a.t)
	if c.Outcome != "applying" {
		a.t.Fatalf("%+v", c)
	}
	a.wire.set(func() { a.wire.lose = "" })
	return by, c.Proposal.ID
}

// unfinished makes a proposal old enough for the background work to ask about.
func (a *agency) unfinished(id string) {
	a.t.Helper()
	if _, err := a.Store.Write().ExecContext(a.t.Context(), `UPDATE proposals SET updated_at = ? WHERE id = ?`,
		time.Now().Add(-time.Minute).UnixMilli(), id); err != nil {
		a.t.Fatal(err)
	}
}

func TestUnfinishedDelete(t *testing.T) {
	for provider := range providers {
		for _, series := range []bool{false, true} {
			for _, made := range []bool{false, true} {
				name := provider
				if series {
					name += "/series"
				}
				if made {
					name += "/made"
				} else {
					name += "/not made"
				}
				start := func(t *testing.T) (*agency, agent, string) {
					a := newAgency(t, provider)
					if series {
						a.repeat()
						a.sync(0)
					}
					a.wire.set(func() { a.wire.lose, a.wire.made = http.MethodDelete, made })
					by := a.agent()
					call := a.call("delete")
					if series {
						call.args["scope"] = "entire_series"
					}
					c := a.http(by, call).change(t)
					if c.Outcome != "applying" {
						t.Fatalf("%+v", c)
					}
					a.wire.set(func() { a.wire.lose = "" })
					return a, by, c.Proposal.ID
				}
				t.Run(name+"/readable", func(t *testing.T) {
					a, _, id := start(t)
					a.unfinished(id)
					a.settle(id)
					a.isDeleted(id)
				})
				for _, disabled := range []bool{false, true} {
					t.Run(fmt.Sprintf("%s/unreadable, client off %t", name, disabled), func(t *testing.T) {
						a, by, id := start(t)
						if disabled {
							a.disable(by)
						}
						writes, events := a.writes(), a.events()
						a.hide(0)
						a.look(id)
						if p := a.stored(id); p.Status != "applying" || a.originals() == 0 {
							t.Fatalf("%+v, %d stored", p, a.originals())
						}
						a.age(id)
						if p := a.settle(id); p.Status != "failed" || !strings.HasSuffix(p.LastError, "; "+a.deleted(0)) {
							t.Errorf("%+v", p)
						}
						if got := a.events(); got != events || a.writes() != writes || a.originals() == 0 {
							t.Errorf("events %v after %v, %d writes after %d, %d stored", got, events, a.writes(), writes, a.originals())
						}
						var open int
						if err := a.Store.Read().QueryRowContext(t.Context(), `SELECT count(*) FROM change_executions WHERE state IN ('running', 'uncertain')`).Scan(&open); err != nil || open != 0 {
							t.Errorf("%d open executions, %v", open, err)
						}
						a.reveal()
						a.retryDelete(id)
					})
				}
			}
		}
		t.Run(provider+"/changed", func(t *testing.T) {
			a := newAgency(t, provider)
			_, id := a.lostDelete(false)
			a.retitle()
			a.unfinished(id)
			if p := a.settle(id); p.Status != "stale" || !strings.HasSuffix(p.LastError, "the event changed and is still in "+a.aliases[0]) {
				t.Errorf("%+v", p)
			}
			a.kept()
		})
	}
}
