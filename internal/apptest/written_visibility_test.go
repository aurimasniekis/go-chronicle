package apptest_test

import (
	"net/http"
	"strings"
	"testing"
)

// hideAtProvider makes one occurrence of a series private at the provider,
// without a synchronization.
func (s *series) hideAtProvider(k kindOfSeries, i int) {
	s.t.Helper()
	at := k.starts(s.t)[i]
	if s.provider == "Google" {
		id := "meeting_" + k.key(at)
		s.edit(id)
		g := s.google.events
		g.set(func() {
			e := g.calendars[firstGoogle][id]
			e["summary"], e["visibility"] = "Meeting", "private"
		})
		return
	}
	st, body := dav(s.t, "GET", s.at("meeting"), "", nil)
	if st != http.StatusOK {
		s.t.Fatalf("GET: %d %s", st, body)
	}
	body = strings.Replace(body, "END:VCALENDAR", "BEGIN:VEVENT\r\nUID:meeting@test\r\nDTSTAMP:20260101T000000Z\r\n"+
		k.ics("RECURRENCE-ID", at)+"\r\n"+k.ics("DTSTART", at)+"\r\n"+k.ics("DTEND", k.end(at))+"\r\nSUMMARY:Meeting\r\nCLASS:PRIVATE\r\n"+
		"ORGANIZER:mailto:boss@example.com\r\nATTENDEE;PARTSTAT=NEEDS-ACTION:mailto:other@example.com\r\nEND:VEVENT\r\nEND:VCALENDAR", 1)
	if st, b := dav(s.t, "PUT", s.at("meeting"), body, map[string]string{"Content-Type": "text/calendar"}); st/100 != 2 {
		s.t.Fatalf("PUT: %d %s", st, b)
	}
}

// An occurrence whose visibility was changed at the provider and not
// synchronized yet is not written. A change of the visibility itself is.
func TestOccurrenceWithAnotherVisibilityAtTheProvider(t *testing.T) {
	k := seriesKinds[0]
	for _, provider := range []string{"Google", "CalDAV"} {
		t.Run(provider, func(t *testing.T) {
			s := invited(t, provider, k, false)
			s.hideAtProvider(k, 1)
			c := s.http(s.agent(), s.on("update", k.key(k.starts(t)[1]), "this_occurrence", map[string]any{"title": "Renamed"})).change(t)
			if p := s.stored(c.Proposal.ID); p.Status != "stale" {
				t.Errorf("%+v", p)
			}
			if got := s.holds(); got != "Meeting 4" {
				t.Errorf("the calendar holds %q", got)
			}
			s.apply(s.on("update", k.key(k.starts(t)[2]), "this_occurrence", map[string]any{"visibility": "private"}))
		})
	}
}

// A changed occurrence that is named by its own event ID does not overlap
// itself.
func TestChangedOccurrenceIsNotItsOwnConflict(t *testing.T) {
	for _, provider := range []string{"Google", "CalDAV"} {
		t.Run(provider, func(t *testing.T) {
			s := invited(t, provider, seriesKinds[0], true)
			var id string
			if err := s.Store.Read().QueryRowContext(t.Context(), `SELECT id FROM calendar_events WHERE calendar_id = ? AND recurrence_id != ''`,
				s.calendars[0]).Scan(&id); err != nil {
				t.Fatal(err)
			}
			got := s.http(s.agent(), s.agency.on("update", id, "")).change(t)
			var p struct{ Conflicts []map[string]any }
			s.admin.Want(http.StatusOK, "GET", "/api/v1/proposals/"+got.Proposal.ID, nil, &p)
			if len(p.Conflicts) != 0 {
				t.Errorf("%+v, conflicts %v", got, p.Conflicts)
			}
		})
	}
}
