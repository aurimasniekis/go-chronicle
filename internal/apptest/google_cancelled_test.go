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

type bareCase struct {
	k                kindOfSeries
	changed, divided bool
}

func (c bareCase) String() string {
	return fmt.Sprintf("%s/changed %t/divided %t", c.k.name, c.changed, c.divided)
}

// bareCases are every kind of series, changed or not, and a divided one.
var bareCases = func() (out []bareCase) {
	for _, k := range seriesKinds {
		for _, changed := range []bool{noneChanged, thirdMoved} {
			out = append(out, bareCase{k, changed, false})
		}
	}
	return append(out, bareCase{utc, noneChanged, true}, bareCase{utc, thirdMoved, true})
}()

// bareSeries is a series of kind k that another system made, at a Google that
// answers a cancelled occurrence with only what it promises of one, and with
// divided set the new part of a divided series. It returns the ID of its third
// occurrence.
func bareSeries(t *testing.T, k kindOfSeries, changed bool, divided ...bool) (*series, string) {
	t.Helper()
	s := invited(t, "Google", k, changed)
	if slices.Contains(divided, true) {
		divide(s)
		// As the first synchronization of the calendar: nothing is stored.
		s.sqlDo(`DELETE FROM calendar_objects`)
		s.sqlDo(`UPDATE calendar_sync_state SET sync_token = ''`)
	}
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

// seriesRef is the ID of the series of bareSeries.
func seriesRef(events map[string]map[string]any) string {
	if events[dividedRef] != nil {
		return dividedRef
	}
	return "meeting"
}

// cancel cancels an occurrence in the calendar app.
func (s *series) cancel(id string) {
	g := s.google.events
	g.set(func() {
		events := g.calendars[firstGoogle]
		if events[id] == nil {
			base, key, _ := strings.Cut(id, "_")
			events[id] = instance(events[seriesRef(events)], base+"_"+key, key)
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
				master := g.calendars[firstGoogle][seriesRef(g.calendars[firstGoogle])]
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
	for _, c := range bareCases {
		k, changed := c.k, c.changed
		for way, sync := range ways {
			t.Run(fmt.Sprintf("%s/%s", c, way), func(t *testing.T) {
				s, occurrence := bareSeries(t, k, changed, c.divided)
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

// Until its series is listed, a cancelled occurrence is neither shown nor
// announced, and it is not forgotten.
func TestCancelledGoogleOccurrenceBeforeItsSeries(t *testing.T) {
	k := utc
	for _, divided := range []bool{false, true} {
		t.Run(fmt.Sprintf("divided %t", divided), func(t *testing.T) {
			s, occurrence := bareSeries(t, k, noneChanged, divided)
			want := s.occurrences()
			ref, master := s.orphan(occurrence)

			g := s.google.events
			before := len(s.published())
			g.set(func() { g.calendars[firstGoogle][ref], g.only = master, []string{ref} })
			s.sync(0)
			s.cancelled(want, k.key(k.starts(t)[2]))
			if got := s.published()[before:]; slices.ContainsFunc(got, func(v string) bool { return !strings.Contains(v, ".created.") }) {
				t.Errorf("published %v", got)
			}
		})
	}
}

// orphan leaves only the cancelled occurrence stored and listed, without
// anything shown or announced. It returns the series taken from Google.
func (s *series) orphan(occurrence string) (ref string, master map[string]any) {
	s.t.Helper()
	g := s.google.events
	s.cancel(occurrence)
	g.set(func() {
		ref = seriesRef(g.calendars[firstGoogle])
		master = g.calendars[firstGoogle][ref]
		delete(g.calendars[firstGoogle], ref)
		g.only = []string{occurrence}
	})
	s.sqlDo(`DELETE FROM calendar_objects`)
	before := len(s.published())
	s.sync(0)
	wantOccurrences(s.t, s.occurrences(), nil)
	if got := s.published()[before:]; len(got) != 0 {
		s.t.Errorf("published %v", got)
	}
	return ref, master
}

// Removing an occurrence whose series never came is no news either.
func TestRemovedCancelledGoogleOccurrenceWithoutItsSeries(t *testing.T) {
	s, occurrence := bareSeries(t, utc, noneChanged)
	s.orphan(occurrence)
	g := s.google.events
	g.set(func() { delete(g.calendars[firstGoogle], occurrence) })
	before := len(s.published())
	s.fullSync()
	if got := s.components(); got != "" {
		t.Errorf("stored:\n%s", got)
	}
	if got := s.published()[before:]; len(got) != 0 {
		t.Errorf("published %v", got)
	}
}

// Nor is removing one that has joined its series since, having never been
// announced.
func TestRemovedCancelledGoogleOccurrenceThatWasNeverAnnounced(t *testing.T) {
	for _, listedAgain := range []bool{false, true} {
		t.Run(fmt.Sprintf("listed again %t", listedAgain), func(t *testing.T) {
			s, occurrence := bareSeries(t, utc, noneChanged)
			ref, master := s.orphan(occurrence)
			g := s.google.events
			g.set(func() { g.calendars[firstGoogle][ref], g.only = master, []string{ref} })
			s.sync(0)
			g.set(func() { g.only = nil })
			if listedAgain {
				s.fullSync()
			}
			before := len(s.published())
			g.set(func() { delete(g.calendars[firstGoogle], occurrence) })
			s.fullSync()
			if got := s.components(); strings.Contains(got, "cancelled") {
				t.Errorf("stored:\n%s", got)
			}
			if got := s.published()[before:]; len(got) != 0 {
				t.Errorf("published %v", got)
			}
		})
	}
}

// Another provider's object is not read as a Google one, also when its UID looks
// like the stand-in UID of one.
func TestCalDAVOccurrenceWithAStandInUID(t *testing.T) {
	a := newAgency(t, "CalDAV")
	u := caldavURL(t) + "/" + davUser + "/" + a.names[0] + "/odd.ics"
	at := soon()
	put := func(body string) {
		t.Helper()
		if st, b := dav(t, "PUT", u, body, map[string]string{"Content-Type": "text/calendar"}); st/100 != 2 {
			t.Fatalf("PUT: %d %s", st, b)
		}
		a.sync(0)
	}
	occurrence := func(uid string) string {
		return "BEGIN:VCALENDAR\r\nVERSION:2.0\r\nPRODID:-//test//EN\r\n" + strings.Replace(changedAt(at, ""), "meeting@test", uid, 1) + "END:VCALENDAR\r\n"
	}
	put(occurrence("odd@test"))
	var ref string
	if err := a.Store.Read().QueryRowContext(t.Context(), `SELECT provider_ref FROM calendar_objects WHERE provider_ref LIKE '%odd.ics'`).Scan(&ref); err != nil {
		t.Fatal(err)
	}
	// A UID cannot be changed in place.
	if st, b := dav(t, "DELETE", u, "", nil); st/100 != 2 {
		t.Fatalf("DELETE: %d %s", st, b)
	}
	a.sync(0)
	put(occurrence(ref + "@google.com"))
	a.put(inICal(at, "RRULE:FREQ=WEEKLY;COUNT=3\r\n", ""))
	var status, message string
	if err := a.Store.Read().QueryRowContext(t.Context(), `SELECT status, last_error FROM calendar_sync_state WHERE calendar_id = ?`,
		a.calendars[0]).Scan(&status, &message); err != nil {
		t.Fatal(err)
	}
	if status == "error" || message != "" {
		t.Errorf("%s: %s", status, message)
	}
}

// An occurrence that one listing has twice ends as it is listed last.
func TestGoogleOccurrenceListedTwice(t *testing.T) {
	k := utc
	for _, last := range []string{"restored", "cancelled"} {
		t.Run(last, func(t *testing.T) {
			s, occurrence := bareSeries(t, k, noneChanged)
			want := s.occurrences()
			s.cancel(occurrence)
			g := s.google.events
			g.set(func() {
				events := g.calendars[firstGoogle]
				restored := maps.Clone(events[occurrence])
				restored["status"], restored["etag"] = "confirmed", "\"restored\""
				g.only, g.then = []string{occurrence}, []map[string]any{restored}
				if last == "cancelled" {
					events[occurrence], g.then = restored, []map[string]any{events[occurrence]}
				}
			})
			s.sync(0)
			g.set(func() {
				// What Google holds now.
				g.calendars[firstGoogle][occurrence], g.only, g.then = g.then[0], []string{}, nil
			})
			if last == "cancelled" {
				s.cancelled(want, k.key(k.starts(t)[2]))
				return
			}
			wantOccurrences(t, s.occurrences(), want)
		})
	}
}

// Cancelled occurrences that were stored apart from their series join it at the
// next full synchronization, although Google has not changed them.
func TestCancelledGoogleOccurrenceStoredWithoutItsSeries(t *testing.T) {
	for _, c := range bareCases {
		k, changed := c.k, c.changed
		t.Run(c.String(), func(t *testing.T) {
			s, occurrence := bareSeries(t, k, changed, c.divided)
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

// divide turns the series of s into the new part of a divided one, which
// Google names <base>_R<start> and whose occurrences keep the base in their IDs.
func divide(s *series) {
	g := s.google.events
	g.set(func() {
		events := g.calendars[firstGoogle]
		for id, e := range maps.Clone(events) {
			if id == "meeting" {
				delete(events, id)
				e["id"] = dividedRef
				events[dividedRef] = e
			} else if e["recurringEventId"] == "meeting" {
				e["recurringEventId"] = dividedRef
			}
		}
	})
}

const dividedRef = "meeting_R20200101T000000"
