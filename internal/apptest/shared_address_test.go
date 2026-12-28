package apptest_test

import (
	"net/http"
	"strings"
	"testing"
)

// guestsOnEvent adds ATTENDEE lines to the event of the first CalDAV calendar.
func (a *agency) guestsOnEvent(lines string) {
	a.t.Helper()
	u := caldavURL(a.t) + "/" + davUser + "/" + a.names[0] + "/meeting.ics"
	st, body := dav(a.t, "GET", u, "", nil)
	if st != http.StatusOK {
		a.t.Fatalf("GET: %d %s", st, body)
	}
	body = strings.Replace(body, "END:VEVENT", lines+"END:VEVENT", 1)
	if st, b := dav(a.t, "PUT", u, body, map[string]string{"Content-Type": "text/calendar"}); st/100 != 2 {
		a.t.Fatalf("PUT: %d %s", st, b)
	}
}

// Guests who share an address cannot be changed one by one: a guest list that
// touches them is refused before anything is stored, and one that leaves them as
// they are keeps each of them.
func TestGuestsSharingAnAddress(t *testing.T) {
	const address = "room@example.com"
	ann := map[string]any{"email": address, "name": "Ann"}
	bob := map[string]any{"email": address, "name": "Bob"}
	for provider := range providers {
		t.Run(provider, func(t *testing.T) {
			a := newAgency(t, provider)
			guestCount := func() int { return strings.Count(a.state(), address) }
			if provider == "Google" {
				g := a.wire
				events := a.google.events
				g.set(func() {
					e := events.calendars[firstGoogle]["meeting"]
					e["attendees"] = append(e["attendees"].([]any),
						map[string]any{"email": address, "displayName": "Ann", "responseStatus": "accepted"},
						map[string]any{"email": address, "displayName": "Bob", "optional": true, "responseStatus": "needsAction"})
					e["etag"] = "\"shared\""
				})
			} else {
				a.guestsOnEvent("ATTENDEE;CN=Ann;PARTSTAT=ACCEPTED:mailto:" + address + "\r\nATTENDEE;CN=Bob;ROLE=OPT-PARTICIPANT:mailto:" + address + "\r\n")
			}
			a.sync(0)
			// Whoever else is on the event stays in the list.
			var self string
			if provider == "Google" {
				self = firstGoogle
			} else {
				self = "other@example.com"
			}
			update := func(guests ...any) response {
				c := a.call("update")
				c.args["changes"] = map[string]any{"attendees": append([]any{map[string]any{"email": self}}, guests...)}
				return a.http(a.agent(), c)
			}
			before, writes := guestCount(), a.writes()
			for name, list := range map[string][]any{
				"one removed":   {bob},
				"all removed":   {},
				"made optional": {map[string]any{"email": address, "name": "Ann", "optional": true}, bob},
			} {
				got := update(list...)
				if got.status != http.StatusUnprocessableEntity || !strings.Contains(got.body, "calendar app") {
					t.Errorf("%s: %d %s", name, got.status, got.body)
				}
			}
			if a.writes() != writes {
				t.Fatal("written")
			}
			// Another guest is added; the order of the list does not matter.
			c := update(bob, ann, map[string]any{"email": "eve@example.com"}).change(t)
			if p := a.stored(c.Proposal.ID); p.Status != "applied" {
				t.Fatalf("%+v", p)
			}
			// iCalendar folds long lines.
			state := strings.NewReplacer("\r\n ", "", "\n ", "").Replace(a.state())
			if guestCount() != before || !strings.Contains(state, "eve@example.com") || !strings.Contains(state, "Ann") || !strings.Contains(state, "Bob") {
				t.Errorf("%s", state)
			}
		})
	}
}
