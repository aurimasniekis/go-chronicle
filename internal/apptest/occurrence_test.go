package apptest_test

import (
	"context"
	"maps"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"
)

// lostOccurrence changes the second occurrence of a series at Google and loses
// the answer. id is the proposal, at the ID Google has for the occurrence.
func lostOccurrence(t *testing.T, op string, made bool) (s *series, by agent, id, at string) {
	t.Helper()
	k := seriesKinds[0]
	s = invited(t, "Google", k, false)
	key := k.key(k.starts(t)[1])
	var changes map[string]any
	method := http.MethodPatch
	if op == "update" {
		changes = map[string]any{"title": "Renamed"}
	}
	g := s.google.events
	g.set(func() { g.lose, g.made = method, made })
	by = s.agent()
	c := s.http(by, s.on(op, key, "this_occurrence", changes)).change(t)
	if c.Outcome != "applying" {
		t.Fatalf("%+v", c)
	}
	g.set(func() { g.lose = "" })
	return s, by, c.Proposal.ID, "meeting_" + key
}

// edit changes an occurrence at Google as someone else would; the series and
// its ETag stay.
func (s *series) edit(id string) {
	g := s.google.events
	g.set(func() {
		events := g.calendars[firstGoogle]
		if events[id] == nil {
			_, key, _ := strings.Cut(id, "_")
			events[id] = instance(events["meeting"], id, key)
		}
		e := maps.Clone(events[id])
		e["summary"], e["etag"] = "Theirs", "\"theirs\""
		events[id] = e
	})
}

func (s *series) googleField(id, field string) (v any) {
	g := s.google.events
	g.set(func() { v = g.calendars[firstGoogle][id][field] })
	return v
}

// One occurrence at Google is asked about as itself, and written on the
// condition of its own ETag: a change that was made is not made again, and a
// newer one is not replaced.
func TestUnfinishedOccurrenceAtGoogle(t *testing.T) {
	for _, op := range []string{"update", "delete"} {
		done := func(s *series, at string) bool {
			if op == "delete" {
				return s.googleField(at, "status") == "cancelled"
			}
			return s.googleField(at, "summary") == "Renamed"
		}
		for _, made := range []bool{false, true} {
			for _, off := range []bool{false, true} {
				name := op + map[bool]string{true: "/made", false: "/not made"}[made] + map[bool]string{true: "/client off", false: ""}[off]
				t.Run(name, func(t *testing.T) {
					s, by, id, at := lostOccurrence(t, op, made)
					if off {
						s.disable(by)
					}
					writes := s.writes()
					p := s.settle(id)
					switch {
					case made:
						if p.Status != "applied" || s.writes() != writes || !done(s, at) {
							t.Errorf("%+v, %d writes after %d", p, s.writes(), writes)
						}
					case off:
						if p.Status != "failed" || !strings.Contains(p.LastError, "the change may have been made") || s.writes() != writes {
							t.Errorf("%+v, %d writes after %d", p, s.writes(), writes)
						}
					default:
						if p.Status != "applied" || !done(s, at) {
							t.Errorf("%+v", p)
						}
					}
				})
			}
		}
		t.Run(op+"/changed by someone else", func(t *testing.T) {
			s, _, id, at := lostOccurrence(t, op, false)
			s.edit(at)
			writes := s.writes()
			if p := s.settle(id); p.Status != "stale" {
				t.Errorf("%+v", p)
			}
			if s.writes() != writes || s.googleField(at, "summary") != "Theirs" || s.googleField(at, "status") == "cancelled" {
				t.Errorf("%d writes after %d, %v", s.writes(), writes, s.googleField(at, "summary"))
			}
		})
		t.Run(op+"/retry after a newer change", func(t *testing.T) {
			s, _, id, at := lostOccurrence(t, op, false)
			s.hide(0)
			s.age(id)
			if p := s.settle(id); p.Status != "failed" {
				t.Fatalf("%+v", p)
			}
			s.reveal()
			s.edit(at)
			s.admin.Want(http.StatusOK, "POST", "/api/v1/proposals/"+id+"/retry", nil, nil)
			if p := s.stored(id); p.Status != "stale" {
				t.Errorf("%+v", p)
			}
			if s.googleField(at, "summary") != "Theirs" || s.googleField(at, "status") == "cancelled" {
				t.Errorf("replaced: %v, %v", s.googleField(at, "summary"), s.googleField(at, "status"))
			}
		})
	}
}

// A store that cannot be read does not say that the event changed: the change is
// asked about again.
func TestUnfinishedDeleteWithAStoreThatCannotBeRead(t *testing.T) {
	a := newAgency(t, "Google")
	_, id := a.lostDelete(false)
	var data string
	if err := a.Store.Read().QueryRowContext(t.Context(), `SELECT data FROM calendar_events WHERE id = ?`, a.event).Scan(&data); err != nil {
		t.Fatal(err)
	}
	set := func(v string) {
		t.Helper()
		if _, err := a.Store.Write().ExecContext(t.Context(), `UPDATE calendar_events SET data = ? WHERE id = ?`, v, a.event); err != nil {
			t.Fatal(err)
		}
	}
	set("[]")
	// The reconciler runs once, and leaves the change as it is.
	a.unfinished(id)
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	_ = a.Proposals.Run(ctx)
	if p := a.stored(id); p.Status != "applying" {
		t.Fatalf("%+v", p)
	}
	set(data)
	a.unfinished(id)
	a.settle(id)
	a.isDeleted(id)
}

// The first write of an occurrence at Google does not replace what was changed
// there and not synchronized yet, and needs nothing but that the occurrence is as
// the change was planned from it.
func TestFirstWriteOfAnOccurrence(t *testing.T) {
	change := map[string]map[string]any{"update": {"title": "Renamed"}, "delete": nil}
	for _, k := range seriesKinds {
		for op, changes := range change {
			t.Run(k.name+"/"+op+"/unchanged", func(t *testing.T) {
				s := invited(t, "Google", k, false)
				c := s.http(s.agent(), s.on(op, k.key(k.starts(t)[1]), "this_occurrence", changes)).change(t)
				if p := s.stored(c.Proposal.ID); p.Status != "applied" {
					t.Errorf("%+v", p)
				}
			})
		}
	}
	k := seriesKinds[0]
	// What Google adds or orders by itself is no change.
	for _, op := range []string{"update", "delete"} {
		t.Run(op+"/touched by Google", func(t *testing.T) {
			s := invited(t, "Google", k, false)
			key := k.key(k.starts(t)[1])
			at := "meeting_" + key
			s.edit(at)
			s.google.events.set(func() {
				e := s.google.events.calendars[firstGoogle][at]
				e["summary"], e["sequence"], e["updated"] = "Meeting", 3, "2026-01-02T10:00:00Z"
				e["htmlLink"], e["visibility"], e["transparency"] = "https://example.com/event", "default", "opaque"
				guests := slices.Clone(e["attendees"].([]any))
				slices.Reverse(guests)
				e["attendees"] = guests
			})
			c := s.http(s.agent(), s.on(op, key, "this_occurrence", change[op])).change(t)
			if p := s.stored(c.Proposal.ID); p.Status != "applied" {
				t.Errorf("%+v", p)
			}
		})
	}
	for _, op := range []string{"update", "delete"} {
		for field, value := range map[string]any{"summary": "Theirs", "location": "Elsewhere"} {
			t.Run(op+"/changed "+field, func(t *testing.T) {
				s := invited(t, "Google", k, false)
				key := k.key(k.starts(t)[1])
				at := "meeting_" + key
				s.edit(at)
				s.google.events.set(func() {
					e := s.google.events.calendars[firstGoogle][at]
					e["summary"] = "Meeting"
					e[field] = value
				})
				writes := s.writes()
				c := s.http(s.agent(), s.on(op, key, "this_occurrence", change[op])).change(t)
				p := s.stored(c.Proposal.ID)
				// An update of the title leaves their location.
				if op == "update" && field == "location" {
					if p.Status != "applied" || s.googleField(at, field) != value {
						t.Errorf("%+v, %v", p, s.googleField(at, field))
					}
					return
				}
				if p.Status != "stale" || s.writes() != writes || s.googleField(at, field) != value {
					t.Errorf("%+v, %d writes after %d, %v", p, s.writes(), writes, s.googleField(at, field))
				}
			})
		}
	}
}

// An occurrence that cannot be read leaves the change waiting, for an hour at
// most, and a retry of one that may have been made says so.
func TestOccurrenceThatCannotBeRead(t *testing.T) {
	k := seriesKinds[0]
	t.Run("first attempt", func(t *testing.T) {
		s := invited(t, "Google", k, false)
		key := k.key(k.starts(t)[1])
		g := s.google.events
		g.set(func() { g.down = true })
		writes := s.writes()
		id := s.http(s.agent(), s.on("update", key, "this_occurrence", map[string]any{"title": "Renamed"})).change(t).Proposal.ID
		if p := s.stored(id); p.Status != "approved" || s.writes() != writes {
			t.Fatalf("%+v", p)
		}
		g.set(func() { g.down = false })
		if p := s.settle(id); p.Status != "applied" {
			t.Errorf("%+v", p)
		}
	})
	t.Run("retry", func(t *testing.T) {
		s, _, id, _ := lostOccurrence(t, "update", true)
		s.hide(0)
		s.age(id)
		if p := s.settle(id); p.Status != "failed" {
			t.Fatalf("%+v", p)
		}
		s.reveal()
		g := s.google.events
		g.set(func() { g.down = true })
		s.admin.Want(http.StatusOK, "POST", "/api/v1/proposals/"+id+"/retry", nil, nil)
		if p := s.stored(id); p.Status != "approved" {
			t.Fatalf("%+v", p)
		}
		if _, err := s.Store.Write().ExecContext(t.Context(), `UPDATE proposals SET updated_at = 1 WHERE id = ?`, id); err != nil {
			t.Fatal(err)
		}
		if p := s.settle(id); p.Status != "failed" || !strings.Contains(p.LastError, "; the change may have been made: check the event in "+s.aliases[0]) {
			t.Errorf("%+v", p)
		}
	})
}
