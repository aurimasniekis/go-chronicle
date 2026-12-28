package google

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/oauth2"

	"github.com/aurimasniekis/go-chronicle/internal/calendar"
	"github.com/aurimasniekis/go-chronicle/internal/provider"
)

// fake is a small Google Calendar API: events of one calendar, sync tokens,
// ETag preconditions and the failures the adapter must classify.
type fake struct {
	t       *testing.T
	mu      sync.Mutex
	events  map[string]map[string]any
	order   []string
	version int
	// patches records the bodies of PATCH requests.
	patches []map[string]any
	// watches and stopped record the channels opened and stopped.
	watches, stopped []map[string]any
	// fail answers the next request with this status (once).
	fail     int
	failBody string
	// role is the account's access to the calendar, as a list of events has it.
	role       string
	tokenCalls int
	refreshBad bool
}

func newFake(t *testing.T) (*fake, *Client) {
	f := &fake{t: t, events: map[string]map[string]any{}}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	cfg := &oauth2.Config{ClientID: "id", ClientSecret: "secret", Endpoint: oauth2.Endpoint{TokenURL: srv.URL + "/token", AuthStyle: oauth2.AuthStyleInParams}}
	c, err := New(t.Context(), Config{OAuth: cfg, Token: &oauth2.Token{RefreshToken: "refresh"}, Write: true, APIBase: srv.URL + "/"})
	if err != nil {
		t.Fatal(err)
	}
	return f, c
}

func (f *fake) put(id string, ev map[string]any) {
	f.version++
	ev["id"] = id
	ev["etag"] = fmt.Sprintf(`"%d"`, f.version)
	ev["updated"] = time.Now().UTC().Format(time.RFC3339)
	if _, ok := ev["iCalUID"]; !ok {
		ev["iCalUID"] = id + "@google.com"
	}
	if _, ok := ev["status"]; !ok {
		ev["status"] = "confirmed"
	}
	if _, seen := f.events[id]; !seen {
		f.order = append(f.order, id)
	}
	ev["_v"] = f.version
	f.events[id] = ev
}

func (f *fake) out(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func gerr(code int, reason, msg string) map[string]any {
	return map[string]any{"error": map[string]any{"code": code, "message": msg, "errors": []map[string]any{{"reason": reason, "message": msg}}}}
}

func (f *fake) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if r.URL.Path == "/token" {
		f.tokenCalls++
		if f.refreshBad {
			f.out(w, 400, map[string]any{"error": "invalid_grant", "error_description": "Token has been expired or revoked."})
			return
		}
		f.out(w, 200, map[string]any{"access_token": "access", "token_type": "Bearer", "expires_in": 3600})
		return
	}
	if r.Header.Get("Authorization") != "Bearer access" {
		f.out(w, 401, gerr(401, "authError", "Invalid Credentials"))
		return
	}
	if f.fail != 0 {
		st := f.fail
		f.fail = 0
		f.out(w, st, gerr(st, f.failBody, "failure"))
		return
	}
	switch r.URL.Path {
	case "/calendars/primary/events/watch":
		var ch map[string]any
		_ = json.NewDecoder(r.Body).Decode(&ch)
		f.watches = append(f.watches, ch)
		f.out(w, 200, map[string]any{"kind": "api#channel", "id": ch["id"], "resourceId": "res-primary", "expiration": "1800000000000"})
		return
	case "/channels/stop":
		var ch map[string]any
		_ = json.NewDecoder(r.Body).Decode(&ch)
		f.stopped = append(f.stopped, ch)
		w.WriteHeader(http.StatusNoContent)
		return
	}
	rest, ok := strings.CutPrefix(r.URL.Path, "/calendars/primary/events")
	if !ok {
		f.out(w, 404, gerr(404, "notFound", "Not Found"))
		return
	}
	id := strings.TrimPrefix(rest, "/")
	switch {
	case r.Method == http.MethodGet && id == "":
		since := 0
		if tok := r.URL.Query().Get("syncToken"); tok != "" {
			if tok == "expired" {
				f.out(w, 410, gerr(410, "fullSyncRequired", "Sync token is no longer valid"))
				return
			}
			_, _ = fmt.Sscanf(tok, "v%d", &since)
		}
		// Two pages, to exercise paging.
		var items []map[string]any
		for _, eid := range f.order {
			if ev := f.events[eid]; ev["_v"].(int) > since {
				items = append(items, ev)
			}
		}
		page := r.URL.Query().Get("pageToken")
		if len(items) > 1 && page == "" {
			f.out(w, 200, map[string]any{"items": items[:1], "nextPageToken": "p2", "accessRole": f.role})
			return
		}
		if page == "p2" {
			items = items[1:]
		}
		f.out(w, 200, map[string]any{"items": items, "nextSyncToken": fmt.Sprintf("v%d", f.version), "accessRole": f.role})
	case r.Method == http.MethodGet:
		ev, ok := f.events[id]
		if !ok {
			f.out(w, 404, gerr(404, "notFound", "Not Found"))
			return
		}
		f.out(w, 200, ev)
	case r.Method == http.MethodPost && id == "":
		var ev map[string]any
		_ = json.NewDecoder(r.Body).Decode(&ev)
		eid, _ := ev["id"].(string)
		if eid == "" {
			eid = fmt.Sprintf("gen%d", f.version+1)
		}
		if _, taken := f.events[eid]; taken {
			f.out(w, 409, gerr(409, "duplicate", "The requested identifier already exists."))
			return
		}
		f.put(eid, ev)
		f.out(w, 200, f.events[eid])
	case r.Method == http.MethodPatch:
		ev, ok := f.events[id]
		if !ok {
			f.out(w, 404, gerr(404, "notFound", "Not Found"))
			return
		}
		if m := r.Header.Get("If-Match"); m != "" && m != ev["etag"] {
			f.out(w, 412, gerr(412, "conditionNotMet", "Precondition Failed"))
			return
		}
		b, _ := io.ReadAll(r.Body)
		var p map[string]any
		_ = json.Unmarshal(b, &p)
		f.patches = append(f.patches, p)
		for k, v := range p {
			ev[k] = v
		}
		f.put(id, ev)
		f.out(w, 200, ev)
	case r.Method == http.MethodDelete:
		ev, ok := f.events[id]
		if !ok || ev["status"] == "cancelled" {
			f.out(w, 410, gerr(410, "deleted", "Resource has been deleted"))
			return
		}
		ev["status"] = "cancelled"
		f.put(id, ev)
		w.WriteHeader(204)
	default:
		f.out(w, 405, gerr(405, "badMethod", "no"))
	}
}

func timed(at time.Time) map[string]any {
	return map[string]any{"dateTime": at.Format(time.RFC3339), "timeZone": "Europe/Vilnius"}
}

func TestSyncPagesTokensAndDeletes(t *testing.T) {
	f, c := newFake(t)
	start := time.Date(2026, 3, 12, 10, 0, 0, 0, time.UTC)
	f.put("one", map[string]any{"summary": "One", "start": timed(start), "end": timed(start.Add(time.Hour))})
	f.put("two", map[string]any{"summary": "Two", "start": map[string]any{"date": "2026-03-13"}, "end": map[string]any{"date": "2026-03-14"}})

	res, err := c.Sync(t.Context(), provider.SyncRequest{CalendarID: "primary"})
	if err != nil {
		t.Fatal(err)
	}
	if !res.Full || len(res.Changed) != 2 || len(res.Seen) != 2 || res.Token == "" {
		t.Fatalf("full sync: %+v", res)
	}
	if ev := res.Changed[1].Events[0]; !ev.AllDay() || ev.Start.Date != "2026-03-13" {
		t.Fatalf("all-day event: %+v", ev)
	}
	if ev := res.Changed[0].Events[0]; ev.Title != "One" || ev.Start.TimeZone != "Europe/Vilnius" || !ev.Start.DateTime.Equal(start) {
		t.Fatalf("timed event: %+v", ev)
	}

	f.events["one"]["status"] = "cancelled"
	f.put("one", f.events["one"])
	inc, err := c.Sync(t.Context(), provider.SyncRequest{CalendarID: "primary", Token: res.Token})
	if err != nil {
		t.Fatal(err)
	}
	if inc.Full || len(inc.Changed) != 0 || len(inc.Deleted) != 1 || inc.Deleted[0] != "one" {
		t.Fatalf("incremental sync: %+v", inc)
	}

	_, err = c.Sync(t.Context(), provider.SyncRequest{CalendarID: "primary", Token: "expired"})
	if provider.KindOf(err) != provider.KindSyncTokenExpired {
		t.Fatalf("expired token: %v", err)
	}
}

func TestCreateIsIdempotent(t *testing.T) {
	f, c := newFake(t)
	start := time.Date(2026, 3, 12, 10, 0, 0, 0, time.UTC)
	ev := &calendar.Event{Title: "Made", Start: calendar.At(start, "Europe/Vilnius"), End: calendar.At(start.Add(time.Hour), "Europe/Vilnius")}
	m := provider.Mutation{Op: "create", CalendarID: "primary", After: ev, NewID: "chr0123456789abcdef", Zone: time.UTC}
	first, err := c.Apply(t.Context(), m)
	if err != nil {
		t.Fatal(err)
	}
	if first.Objects[0].Ref != "chr0123456789abcdef" {
		t.Fatalf("the create did not use the stable ID: %+v", first)
	}
	again, err := c.Apply(t.Context(), m)
	if err != nil {
		t.Fatal(err)
	}
	if len(f.events) != 1 || again.Objects[0].Ref != first.Objects[0].Ref {
		t.Fatalf("a retried create made a second event: %d events", len(f.events))
	}
}

// An event is gone when it is cancelled, or not found in a calendar whose
// events the account can read.
func TestLocateNeedsAReadableCalendar(t *testing.T) {
	f, c := newFake(t)
	at := time.Now().Add(time.Hour)
	f.role = "owner"
	f.put("kept", map[string]any{"start": timed(at), "end": timed(at)})
	f.put("deleted", map[string]any{"start": timed(at), "end": timed(at), "status": "cancelled"})
	if obj, err := c.Locate(t.Context(), "primary", "kept"); err != nil || obj == nil || obj.Ref != "kept" {
		t.Errorf("kept: %v, %v", obj, err)
	}
	for _, ref := range []string{"deleted", "missing"} {
		if obj, err := c.Locate(t.Context(), "primary", ref); err != nil || obj != nil {
			t.Errorf("%s: %v, %v", ref, obj, err)
		}
	}
	if obj, err := c.Locate(t.Context(), "other", "missing"); err == nil || obj != nil {
		t.Errorf("in a calendar out of reach: %v, %v", obj, err)
	}
	// Out of reach for one answer.
	f.fail, f.failBody = http.StatusNotFound, "notFound"
	if obj, err := c.Locate(t.Context(), "primary", "kept"); err != nil || obj == nil {
		t.Errorf("kept, not found once: %v, %v", obj, err)
	}
	for _, role := range []string{"reader", "writer", "writerWithoutPrivateAccess"} {
		f.role = role
		if obj, err := c.Locate(t.Context(), "primary", "missing"); err != nil || obj != nil {
			t.Errorf("as %s: %v, %v", role, obj, err)
		}
	}
	// Roles that cannot read events, or are not known to.
	for _, role := range []string{"freeBusyReader", "none", ""} {
		f.role = role
		if obj, err := c.Locate(t.Context(), "primary", "missing"); err == nil || obj != nil {
			t.Errorf("with the role %q: %v, %v", role, obj, err)
		}
	}
}

// Google takes a cancelled event as deleted, so none is written as cancelled.
func TestNoEventIsWrittenAsCancelled(t *testing.T) {
	f, c := newFake(t)
	at := time.Date(2026, 3, 12, 10, 0, 0, 0, time.UTC)
	f.put("one", map[string]any{"summary": "One", "start": timed(at), "end": timed(at.Add(time.Hour))})
	now, err := c.Get(t.Context(), "primary", "one")
	if err != nil {
		t.Fatal(err)
	}
	version, after := f.version, now.Events[0].Clone()
	after.Status = calendar.StatusCancelled
	for _, m := range []provider.Mutation{
		{Op: "create", After: after, NewID: "chr0123456789abcdef"},
		{Op: "update", Target: now, Before: &now.Events[0], After: after},
	} {
		m.CalendarID, m.Zone = "primary", time.UTC
		if _, err := c.Apply(t.Context(), m); provider.KindOf(err) != provider.KindUnsupported || provider.IsUncertain(err) {
			t.Errorf("%s: %v", m.Op, err)
		}
	}
	if f.version != version || len(f.events) != 1 {
		t.Errorf("Google holds %v", f.events)
	}
}

func TestUpdateSendsOnlyChangesWithIfMatch(t *testing.T) {
	f, c := newFake(t)
	start := time.Date(2026, 3, 12, 10, 0, 0, 0, time.UTC)
	f.put("ev", map[string]any{"summary": "Old", "location": "Room 1", "start": timed(start), "end": timed(start.Add(time.Hour))})
	obj, err := c.Get(t.Context(), "primary", "ev")
	if err != nil {
		t.Fatal(err)
	}
	before := obj.Events[0]
	after := before.Clone()
	after.Title = "New"
	m := provider.Mutation{Op: "update", CalendarID: "primary", Target: obj, Before: &before, After: after, Zone: time.UTC}
	if _, err := c.Apply(t.Context(), m); err != nil {
		t.Fatal(err)
	}
	p := f.patches[0]
	if p["summary"] != "New" || len(p) != 1 {
		t.Fatalf("patch sent %v, want only the title", p)
	}
	if f.events["ev"]["location"] != "Room 1" {
		t.Fatalf("an unchanged field was lost")
	}
	// The object is now older than the event at Google.
	if _, err := c.Apply(t.Context(), m); provider.KindOf(err) != provider.KindConflict {
		t.Fatalf("a stale ETag gave %v, want a conflict", err)
	}
}

// Ending a series before an occurrence sends only its recurrence and the mark of
// the change, and only for the series as it was read.
func TestEndSeriesIsConditional(t *testing.T) {
	f, c := newFake(t)
	start := time.Date(2026, 3, 12, 10, 0, 0, 0, time.UTC)
	f.put("ev", map[string]any{"summary": "Weekly", "start": timed(start), "end": timed(start.Add(time.Hour)), "recurrence": []any{"RRULE:FREQ=WEEKLY;COUNT=5"}})
	obj, err := c.Get(t.Context(), "primary", "ev")
	if err != nil {
		t.Fatal(err)
	}
	m := provider.Mutation{Op: "delete", CalendarID: "primary", Target: obj, Scope: calendar.ScopeThisAndFuture, Before: &obj.Events[0],
		RecurrenceID: calendar.RecurrenceKey(start.AddDate(0, 0, 14), false), NewID: "chr1", Zone: time.UTC}
	res, err := c.Apply(t.Context(), m)
	if err != nil {
		t.Fatal(err)
	}
	if p := f.patches[0]; len(p) != 2 || p["recurrence"] == nil || p["extendedProperties"] == nil {
		t.Errorf("patch sent %v, want only the recurrence and the mark", p)
	}
	if got, err := c.Get(t.Context(), "primary", "ev"); err != nil || got.EndedBy != "chr1" || obj.EndedBy != "" {
		t.Errorf("ended by %+v, %v", got, err)
	}
	if occ, err := calendar.Expand(&res.Objects[0].Events[0], nil, start, start.AddDate(1, 0, 0), time.UTC); err != nil || len(occ) != 2 {
		t.Errorf("%d occurrences left, %v", len(occ), err)
	}
	if _, err := c.Apply(t.Context(), m); provider.KindOf(err) != provider.KindConflict {
		t.Errorf("a stale ETag gave %v, want a conflict", err)
	}
}

func TestErrorClassification(t *testing.T) {
	f, c := newFake(t)
	f.fail, f.failBody = 429, "rateLimitExceeded"
	_, err := c.Get(t.Context(), "primary", "x")
	if provider.KindOf(err) != provider.KindRateLimited || !provider.Retryable(err) {
		t.Fatalf("429: %v", err)
	}
	_, err = c.Get(t.Context(), "primary", "missing")
	if provider.KindOf(err) != provider.KindNotFound {
		t.Fatalf("404: %v", err)
	}
	f.fail, f.failBody = 503, "backendError"
	_, err = c.Get(t.Context(), "primary", "x")
	if !provider.Retryable(err) {
		t.Fatalf("503 is not retryable: %v", err)
	}

	f2, c2 := newFake(t)
	f2.refreshBad = true
	_, err = c2.ListCalendars(t.Context())
	if provider.KindOf(err) != provider.KindAuth {
		t.Fatalf("a revoked refresh token gave %v, want an auth error", err)
	}
}

func TestReadOnlyAccountRefusesWrites(t *testing.T) {
	_, c := newFake(t)
	c.write = false
	_, err := c.Apply(t.Context(), provider.Mutation{Op: "create", CalendarID: "primary", After: &calendar.Event{Title: "x"}})
	if provider.KindOf(err) != provider.KindForbidden {
		t.Fatalf("got %v", err)
	}
}

func TestUpdateSendsWhatOtherwiseGetsLost(t *testing.T) {
	f, c := newFake(t)
	start := time.Date(2026, 3, 12, 10, 0, 0, 0, time.UTC)
	f.put("ev", map[string]any{"summary": "Call", "visibility": "private", "start": timed(start), "end": timed(start.Add(time.Hour)),
		"conferenceData": map[string]any{"conferenceId": "abc", "conferenceSolution": map[string]any{"name": "Google Meet"},
			"entryPoints": []any{map[string]any{"entryPointType": "video", "uri": "https://meet.google.com/abc"}}}})
	update := func(change func(*calendar.Event)) error {
		obj, err := c.Get(t.Context(), "primary", "ev")
		if err != nil {
			t.Fatal(err)
		}
		before := obj.Events[0]
		after := before.Clone()
		change(after)
		_, err = c.Apply(t.Context(), provider.Mutation{Op: "update", CalendarID: "primary", Target: obj, Before: &before, After: after, Zone: time.UTC, NewID: "chrtest"})
		return err
	}

	// Back to the calendar's default visibility is sent by name.
	if err := update(func(e *calendar.Event) { e.Visibility = "" }); err != nil {
		t.Fatal(err)
	}
	if p := f.patches[len(f.patches)-1]; p["visibility"] != "default" {
		t.Fatalf("visibility reset sent %v", p)
	}
	// A third-party link cannot be attached through Google's API: refused, not dropped.
	n := len(f.patches)
	err := update(func(e *calendar.Event) {
		e.Conference = &calendar.Conference{Provider: "Zoom", URL: "https://zoom.us/j/1"}
	})
	if provider.KindOf(err) != provider.KindUnsupported || len(f.patches) != n {
		t.Fatalf("a Zoom link gave %v after %d patches, want unsupported and nothing sent", err, len(f.patches)-n)
	}
	err = update(func(e *calendar.Event) { e.Organizer = &calendar.Person{Email: "someone@example.com"} })
	if provider.KindOf(err) != provider.KindUnsupported {
		t.Fatalf("an organizer change gave %v, want unsupported", err)
	}
	// Removing the conference clears it.
	if err := update(func(e *calendar.Event) { e.Conference = nil }); err != nil {
		t.Fatal(err)
	}
	if p := f.patches[len(f.patches)-1]; p["conferenceData"] != nil || len(p) != 1 {
		t.Fatalf("conference removal sent %v, want conferenceData: null", p)
	}
}

func TestWatchAndStop(t *testing.T) {
	f, c := newFake(t)
	res, exp, err := c.Watch(t.Context(), "primary", "gch_1", "https://chronicle.example.com/hooks/google", "secret", 7*24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if res != "res-primary" || !exp.Equal(time.UnixMilli(1800000000000)) {
		t.Fatalf("watch: %q until %v", res, exp)
	}
	w := f.watches[0]
	if w["id"] != "gch_1" || w["type"] != "web_hook" || w["address"] != "https://chronicle.example.com/hooks/google" || w["token"] != "secret" ||
		w["params"].(map[string]any)["ttl"] != "604800" {
		t.Fatalf("watch request: %v", w)
	}
	if err := c.StopWatch(t.Context(), "gch_1", "res-primary"); err != nil {
		t.Fatal(err)
	}
	if s := f.stopped[0]; s["id"] != "gch_1" || s["resourceId"] != "res-primary" {
		t.Fatalf("stop request: %v", s)
	}
}
