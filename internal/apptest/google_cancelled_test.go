package apptest_test

import (
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"testing"
)

const foreignUID = "weekly@elsewhere.example"

// bareSeries is a series of kind k that another system made, at a Google that
// answers a cancelled occurrence with only what it promises of one. It returns
// the ID of its third occurrence.
func bareSeries(t *testing.T, k kindOfSeries, changed bool) (*series, string) {
	t.Helper()
	s := invited(t, "Google", k, changed)
	g := s.google.events
	g.set(func() {
		g.bare = true
		for _, e := range g.calendars[firstGoogle] {
			e["iCalUID"], e["etag"] = foreignUID, "\"foreign\""
		}
	})
	s.sync(0)
	if err := s.Store.Read().QueryRowContext(t.Context(), `SELECT id FROM calendar_events WHERE calendar_id = ? AND recurrence_id = ''`,
		s.calendars[0]).Scan(&s.event); err != nil {
		t.Fatal(err)
	}
	s.sqlDo(`UPDATE calendar_events SET owner = 'mcp_creator' WHERE id = ?`, s.event)
	return s, "meeting_" + k.key(k.starts(t)[2])
}

// cancel cancels an occurrence in the calendar app.
func (s *series) cancel(id string) {
	g := s.google.events
	g.set(func() {
		events := g.calendars[firstGoogle]
		if events[id] == nil {
			series, key, _ := strings.Cut(id, "_")
			events[id] = instance(events[series], id, key)
		}
		events[id] = maps.Clone(events[id])
		events[id]["status"], events[id]["etag"] = "cancelled", "\"cancelled\""
	})
}

func (s *series) fullSync() {
	s.t.Helper()
	s.sqlDo(`UPDATE calendar_sync_state SET last_full_sync_at = 0`)
	s.sync(0)
}

// components lists the components of the first calendar: their IDs, UIDs, owners
// and recurrence keys.
func (s *series) components() string {
	s.t.Helper()
	var out string
	if err := s.Store.Read().QueryRowContext(s.t.Context(), `SELECT coalesce(group_concat(id || ' ' || uid || ' ' || owner || ' ' || recurrence_id || ' ' || status, char(10) ORDER BY recurrence_id), '')
		FROM calendar_events WHERE calendar_id = ?`, s.calendars[0]).Scan(&out); err != nil {
		s.t.Fatal(err)
	}
	return out
}

// published lists the types of the published events, in their order.
func (s *series) published() []string {
	s.t.Helper()
	rows, err := s.Store.Read().QueryContext(s.t.Context(), `SELECT type FROM published_events WHERE type LIKE 'chronicle.event.%' ORDER BY rowid`)
	if err != nil {
		s.t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var v string
		if err := rows.Scan(&v); err != nil {
			s.t.Fatal(err)
		}
		out = append(out, v)
	}
	if err := rows.Err(); err != nil {
		s.t.Fatal(err)
	}
	return out
}

// cancelled checks that the series lacks its third occurrence, which is stored
// as one of the series.
func (s *series) cancelled(want []shown, key string) {
	s.t.Helper()
	wantOccurrences(s.t, s.occurrences(), slices.Delete(slices.Clone(want), 2, 3))
	if got := s.components(); strings.Count(got, foreignUID) != 2 || strings.Count(got, "\n") != 1 || !strings.Contains(got, key+" cancelled") {
		s.t.Errorf("stored:\n%s", got)
	}
}

// A cancelled occurrence without a UID belongs to its series, wherever the
// listing has the series.
func TestCancelledGoogleOccurrenceWithoutUID(t *testing.T) {
	ways := map[string]func(s *series, occurrence string){
		"incremental, alone": func(s *series, occurrence string) {
			s.google.events.set(func() { s.google.events.only = []string{occurrence} })
			s.sync(0)
		},
		"incremental, before its series": func(s *series, _ string) {
			g := s.google.events
			g.set(func() {
				master := g.calendars[firstGoogle]["meeting"]
				master["etag"], g.page, g.reverse = "\"again\"", 1, true
			})
			s.sync(0)
		},
		"full": func(s *series, _ string) { s.fullSync() },
		"full, series on a later page": func(s *series, _ string) {
			g := s.google.events
			g.set(func() { g.page, g.reverse = 1, true })
			// As the first synchronization of the calendar: nothing is stored.
			s.sqlDo(`DELETE FROM calendar_objects`)
			s.sqlDo(`UPDATE calendar_sync_state SET sync_token = ''`)
			s.sync(0)
			if err := s.Store.Read().QueryRowContext(s.t.Context(), `SELECT id FROM calendar_events WHERE calendar_id = ? AND recurrence_id = ''`,
				s.calendars[0]).Scan(&s.event); err != nil {
				s.t.Fatal(err)
			}
		},
	}
	for _, k := range seriesKinds {
		for _, changed := range []bool{noneChanged, thirdMoved} {
			for way, sync := range ways {
				t.Run(fmt.Sprintf("%s/changed %t/%s", k.name, changed, way), func(t *testing.T) {
					s, occurrence := bareSeries(t, k, changed)
					want := s.occurrences()
					before := len(s.published())
					s.cancel(occurrence)
					sync(s, occurrence)
					s.cancelled(want, k.key(k.starts(t)[2]))
					if got := s.published()[before:]; way != "full, series on a later page" && (len(got) != 1 || !strings.Contains(got[0], "cancelled")) {
						t.Errorf("published %v", got)
					}
				})
			}
		}
	}
}

// Until its series is listed, a cancelled occurrence is neither shown nor
// announced, and it is not forgotten.
func TestCancelledGoogleOccurrenceBeforeItsSeries(t *testing.T) {
	k := utc
	s, occurrence := bareSeries(t, k, noneChanged)
	want := s.occurrences()
	g := s.google.events
	var master map[string]any
	g.set(func() {
		master = g.calendars[firstGoogle]["meeting"]
	})
	s.cancel(occurrence)
	g.set(func() { delete(g.calendars[firstGoogle], "meeting") })
	s.sqlDo(`DELETE FROM calendar_objects`)
	before := len(s.published())
	g.set(func() { g.only = []string{occurrence} })
	s.sync(0)
	wantOccurrences(t, s.occurrences(), nil)
	if got := s.published()[before:]; len(got) != 0 {
		t.Errorf("published %v", got)
	}

	g.set(func() { g.calendars[firstGoogle]["meeting"], g.only = master, []string{"meeting"} })
	s.sync(0)
	s.cancelled(want, k.key(k.starts(t)[2]))
}

// Cancelled occurrences that were stored apart from their series join it at the
// next full synchronization, although Google has not changed them.
func TestCancelledGoogleOccurrenceStoredWithoutItsSeries(t *testing.T) {
	for _, k := range seriesKinds {
		for _, changed := range []bool{noneChanged, thirdMoved} {
			t.Run(fmt.Sprintf("%s/changed %t", k.name, changed), func(t *testing.T) {
				s, occurrence := bareSeries(t, k, changed)
				want := s.occurrences()
				s.cancel(occurrence)
				s.sync(0)
				stored := s.components()
				s.sqlDo(`UPDATE calendar_events SET uid = provider_id || '@google.com', data = json_set(data, '$.uid', provider_id || '@google.com')
					WHERE recurrence_id != ''`)
				if err := s.Syncer.RollWindow(t.Context()); err != nil {
					t.Fatal(err)
				}
				var shownAgain int
				if err := s.Store.Read().QueryRowContext(t.Context(), `SELECT count(*) FROM calendar_occurrences`).Scan(&shownAgain); err != nil || shownAgain != 4 {
					t.Fatalf("%d occurrences, %v", shownAgain, err)
				}
				before := len(s.published())

				s.fullSync()
				s.cancelled(want, k.key(k.starts(t)[2]))
				if got := s.components(); got != stored {
					t.Errorf("stored:\n%s\nwant:\n%s", got, stored)
				}
				if got := s.published()[before:]; len(got) != 0 {
					t.Errorf("published %v", got)
				}
			})
		}
	}
}

// An occurrence deleted through Chronicle stays deleted, also when the answer
// is lost.
func TestDeletedGoogleOccurrenceWithoutUID(t *testing.T) {
	for _, k := range seriesKinds {
		for _, changed := range []bool{noneChanged, thirdMoved} {
			for _, lost := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s/changed %t/answer lost %t", k.name, changed, lost), func(t *testing.T) {
					s, _ := bareSeries(t, k, changed)
					want := s.occurrences()
					key := k.key(k.starts(t)[2])
					c := s.on("delete", key, "this_occurrence", nil)
					if lost {
						s.wire.set(func() { s.wire.lose, s.wire.made = http.MethodPatch, true })
						got := s.http(s.agent(), c).change(t)
						if got.Outcome != "applying" {
							t.Fatalf("%+v", got)
						}
						s.wire.set(func() { s.wire.lose = "" })
						s.unfinished(got.Proposal.ID)
						if p := s.settle(got.Proposal.ID); p.Status != "applied" {
							t.Fatalf("%+v", p)
						}
					} else {
						s.apply(c)
					}
					var left int
					if err := s.Store.Read().QueryRowContext(t.Context(), `SELECT count(*) FROM calendar_occurrences`).Scan(&left); err != nil || left != 3 {
						t.Errorf("%d occurrences right after the delete, %v", left, err)
					}
					s.cancelled(want, key)
					s.fullSync()
					s.cancelled(want, key)
				})
			}
		}
	}
}
