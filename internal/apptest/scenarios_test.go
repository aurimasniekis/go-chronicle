package apptest_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/aurimasniekis/go-chronicle/internal/apptest"
)

// The scenarios run the whole server against a real CalDAV server (make
// radicale): CHRONICLE_TEST_CALDAV_URL=http://127.0.0.1:5232/
func caldavURL(t *testing.T) string {
	u := os.Getenv("CHRONICLE_TEST_CALDAV_URL")
	if u == "" {
		t.Skip("set CHRONICLE_TEST_CALDAV_URL to run against a CalDAV server")
	}
	return strings.TrimSuffix(u, "/")
}

const davUser, davPass = "other", "other"

func dav(t *testing.T, method, url, body string, header map[string]string) (int, string) {
	t.Helper()
	req, err := http.NewRequestWithContext(context.WithoutCancel(t.Context()), method, url, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.SetBasicAuth(davUser, davPass)
	for k, v := range header {
		req.Header.Set(k, v)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	b, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(b)
}

func ics(uid, title string, start time.Time) string {
	f := "20060102T150405Z"
	return strings.ReplaceAll(fmt.Sprintf(`BEGIN:VCALENDAR
VERSION:2.0
PRODID:-//test//EN
BEGIN:VEVENT
UID:%s
DTSTAMP:%s
DTSTART:%s
DTEND:%s
SUMMARY:%s
END:VEVENT
END:VCALENDAR
`, uid, time.Now().UTC().Format(f), start.UTC().Format(f), start.Add(time.Hour).UTC().Format(f), title), "\n", "\r\n")
}

type env struct {
	t      *testing.T
	srv    *apptest.Server
	admin  *apptest.Client
	agent  *apptest.Client
	calURL string
	cal    string // calendar ID
	alias  string
	client string
	start  time.Time
}

type calendarDoc struct {
	ID         string         `json:"id"`
	Alias      string         `json:"alias"`
	ProviderID string         `json:"provider_id"`
	Policy     string         `json:"policy"`
	Restr      map[string]any `json:"restrictions"`
}

// setup connects a fresh CalDAV calendar holding one event and an MCP
// client granted write access to it.
func setup(t *testing.T) *env {
	base := caldavURL(t)
	e := &env{t: t, srv: apptest.New(t)}
	e.admin = e.srv.Admin()
	name := fmt.Sprintf("t%d", time.Now().UnixNano())
	e.calURL = base + "/" + davUser + "/" + name + "/"
	if st, b := dav(t, "MKCALENDAR", e.calURL, `<?xml version="1.0"?><C:mkcalendar xmlns:D="DAV:" xmlns:C="urn:ietf:params:xml:ns:caldav">
<D:set><D:prop><D:displayname>`+name+`</D:displayname></D:prop></D:set></C:mkcalendar>`, map[string]string{"Content-Type": "application/xml"}); st != 201 {
		t.Fatalf("MKCALENDAR: %d %s", st, b)
	}
	t.Cleanup(func() { dav(t, "DELETE", e.calURL, "", nil) })
	e.start = time.Now().Add(48 * time.Hour).Truncate(time.Hour)
	if st, b := dav(t, "PUT", e.calURL+"existing.ics", ics("existing@test", "Existing meeting", e.start), map[string]string{"Content-Type": "text/calendar"}); st != 201 {
		t.Fatalf("PUT: %d %s", st, b)
	}

	var caldav map[string]any
	h := e.admin.Want(200, "GET", "/api/v1/settings/caldav", nil, &caldav)
	caldav["allow_http"], caldav["allowed_networks"] = true, []string{"127.0.0.1/32"}
	e.admin.Want(200, "PUT", "/api/v1/settings/caldav", caldav, nil, http.Header{"If-Match": {h.Get("ETag")}})
	var acc struct {
		ID string `json:"id"`
	}
	e.admin.Want(201, "POST", "/api/v1/accounts/caldav", map[string]string{"name": "Test", "url": base + "/", "username": davUser, "password": davPass,
		"email": "other@example.com"}, &acc)
	var cals struct{ Items []calendarDoc }
	e.admin.Want(200, "GET", "/api/v1/calendars", nil, &cals)
	for _, c := range cals.Items {
		if strings.Contains(c.ProviderID, name) {
			e.cal, e.alias = c.ID, c.Alias
		}
	}
	if e.cal == "" {
		t.Fatalf("calendar %s not discovered: %+v", name, cals.Items)
	}
	e.sync()
	e.policy("approval_required")

	var created struct {
		Client struct {
			ID string `json:"id"`
		} `json:"client"`
		Token string `json:"token"`
	}
	e.admin.Want(201, "POST", "/api/v1/mcp-clients", map[string]any{"name": "Assistant", "enabled": true}, &created)
	e.client = created.Client.ID
	h = e.admin.Want(200, "GET", "/api/v1/mcp-clients/"+e.client, nil, nil)
	grants := map[string]any{"grants": []map[string]string{{"calendar": e.cal, "access": "write"}}}
	e.admin.Want(428, "PUT", "/api/v1/mcp-clients/"+e.client+"/grants", grants, nil)
	e.admin.Want(200, "PUT", "/api/v1/mcp-clients/"+e.client+"/grants", grants, nil, http.Header{"If-Match": {h.Get("ETag")}})
	e.admin.Want(412, "PUT", "/api/v1/mcp-clients/"+e.client+"/grants", grants, nil, http.Header{"If-Match": {h.Get("ETag")}})
	e.agent = e.srv.WithToken(created.Token)
	return e
}

func (e *env) sync() {
	e.t.Helper()
	if err := e.srv.Syncer.Calendar(e.t.Context(), e.cal); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) policy(p string) {
	e.t.Helper()
	var c map[string]any
	h := e.admin.Want(200, "GET", "/api/v1/calendars/"+e.cal, nil, &c)
	r := c["restrictions"].(map[string]any)
	for _, k := range []string{"allow_create", "allow_update", "allow_delete", "allow_series_changes"} {
		r[k] = true
	}
	body := map[string]any{"display_name": c["display_name"], "alias": c["alias"], "color_override": c["color_override"], "timezone_override": c["timezone_override"],
		"sync_enabled": true, "visible": true, "policy": p, "restrictions": r, "publishing": c["publishing"]}
	e.admin.Want(200, "PUT", "/api/v1/calendars/"+e.cal, body, nil, http.Header{"If-Match": {h.Get("ETag")}})
}

type change struct {
	Outcome  string `json:"outcome"`
	Message  string `json:"message"`
	Proposal struct {
		ID     string `json:"id"`
		Status string `json:"status"`
	} `json:"proposal"`
	Event *struct {
		Ref string `json:"ref"`
	} `json:"event"`
}

func (e *env) existingRef() string {
	e.t.Helper()
	var out struct {
		Events []struct {
			Ref     string `json:"ref"`
			Content struct {
				Title string `json:"title"`
			} `json:"content"`
		} `json:"events"`
	}
	e.agent.Want(200, "GET", "/agent/v1/events?calendars="+e.alias+"&from="+e.start.Add(-time.Hour).UTC().Format(time.RFC3339)+"&to="+
		e.start.Add(2*time.Hour).UTC().Format(time.RFC3339), nil, &out)
	for _, ev := range out.Events {
		if strings.HasPrefix(ev.Content.Title, "Existing") {
			return ev.Ref
		}
	}
	e.t.Fatalf("existing event not listed: %+v", out)
	return ""
}

func (e *env) newEvent(title string, at time.Time, key string) map[string]any {
	return map[string]any{"calendar": e.alias, "idempotency_key": key, "justification": "test",
		"event": map[string]any{"title": title, "start": map[string]any{"date_time": at.Format(time.RFC3339)},
			"end": map[string]any{"date_time": at.Add(30 * time.Minute).Format(time.RFC3339)}}}
}

func (e *env) approve(id string) map[string]any {
	e.t.Helper()
	var p map[string]any
	h := e.admin.Want(200, "GET", "/api/v1/proposals/"+id, nil, &p)
	e.admin.Want(200, "POST", "/api/v1/proposals/"+id+"/approve", map[string]any{}, &p, http.Header{"If-Match": {h.Get("ETag")}})
	return p
}

func (e *env) objects() string {
	_, b := dav(e.t, "PROPFIND", e.calURL, "", map[string]string{"Depth": "1"})
	return b
}

// Scenario: a create on an approval-required calendar waits; nothing
// reaches the provider until a person approves; a retry with the same key
// returns the same proposal.
func TestCreateNeedsApproval(t *testing.T) {
	e := setup(t)
	var r change
	e.agent.Want(200, "POST", "/agent/v1/events", e.newEvent("Planning", e.start.Add(3*time.Hour), "k1"), &r)
	if r.Outcome != "pending_approval" || r.Proposal.Status != "pending" {
		t.Fatalf("outcome %+v", r)
	}
	var again change
	e.agent.Want(200, "POST", "/agent/v1/events", e.newEvent("Planning", e.start.Add(3*time.Hour), "k1"), &again)
	if again.Proposal.ID != r.Proposal.ID {
		t.Fatalf("a retried request made a second proposal")
	}
	e.agent.Want(409, "POST", "/agent/v1/events", e.newEvent("Other", e.start.Add(3*time.Hour), "k1"), nil)
	if strings.Count(e.objects(), ".ics") != 1 {
		t.Fatalf("a pending proposal reached the provider: %s", e.objects())
	}
	// A client cannot approve: there is no such tool, and the admin API
	// refuses its token.
	e.agent.Want(401, "POST", "/api/v1/proposals/"+r.Proposal.ID+"/approve", map[string]any{}, nil)

	p := e.approve(r.Proposal.ID)
	if p["status"] != "applied" {
		t.Fatalf("status %v: %v", p["status"], p["last_error"])
	}
	if strings.Count(e.objects(), ".ics") != 2 {
		t.Fatalf("the approved event is not at the provider: %s", e.objects())
	}
	var mine struct {
		Proposals []struct {
			Status string `json:"status"`
		} `json:"proposals"`
	}
	e.agent.Want(200, "GET", "/agent/v1/proposals", nil, &mine)
	if len(mine.Proposals) != 1 || mine.Proposals[0].Status != "applied" {
		t.Fatalf("client's proposals: %+v", mine)
	}
}

// Scenario: an update proposal becomes stale when someone changes the
// event at the provider first; approving never overwrites that change.
func TestStaleProposalIsNotApplied(t *testing.T) {
	e := setup(t)
	ref := e.existingRef()
	var r change
	e.agent.Want(200, "PATCH", "/agent/v1/events/"+ref, map[string]any{"changes": map[string]any{"title": "Renamed by agent"}}, &r)
	if r.Outcome != "pending_approval" {
		t.Fatalf("outcome %+v", r)
	}
	if st, b := dav(t, "PUT", e.calURL+"existing.ics", ics("existing@test", "Existing meeting (moved by a person)", e.start.Add(time.Hour)),
		map[string]string{"Content-Type": "text/calendar"}); st != 204 {
		t.Fatalf("PUT: %d %s", st, b)
	}
	e.sync()
	p := e.approve(r.Proposal.ID)
	if p["status"] != "stale" {
		t.Fatalf("status %v, want stale", p["status"])
	}
	if _, b := dav(t, "GET", e.calURL+"existing.ics", "", nil); !strings.Contains(b, "moved by a person") {
		t.Fatalf("the person's change was overwritten: %s", b)
	}
}

// Scenario: a rejected delete leaves the event alone.
func TestRejectedDeleteKeepsEvent(t *testing.T) {
	e := setup(t)
	var r change
	e.agent.Want(200, "POST", "/agent/v1/events/"+e.existingRef()+"/delete", map[string]any{}, &r)
	var p map[string]any
	h := e.admin.Want(200, "GET", "/api/v1/proposals/"+r.Proposal.ID, nil, &p)
	e.admin.Want(200, "POST", "/api/v1/proposals/"+r.Proposal.ID+"/reject", map[string]any{"reason": "keep it"}, &p, http.Header{"If-Match": {h.Get("ETag")}})
	if p["status"] != "rejected" {
		t.Fatalf("status %v", p["status"])
	}
	if st, _ := dav(t, "GET", e.calURL+"existing.ics", "", nil); st != 200 {
		t.Fatalf("the event is gone: %d", st)
	}
}

// Scenario: auto-approve applies at once; the change is still recorded as
// a proposal.
func TestAutoApprove(t *testing.T) {
	e := setup(t)
	e.policy("auto_approve")
	var r change
	e.agent.Want(200, "POST", "/agent/v1/events", e.newEvent("Focus", e.start.Add(5*time.Hour), "a1"), &r)
	if r.Outcome != "applied" || r.Event == nil {
		t.Fatalf("outcome %+v", r)
	}
	var list struct{ Items []map[string]any }
	e.admin.Want(200, "GET", "/api/v1/proposals?status=applied", nil, &list)
	if len(list.Items) != 1 || list.Items[0]["decided_by"] != "policy:auto_approve" {
		t.Fatalf("history: %+v", list.Items)
	}
	var upd change
	e.agent.Want(200, "PATCH", "/agent/v1/events/"+r.Event.Ref, map[string]any{"changes": map[string]any{"location": "Room 2"}}, &upd)
	if upd.Outcome != "applied" {
		t.Fatalf("update: %+v", upd)
	}
}

// Scenario: hidden calendars do not exist for clients; availability-only
// ones show busy time and nothing else.
func TestHiddenAndAvailabilityOnly(t *testing.T) {
	e := setup(t)
	ref := e.existingRef()
	e.policy("hidden")
	var cals struct {
		Calendars []map[string]any `json:"calendars"`
	}
	e.agent.Want(200, "GET", "/agent/v1/calendars", nil, &cals)
	if len(cals.Calendars) != 0 {
		t.Fatalf("a hidden calendar is listed: %+v", cals)
	}
	e.agent.Want(404, "GET", "/agent/v1/events/"+ref, nil, nil)
	e.agent.Want(404, "POST", "/agent/v1/events", e.newEvent("x", e.start, "h1"), nil)

	e.policy("availability_only")
	e.agent.Want(404, "GET", "/agent/v1/events/"+ref, nil, nil)
	var busy struct {
		Busy []struct {
			Start time.Time `json:"start"`
		} `json:"busy"`
	}
	e.agent.Want(200, "GET", "/agent/v1/availability?from="+e.start.Add(-time.Hour).UTC().Format(time.RFC3339)+"&to="+e.start.Add(3*time.Hour).UTC().Format(time.RFC3339), nil, &busy)
	if len(busy.Busy) != 1 || !busy.Busy[0].Start.Equal(e.start) {
		t.Fatalf("busy: %+v", busy)
	}
	var events struct {
		Events []any `json:"events"`
	}
	e.agent.Want(200, "GET", "/agent/v1/events", nil, &events)
	if len(events.Events) != 0 {
		t.Fatalf("events of an availability-only calendar: %+v", events)
	}
}

// Scenario: the MCP endpoint lists the tools and calls them with the
// client's token; without a token it refuses.
func TestMCPEndpoint(t *testing.T) {
	e := setup(t)
	rpc := func(token string, method string, params any) (int, map[string]any) {
		body, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params})
		req, _ := http.NewRequestWithContext(context.Background(), "POST", e.srv.URL+"/mcp", bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		req.Header.Set("Mcp-Protocol-Version", "2025-06-18")
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = res.Body.Close() }()
		var out map[string]any
		_ = json.NewDecoder(res.Body).Decode(&out)
		return res.StatusCode, out
	}
	if st, _ := rpc("", "tools/list", map[string]any{}); st != 401 {
		t.Fatalf("no token: %d", st)
	}
	if st, _ := rpc("chronicle_mcp_bogus", "tools/list", map[string]any{}); st != 401 {
		t.Fatalf("bad token: %d", st)
	}
	var token string
	var created struct {
		Token string `json:"token"`
	}
	e.admin.Want(201, "POST", "/api/v1/mcp-clients/"+e.client+"/tokens", map[string]any{"name": "mcp"}, &created)
	token = created.Token
	_, out := rpc(token, "tools/list", map[string]any{})
	tools := out["result"].(map[string]any)["tools"].([]any)
	if len(tools) < 18 {
		t.Fatalf("%d tools", len(tools))
	}
	_, out = rpc(token, "tools/call", map[string]any{"name": "list_calendars", "arguments": map[string]any{}})
	sc := out["result"].(map[string]any)["structuredContent"].(map[string]any)
	if cals := sc["calendars"].([]any); len(cals) != 1 || cals[0].(map[string]any)["access"] != "approval_required" {
		t.Fatalf("calendars: %+v", sc)
	}
}
