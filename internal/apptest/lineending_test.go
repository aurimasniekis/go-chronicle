package apptest_test

import (
	"net/http"
	"strings"
	"testing"
)

// A description with CR or CRLF line endings is written, and recognized when the
// answer of the write is lost.
func TestLineEndingsInADescription(t *testing.T) {
	const description, written = "one\r\ntwo\rthree", `one\ntwo\nthree`
	for provider := range providers {
		for _, scope := range []string{"entire_series", "this_occurrence", "this_and_future"} {
			for _, lost := range []bool{false, true} {
				name := provider + "/" + scope + map[bool]string{true: "/answer lost"}[lost]
				t.Run(name, func(t *testing.T) {
					k := seriesKinds[0]
					s := invited(t, provider, k, false)
					method := http.MethodPatch
					if provider == "CalDAV" {
						method = http.MethodPut
					}
					if lost {
						s.wire.set(func() { s.wire.lose, s.wire.made = method, true })
					}
					c := s.http(s.agent(), s.on("update", k.key(k.starts(t)[1]), scope, map[string]any{"description": description})).change(t)
					if lost {
						s.wire.set(func() { s.wire.lose = "" })
						if c.Outcome != "applying" {
							t.Fatalf("%+v", c)
						}
						if p := s.settle(c.Proposal.ID); p.Status != "applied" {
							t.Fatalf("%+v", p)
						}
					} else if c.Outcome != "applied" {
						t.Fatalf("%+v", c)
					}
					if provider == "CalDAV" && !strings.Contains(s.state(), written) {
						t.Errorf("no %q in %s", written, s.state())
					}
				})
			}
		}
	}
}

// A guest who is on the event without an e-mail address does not make an update
// fail; a new one is refused.
func TestGuestWithoutAnAddress(t *testing.T) {
	k := seriesKinds[0]
	s := invited(t, "CalDAV", k, false)
	st, body := dav(t, "GET", s.at("meeting"), "", nil)
	if st != http.StatusOK {
		t.Fatalf("GET: %d %s", st, body)
	}
	body = strings.Replace(body, "ORGANIZER:", "ATTENDEE;CN=Ann:invalid:nomail\r\nORGANIZER:", 1)
	if st, b := dav(t, "PUT", s.at("meeting"), body, map[string]string{"Content-Type": "text/calendar"}); st/100 != 2 {
		t.Fatalf("PUT: %d %s", st, b)
	}
	s.sync(0)
	key := k.key(k.starts(t)[1])
	for _, scope := range []string{"this_occurrence", "entire_series", "this_and_future"} {
		s.apply(s.on("update", key, scope, map[string]any{"title": "Renamed " + scope}))
		s.sync(0)
	}
	got := s.http(s.agent(), s.on("update", k.key(k.starts(t)[0]), "entire_series", map[string]any{"attendees": []any{map[string]any{"email": "invalid:other"}}}))
	if got.status != http.StatusUnprocessableEntity {
		t.Errorf("a new guest without an address: %d %s", got.status, got.body)
	}
}
