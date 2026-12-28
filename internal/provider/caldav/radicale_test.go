package caldav_test

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/aurimasniekis/go-chronicle/internal/calendar"
	"github.com/aurimasniekis/go-chronicle/internal/provider"
	"github.com/aurimasniekis/go-chronicle/internal/provider/caldav"
)

// These tests run against a real CalDAV server: set CHRONICLE_TEST_CALDAV_URL
// (make radicale starts one at http://127.0.0.1:5232/ with user chronicle,
// password chronicle).
func server(t *testing.T) (base, user, pass string) {
	t.Helper()
	base = os.Getenv("CHRONICLE_TEST_CALDAV_URL")
	if base == "" {
		t.Skip("CHRONICLE_TEST_CALDAV_URL is not set; run make radicale")
	}
	user, pass = os.Getenv("CHRONICLE_TEST_CALDAV_USER"), os.Getenv("CHRONICLE_TEST_CALDAV_PASSWORD")
	if user == "" {
		user, pass = "chronicle", "chronicle"
	}
	return strings.TrimSuffix(base, "/"), user, pass
}

// newCalendar makes a fresh calendar collection for one test.
func newCalendar(t *testing.T, base, user, pass string) string {
	t.Helper()
	p := fmt.Sprintf("/%s/test-%d/", user, time.Now().UnixNano())
	req, _ := http.NewRequestWithContext(t.Context(), "MKCALENDAR", base+p, strings.NewReader(
		`<?xml version="1.0" encoding="utf-8"?><C:mkcalendar xmlns:D="DAV:" xmlns:C="urn:ietf:params:xml:ns:caldav"><D:set><D:prop><D:displayname>Test</D:displayname></D:prop></D:set></C:mkcalendar>`))
	req.SetBasicAuth(user, pass)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("MKCALENDAR: %d", resp.StatusCode)
	}
	t.Cleanup(func() {
		req, _ := http.NewRequestWithContext(context.Background(), http.MethodDelete, base+p, nil)
		req.SetBasicAuth(user, pass)
		if resp, err := http.DefaultClient.Do(req); err == nil {
			_ = resp.Body.Close()
		}
	})
	return p
}

func client(t *testing.T) (*caldav.Client, string) {
	base, user, pass := server(t)
	cal := newCalendar(t, base, user, pass)
	c, err := caldav.New(caldav.Config{URL: base + "/", Username: user, Password: pass, Email: "me@example.com"})
	if err != nil {
		t.Fatal(err)
	}
	return c, cal
}

func vilnius(t *testing.T) *time.Location {
	loc, err := time.LoadLocation("Europe/Vilnius")
	if err != nil {
		t.Fatal(err)
	}
	return loc
}

func TestDiscoveryAndCalendars(t *testing.T) {
	c, cal := client(t)
	home, err := c.Discover(t.Context())
	if err != nil || home == "" {
		t.Fatalf("discover: %q, %v", home, err)
	}
	cals, err := c.ListCalendars(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, ci := range cals {
		if ci.ProviderID == cal {
			found = ci.Name == "Test" && ci.Capabilities.Write
		}
	}
	if !found {
		t.Fatalf("calendar %s not listed: %+v", cal, cals)
	}
}

func TestWrongPasswordIsAuthError(t *testing.T) {
	base, user, _ := server(t)
	c, err := caldav.New(caldav.Config{URL: base + "/", Username: user, Password: "wrong"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Discover(t.Context()); provider.KindOf(err) != provider.KindAuth {
		t.Fatalf("got %v, want an auth error", err)
	}
}

func TestOtherOriginIsRefused(t *testing.T) {
	c, err := caldav.New(caldav.Config{URL: "http://127.0.0.1:5232/"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Get(t.Context(), "", "http://example.com/x.ics"); err == nil {
		t.Fatal("a request to another origin was made")
	}
}

func TestCreateSyncUpdateDelete(t *testing.T) {
	c, cal := client(t)
	ctx, loc := t.Context(), vilnius(t)
	first, err := c.Sync(ctx, provider.SyncRequest{CalendarID: cal})
	if err != nil || !first.Full || first.Token == "" || len(first.Changed) != 0 {
		t.Fatalf("empty sync: %+v, %v", first, err)
	}
	start := time.Date(2026, 3, 12, 9, 0, 0, 0, loc)
	ev := &calendar.Event{
		Title: "Planning", Location: "Room 1", Start: calendar.At(start, "Europe/Vilnius"), End: calendar.At(start.Add(time.Hour), "Europe/Vilnius"),
		Attendees: []calendar.Attendee{{Email: "ana@example.com", Response: calendar.ResponseNeedsAction}},
		Organizer: &calendar.Person{Email: "me@example.com"},
	}
	res, err := c.Apply(ctx, provider.Mutation{Op: "create", CalendarID: cal, After: ev, NewID: "chr01create", Zone: loc})
	if err != nil {
		t.Fatal(err)
	}
	obj := res.Objects[0]
	if obj.ETag == "" || !strings.Contains(string(obj.Raw), "BEGIN:VTIMEZONE") || !strings.Contains(string(obj.Raw), "TZID=Europe/Vilnius") {
		t.Fatalf("created object: %s", obj.Raw)
	}
	// A retried create finds the first one instead of making a second.
	again, err := c.Apply(ctx, provider.Mutation{Op: "create", CalendarID: cal, After: &calendar.Event{UID: res.UID, Title: "Planning",
		Start: ev.Start, End: ev.End}, NewID: "chr01create", Zone: loc})
	if err != nil || again.Objects[0].Ref != obj.Ref {
		t.Fatalf("retried create: %+v, %v", again, err)
	}

	inc, err := c.Sync(ctx, provider.SyncRequest{CalendarID: cal, Token: first.Token})
	if err != nil || inc.Full || len(inc.Changed) != 1 {
		t.Fatalf("incremental sync: %+v, %v", inc, err)
	}
	got := inc.Changed[0].Events[0]
	if got.Title != "Planning" || !got.Start.SameMoment(ev.Start) || got.Start.TimeZone != "Europe/Vilnius" || len(got.Attendees) != 1 {
		t.Fatalf("synced event: %+v", got)
	}

	after := got.Clone()
	after.Title = "Planning (moved)"
	after.Start = calendar.At(start.Add(2*time.Hour), "Europe/Vilnius")
	after.End = calendar.At(start.Add(3*time.Hour), "Europe/Vilnius")
	target := inc.Changed[0]
	upd, err := c.Apply(ctx, provider.Mutation{Op: "update", CalendarID: cal, Target: &target, UID: got.UID, Before: &got, After: after, Zone: loc})
	if err != nil {
		t.Fatal(err)
	}
	// Location was not changed and survives; SEQUENCE grew.
	u := upd.Objects[0].Events[0]
	if u.Location != "Room 1" || u.Title != "Planning (moved)" || u.Sequence != 1 {
		t.Fatalf("updated: %+v", u)
	}
	// The old ETag no longer applies: a stale change is refused.
	_, err = c.Apply(ctx, provider.Mutation{Op: "update", CalendarID: cal, Target: &target, UID: got.UID, Before: &got, After: after, Zone: loc})
	if provider.KindOf(err) != provider.KindConflict {
		t.Fatalf("stale update: %v", err)
	}
	cur := upd.Objects[0]
	if _, err := c.Apply(ctx, provider.Mutation{Op: "delete", CalendarID: cal, Target: &cur, UID: got.UID, Before: &u, Zone: loc}); err != nil {
		t.Fatal(err)
	}
	gone, err := c.Sync(ctx, provider.SyncRequest{CalendarID: cal, Token: inc.Token})
	if err != nil || len(gone.Deleted) != 1 || gone.Deleted[0] != obj.Ref {
		t.Fatalf("deletion sync: %+v, %v", gone, err)
	}
}

func TestRecurringScopes(t *testing.T) {
	c, cal := client(t)
	ctx, loc := t.Context(), vilnius(t)
	start := time.Date(2026, 3, 2, 9, 0, 0, 0, loc) // a Monday
	series := &calendar.Event{
		Title: "Standup", Start: calendar.At(start, "Europe/Vilnius"), End: calendar.At(start.Add(15*time.Minute), "Europe/Vilnius"),
		Recurrence: []string{"RRULE:FREQ=WEEKLY;BYDAY=MO;COUNT=10"},
	}
	res, err := c.Apply(ctx, provider.Mutation{Op: "create", CalendarID: cal, After: series, NewID: "chr02series", Zone: loc})
	if err != nil {
		t.Fatal(err)
	}
	obj := res.Objects[0]
	master := obj.Events[0]

	// Move one occurrence (the 4th, across the DST change on 29 March).
	occ := time.Date(2026, 3, 30, 9, 0, 0, 0, loc)
	rid := calendar.RecurrenceKey(occ, false)
	before := master.Clone()
	before.RecurrenceID, before.Recurrence = rid, nil
	before.Start, before.End = calendar.At(occ, "Europe/Vilnius"), calendar.At(occ.Add(15*time.Minute), "Europe/Vilnius")
	after := before.Clone()
	after.Start, after.End = calendar.At(occ.Add(time.Hour), "Europe/Vilnius"), calendar.At(occ.Add(75*time.Minute), "Europe/Vilnius")
	r2, err := c.Apply(ctx, provider.Mutation{Op: "update", CalendarID: cal, Target: &obj, UID: master.UID, RecurrenceID: rid,
		Scope: calendar.ScopeThisOccurrence, Before: before, After: after, Zone: loc})
	if err != nil {
		t.Fatal(err)
	}
	obj = r2.Objects[0]
	if len(obj.Events) != 2 || obj.Events[1].RecurrenceID != rid {
		t.Fatalf("override: %+v", obj.Events)
	}
	var overrides []*calendar.Event
	for i := range obj.Events[1:] {
		overrides = append(overrides, &obj.Events[1+i])
	}
	occs, err := calendar.Expand(&obj.Events[0], overrides, start, start.AddDate(0, 3, 0), loc)
	if err != nil || len(occs) != 10 {
		t.Fatalf("expand: %d, %v", len(occs), err)
	}
	if got := occs[4].StartAt; !got.Equal(occ.Add(time.Hour)) {
		t.Fatalf("moved occurrence at %v", got)
	}
	if got := occs[5].StartAt.In(loc); got.Hour() != 9 {
		t.Fatalf("after DST the series is at %v", got)
	}

	// Cancel another occurrence.
	occ2 := time.Date(2026, 4, 13, 9, 0, 0, 0, loc)
	rid2 := calendar.RecurrenceKey(occ2, false)
	b2 := master.Clone()
	b2.RecurrenceID, b2.Recurrence = rid2, nil
	r3, err := c.Apply(ctx, provider.Mutation{Op: "delete", CalendarID: cal, Target: &obj, UID: master.UID, RecurrenceID: rid2,
		Scope: calendar.ScopeThisOccurrence, Before: b2, Zone: loc})
	if err != nil {
		t.Fatal(err)
	}
	obj = r3.Objects[0]
	occs, _ = calendar.Expand(&obj.Events[0], []*calendar.Event{&obj.Events[1]}, start, start.AddDate(0, 3, 0), loc)
	if len(occs) != 9 {
		t.Fatalf("after cancelling: %d occurrences", len(occs))
	}

	// Change this and future occurrences from 4 May.
	occ3 := time.Date(2026, 5, 4, 9, 0, 0, 0, loc)
	rid3 := calendar.RecurrenceKey(occ3, false)
	m3 := obj.Events[0]
	a3 := m3.Clone()
	a3.Title = "Standup v2"
	a3.Start, a3.End = calendar.At(occ3.Add(30*time.Minute), "Europe/Vilnius"), calendar.At(occ3.Add(45*time.Minute), "Europe/Vilnius")
	_, tail, err := calendar.SplitRecurrence(&m3, rid3, loc)
	if err != nil {
		t.Fatal(err)
	}
	a3.UID, a3.Recurrence = "", tail
	split := provider.Mutation{Op: "delete", CalendarID: cal, Target: &obj, UID: m3.UID, RecurrenceID: rid3,
		Scope: calendar.ScopeThisAndFuture, Before: &m3, Zone: loc}
	r4, err := c.Apply(ctx, split)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Apply(ctx, split); provider.KindOf(err) != provider.KindConflict {
		t.Fatalf("ending the series again gave %v, want a conflict", err)
	}
	r5, err := c.Apply(ctx, provider.Mutation{Op: "create", CalendarID: cal, After: a3, NewID: "chr02split", Zone: loc})
	if err != nil {
		t.Fatal(err)
	}
	old := r4.Objects[0]
	occs, _ = calendar.Expand(&old.Events[0], []*calendar.Event{&old.Events[1]}, start, start.AddDate(1, 0, 0), loc)
	if len(occs) != 8 { // 9 before 4 May, less the cancelled one
		t.Fatalf("old series has %d occurrences", len(occs))
	}
	nw := r5.Objects[0].Events[0]
	nocc, _ := calendar.Expand(&nw, nil, start, start.AddDate(0, 4, 0), loc)
	if len(nocc) == 0 || !nocc[0].StartAt.Equal(occ3.Add(30*time.Minute)) || nw.Title != "Standup v2" {
		t.Fatalf("new series: %+v %v", nw, nocc)
	}
}

func TestRespondToInvitation(t *testing.T) {
	c, cal := client(t)
	ctx, loc := t.Context(), vilnius(t)
	start := time.Date(2026, 6, 1, 14, 0, 0, 0, loc)
	ev := &calendar.Event{
		Title: "Review", Start: calendar.At(start, "Europe/Vilnius"), End: calendar.At(start.Add(time.Hour), "Europe/Vilnius"),
		Organizer: &calendar.Person{Email: "boss@example.com"},
		Attendees: []calendar.Attendee{{Email: "boss@example.com", Response: calendar.ResponseAccepted}, {Email: "me@example.com"}},
	}
	res, err := c.Apply(ctx, provider.Mutation{Op: "create", CalendarID: cal, After: ev, NewID: "chr03invite", Zone: loc})
	if err != nil {
		t.Fatal(err)
	}
	cur := res.Objects[0].Events[0]
	if !cur.Attendees[1].Self {
		t.Fatalf("self attendee not marked: %+v", cur.Attendees)
	}
	after := cur.Clone()
	after.Attendees[1].Response = calendar.ResponseAccepted
	r2, err := c.Apply(ctx, provider.Mutation{Op: "respond", CalendarID: cal, Target: &res.Objects[0], UID: cur.UID, Before: &cur, After: after, Zone: loc})
	if err != nil {
		t.Fatal(err)
	}
	if got := r2.Objects[0].Events[0].Attendees[1]; got.Response != calendar.ResponseAccepted {
		t.Fatalf("response: %+v", got)
	}
}

// TestCalendarTimeZone: a calendar created with a VTIMEZONE (as Apple
// Calendar and Thunderbird do) is listed with that zone.
func TestCalendarTimeZone(t *testing.T) {
	base, user, pass := server(t)
	p := fmt.Sprintf("/%s/tz-%d/", user, time.Now().UnixNano())
	vtz := "BEGIN:VCALENDAR\r\nVERSION:2.0\r\nPRODID:-//test//EN\r\nBEGIN:VTIMEZONE\r\nTZID:Europe/Vilnius\r\nBEGIN:STANDARD\r\n" +
		"DTSTART:19701025T040000\r\nTZOFFSETFROM:+0300\r\nTZOFFSETTO:+0200\r\nEND:STANDARD\r\nEND:VTIMEZONE\r\nEND:VCALENDAR\r\n"
	req, _ := http.NewRequestWithContext(t.Context(), "MKCALENDAR", base+p, strings.NewReader(
		`<?xml version="1.0" encoding="utf-8"?><C:mkcalendar xmlns:D="DAV:" xmlns:C="urn:ietf:params:xml:ns:caldav"><D:set><D:prop>`+
			`<D:displayname>Zoned</D:displayname><C:calendar-timezone><![CDATA[`+vtz+`]]></C:calendar-timezone></D:prop></D:set></C:mkcalendar>`))
	req.SetBasicAuth(user, pass)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("MKCALENDAR: %d", resp.StatusCode)
	}
	t.Cleanup(func() {
		req, _ := http.NewRequestWithContext(context.Background(), http.MethodDelete, base+p, nil)
		req.SetBasicAuth(user, pass)
		if resp, err := http.DefaultClient.Do(req); err == nil {
			_ = resp.Body.Close()
		}
	})
	plain := newCalendar(t, base, user, pass)
	c, err := caldav.New(caldav.Config{URL: base + "/", Username: user, Password: pass, Email: "me@example.com"})
	if err != nil {
		t.Fatal(err)
	}
	cals, err := c.ListCalendars(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, ci := range cals {
		got[ci.ProviderID] = ci.Timezone
	}
	if got[p] != "Europe/Vilnius" || got[plain] != "" {
		t.Fatalf("zones: %q for the zoned calendar, %q for the plain one; want Europe/Vilnius and none", got[p], got[plain])
	}
}
