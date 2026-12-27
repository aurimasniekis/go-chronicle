package caldav_test

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/aurimasniekis/go-chronicle/internal/provider/caldav"
)

// An event is gone only when the server lists its calendar without it. Any
// other answer to a missing event is an error.
func TestLocateNeedsTheListOfTheCalendar(t *testing.T) {
	const calendar, ref = "/cal/work/", "/cal/work/a b.ics"
	list := func(responses string) string {
		return `<?xml version="1.0"?><d:multistatus xmlns:d="DAV:">` + responses + `</d:multistatus>`
	}
	const self = `<d:response><d:href>/cal/work/</d:href><d:propstat><d:prop/><d:status>HTTP/1.1 404 Not Found</d:status></d:propstat></d:response>`
	entry := func(name string) string {
		return `<d:response><d:href>/cal/work/` + name + `</d:href><d:propstat><d:prop><d:getetag>"1"</d:getetag></d:prop><d:status>HTTP/1.1 200 OK</d:status></d:propstat></d:response>`
	}
	for _, tc := range []struct {
		name   string
		status int
		body   string
		gone   bool
	}{
		{"listed without the event", 207, list(self + entry("other.ics")), true},
		{"empty calendar", 207, list(self), true},
		{"listed with the event", 207, list(self + entry("a%20b.ics")), false},
		{"calendar not found", 404, "", false},
		{"calendar forbidden", 403, "", false},
		{"server error", 503, "", false},
		{"another page", 200, "<html></html>", false},
		{"list without the calendar", 207, list(""), false},
		{"list cut off by the server", 207, list(self + `<d:response><d:href>/cal/work/</d:href><d:status>HTTP/1.1 507 Insufficient Storage</d:status></d:response>`), false},
		{"list cut off on the way", 207, list(self)[:80], false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != "PROPFIND" || r.URL.Path != calendar || r.Header.Get("Depth") != "1" {
					http.NotFound(w, r)
					return
				}
				w.WriteHeader(tc.status)
				_, _ = io.WriteString(w, tc.body)
			}))
			defer s.Close()
			c, err := caldav.New(caldav.Config{URL: s.URL + "/", Username: "alice", Password: "secret"})
			if err != nil {
				t.Fatal(err)
			}
			if obj, err := c.Locate(t.Context(), calendar, ref); obj != nil || (err == nil) != tc.gone {
				t.Errorf("%v, %v", obj, err)
			}
		})
	}
}

func TestLocateOnAServer(t *testing.T) {
	c, cal := client(t)
	name := fmt.Sprintf("missing-%d", time.Now().UnixNano())
	if obj, err := c.Locate(t.Context(), cal, c.NewRef(cal, name)); obj != nil || err != nil {
		t.Errorf("in a calendar: %v, %v", obj, err)
	}
	if obj, err := c.Locate(t.Context(), "/chronicle/missing/", c.NewRef("/chronicle/missing/", name)); obj != nil || err == nil {
		t.Errorf("in a missing calendar: %v, %v", obj, err)
	}
}
