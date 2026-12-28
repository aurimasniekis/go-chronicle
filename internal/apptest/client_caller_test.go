package apptest_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aurimasniekis/go-x/audit"
	"github.com/aurimasniekis/go-x/auditchain"
	"github.com/aurimasniekis/go-x/sqlitedb"

	gcfg "github.com/aurimasniekis/go-chronicle/internal/config"
)

// faults come between Chronicle and a calendar provider, and count the
// requests that ask for a change.
type faults struct {
	mu     sync.Mutex
	writes int
	// refuse answers 400 to changes. lose is a method whose answers are lost,
	// after the change is made when made is set.
	refuse bool
	lose   string
	made   bool
	// passed is how many of those changes are answered before one is lost. late,
	// when set, is given a change that is not made, to make it later.
	passed int
	late   func(send func())
	// status, when set, answers those changes in place of losing the answer.
	// After such an answer the provider answers no reads when blind is set.
	status      int
	blind, down bool
	// hidden are parts of the paths that are answered with 404, also in place of
	// the calendars that hold them; hides become hidden with the first change that
	// lose names. misses counts those answers.
	hidden, hides []string
	misses        int
	// hold is a method whose next answer waits for release, after telling held.
	hold          string
	held, release chan struct{}
	// sent is what the changes asked for, in their order (see sentAs).
	sent []string
}

func (f *faults) set(change func()) {
	f.mu.Lock()
	defer f.mu.Unlock()
	change()
}

func (f *faults) send(r *http.Request, do func(*http.Request) (*http.Response, error)) (*http.Response, error) {
	answer := func(status int) *http.Response {
		return &http.Response{StatusCode: status, Header: http.Header{}, Body: http.NoBody, Request: r}
	}
	hidden := func() (yes bool) {
		f.set(func() {
			if yes = slices.ContainsFunc(f.hidden, func(part string) bool { return strings.Contains(r.URL.Path, part) }); yes {
				f.misses++
			}
		})
		return yes
	}
	if !slices.Contains([]string{http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete}, r.Method) {
		if hidden() {
			return answer(http.StatusNotFound), nil
		}
		var down bool
		f.set(func() { down = f.down })
		if down && r.Method == http.MethodGet {
			return answer(http.StatusServiceUnavailable), nil
		}
		return do(r)
	}
	if hidden() {
		f.set(func() { f.writes++ })
		return answer(http.StatusNotFound), nil
	}
	var refuse, lose, made bool
	var status int
	var held, release chan struct{}
	f.set(func() {
		f.writes++
		f.sent = append(f.sent, sentAs(r))
		refuse, lose, made, status = f.refuse, r.Method == f.lose, f.made, f.status
		if lose && f.passed > 0 {
			f.passed--
			lose = false
		}
		f.down = f.down || lose && f.blind
		if lose {
			f.hidden = append(f.hidden, f.hides...)
		}
		if r.Method == f.hold {
			held, release, f.hold = f.held, f.release, ""
		}
	})
	reset := errors.New("the connection was reset")
	var res *http.Response
	var err error
	if lose && !made && f.late != nil {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			return nil, err
		}
		f.late(func() {
			again := r.Clone(context.Background())
			again.Body = io.NopCloser(bytes.NewReader(body))
			if res, err := do(again); err == nil {
				_ = res.Body.Close()
			}
		})
	}
	switch {
	case refuse:
		res = answer(http.StatusBadRequest)
	case lose && !made && status != 0:
		return answer(status), nil
	case lose && !made:
		return nil, reset
	default:
		res, err = do(r)
	}
	if held != nil {
		close(held)
		<-release
	}
	if lose && err == nil {
		_ = res.Body.Close()
		if status != 0 {
			return answer(status), nil
		}
		return nil, reset
	}
	return res, err
}

// sentAs tells of a write what it asks the provider to tell others.
func sentAs(r *http.Request) string {
	s := r.Method
	if v := r.URL.Query().Get("sendUpdates"); v != "" {
		s += " sendUpdates=" + v
	}
	if v := r.Header.Get("Schedule-Reply"); v != "" {
		s += " Schedule-Reply=" + v
	}
	return s
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// proxy is a CalDAV server reached through f.
func (f *faults) proxy(t *testing.T, base string) string {
	t.Helper()
	target, err := url.Parse(base)
	if err != nil {
		t.Fatal(err)
	}
	s := httptest.NewServer(&httputil.ReverseProxy{
		Rewrite:   func(r *httputil.ProxyRequest) { r.SetURL(target) },
		Transport: roundTrip(func(r *http.Request) (*http.Response, error) { return f.send(r, http.DefaultTransport.RoundTrip) }),
		// A lost answer ends the connection.
		ErrorHandler: func(http.ResponseWriter, *http.Request, error) { panic(http.ErrAbortHandler) },
	})
	t.Cleanup(s.Close)
	return s.URL
}

// googleEvents holds the events of two Google calendars.
type googleEvents struct {
	faults
	calendars map[string]map[string]map[string]any
	// keeps leaves a deleted event readable as cancelled, as Google does.
	keeps bool
	// patched holds the bodies of the PATCH requests.
	patched []string
	// drops keeps only the owner of the guests after a PATCH.
	drops bool
	// bare answers a cancelled occurrence with only what Google promises of
	// one: without a UID, a title or an end.
	bare bool
	// only, when set, is what a listing with a sync token holds. page is how
	// many events a page holds, 0 all; a listing is in the order of the IDs,
	// backwards when reverse is set. then is listed once more at its end.
	then    []map[string]any
	only    []string
	page    int
	reverse bool
}

// shown is an event as Google answers it.
func (g *googleEvents) shown(e map[string]any) map[string]any {
	if !g.bare || e["status"] != "cancelled" || e["recurringEventId"] == nil {
		return e
	}
	out := map[string]any{}
	for _, k := range []string{"id", "etag", "status", "recurringEventId", "originalStartTime"} {
		out[k] = e[k]
	}
	return out
}

func (g *googleEvents) list(r *http.Request, events map[string]map[string]any) map[string]any {
	ids := slices.Sorted(maps.Keys(events))
	if g.only != nil && r.URL.Query().Get("syncToken") != "" {
		ids = slices.DeleteFunc(ids, func(id string) bool { return !slices.Contains(g.only, id) })
	}
	if g.reverse {
		slices.Reverse(ids)
	}
	out := map[string]any{"accessRole": "owner"}
	from, _ := strconv.Atoi(r.URL.Query().Get("pageToken"))
	ids = ids[min(from, len(ids)):]
	if g.page > 0 && len(ids) > g.page {
		ids, out["nextPageToken"] = ids[:g.page], strconv.Itoa(from+g.page)
	} else {
		out["nextSyncToken"] = "next"
	}
	items := []any{}
	for _, id := range ids {
		items = append(items, g.shown(events[id]))
	}
	if out["nextPageToken"] == nil {
		for _, e := range g.then {
			items = append(items, g.shown(e))
		}
	}
	out["items"] = items
	return out
}

const firstGoogle, secondGoogle = "me@example.com", "second@example.com"

func (g *googleEvents) RoundTrip(r *http.Request) (*http.Response, error) {
	return g.send(r, func(r *http.Request) (*http.Response, error) {
		g.mu.Lock()
		defer g.mu.Unlock()
		var body map[string]any
		if r.Body != nil {
			_ = json.NewDecoder(r.Body).Decode(&body)
			_ = r.Body.Close()
		}
		status, out := g.answer(r, body)
		rec := httptest.NewRecorder()
		rec.Header().Set("Content-Type", "application/json")
		rec.WriteHeader(status)
		if out != nil {
			_ = json.NewEncoder(rec).Encode(out)
		}
		res := rec.Result()
		res.Request = r
		return res, nil
	})
}

// live counts the events of a calendar that are not cancelled.
func (g *googleEvents) live(calendar string) (n int) {
	g.mu.Lock()
	defer g.mu.Unlock()
	for _, e := range g.calendars[calendar] {
		if e["status"] != "cancelled" {
			n++
		}
	}
	return n
}

func (g *googleEvents) answer(r *http.Request, body map[string]any) (int, any) {
	fail := func(code int) (int, any) {
		return code, map[string]any{"error": map[string]any{"code": code, "message": http.StatusText(code)}}
	}
	if r.URL.Path == "/users/me/calendarList" {
		items := []any{}
		for _, id := range slices.Sorted(maps.Keys(g.calendars)) {
			items = append(items, map[string]any{"id": id, "summary": id, "timeZone": "UTC", "accessRole": "owner", "primary": id == firstGoogle})
		}
		return http.StatusOK, map[string]any{"items": items}
	}
	parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/calendars/"), "/")
	events, id := g.calendars[parts[0]], ""
	if len(parts) == 3 {
		id = parts[2]
	}
	if series, key, ok := strings.Cut(id, "_"); ok && events[id] == nil && events[series] != nil && events[series]["recurrence"] != nil {
		switch r.Method {
		case http.MethodPatch:
			events[id] = instance(events[series], id, key)
		case http.MethodGet:
			// Google also reads an occurrence that was never changed.
			return http.StatusOK, instance(events[series], id, key)
		}
	}
	if id != "" && events[id] == nil {
		return fail(http.StatusNotFound)
	}
	if match := r.Header.Get("If-Match"); match != "" && match != events[id]["etag"] {
		return fail(http.StatusPreconditionFailed)
	}
	switch r.Method {
	case http.MethodPost:
		id = fmt.Sprint(body["id"])
		if events[id] != nil {
			return fail(http.StatusConflict)
		}
		body["iCalUID"] = id + "@google.com"
		// An event inserted as cancelled is a deleted one.
		if body["status"] != "cancelled" {
			body["status"] = "confirmed"
		}
		events[id] = map[string]any{}
	case http.MethodPatch:
		b, _ := json.Marshal(body)
		g.patched = append(g.patched, string(b))
	case http.MethodDelete:
		if g.keeps {
			events[id]["status"], events[id]["etag"] = "cancelled", fmt.Sprintf("\"%d\"", g.writes)
		} else {
			delete(events, id)
		}
		return http.StatusNoContent, nil
	default:
		if id != "" {
			return http.StatusOK, g.shown(events[id])
		}
		return http.StatusOK, g.list(r, events)
	}
	// A patch replaces an array whole. With attendeesOmitted it updates only
	// the participant's response: what is sent takes the place of the owner's
	// entry, and the other guests stay.
	if body["attendeesOmitted"] == true {
		delete(body, "attendeesOmitted")
		list, _ := events[id]["attendees"].([]any)
		sent, _ := body["attendees"].([]any)
		list = slices.Clone(list)
		for i, a := range list {
			if own(a, parts[0]) {
				for _, s := range sent {
					if own(s, parts[0]) {
						list[i] = s
					}
				}
			}
		}
		body["attendees"] = list
	}
	maps.Copy(events[id], body)
	// Google tells which attendee is the calendar's owner, whatever is written.
	if list, ok := body["attendees"].([]any); ok {
		for _, a := range list {
			if v, ok := a.(map[string]any); ok && v["email"] == parts[0] {
				v["self"] = true
			}
		}
	}
	if list, ok := events[id]["attendees"].([]any); ok && g.drops && r.Method == http.MethodPatch {
		events[id]["attendees"] = slices.DeleteFunc(slices.Clone(list), func(a any) bool { return !own(a, parts[0]) })
	}
	events[id]["etag"] = fmt.Sprintf("\"%d\"", g.writes)
	return http.StatusOK, g.shown(events[id])
}

// own reports whether a is the attendee entry of the calendar's owner.
func own(a any, email string) bool {
	v, ok := a.(map[string]any)
	return ok && v["email"] == email
}

// instance is the occurrence of a series that Google makes when it is changed.
func instance(series map[string]any, id, key string) map[string]any {
	out := maps.Clone(series)
	delete(out, "recurrence")
	out["id"], out["recurringEventId"] = id, series["id"]
	start, end := series["start"].(map[string]any), series["end"].(map[string]any)
	move := func(at map[string]any, to time.Time) map[string]any {
		if at["date"] != nil {
			return map[string]any{"date": to.Format(time.DateOnly)}
		}
		zone, _ := time.LoadLocation(at["timeZone"].(string))
		return map[string]any{"dateTime": to.In(zone).Format(time.RFC3339), "timeZone": at["timeZone"]}
	}
	layout, field := "20060102T150405Z", "dateTime"
	if start["date"] != nil {
		layout, field = "20060102", "date"
	}
	parse := func(v map[string]any) time.Time {
		l := time.RFC3339
		if field == "date" {
			l = time.DateOnly
		}
		t, _ := time.Parse(l, v[field].(string))
		return t
	}
	from, _ := time.Parse(layout, key)
	out["originalStartTime"] = move(start, from)
	out["start"], out["end"] = move(start, from), move(end, from.Add(parse(end).Sub(parse(start))))
	return out
}

func (g *googleEvents) state() string {
	g.mu.Lock()
	defer g.mu.Unlock()
	b, _ := json.Marshal(g.calendars)
	return fmt.Sprintf("%d writes: %s", g.writes, b)
}

// agency is a server with two writable calendars at a provider that apply the
// changes of MCP clients at once. The first holds an event its owner is
// invited to.
type agency struct {
	*desk
	// names are part of the calendars' paths at the provider.
	calendars, aliases, names [2]string
	event                     string
	// state is what the provider holds, events how many of them in each
	// calendar.
	state  func() string
	events func() [2]int
	wire   *faults
	// post is the method that creates an event at the provider.
	post string
	// retitle changes the first calendar's event at the provider, drop
	// deletes the events of a calendar there.
	retitle func()
	drop    func(calendar int)
	// repeat turns the first calendar's event into a series there.
	repeat func()
	// updates counts the updates of belongs.
	updates int
}

// providers are the two ways to set up an agency.
var providers = map[string]func(a *agency) (names [2]string){
	"Google": func(a *agency) [2]string {
		d := a.desk
		at := time.Now().Add(48 * time.Hour).UTC().Truncate(time.Hour)
		d.google.events = &googleEvents{calendars: map[string]map[string]map[string]any{secondGoogle: {}, firstGoogle: {"meeting": {
			"id": "meeting", "iCalUID": "meeting@google.com", "etag": "\"0\"", "status": "confirmed", "summary": "Meeting",
			"start":     map[string]any{"dateTime": at.Format(time.RFC3339), "timeZone": "UTC"},
			"end":       map[string]any{"dateTime": at.Add(time.Hour).Format(time.RFC3339), "timeZone": "UTC"},
			"attendees": []any{map[string]any{"email": firstGoogle, "self": true, "responseStatus": "needsAction"}},
		}}}}
		signIn(d.t, d.admin, "", "one")
		g := d.google.events
		a.state, a.wire, a.post = g.state, &g.faults, http.MethodPost
		a.events = func() [2]int { return [2]int{g.live(firstGoogle), g.live(secondGoogle)} }
		a.retitle = func() {
			g.set(func() {
				e := g.calendars[firstGoogle]["meeting"]
				e["summary"], e["etag"] = "Renamed", "\"renamed\""
			})
		}
		a.repeat = func() {
			g.set(func() {
				e := g.calendars[firstGoogle]["meeting"]
				e["recurrence"], e["etag"] = []any{"RRULE:FREQ=WEEKLY;COUNT=3"}, "\"series\""
			})
		}
		a.drop = func(calendar int) {
			g.set(func() { clear(g.calendars[[2]string{firstGoogle, secondGoogle}[calendar]]) })
		}
		return [2]string{firstGoogle, secondGoogle}
	},
	"CalDAV": func(a *agency) [2]string {
		d := a.desk
		base, stamp := caldavURL(d.t), time.Now().UnixNano()
		names := [2]string{fmt.Sprintf("a%d", stamp), fmt.Sprintf("b%d", stamp)}
		var urls [2]string
		for i, name := range names {
			urls[i] = base + "/" + davUser + "/" + name + "/"
			if st, b := dav(d.t, "MKCALENDAR", urls[i], "", nil); st != http.StatusCreated {
				d.t.Fatalf("MKCALENDAR: %d %s", st, b)
			}
			d.t.Cleanup(func() { dav(d.t, "DELETE", urls[i], "", nil) })
		}
		event := strings.Replace(ics("meeting@test", "Meeting", time.Now().Add(48*time.Hour).Truncate(time.Hour)), "END:VEVENT",
			"ORGANIZER:mailto:boss@example.com\r\nATTENDEE;PARTSTAT=NEEDS-ACTION:mailto:other@example.com\r\nEND:VEVENT", 1)
		if st, b := dav(d.t, "PUT", urls[0]+"meeting.ics", event, map[string]string{"Content-Type": "text/calendar"}); st != http.StatusCreated {
			d.t.Fatalf("PUT: %d %s", st, b)
		}
		a.wire, a.post = &faults{}, http.MethodPut
		d.create("/api/v1/accounts/caldav", map[string]string{"name": "Test", "url": a.wire.proxy(d.t, base) + "/", "username": davUser, "password": davPass, "email": "other@example.com"})
		report := func(u string) string {
			st, b := dav(d.t, "REPORT", u, `<?xml version="1.0"?><C:calendar-query xmlns:D="DAV:" xmlns:C="urn:ietf:params:xml:ns:caldav"><D:prop><D:getetag/><C:calendar-data/></D:prop>
<C:filter><C:comp-filter name="VCALENDAR"/></C:filter></C:calendar-query>`, map[string]string{"Depth": "1", "Content-Type": "application/xml"})
			if st != http.StatusMultiStatus {
				d.t.Fatalf("REPORT: %d %s", st, b)
			}
			return b
		}
		a.state = func() string { return report(urls[0]) + report(urls[1]) }
		a.retitle = func() {
			if st, b := dav(d.t, "PUT", urls[0]+"meeting.ics", strings.Replace(event, "SUMMARY:Meeting", "SUMMARY:Renamed", 1),
				map[string]string{"Content-Type": "text/calendar"}); st/100 != 2 {
				d.t.Fatalf("PUT: %d %s", st, b)
			}
		}
		a.repeat = func() {
			if st, b := dav(d.t, "PUT", urls[0]+"meeting.ics", strings.Replace(event, "END:VEVENT", "RRULE:FREQ=WEEKLY;COUNT=3\r\nEND:VEVENT", 1),
				map[string]string{"Content-Type": "text/calendar"}); st/100 != 2 {
				d.t.Fatalf("PUT: %d %s", st, b)
			}
		}
		a.drop = func(calendar int) {
			for _, m := range regexp.MustCompile(`>([^<>]+\.ics)<`).FindAllStringSubmatch(report(urls[calendar]), -1) {
				u, err := url.Parse(urls[calendar])
				if err != nil {
					d.t.Fatal(err)
				}
				u.Path, u.RawPath = "", ""
				if st, b := dav(d.t, "DELETE", u.String()+m[1], "", nil); st/100 != 2 {
					d.t.Fatalf("DELETE: %d %s", st, b)
				}
			}
		}
		a.events = func() [2]int {
			return [2]int{strings.Count(report(urls[0]), "BEGIN:VEVENT"), strings.Count(report(urls[1]), "BEGIN:VEVENT")}
		}
		return names
	},
}

func newAgency(t *testing.T, provider string, configure ...func(*gcfg.Config)) *agency {
	t.Helper()
	if provider == "CalDAV" {
		caldavURL(t)
	}
	a := &agency{desk: newDesk(t, configure...)}
	a.open(providers[provider](a))
	return a
}

// open finds the calendars with these names, the first with the event, and
// reads them.
func (a *agency) open(names [2]string) {
	a.t.Helper()
	a.names = names
	var list struct{ Items []calendarDoc }
	a.admin.Want(http.StatusOK, "GET", "/api/v1/calendars", nil, &list)
	for i, name := range names {
		for _, c := range list.Items {
			if strings.Contains(c.ProviderID, name) {
				a.calendars[i], a.aliases[i] = c.ID, c.Alias
			}
		}
		a.policy(i, "auto_approve")
		a.sync(i)
	}
	if err := a.Store.Read().QueryRowContext(a.t.Context(), `SELECT id FROM calendar_events WHERE calendar_id = ?`, a.calendars[0]).Scan(&a.event); err != nil {
		a.t.Fatal(err)
	}
}

// policy sets the policy of a calendar, which allows every change.
func (a *agency) policy(calendar int, policy string) {
	a.t.Helper()
	a.configure(a.calendars[calendar], map[string]any{"policy": policy, "sync_enabled": true, "restrictions": map[string]any{
		"allow_create": true, "allow_update": true, "allow_delete": true, "allow_attendee_changes": true, "allow_series_changes": true,
		"allow_invitations": true, "allow_responses": true, "allow_move_out": true, "own_events_only": false, "approve_destructive": false,
		"conflicts": "warn", "hidden_fields": []string{}}})
}

// agent is an MCP client that may write to both calendars.
type agent struct {
	id, token string
}

func (a *agency) agent() agent {
	a.t.Helper()
	var made struct {
		Client createdItem `json:"client"`
		Token  string      `json:"token"`
	}
	a.callers++
	a.admin.Want(http.StatusCreated, "POST", "/api/v1/mcp-clients", map[string]any{"name": fmt.Sprintf("agent%d", a.callers), "enabled": true}, &made)
	p := "/api/v1/mcp-clients/" + made.Client.ID
	a.admin.Want(http.StatusOK, "PUT", p+"/grants", map[string]any{"grants": []map[string]string{
		{"calendar": a.calendars[0], "access": "write"}, {"calendar": a.calendars[1], "access": "write"}}}, nil, a.etag(p))
	// The first use of a token is a write of its own.
	a.WithToken(made.Token).Want(http.StatusOK, "GET", "/agent/v1/calendars", nil, nil)
	return agent{made.Client.ID, made.Token}
}

// agentCall is a tool, called through /agent/v1 or /mcp.
type agentCall struct {
	tool, method, path string
	// args are the arguments of the tool; ref is in the path of /agent/v1.
	args map[string]any
}

// calls are the changes a client can ask for, by operation.
func (a *agency) call(op string) agentCall {
	event := "/agent/v1/events/" + a.event
	switch op {
	case "create":
		return agentCall{"create_event", "POST", "/agent/v1/events", agentEvent(a.aliases[0])}
	case "update":
		return agentCall{"update_event", "PATCH", event, map[string]any{"ref": a.event, "changes": map[string]any{"title": "Renamed"}}}
	case "delete":
		return agentCall{"delete_event", "POST", event + "/delete", map[string]any{"ref": a.event}}
	case "respond":
		return agentCall{"respond_to_event", "POST", event + "/respond", map[string]any{"ref": a.event, "response": "accepted"}}
	case "move":
		return agentCall{"move_event", "POST", event + "/move", map[string]any{"ref": a.event, "calendar": a.aliases[1]}}
	}
	a.t.Fatalf("operation %q", op)
	return agentCall{}
}

// http calls the agent API.
func (a *agency) http(by agent, c agentCall) response {
	args := maps.Clone(c.args)
	delete(args, "ref")
	return send(a.t.Context(), a.WithToken(by.token), request{c.method, c.path, args, nil})
}

// mcp calls the tool at the MCP endpoint. A failed call has the status 0.
func (a *agency) mcp(by agent, c agentCall) response {
	body := maps.Clone(c.args)
	delete(body, "ref")
	args := map[string]any{"body": body}
	if ref, ok := c.args["ref"]; ok {
		args["ref"] = ref
	}
	b, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": map[string]any{"name": c.tool, "arguments": args}})
	req, err := http.NewRequestWithContext(a.t.Context(), http.MethodPost, a.URL+"/mcp", bytes.NewReader(b))
	if err != nil {
		return response{body: err.Error()}
	}
	req.Header = http.Header{"Content-Type": {"application/json"}, "Accept": {"application/json, text/event-stream"},
		"Mcp-Protocol-Version": {"2025-06-18"}, "Authorization": {"Bearer " + by.token}}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return response{body: err.Error()}
	}
	defer func() { _ = res.Body.Close() }()
	var out struct {
		Result struct {
			IsError bool            `json:"isError"`
			Content json.RawMessage `json:"content"`
			Result  json.RawMessage `json:"structuredContent"`
		} `json:"result"`
	}
	if err := json.NewDecoder(res.Body).Decode(&out); err != nil {
		return response{body: err.Error()}
	}
	if out.Result.IsError || res.StatusCode != http.StatusOK {
		return response{body: string(out.Result.Content)}
	}
	return response{http.StatusOK, string(out.Result.Result)}
}

func (r response) change(t *testing.T) (c change) {
	t.Helper()
	if err := json.Unmarshal([]byte(r.body), &c); err != nil {
		t.Fatalf("%v in %d %s", err, r.status, r.body)
	}
	return c
}

// The writes of an agent's change: the count of its calls, the proposal, and
// the start of the write to the provider.
const (
	storesProposal = 2
	startsWriting  = 3
)

// beforeWrite runs do and, in the transaction right before its nth write,
// change. It holds the writer from the start: whenever it lets a write of the
// request through, it already waits to go next.
func (a *agency) beforeWrite(n int, do func() response, change func(*sqlitedb.Tx) error) response {
	a.t.Helper()
	ctx, answered := a.t.Context(), make(chan response, 1)
	// Every write but the first hold waits for the writer once.
	base := a.Store.Write().Stats().WaitCount
	waited := func(want int) error {
		for deadline := time.Now().Add(20 * time.Second); a.Store.Write().Stats().WaitCount-base < int64(want); time.Sleep(time.Millisecond) {
			if len(answered) > 0 {
				r := <-answered
				answered <- r
				return fmt.Errorf("answered before write %d: %d %s", n, r.status, r.body)
			}
			if time.Now().After(deadline) {
				return fmt.Errorf("the request does not reach write %d", n)
			}
		}
		return nil
	}
	// The writes of the request before the nth: a counted call, a stored approval.
	stored := func(tx *sqlitedb.Tx) (count int, err error) {
		err = tx.QueryRowContext(ctx, `SELECT (SELECT coalesce(sum(request_count), 0) FROM mcp_clients) + (SELECT count(*) FROM proposals WHERE status = 'approved')`).Scan(&count)
		return count, err
	}
	before, finished := 0, make(chan error, 1)
	var hold func(holds int)
	hold = func(holds int) {
		last := false
		err := a.Store.DB.Tx(ctx, "test.hold", func(tx *sqlitedb.Tx) error {
			done, err := stored(tx)
			if err != nil {
				return err
			}
			if holds == 0 {
				before = done
				go func() { answered <- do() }()
			}
			done -= before
			if err := waited(holds + done + 1); err != nil {
				return err
			}
			if last = done == n-1; last {
				return change(tx)
			}
			go hold(holds + 1)
			return waited(holds + done + 2)
		})
		if err != nil || last {
			finished <- err
		}
	}
	go hold(0)
	if err := <-finished; err != nil {
		a.t.Fatal(err)
	}
	return <-answered
}

// clientLoss takes access away from an MCP client, as stored. args are the
// client's ID and, when the query is about one, the calendar's.
type clientLoss struct {
	name     string
	query    string
	calendar bool
	// status is 0 when the change waits for approval instead of being refused.
	status int
	reason string
}

var clientLosses = []clientLoss{
	{"client disabled", `UPDATE mcp_clients SET enabled = 0 WHERE id = ?1`, false, 401, "client_disabled"},
	{"client expired", `UPDATE mcp_clients SET expires_at = 1 WHERE id = ?1`, false, 401, "client_expired"},
	{"client deleted", `DELETE FROM mcp_clients WHERE id = ?1`, false, 401, "client_deleted"},
	{"tool removed", `UPDATE mcp_clients SET tools = '["list_calendars"]' WHERE id = ?1`, false, 403, "tool_not_allowed"},
	{"token revoked", `UPDATE mcp_auth_tokens SET revoked_at = 1 WHERE owner_id = ?1`, false, 401, "token_ended"},
	{"token expired", `UPDATE mcp_auth_tokens SET expires_at = 1 WHERE owner_id = ?1`, false, 401, "token_ended"},
	{"grant removed", `DELETE FROM mcp_grants WHERE client_id = ?1 AND calendar_id = ?2`, true, 404, "calendar_access"},
	{"grant lowered to read", `UPDATE mcp_grants SET access = 'read' WHERE client_id = ?1 AND calendar_id = ?2`, true, 403, "calendar_access"},
	{"grant lowered to propose", `UPDATE mcp_grants SET access = 'propose' WHERE client_id = ?1 AND calendar_id = ?2`, true, 0, "calendar_access"},
	{"calendar hidden", `UPDATE calendars SET policy = 'hidden' WHERE ?1 <> '' AND id = ?2`, true, 404, "calendar_access"},
	{"calendar read-only", `UPDATE calendars SET policy = 'read_only' WHERE ?1 <> '' AND id = ?2`, true, 403, "calendar_access"},
	{"calendar requires approval", `UPDATE calendars SET policy = 'approval_required' WHERE ?1 <> '' AND id = ?2`, true, 0, "calendar_access"},
	{"calendar refuses the operation", `UPDATE calendars SET restrictions = json_set(restrictions, '$.allow_create', json('false'), '$.allow_update', json('false'),
		'$.allow_delete', json('false'), '$.allow_responses', json('false')) WHERE ?1 <> '' AND id = ?2`, true, 403, "calendar_access"},
}

func (l clientLoss) apply(ctx context.Context, tx *sqlitedb.Tx, client, calendar string) error {
	args := []any{client}
	if l.calendar {
		args = append(args, calendar)
	}
	_, err := tx.ExecContext(ctx, l.query, args...)
	return err
}

// eachLoss runs do for every loss, for a move with each of its calendars, and
// gives the calendars their policy back.
func (a *agency) eachLoss(losses []clientLoss, op string, do func(name string, l clientLoss, calendar string)) {
	a.t.Helper()
	for _, l := range losses {
		for i, name := range []string{"", ", destination"} {
			if i == 1 && (op != "move" || !l.calendar) {
				continue
			}
			do(l.name+name, l, a.calendars[i])
			if l.calendar {
				a.policy(i, "auto_approve")
			}
		}
	}
}

func (a *agency) count(table string) (n int) {
	a.t.Helper()
	if err := a.Store.Read().QueryRowContext(a.t.Context(), `SELECT count(*) FROM `+table).Scan(&n); err != nil {
		a.t.Fatal(err)
	}
	return n
}

// proposal is a proposal as the administrator sees it.
type proposalDoc struct {
	Status    string `json:"status"`
	DecidedBy string `json:"decided_by"`
	LastError string `json:"last_error"`
	// SendUpdates is who the proposal says is e-mailed.
	SendUpdates string `json:"send_updates"`
}

func (a *agency) stored(id string) (p proposalDoc) {
	a.t.Helper()
	a.admin.Want(http.StatusOK, "GET", "/api/v1/proposals/"+id, nil, &p)
	return p
}

var agentOperations = []string{"create", "update", "delete", "respond", "move"}

// A change of an MCP client is stored only while the client and its token work,
// the client may use the tool, and its access to every calendar involved allows
// the change at the moment of writing. Otherwise it is refused and audited, or
// waits for approval when that is what the access asks for, and the provider
// sees nothing. It is the same through both endpoints.
func TestAgentChangesNeedAccessAtTheWrite(t *testing.T) {
	for provider := range providers {
		for _, op := range agentOperations {
			t.Run(provider+"/"+op, func(t *testing.T) {
				a := newAgency(t, provider)
				call := a.call(op)
				call.args["idempotency_key"] = "once"
				for endpoint, do := range map[string]func(agent, agentCall) response{"/agent/v1": a.http, "/mcp": a.mcp} {
					a.eachLoss(clientLosses, op, func(name string, l clientLoss, calendar string) {
						name = endpoint + ", " + name
						by, state, proposals, keys, audited := a.agent(), a.state(), a.count("proposals"), a.count("idempotency_records"), len(a.refusals())
						got := a.beforeWrite(storesProposal, func() response { return do(by, call) }, func(tx *sqlitedb.Tx) error { return l.apply(t.Context(), tx, by.id, calendar) })
						if now := a.state(); now != state {
							t.Errorf("%s: the provider holds\n%s\nand held\n%s", name, now, state)
						}
						if l.status == 0 {
							if c := got.change(t); c.Outcome != "pending_approval" || a.stored(c.Proposal.ID).Status != "pending" || len(a.refusals()) != audited {
								t.Errorf("%s: %+v", name, c)
							}
							return
						}
						if want := map[string]int{"/agent/v1": l.status}[endpoint]; got.status != want {
							t.Errorf("%s: got %d, want %d: %s", name, got.status, want, got.body)
						}
						if a.count("proposals") != proposals || a.count("idempotency_records") != keys {
							t.Errorf("%s: the refused change is stored", name)
						}
						refused := a.refusals()
						if len(refused) != audited+1 || refused[0].Event.Reason != l.reason || refused[0].Event.Outcome != audit.OutcomeDenied ||
							refused[0].Event.Actor.ID != by.id || refused[0].Event.Details["tool"] != call.tool {
							t.Errorf("%s: audit entries: %+v", name, refused)
						}
					})
				}

				by, state := a.agent(), a.state()
				got := a.beforeWrite(startsWriting, func() response { return a.http(by, call) }, func(*sqlitedb.Tx) error { return nil })
				if c := got.change(t); c.Outcome != "applied" || a.state() == state {
					t.Errorf("with access: %+v", c)
				}
			})
		}
	}
}

// A repeated idempotency key returns the first proposal, also when the first
// request is stored while the second is on its way and access is lowered then.
func TestRepeatedKeyReturnsTheFirstProposal(t *testing.T) {
	a := newAgency(t, "Google")
	by, call := a.agent(), a.call("create")
	call.args["idempotency_key"] = "other"
	first := a.http(by, call).change(t)
	call.args["idempotency_key"] = "same"
	state := a.state()
	second := a.beforeWrite(storesProposal, func() response { return a.http(by, call) }, func(tx *sqlitedb.Tx) error {
		_, err := tx.ExecContext(t.Context(), `UPDATE idempotency_records SET key = 'same'; DELETE FROM mcp_grants`)
		return err
	}).change(t)
	if first.Outcome != "applied" || second.Proposal.ID != first.Proposal.ID || a.state() != state {
		t.Errorf("first %+v, second %+v", first, second)
	}
}

// A change the policy approved is written only while the client and its token
// work, it may use the tool and the policy would approve it, as stored right before the provider is
// asked. Otherwise it ends withdrawn, with the reason on record.
func TestPolicyApprovalEndsWithTheAccess(t *testing.T) {
	for provider := range providers {
		for _, op := range []string{"create", "move"} {
			t.Run(provider+"/"+op, func(t *testing.T) {
				a := newAgency(t, provider)
				var me struct {
					User createdItem `json:"user"`
				}
				a.admin.Want(http.StatusOK, "GET", "/api/v1/auth/me", nil, &me)
				check := func(name, reason string, by agent, lose func(tx *sqlitedb.Tx) error) {
					state := a.state()
					c := a.beforeWrite(startsWriting, func() response { return a.http(by, a.call(op)) }, lose).change(t)
					p := a.stored(c.Proposal.ID)
					if c.Outcome != "withdrawn" || p.Status != "withdrawn" || p.DecidedBy != "policy:auto_approve" ||
						!strings.HasSuffix(p.LastError, "; nothing changed") || !strings.Contains(c.Message, p.LastError) {
						t.Errorf("%s: answer %+v, stored %+v", name, c, p)
					}
					if a.state() != state {
						t.Errorf("%s: the change reached the provider", name)
					}
					entries, err := a.Store.Chain.Query(t.Context(), auditchain.Filter{Action: "proposal.withdrawn", Newest: true})
					if err != nil || len(entries) == 0 || entries[0].Event.Target.ID != c.Proposal.ID || entries[0].Event.Reason != reason {
						t.Errorf("%s: audit entries %+v, %v", name, entries, err)
					}
				}
				a.eachLoss(clientLosses, op, func(name string, l clientLoss, calendar string) {
					by := a.agent()
					check(name, l.reason, by, func(tx *sqlitedb.Tx) error { return l.apply(t.Context(), tx, by.id, calendar) })
				})
				check("creator disabled", "client_disabled", a.agent(), func(tx *sqlitedb.Tx) error {
					return a.Clients.DisableCreatedTx(t.Context(), tx, me.User.ID, "account_disabled")
				})
			})
		}
	}
}

// A change a person approved is written, whatever happens to the client.
func TestPersonsApprovalOutlivesTheAccess(t *testing.T) {
	for provider := range providers {
		t.Run(provider, func(t *testing.T) {
			a := newAgency(t, provider)
			a.eachLoss(clientLosses, "create", func(name string, l clientLoss, calendar string) {
				a.policy(0, "approval_required")
				by := a.agent()
				asked := a.http(by, a.call("create")).change(t)
				if asked.Outcome != "pending_approval" {
					t.Fatalf("%s: %+v", name, asked)
				}
				state, p := a.state(), "/api/v1/proposals/"+asked.Proposal.ID
				approve := request{"POST", p + "/approve", map[string]any{}, a.etag(p)}
				got := a.beforeWrite(2, func() response { return send(t.Context(), a.admin, approve) }, func(tx *sqlitedb.Tx) error { return l.apply(t.Context(), tx, by.id, calendar) })
				if stored := a.stored(asked.Proposal.ID); got.status != http.StatusOK || stored.Status != "applied" || a.state() == state {
					t.Errorf("%s: %d %s, stored %+v", name, got.status, got.body, stored)
				}
			})
		})
	}
}

// settle lets the background work finish a proposal whose outcome is unknown.
func (a *agency) settle(id string) proposalDoc {
	a.t.Helper()
	if _, err := a.Store.Write().ExecContext(a.t.Context(), `UPDATE proposals SET updated_at = 1 WHERE id = ?`, id); err != nil {
		a.t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(a.t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = a.Proposals.Run(ctx)
	}()
	defer func() {
		cancel()
		<-done
	}()
	for range 500 {
		if p := a.stored(id); p.Status != "applying" && p.Status != "approved" {
			return p
		}
		time.Sleep(10 * time.Millisecond)
	}
	a.t.Fatalf("not settled: %+v", a.stored(id))
	return proposalDoc{}
}

func (a *agency) disable(by agent) {
	a.t.Helper()
	if _, err := a.Store.Write().ExecContext(a.t.Context(), `UPDATE mcp_clients SET enabled = 0 WHERE id = ?`, by.id); err != nil {
		a.t.Fatal(err)
	}
}

// A change the provider has no trace of is written again while the client
// works.
func TestUnknownOutcomeIsWrittenAgain(t *testing.T) {
	for _, op := range agentOperations {
		t.Run(op, func(t *testing.T) {
			a := newAgency(t, "Google")
			g, call := a.google.events, a.call(op)
			g.set(func() {
				g.lose = map[string]string{"create": http.MethodPost, "update": http.MethodPatch, "respond": http.MethodPatch}[op]
				if g.lose == "" {
					g.lose = http.MethodDelete
				}
			})
			c := a.http(a.agent(), call).change(t)
			if c.Outcome != "applying" {
				t.Fatalf("%+v", c)
			}
			g.set(func() { g.lose = "" })
			if p := a.settle(c.Proposal.ID); p.Status != "applied" {
				t.Errorf("%+v", p)
			}
		})
	}
}

// When the provider's answer is lost and the client is turned off, Chronicle
// finds out what happened and starts no other write.
func TestUnknownOutcomeOfADisabledClient(t *testing.T) {
	for _, tc := range []struct {
		name, op, lose string
		made           bool
		status, reason string
		first, second  int
	}{
		{"created", "create", http.MethodPost, true, "applied", "", 2, 0},
		{"not created", "create", http.MethodPost, false, "failed", "the MCP client is turned off; the event may be in ", 1, 0},
		{"copied, original not deleted", "move", http.MethodDelete, false, "failed", "", 1, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := newAgency(t, "Google")
			g, by := a.google.events, a.agent()
			g.set(func() { g.lose, g.made = tc.lose, tc.made })
			c := a.http(by, a.call(tc.op)).change(t)
			if c.Outcome != "applying" {
				t.Fatalf("%+v", c)
			}
			a.disable(by)
			var writes int
			g.set(func() { g.lose, writes = "", g.writes })

			p := a.settle(c.Proposal.ID)
			reason := tc.reason
			if tc.op == "move" {
				reason = "the MCP client is turned off; " + a.inBoth()
			}
			if tc.name == "not created" {
				reason += a.aliases[0]
			}
			if p.Status != tc.status || p.LastError != reason {
				t.Errorf("stored %+v, want %s %q", p, tc.status, reason)
			}
			g.set(func() {
				if g.writes != writes || len(g.calendars[firstGoogle]) != tc.first || len(g.calendars[secondGoogle]) != tc.second {
					t.Errorf("%d writes after %d; calendars %+v", g.writes, writes, g.calendars)
				}
			})
		})
	}
}

// A person who retries a change the policy approved approves it.
func TestRetryIsAPersonsApproval(t *testing.T) {
	a := newAgency(t, "Google")
	g, by := a.google.events, a.agent()
	g.set(func() { g.refuse = true })
	c := a.http(by, a.call("create")).change(t)
	if c.Outcome != "failed" {
		t.Fatalf("%+v", c)
	}
	g.set(func() { g.refuse = false })
	a.disable(by)
	a.admin.Want(http.StatusOK, "POST", "/api/v1/proposals/"+c.Proposal.ID+"/retry", nil, nil)
	if p := a.stored(c.Proposal.ID); p.Status != "applied" || p.DecidedBy != "user:admin" {
		t.Errorf("%+v", p)
	}
}

// Withdrawing needs a working client and a proposal that is pending at the
// moment of writing.
func TestWithdrawAtTheWrite(t *testing.T) {
	a := newAgency(t, "Google")
	a.policy(0, "approval_required")
	for _, tc := range []struct {
		name, query, proposal string
		status                int
	}{
		{"client disabled", `UPDATE mcp_clients SET enabled = 0`, "pending", http.StatusUnauthorized},
		{"tool removed", `UPDATE mcp_clients SET tools = '["list_calendars"]'`, "pending", http.StatusForbidden},
		{"approved meanwhile", `UPDATE proposals SET status = 'approved', version = version + 1 WHERE status = 'pending'`, "approved", http.StatusConflict},
		{"with access", `SELECT 1`, "withdrawn", http.StatusOK},
	} {
		by := a.agent()
		id := a.http(by, a.call("create")).change(t).Proposal.ID
		withdraw := agentCall{"withdraw_proposal", "POST", "/agent/v1/proposals/" + id + "/withdraw", nil}
		got := a.beforeWrite(2, func() response { return a.http(by, withdraw) }, func(tx *sqlitedb.Tx) error {
			_, err := tx.ExecContext(t.Context(), tc.query)
			return err
		})
		if p := a.stored(id); got.status != tc.status || p.Status != tc.proposal {
			t.Errorf("%s: %d %s, stored %+v", tc.name, got.status, got.body, p)
		}
	}
}

// lostMove asks for a move of a new client while the answer to one step is lost.
func (a *agency) lostMove(step string, made bool) (agent, string) {
	a.t.Helper()
	a.wire.set(func() { a.wire.lose, a.wire.made = step, made })
	by := a.agent()
	c := a.http(by, a.call("move")).change(a.t)
	if c.Outcome != "applying" {
		a.t.Fatalf("%+v", c)
	}
	a.wire.set(func() { a.wire.lose = "" })
	return by, c.Proposal.ID
}

func (a *agency) writes() (n int) {
	a.wire.set(func() { n = a.wire.writes })
	return n
}

func (a *agency) sync(calendar int) {
	a.t.Helper()
	if err := a.Syncer.Calendar(a.t.Context(), a.calendars[calendar]); err != nil {
		a.t.Fatal(err)
	}
}

// A move whose original is deleted is applied, whether or not the answer
// arrives, the client still works or the calendar has been synchronized since.
func TestMoveWithAnUnansweredDeleteIsApplied(t *testing.T) {
	for provider := range providers {
		for _, tc := range []struct {
			name                    string
			disabled, synced, keeps bool
		}{
			{name: "client on"},
			{name: "client off", disabled: true},
			{name: "client on, source synced", synced: true},
			{name: "client off, source synced", disabled: true, synced: true},
			{name: "client off, cancelled at Google", disabled: true, keeps: true},
		} {
			if tc.keeps && provider != "Google" {
				continue
			}
			t.Run(provider+"/"+tc.name, func(t *testing.T) {
				a := newAgency(t, provider)
				if tc.keeps {
					a.google.events.keeps = true
				}
				by, id := a.lostMove(http.MethodDelete, true)
				if tc.disabled {
					a.disable(by)
				}
				if tc.synced {
					a.sync(0)
				}
				writes := a.writes()
				if p := a.settle(id); p.Status != "applied" || p.LastError != "" {
					t.Errorf("%+v", p)
				}
				if got := a.events(); got != [2]int{0, 1} || a.writes() != writes {
					t.Errorf("events %v, %d writes after %d", got, a.writes(), writes)
				}
				a.sync(0)
				a.sync(1)
				var stored int
				if err := a.Store.Read().QueryRowContext(t.Context(), `SELECT count(*) FROM calendar_events WHERE calendar_id = ?`, a.calendars[0]).Scan(&stored); err != nil || stored != 0 {
					t.Errorf("%d originals stored, %v", stored, err)
				}
			})
		}
	}
}

// A move stopped with the copy made says that the event is in both calendars,
// also when a sync has stored the copy. Without asking the providers, it names
// both calendars and suggests no deletion.
func TestStoppedHalfDoneMove(t *testing.T) {
	for provider := range providers {
		for _, tc := range []struct {
			name, lose   string
			made         bool
			synced, left bool
		}{
			{name: "original not deleted", lose: http.MethodDelete},
			{name: "copy unanswered and synced", lose: "copy", made: true, synced: true},
			{name: "left approved", lose: http.MethodDelete, left: true},
		} {
			t.Run(provider+"/"+tc.name, func(t *testing.T) {
				a := newAgency(t, provider)
				lose := tc.lose
				if lose == "copy" {
					lose = a.post
				}
				by, id := a.lostMove(lose, tc.made)
				a.disable(by)
				if tc.synced {
					a.sync(1)
				}
				want := "the MCP client is turned off; " + a.inBoth()
				if tc.left {
					// As after a restart between the retry and its write.
					if _, err := a.Store.Write().ExecContext(t.Context(), `UPDATE proposals SET status = 'approved' WHERE id = ?`, id); err != nil {
						t.Fatal(err)
					}
					want = "the MCP client is turned off; " + a.mayBeInBoth()
				}
				writes := a.writes()
				if p := a.settle(id); p.Status != "failed" || p.LastError != want {
					t.Errorf("stored %+v, want %q", p, want)
				}
				if got := a.events(); got != [2]int{1, 1} || a.writes() != writes {
					t.Errorf("events %v, %d writes after %d", got, a.writes(), writes)
				}
			})
		}
	}
}

// A copy deleted at Google, which keeps its ID taken, is not a copy: the move
// ends and the original stays.
func TestMoveKeepsTheOriginalWhenTheCopyIsDeleted(t *testing.T) {
	for name, tc := range map[string]struct {
		disabled     bool
		status, says string
	}{"client on": {status: "stale", says: "the event is still in "}, "client off": {true, "failed", "the event may be in both calendars"}} {
		t.Run(name, func(t *testing.T) {
			a := newAgency(t, "Google")
			g := a.google.events
			by, id := a.lostMove(a.post, true)
			g.set(func() {
				for _, e := range g.calendars[secondGoogle] {
					e["status"] = "cancelled"
				}
			})
			if tc.disabled {
				a.disable(by)
			}
			if p := a.settle(id); p.Status != tc.status || !strings.Contains(p.LastError, tc.says) {
				t.Errorf("%+v", p)
			}
			if got := a.events(); got != [2]int{1, 0} {
				t.Errorf("events %v", got)
			}
		})
	}
}

// A proposal that finishes while the background work waits for its calendar
// stays as it finished, and nothing is written again.
func TestReconcilerLeavesAFinishedProposal(t *testing.T) {
	for provider := range providers {
		for _, tc := range []struct {
			name, op, status string
			refuse, disabled bool
			after            [2]int
		}{
			{name: "applied move", op: "move", status: "applied", after: [2]int{0, 1}},
			{name: "applied create", op: "create", status: "applied", after: [2]int{2, 0}},
			{name: "failed create", op: "create", status: "failed", refuse: true, after: [2]int{1, 0}},
			{name: "failed create, client off", op: "create", status: "failed", refuse: true, disabled: true, after: [2]int{1, 0}},
		} {
			t.Run(provider+"/"+tc.name, func(t *testing.T) {
				a := newAgency(t, provider)
				held, release := make(chan struct{}), make(chan struct{})
				a.wire.set(func() {
					a.wire.refuse, a.wire.held, a.wire.release = tc.refuse, held, release
					a.wire.hold = a.post
					if tc.op == "move" {
						a.wire.hold = http.MethodDelete
					}
				})
				by, answered := a.agent(), make(chan response, 1)
				go func() { answered <- a.http(by, a.call(tc.op)) }()
				<-held
				if tc.disabled {
					a.disable(by)
				}
				var id string
				if err := a.Store.Read().QueryRowContext(t.Context(), `SELECT id FROM proposals WHERE status = 'applying'`).Scan(&id); err != nil {
					t.Fatal(err)
				}
				if _, err := a.Store.Write().ExecContext(t.Context(), `UPDATE proposals SET updated_at = 1 WHERE id = ?`, id); err != nil {
					t.Fatal(err)
				}
				ctx, cancel := context.WithCancel(t.Context())
				done := make(chan struct{})
				go func() {
					defer close(done)
					_ = a.Proposals.Run(ctx)
				}()
				// Time for the background work to reach the calendar's lock, and
				// after the answer to do what it does.
				time.Sleep(300 * time.Millisecond)
				close(release)
				<-answered
				writes := a.writes()
				time.Sleep(500 * time.Millisecond)
				cancel()
				<-done
				if p := a.stored(id); p.Status != tc.status {
					t.Errorf("%+v", p)
				}
				if got := a.events(); got != tc.after || a.writes() != writes {
					t.Errorf("events %v, %d writes after %d", got, a.writes(), writes)
				}
				var applied int
				if err := a.Store.Read().QueryRowContext(t.Context(), `SELECT count(*) FROM proposal_history WHERE proposal_id = ? AND action = 'applied'`, id).Scan(&applied); err != nil {
					t.Fatal(err)
				}
				if want := map[string]int{"applied": 1}[tc.status]; applied != want {
					t.Errorf("recorded as applied %d times", applied)
				}
			})
		}
	}
}

// The texts that tell where the event of a move is.
func (a *agency) inBoth() string {
	return fmt.Sprintf("the event is in both calendars: the original in %s and an extra copy in %s; before you delete the copy, check that the original is still there", a.aliases[0], a.aliases[1])
}

func (a *agency) mayBeInBoth() string {
	return fmt.Sprintf("the event may be in both calendars: check %s and %s", a.aliases[0], a.aliases[1])
}

// A provider may carry out a request of a move and still answer with an error.
// The proposal ends by what the calendars hold.
func TestMoveAnsweredWithAnError(t *testing.T) {
	for provider := range providers {
		for _, tc := range []struct {
			name, step  string
			status      int
			made, blind bool
			// what the proposal ends as, with what in its reason, and how many
			// events are left in each calendar.
			want, says string
			events     [2]int
		}{
			{name: "delete made, 502", step: "delete", status: 502, made: true, want: "applied", events: [2]int{0, 1}},
			{name: "delete made, 504", step: "delete", status: 504, made: true, want: "applied", events: [2]int{0, 1}},
			{name: "delete made, 412", step: "delete", status: 412, made: true, want: "applied", events: [2]int{0, 1}},
			{name: "delete made, 404", step: "delete", status: 404, made: true, want: "applied", events: [2]int{0, 1}},
			// The delete can still finish.
			{name: "delete not made, 502", step: "delete", status: 502, want: "failed", says: "may", events: [2]int{1, 1}},
			{name: "delete not made, 503", step: "delete", status: 503, want: "failed", says: "may", events: [2]int{1, 1}},
			{name: "delete not made, 404", step: "delete", status: 404, want: "failed", says: "both", events: [2]int{1, 1}},
			{name: "delete not made, 412", step: "delete", status: 412, want: "stale", says: "both", events: [2]int{1, 1}},
			{name: "copy made, 502", step: "copy", status: 502, made: true, want: "failed", says: "both", events: [2]int{1, 1}},
			{name: "copy made, 504", step: "copy", status: 504, made: true, want: "failed", says: "both", events: [2]int{1, 1}},
			{name: "copy not made, 502", step: "copy", status: 502, want: "failed", events: [2]int{1, 0}},
			{name: "copy refused at the sign-in, no reads", step: "copy", status: 401, blind: true, want: "failed", events: [2]int{1, 0}},
			{name: "delete made, 502, no reads", step: "delete", status: 502, made: true, blind: true, want: "failed", says: "may", events: [2]int{0, 1}},
			{name: "copy made, 502, no reads", step: "copy", status: 502, made: true, blind: true, want: "failed", says: "may", events: [2]int{1, 1}},
		} {
			t.Run(provider+"/"+tc.name, func(t *testing.T) {
				a := newAgency(t, provider)
				step := http.MethodDelete
				if tc.step == "copy" {
					step = a.post
				}
				a.wire.set(func() { a.wire.lose, a.wire.status, a.wire.made, a.wire.blind = step, tc.status, tc.made, tc.blind })
				id := a.http(a.agent(), a.call("move")).change(t).Proposal.ID
				a.wire.set(func() { a.wire.lose, a.wire.down = "", false })
				p := a.stored(id)
				if p.Status != tc.want {
					t.Errorf("stored %+v, want %s", p, tc.want)
				}
				both, may := strings.Contains(p.LastError, a.inBoth()), strings.Contains(p.LastError, a.mayBeInBoth())
				if both != (tc.says == "both") || may != (tc.says == "may") || tc.says != "both" && strings.Contains(p.LastError, "delete the copy") {
					t.Errorf("reason %q", p.LastError)
				}
				if got := a.events(); got != tc.events {
					t.Errorf("events %v, want %v", got, tc.events)
				}
			})
		}
	}
}

// A half-done move that is not finished, because its original changed or its
// calendar takes no changes, names both calendars and the extra copy.
func TestHalfDoneMoveThatCannotBeFinished(t *testing.T) {
	for provider := range providers {
		for _, disabled := range []bool{false, true} {
			for _, tc := range []struct{ name, status, reason string }{
				{"original changed", "stale", "the event changed after the proposal was made"},
				{"read-only calendar", "failed", "Chronicle cannot write to this calendar"},
			} {
				t.Run(fmt.Sprintf("%s/%s, client off %t", provider, tc.name, disabled), func(t *testing.T) {
					a := newAgency(t, provider)
					by, id := a.lostMove(http.MethodDelete, false)
					if tc.name == "original changed" {
						a.retitle()
						a.sync(0)
					} else if _, err := a.Store.Write().ExecContext(t.Context(), `UPDATE calendars SET capabilities = json_set(capabilities, '$.write', json('false'))
						WHERE id = ?`, a.calendars[1]); err != nil {
						t.Fatal(err)
					}
					if disabled {
						a.disable(by)
					}
					writes := a.writes()
					if p := a.settle(id); p.Status != tc.status || p.LastError != tc.reason+"; "+a.inBoth() {
						t.Errorf("%+v", p)
					}
					if got := a.events(); got != [2]int{1, 1} || a.writes() != writes {
						t.Errorf("events %v, %d writes after %d", got, a.writes(), writes)
					}
				})
			}
		}
	}
}

// A person who retries a failed half-done move of a changed event is told that
// it may be in both calendars.
func TestRetryOfAHalfDoneMoveOfAChangedEvent(t *testing.T) {
	for provider := range providers {
		t.Run(provider, func(t *testing.T) {
			a := newAgency(t, provider)
			a.wire.set(func() { a.wire.lose, a.wire.status = http.MethodDelete, http.StatusBadGateway })
			id := a.http(a.agent(), a.call("move")).change(t).Proposal.ID
			a.wire.set(func() { a.wire.lose = "" })
			a.retitle()
			a.sync(0)
			a.admin.Want(http.StatusOK, "POST", "/api/v1/proposals/"+id+"/retry", nil, nil)
			if p := a.stored(id); p.Status != "stale" || p.LastError != "the event changed after the proposal was made; "+a.mayBeInBoth() {
				t.Errorf("%+v", p)
			}
		})
	}
}

// A move whose original and copy are both gone writes nothing and says so.
func TestMoveWithTheEventInNeitherCalendar(t *testing.T) {
	for provider := range providers {
		for _, tc := range []struct{ disabled, synced bool }{{}, {disabled: true}, {synced: true}, {true, true}} {
			t.Run(fmt.Sprintf("%s/client off %t, synced %t", provider, tc.disabled, tc.synced), func(t *testing.T) {
				a := newAgency(t, provider)
				by, id := a.lostMove(http.MethodDelete, true)
				a.drop(1)
				if tc.synced {
					a.sync(0)
					a.sync(1)
				}
				if tc.disabled {
					a.disable(by)
				}
				writes := a.writes()
				want := fmt.Sprintf("the event is in neither calendar: not in %s and not in %s", a.aliases[0], a.aliases[1])
				if p := a.settle(id); p.Status != "stale" || p.LastError != want {
					t.Errorf("stored %+v, want %q", p, want)
				}
				if got := a.events(); got != [2]int{} || a.writes() != writes {
					t.Errorf("events %v, %d writes after %d", got, a.writes(), writes)
				}
			})
		}
	}
}

// The history of a move that is written again says what the calendars held.
func TestHistoryOfAMoveWrittenAgain(t *testing.T) {
	for _, tc := range []struct {
		name, step, reason string
	}{
		{"no copy", "copy", "the target calendar has no copy"},
		{"copy made", "delete", "the copy is made and the original is still there"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := newAgency(t, "Google")
			step := http.MethodDelete
			if tc.step == "copy" {
				step = a.post
			}
			_, id := a.lostMove(step, false)
			if p := a.settle(id); p.Status != "applied" {
				t.Fatalf("%+v", p)
			}
			var details string
			if err := a.Store.Read().QueryRowContext(t.Context(), `SELECT details FROM proposal_history WHERE proposal_id = ? AND action = 'retrying'`, id).Scan(&details); err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(details, tc.reason) {
				t.Errorf("history says %s", details)
			}
		})
	}
}

// hide makes the provider answer 404 for everything in the calendars, reveal
// ends that.
func (a *agency) hide(calendars ...int) {
	a.wire.set(func() {
		for _, c := range calendars {
			a.wire.hidden = append(a.wire.hidden, a.names[c])
		}
	})
}

func (a *agency) reveal() {
	a.wire.set(func() { a.wire.hidden, a.wire.hides, a.wire.lose, a.wire.status, a.wire.made = nil, nil, "", 0, false })
}

// originals counts the stored events of the source calendar.
func (a *agency) originals() (n int) {
	a.t.Helper()
	if err := a.Store.Read().QueryRowContext(a.t.Context(), `SELECT count(*) FROM calendar_events WHERE calendar_id = ?`, a.calendars[0]).Scan(&n); err != nil {
		a.t.Fatal(err)
	}
	return n
}

// retryMoves has a person retry a move once the calendars can be read: the event
// is in the target calendar alone then, at the provider and as stored.
func (a *agency) retryMoves(id string) {
	a.t.Helper()
	a.admin.Want(http.StatusOK, "POST", "/api/v1/proposals/"+id+"/retry", nil, nil)
	if p := a.stored(id); p.Status != "applied" || p.LastError != "" {
		a.t.Errorf("retried: %+v", p)
	}
	if got := a.events(); got != [2]int{0, 1} {
		a.t.Errorf("events after the retry %v", got)
	}
	a.sync(0)
	a.sync(1)
	if n := a.originals(); n != 0 {
		a.t.Errorf("%d originals stored after the retry", n)
	}
}

// unreadable are the calendars that a move finds out of reach.
var unreadable = map[string][]int{"source": {0}, "target": {1}, "source and target": {0, 1}}

// A calendar that cannot be read answers 404 for its events too, which proves
// nothing: the move fails, says that the event may be in both calendars, keeps
// what is stored, and can be retried without making a second copy.
func TestFailedMoveWithAnUnreadableCalendar(t *testing.T) {
	for provider := range providers {
		for hidden, calendars := range unreadable {
			for _, tc := range []struct {
				name, step string
				status     int
				made       bool
				events     [2]int
			}{
				{"original only", "copy", 502, false, [2]int{1, 0}},
				{"both", "delete", 502, false, [2]int{1, 1}},
				{"both, delete answered 404", "delete", 404, false, [2]int{1, 1}},
				{"both, delete answered 412", "delete", 412, false, [2]int{1, 1}},
				{"copy only", "delete", 502, true, [2]int{0, 1}},
				{"copy only, delete answered 404", "delete", 404, true, [2]int{0, 1}},
			} {
				if hidden != "source" && tc.step == "delete" && tc.status != 502 {
					continue // the answers to the delete differ by what the source says
				}
				t.Run(provider+"/"+hidden+"/"+tc.name, func(t *testing.T) {
					a := newAgency(t, provider)
					a.wire.set(func() {
						a.wire.lose, a.wire.status, a.wire.made = http.MethodDelete, tc.status, tc.made
						if tc.step == "copy" {
							a.wire.lose = a.post
						}
						for _, c := range calendars {
							a.wire.hides = append(a.wire.hides, a.names[c])
						}
					})
					id := a.http(a.agent(), a.call("move")).change(t).Proposal.ID
					if p := a.stored(id); p.Status != "failed" || !strings.HasSuffix(p.LastError, "; "+a.mayBeInBoth()) {
						t.Errorf("%+v", p)
					}
					if n := a.originals(); n != 1 {
						t.Errorf("%d originals stored", n)
					}
					// Retried while the calendar is still out of reach.
					a.admin.Want(http.StatusOK, "POST", "/api/v1/proposals/"+id+"/retry", nil, nil)
					if p := a.stored(id); p.Status != "failed" || !strings.HasSuffix(p.LastError, "; "+a.mayBeInBoth()) {
						t.Errorf("retried: %+v", p)
					}
					if n := a.originals(); n != 1 {
						t.Errorf("%d originals stored after the retry", n)
					}
					a.reveal()
					if got := a.events(); got != tc.events {
						t.Errorf("events %v, want %v", got, tc.events)
					}
					a.retryMoves(id)
				})
			}
		}
	}
}

// While a calendar of an unfinished move cannot be read, the move stays
// applying and nothing is written. After an hour it ends as failed, whether or
// not the client works, and a person can retry it. When the calendar can be read
// before that, the move goes on.
func TestUnfinishedMoveWithAnUnreadableCalendar(t *testing.T) {
	for provider := range providers {
		for hidden, calendars := range unreadable {
			for _, disabled := range []bool{false, true} {
				for _, tc := range []struct {
					name, step string
					made       bool
				}{{"original only", "copy", false}, {"both", "delete", false}, {"copy only", "delete", true}} {
					t.Run(fmt.Sprintf("%s/%s/%s, client off %t", provider, hidden, tc.name, disabled), func(t *testing.T) {
						a := newAgency(t, provider)
						step := http.MethodDelete
						if tc.step == "copy" {
							step = a.post
						}
						by, id := a.lostMove(step, tc.made)
						if disabled {
							a.disable(by)
						}
						writes, events := a.writes(), a.events()
						a.hide(calendars...)
						a.look(id)
						if p := a.stored(id); p.Status != "applying" {
							t.Fatalf("%+v", p)
						}
						if _, err := a.Store.Write().ExecContext(t.Context(), `UPDATE change_executions SET started_at = started_at - 3600000 WHERE proposal_id = ?`, id); err != nil {
							t.Fatal(err)
						}
						if p := a.settle(id); p.Status != "failed" || !strings.HasSuffix(p.LastError, "; "+a.mayBeInBoth()) {
							t.Errorf("%+v", p)
						}
						if got := a.events(); got != events || a.writes() != writes || a.originals() != 1 {
							t.Errorf("events %v after %v, %d writes after %d, %d originals stored", got, events, a.writes(), writes, a.originals())
						}
						var open int
						if err := a.Store.Read().QueryRowContext(t.Context(), `SELECT count(*) FROM change_executions WHERE state IN ('running', 'uncertain')`).Scan(&open); err != nil || open != 0 {
							t.Errorf("%d open executions, %v", open, err)
						}
						a.reveal()
						a.retryMoves(id)
					})
				}
			}
		}
		t.Run(provider+"/readable again", func(t *testing.T) {
			a := newAgency(t, provider)
			_, id := a.lostMove(http.MethodDelete, false)
			a.hide(0)
			a.look(id)
			a.reveal()
			if p := a.settle(id); p.Status != "applied" {
				t.Errorf("%+v", p)
			}
			if got := a.events(); got != [2]int{0, 1} {
				t.Errorf("events %v", got)
			}
		})
	}
}

// look lets the background work ask about a proposal once, with a calendar
// hidden, and waits until it has done with the answer.
func (a *agency) look(id string) {
	a.t.Helper()
	if _, err := a.Store.Write().ExecContext(a.t.Context(), `UPDATE proposals SET updated_at = 1 WHERE id = ?`, id); err != nil {
		a.t.Fatal(err)
	}
	misses := func() (n int) {
		a.wire.set(func() { n = a.wire.misses })
		return n
	}
	before := misses()
	ctx, cancel := context.WithCancel(a.t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = a.Proposals.Run(ctx)
	}()
	for deadline := time.Now().Add(10 * time.Second); misses() == before && time.Now().Before(deadline); {
		time.Sleep(5 * time.Millisecond)
	}
	time.Sleep(200 * time.Millisecond)
	cancel()
	<-done
	if misses() == before {
		a.t.Fatal("the providers were not asked")
	}
}
