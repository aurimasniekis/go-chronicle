package apptest_test

import (
	"maps"
	"net/http"
	"slices"
	"strings"
	"testing"
)

// withdraw has a person withdraw a proposal as it is now.
func (s *series) withdraw(id string, status int) {
	s.t.Helper()
	p := "/api/v1/proposals/" + id
	s.admin.Want(status, "POST", p+"/withdraw", nil, nil, s.etag(p))
}

func (s *series) isWaiting(id string) bool {
	s.t.Helper()
	var p struct{ Waiting bool }
	s.admin.Want(http.StatusOK, "GET", "/api/v1/proposals/"+id, nil, &p)
	return p.Waiting
}

// A person can withdraw a change that waits for another one, and no other.
func TestWithdrawAWaitingChange(t *testing.T) {
	start := shared(t)
	for provider := range providers {
		t.Run(provider+"/waiting", func(t *testing.T) {
			s := start(t, provider)
			_, one := s.lost(s.call("update", "this_and_future"), 1, true, 0)
			two := s.http(s.agent(), s.agency.call("update")).change(t).Proposal.ID
			writes := s.writes()
			s.waits(two, writes)
			if !s.isWaiting(two) || s.isWaiting(one) {
				t.Error("waiting is told wrongly")
			}
			s.withdraw(one, http.StatusConflict)
			s.withdraw(two, http.StatusOK)
			if p := s.stored(two); p.Status != "withdrawn" || !strings.HasSuffix(p.LastError, "while it waited; not written") || s.isWaiting(two) {
				t.Errorf("%+v", p)
			}
			s.withdraw(two, http.StatusConflict)
			s.settle(one)
			s.settle(two)
			s.check(one, "applied", "", divided)
			if p := s.stored(two); p.Status != "withdrawn" {
				t.Errorf("%+v", p)
			}
		})
		t.Run(provider+"/a retry of a half-made change", func(t *testing.T) {
			s := start(t, provider)
			_, one := s.lost(s.call("update", "this_and_future"), 1, true, 0)
			set := func(write string) {
				if _, err := s.Store.Write().ExecContext(t.Context(), `UPDATE calendars SET capabilities = json_set(capabilities, '$.write', json(?)) WHERE id = ?`,
					write, s.calendars[0]); err != nil {
					t.Fatal(err)
				}
			}
			set("false")
			s.settle(one)
			set("true")
			_, two := s.lost(s.agency.call("update"), 1, false, 0)
			writes := s.writes()
			s.retry(one)
			s.waits(one, writes)
			s.withdraw(one, http.StatusOK)
			// The new part is still missing, so it can still be retried.
			if p := s.stored(one); p.Status != "failed" || !strings.HasSuffix(p.LastError, retryMakes) {
				t.Errorf("%+v", p)
			}
			s.settle(two)
		})
	}
}

// Guests who share an address are compared one by one before the first write of
// an occurrence at Google.
func TestFirstWriteOfAnOccurrenceWithGuestsWhoShareAnAddress(t *testing.T) {
	const address = "room@example.com"
	k := seriesKinds[0]
	for _, op := range []string{"update", "delete"} {
		t.Run(op, func(t *testing.T) {
			s := invited(t, "Google", k, false)
			g := s.google.events
			var guests []any
			g.set(func() {
				e := g.calendars[firstGoogle]["meeting"]
				e["attendees"] = append(slices.Clone(e["attendees"].([]any)),
					map[string]any{"email": address, "displayName": "Ann"}, map[string]any{"email": address, "displayName": "Bob"})
				e["etag"] = "\"shared\""
				for _, a := range e["attendees"].([]any) {
					a := a.(map[string]any)
					guest := map[string]any{"email": a["email"]}
					if a["displayName"] != nil {
						guest["name"] = a["displayName"]
					}
					guests = append(guests, guest)
				}
			})
			s.sync(0)
			key := k.key(k.starts(t)[1])
			at := "meeting_" + key
			s.edit(at)
			g.set(func() {
				e := maps.Clone(g.calendars[firstGoogle][at])
				e["summary"] = "Meeting"
				e["attendees"] = slices.DeleteFunc(slices.Clone(e["attendees"].([]any)),
					func(a any) bool { return a.(map[string]any)["displayName"] == "Ann" })
				g.calendars[firstGoogle][at] = e
			})
			var changes map[string]any
			if op == "update" {
				changes = map[string]any{"attendees": append(guests, map[string]any{"email": "eve@example.com"})}
			}
			writes := s.writes()
			c := s.http(s.agent(), s.on(op, key, "this_occurrence", changes)).change(t)
			if p := s.stored(c.Proposal.ID); p.Status != "stale" || s.writes() != writes {
				t.Errorf("%+v, %d writes after %d", p, s.writes(), writes)
			}
		})
	}
}

// An attempt stored without the occurrence's own ETag leaves nothing to tell
// whether the occurrence changed, and the reason says so.
func TestUnfinishedOccurrenceThatCannotBeCompared(t *testing.T) {
	s, _, id, at := lostOccurrence(t, "update", false)
	g := s.google.events
	s.edit(at)
	g.set(func() { g.calendars[firstGoogle][at]["summary"] = "Meeting" })
	// Such an attempt names the series.
	if _, err := s.Store.Write().ExecContext(t.Context(),
		`UPDATE change_executions SET provider_ref = 'meeting', request = json_remove(request, '$.occurrence_etag') WHERE proposal_id = ?`, id); err != nil {
		t.Fatal(err)
	}
	s.unfinished(id)
	want := "whether the occurrence has changed since cannot be checked; check it in " + s.aliases[0] + " and propose the change again"
	if p := s.settle(id); p.Status != "stale" || !strings.Contains(p.LastError, want) {
		t.Errorf("%+v", p)
	}
}

// A create in a calendar that is no longer at the CalDAV server ends at once.
func TestCreateInADeletedCalDAVCalendar(t *testing.T) {
	a := newAgency(t, "CalDAV")
	u := caldavURL(t) + "/" + davUser + "/" + a.names[0] + "/"
	if st, b := dav(t, "DELETE", u, "", nil); st/100 != 2 {
		t.Fatalf("DELETE: %d %s", st, b)
	}
	c := a.http(a.agent(), a.call("create")).change(t)
	if p := a.stored(c.Proposal.ID); c.Outcome != "failed" || p.Status != "failed" || !strings.Contains(p.LastError, "HTTP 409") {
		t.Errorf("%+v, %+v", c, p)
	}
}
