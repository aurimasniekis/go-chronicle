package apptest_test

import (
	"fmt"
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

// A change that is not written any more, here because the calendar became
// read-only, still finds the event an earlier attempt made, or says that it may
// be there.
func TestRetriedCreateInAReadOnlyCalendar(t *testing.T) {
	for provider := range providers {
		for _, hidden := range []bool{false, true} {
			t.Run(provider+map[bool]string{true: "/unreadable"}[hidden], func(t *testing.T) {
				a := newAgency(t, provider)
				a.wire.set(func() { a.wire.lose, a.wire.made, a.wire.blind = a.post, true, true })
				id := a.http(a.agent(), a.call("create")).change(t).Proposal.ID
				a.age(id)
				a.settle(id)
				a.reveal()
				a.wire.set(func() { a.wire.down = false })
				if hidden {
					a.hide(0)
				}
				if _, err := a.Store.Write().ExecContext(t.Context(), `UPDATE calendars SET capabilities = json_set(capabilities, '$.write', json('false'))
					WHERE id = ?`, a.calendars[0]); err != nil {
					t.Fatal(err)
				}
				writes := a.writes()
				a.admin.Want(http.StatusOK, "POST", "/api/v1/proposals/"+id+"/retry", nil, nil)
				p := a.stored(id)
				if hidden {
					if p.Status != "failed" || p.LastError != "Chronicle cannot write to this calendar; the event may be in "+a.aliases[0] {
						t.Errorf("%+v", p)
					}
				} else if p.Status != "applied" {
					t.Errorf("%+v", p)
				}
				if a.writes() != writes {
					t.Error("written")
				}
			})
		}
	}
}

// A create that was carried out is not given up because of the error it was
// answered with, and one that was not is failed or stale.
func TestCreateAnsweredWithAnError(t *testing.T) {
	for provider := range providers {
		for _, status := range []int{http.StatusRequestTimeout, http.StatusPreconditionFailed, http.StatusBadGateway} {
			for _, made := range []bool{false, true} {
				for _, down := range []bool{false, true} {
					t.Run(fmt.Sprintf("%s/%d, made %t, reads down %t", provider, status, made, down), func(t *testing.T) {
						a := newAgency(t, provider)
						a.wire.set(func() {
							a.wire.lose, a.wire.status, a.wire.made, a.wire.blind = a.post, status, made, down
						})
						c := a.http(a.agent(), a.call("create")).change(t)
						p := a.stored(c.Proposal.ID)
						refused := status == http.StatusPreconditionFailed
						switch {
						case down:
							// CalDAV reads the object itself after a 412.
							if p.Status != "applying" {
								t.Fatalf("%+v", p)
							}
						case made:
							if p.Status != "applied" {
								t.Errorf("%+v", p)
							}
						default:
							want, hint := "failed", !refused
							if refused {
								want = "stale"
							}
							if p.Status != want || strings.HasSuffix(p.LastError, "; the event may still appear: check "+a.aliases[0]) != hint {
								t.Errorf("%+v", p)
							}
						}
						if !down {
							return
						}
						a.reveal()
						a.wire.set(func() { a.wire.blind, a.wire.down = false, false })
						a.unfinished(c.Proposal.ID)
						want := [2]int{2, 0}
						if got := a.settle(c.Proposal.ID); got.Status != "applied" || a.events() != want {
							t.Errorf("readable again: %+v, events %v", got, a.events())
						}
					})
				}
			}
		}
	}
}

// A person's retry of a create whose answer was lost, answered with an error:
// the event that the first attempt made is found, or the proposal says that it
// may be there.
func TestRetriedCreateAnsweredWithAnError(t *testing.T) {
	statuses := []int{http.StatusUnauthorized, http.StatusForbidden, http.StatusTooManyRequests, http.StatusServiceUnavailable}
	for provider := range providers {
		for _, status := range statuses {
			for _, down := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s/%d, reads down %t", provider, status, down), func(t *testing.T) {
					a := newAgency(t, provider)
					a.wire.set(func() { a.wire.lose, a.wire.made, a.wire.blind = a.post, true, true })
					id := a.http(a.agent(), a.call("create")).change(t).Proposal.ID
					a.age(id)
					if p := a.settle(id); p.Status != "failed" || !strings.HasSuffix(p.LastError, "; the event may be in "+a.aliases[0]) {
						t.Fatalf("%+v", p)
					}
					a.wire.set(func() { a.wire.made, a.wire.status, a.wire.blind, a.wire.down = false, status, false, down })
					a.admin.Want(http.StatusOK, "POST", "/api/v1/proposals/"+id+"/retry", nil, nil)
					p := a.stored(id)
					if !down {
						if p.Status != "applied" {
							t.Errorf("%+v", p)
						}
						return
					}
					if p.Status != "applying" {
						t.Fatalf("%+v", p)
					}
					a.age(id)
					if p = a.settle(id); p.Status != "failed" || !strings.HasSuffix(p.LastError, "; the event may be in "+a.aliases[0]) {
						t.Errorf("%+v", p)
					}
				})
			}
		}
	}
}
