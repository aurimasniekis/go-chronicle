package apptest_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/aurimasniekis/go-x/audit"
	"github.com/aurimasniekis/go-x/auditchain"
	"github.com/aurimasniekis/go-x/config"
	"github.com/aurimasniekis/go-x/sqlitedb"

	"github.com/aurimasniekis/go-chronicle/internal/app"
	"github.com/aurimasniekis/go-chronicle/internal/apptest"
	gcfg "github.com/aurimasniekis/go-chronicle/internal/config"
	"github.com/aurimasniekis/go-chronicle/internal/connector"
	"github.com/aurimasniekis/go-chronicle/internal/store"
	"github.com/aurimasniekis/go-chronicle/internal/terralink"
)

// writableGoogle is oauthGoogle with one calendar that takes new events.
type writableGoogle struct {
	*oauthGoogle
	written atomic.Int32
	// failing makes Google refuse new events.
	failing atomic.Bool
	// during runs once, while a code is exchanged.
	during func()
	// events, when set, answers for calendars and events.
	events *googleEvents
}

func (g *writableGoogle) RoundTrip(r *http.Request) (*http.Response, error) {
	if g.events != nil && (r.URL.Path == "/users/me/calendarList" || strings.HasPrefix(r.URL.Path, "/calendars/")) {
		return g.events.RoundTrip(r)
	}
	answer := func(status int, v any) (*http.Response, error) {
		rec := httptest.NewRecorder()
		rec.Header().Set("Content-Type", "application/json")
		rec.WriteHeader(status)
		_ = json.NewEncoder(rec).Encode(v)
		res := rec.Result()
		res.Request = r
		return res, nil
	}
	body := func() string {
		b, _ := io.ReadAll(r.Body)
		_ = r.Body.Close()
		return string(b)
	}
	switch {
	case r.URL.Path == "/token":
		form, _ := url.ParseQuery(body())
		out := map[string]any{"access_token": "access", "token_type": "Bearer", "expires_in": 3600}
		if code := form.Get("code"); code != "" {
			if during := g.during; during != nil {
				g.during = nil
				during()
			}
			out["refresh_token"] = "refresh-" + code
			out["scope"] = "https://www.googleapis.com/auth/calendar.calendarlist.readonly https://www.googleapis.com/auth/calendar.events"
		}
		return answer(http.StatusOK, out)
	case r.URL.Path == "/users/me/calendarList":
		return answer(http.StatusOK, map[string]any{"items": []any{map[string]any{"id": "me@example.com", "summary": "Work", "timeZone": "UTC",
			"accessRole": "owner", "primary": true}}})
	case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/events"):
		var ev map[string]any
		_ = json.Unmarshal([]byte(body()), &ev)
		g.written.Add(1)
		if g.failing.Load() {
			return answer(http.StatusBadRequest, map[string]any{"error": map[string]any{"code": 400, "message": "not today"}})
		}
		ev["etag"], ev["iCalUID"], ev["status"] = "\"1\"", fmt.Sprint(ev["id"], "@google.com"), "confirmed"
		return answer(http.StatusOK, ev)
	}
	return g.oauthGoogle.RoundTrip(r)
}

// davServer is a CalDAV server without calendars. It refuses the password
// "wrong".
type davServer struct {
	*httptest.Server
	mu sync.Mutex
	// during runs once, at the next request.
	during func()
}

func newDAVServer(t *testing.T) *davServer {
	d := &davServer{}
	d.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		d.mu.Lock()
		during := d.during
		d.during = nil
		d.mu.Unlock()
		if during != nil {
			during()
		}
		if _, password, _ := r.BasicAuth(); password == "wrong" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/xml")
		w.WriteHeader(http.StatusMultiStatus)
		_, _ = fmt.Fprintf(w, `<?xml version="1.0"?><d:multistatus xmlns:d="DAV:" xmlns:c="urn:ietf:params:xml:ns:caldav"><d:response><d:href>%s</d:href>
<d:propstat><d:prop><d:current-user-principal><d:href>/alice/</d:href></d:current-user-principal>
<c:calendar-home-set><d:href>/alice/home/</d:href></c:calendar-home-set><d:resourcetype><d:collection/></d:resourcetype></d:prop>
<d:status>HTTP/1.1 200 OK</d:status></d:propstat></d:response></d:multistatus>`, r.URL.Path)
	}))
	t.Cleanup(d.Close)
	return d
}

func (d *davServer) next(during func()) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.during = during
}

// desk is a server with a Google and a CalDAV account to connect to, and a
// webhook endpoint, that counts what it sends out.
type desk struct {
	*apptest.Server
	t       *testing.T
	admin   *apptest.Client
	google  *writableGoogle
	dav     *davServer
	hooks   *receiver
	callers int
}

func newDesk(t *testing.T, configure ...func(*gcfg.Config)) *desk {
	t.Helper()
	d := &desk{t: t, google: &writableGoogle{oauthGoogle: newOAuthGoogle(t)}, dav: newDAVServer(t), hooks: &receiver{}}
	d.Server = apptest.NewWith(t, func(o *app.Options) {
		o.Connector = func(c *connector.Connector) {
			d.google.use(c)
			c.GoogleHTTP = &http.Client{Transport: d.google}
		}
	}, append([]func(*gcfg.Config){func(c *gcfg.Config) {
		c.Google = gcfg.Google{ClientID: defaultClientID, ClientSecret: config.NewSecret(defaultSecret)}
	}}, configure...)...)
	d.Webhooks.Client = &http.Client{Transport: d.hooks}
	d.admin = d.Admin()
	d.change("/api/v1/settings/google", map[string]any{"write": true})
	d.change("/api/v1/settings/caldav", map[string]any{"allow_http": true, "allowed_networks": []string{"127.0.0.1/32"}})
	return d
}

func (d *desk) sent() int {
	return int(d.google.written.Load()) + len(d.google.revocations()) + int(d.hooks.hits.Load())
}

func (d *desk) etag(path string) http.Header {
	d.t.Helper()
	return http.Header{"If-Match": {d.admin.Want(http.StatusOK, "GET", path, nil, nil).Get("ETag")}}
}

// with returns the resource at path with fields changed.
func (d *desk) with(path string, fields map[string]any) map[string]any {
	d.t.Helper()
	var v map[string]any
	d.admin.Want(http.StatusOK, "GET", path, nil, &v)
	for k, f := range fields {
		v[k] = f
	}
	return v
}

// calendar is the request that configures a calendar with fields changed.
func (d *desk) calendar(id string, fields map[string]any) request {
	d.t.Helper()
	p := "/api/v1/calendars/" + id
	c, body := d.with(p, fields), map[string]any{}
	for _, k := range []string{"display_name", "alias", "color_override", "timezone_override", "sync_enabled", "visible", "policy", "restrictions", "publishing"} {
		body[k] = c[k]
	}
	return request{"PUT", p, body, d.etag(p)}
}

func (d *desk) configure(id string, fields map[string]any) {
	d.t.Helper()
	if got := send(d.t.Context(), d.admin, d.calendar(id, fields)); got.status != http.StatusOK {
		d.t.Fatalf("configure calendar: %d %s", got.status, got.body)
	}
}

func (d *desk) change(path string, fields map[string]any) {
	d.t.Helper()
	d.admin.Want(http.StatusOK, "PUT", path, d.with(path, fields), nil, d.etag(path))
}

func (d *desk) create(path string, body any) string {
	d.t.Helper()
	var out struct {
		ID      string      `json:"id"`
		Client  createdItem `json:"client"`
		Webhook createdItem `json:"webhook"`
	}
	d.admin.Want(http.StatusCreated, "POST", path, body, &out)
	return out.ID + out.Client.ID + out.Webhook.ID
}

// caller is an administrator with a session and an API token, made for one
// request.
type caller struct {
	id             string
	browser, token *apptest.Client
}

func (d *desk) caller() caller {
	d.t.Helper()
	d.callers++
	name := fmt.Sprintf("caller%d", d.callers)
	c := caller{id: d.create("/api/v1/users", map[string]any{"username": name, "password": bobPassword, "roles": []string{"admin"}})}
	c.browser = d.SignIn(name, bobPassword)
	c.token = d.WithToken(issueToken(c.browser))
	// The first use of a token is a write of its own.
	c.token.Want(http.StatusOK, "GET", "/api/v1/version", nil, nil)
	return c
}

// loss takes access away from a caller, as stored.
type loss struct {
	name    string
	queries []string
	status  int
	reason  string
}

const viewerOnly = `UPDATE user_roles SET role = 'viewer' WHERE user_id = ?`

var (
	disabled      = `UPDATE users SET disabled = 1 WHERE id = ?`
	sessionLosses = []loss{
		{"signed out", []string{`UPDATE auth_sessions SET revoked_at = 1, revoke_reason = 'test' WHERE user_id = ?`}, http.StatusUnauthorized, "session_ended"},
		{"disabled", []string{disabled}, http.StatusUnauthorized, "account_disabled"},
		{"role removed", []string{viewerOnly}, http.StatusForbidden, "permission_missing"},
	}
	tokenLosses = []loss{
		{"token revoked", []string{`UPDATE auth_api_tokens SET revoked_at = 1 WHERE owner_id = ?`}, http.StatusUnauthorized, "token_ended"},
		{"token owner disabled", []string{disabled}, http.StatusUnauthorized, "account_disabled"},
		{"token owner's role removed", []string{viewerOnly}, http.StatusForbidden, "permission_missing"},
		{"token scope lowered", []string{`UPDATE auth_api_tokens SET scope = '{"permissions":[{"object":"calendars","action":"read"}]}' WHERE owner_id = ?`},
			http.StatusForbidden, "permission_missing"},
	}
)

func (l loss) apply(ctx context.Context, tx *sqlitedb.Tx, userID string) error {
	for _, q := range l.queries {
		if _, err := tx.ExecContext(ctx, q, userID); err != nil {
			return err
		}
	}
	return nil
}

// contents is every row outside the audit log, by table.
func contents(ctx context.Context, tx *sqlitedb.Tx) (map[string]string, error) {
	rows, err := tx.QueryContext(ctx, `SELECT name FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite_%' AND name NOT LIKE 'audit_%'`)
	tables, err := store.Collect(rows, err, func(r *sql.Rows) (name string, err error) { return name, r.Scan(&name) })
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	for _, table := range tables {
		rows, err := tx.QueryContext(ctx, `SELECT * FROM "`+table+`"`)
		list, err := store.Collect(rows, err, func(r *sql.Rows) (string, error) {
			cols, err := r.Columns()
			if err != nil {
				return "", err
			}
			row, dst := make([]any, len(cols)), make([]any, len(cols))
			for i := range row {
				dst[i] = &row[i]
			}
			err = r.Scan(dst...)
			return fmt.Sprintf("%v\n", row), err
		})
		if err != nil {
			return nil, err
		}
		out[table] = strings.Join(list, "")
	}
	return out, nil
}

func (d *desk) contents() map[string]string {
	d.t.Helper()
	var out map[string]string
	err := d.Store.DB.Tx(d.t.Context(), "test.contents", func(tx *sqlitedb.Tx) (err error) {
		out, err = contents(d.t.Context(), tx)
		return err
	})
	if err != nil {
		d.t.Fatal(err)
	}
	return out
}

// refusals returns the audit entries of refused changes, newest first.
func (d *desk) refusals() []auditchain.Record {
	d.t.Helper()
	list, err := d.Store.Chain.Query(d.t.Context(), auditchain.Filter{Action: "change.refused", Newest: true})
	if err != nil {
		d.t.Fatal(err)
	}
	return list
}

type response struct {
	status int
	body   string
}

func send(ctx context.Context, c *apptest.Client, r request) response {
	res := c.Do(ctx, r.method, r.path, r.body, r.header)
	defer func() { _ = res.Body.Close() }()
	b, _ := io.ReadAll(res.Body)
	return response{res.StatusCode, string(b)}
}

// atWrite sends a request and runs change when the request waits to write,
// in the transaction before its own.
func (d *desk) atWrite(c *apptest.Client, r request, change func(*sqlitedb.Tx) error) response {
	d.t.Helper()
	ctx := d.t.Context()
	answered := make(chan response, 1)
	err := d.Store.DB.Tx(ctx, "test.hold", func(tx *sqlitedb.Tx) error {
		go func() { answered <- send(ctx, c, r) }()
		for deadline := time.Now().Add(20 * time.Second); d.Store.WriterQueue() == 0; time.Sleep(time.Millisecond) {
			if len(answered) > 0 || time.Now().After(deadline) {
				return fmt.Errorf("%s %s does not reach a write", r.method, r.path)
			}
		}
		return change(tx)
	})
	if err != nil {
		d.t.Fatal(err)
	}
	return <-answered
}

type request struct {
	method, path string
	body         any
	header       http.Header
}

// operation is a change a person or an API token can ask for.
type operation struct {
	name string
	// status of a caller who may make it; sends is what it sends to Google or
	// a webhook then.
	status, sends int
	// only limits it to "session" or "token".
	only    string
	prepare func(d *desk) request
}

func agentEvent(alias string) map[string]any {
	at := time.Now().Add(48 * time.Hour).UTC().Truncate(time.Hour)
	return map[string]any{"calendar": alias, "justification": "test", "event": map[string]any{"title": "Planning",
		"start": map[string]any{"date_time": at.Format(time.RFC3339)}, "end": map[string]any{"date_time": at.Add(time.Hour).Format(time.RFC3339)}}}
}

// connected connects the Google account and returns it with its calendar.
func (d *desk) connected() (account, calendar string) {
	d.t.Helper()
	signIn(d.t, d.admin, "", "one")
	var list struct {
		Items []struct {
			ID      string `json:"id"`
			Account string `json:"account_id"`
		} `json:"items"`
	}
	d.admin.Want(http.StatusOK, "GET", "/api/v1/calendars", nil, &list)
	if len(list.Items) != 1 {
		d.t.Fatalf("calendars: %+v", list)
	}
	return list.Items[0].Account, list.Items[0].ID
}

// proposal is a new event an MCP client asked for.
func (d *desk) proposal() (path string) {
	d.t.Helper()
	_, cal := d.connected()
	var c map[string]any
	d.admin.Want(http.StatusOK, "GET", "/api/v1/calendars/"+cal, nil, &c)
	restrictions, _ := c["restrictions"].(map[string]any)
	restrictions["allow_create"] = true
	d.configure(cal, map[string]any{"policy": "approval_required", "sync_enabled": true, "restrictions": restrictions})
	var made struct {
		Client createdItem `json:"client"`
		Token  string      `json:"token"`
	}
	d.admin.Want(http.StatusCreated, "POST", "/api/v1/mcp-clients", map[string]any{"name": "Assistant", "enabled": true}, &made)
	d.admin.Want(http.StatusOK, "PUT", "/api/v1/mcp-clients/"+made.Client.ID+"/grants",
		map[string]any{"grants": []map[string]string{{"calendar": cal, "access": "write"}}}, nil, d.etag("/api/v1/mcp-clients/"+made.Client.ID))
	var asked change
	d.WithToken(made.Token).Want(http.StatusOK, "POST", "/agent/v1/events", agentEvent(fmt.Sprint(c["alias"])), &asked)
	if asked.Proposal.Status != "pending" {
		d.t.Fatalf("proposal: %+v", asked)
	}
	return "/api/v1/proposals/" + asked.Proposal.ID
}

var operations = []operation{
	{"create user", 201, 0, "", func(*desk) request {
		return request{"POST", "/api/v1/users", map[string]any{"username": "erin", "password": bobPassword, "roles": []string{"viewer"}}, nil}
	}},
	{"update user", 200, 0, "", func(d *desk) request {
		p := "/api/v1/users/" + d.create("/api/v1/users", map[string]any{"username": "erin", "password": bobPassword, "roles": []string{"viewer"}})
		return request{"PUT", p, map[string]any{"username": "erin", "roles": []string{"admin"}}, d.etag(p)}
	}},
	{"delete user", 204, 0, "", func(d *desk) request {
		return request{"DELETE", "/api/v1/users/" + d.create("/api/v1/users", map[string]any{"username": "erin", "roles": []string{}}), nil, nil}
	}},
	{"reset two-factor", 204, 0, "", func(d *desk) request {
		return request{"POST", "/api/v1/users/" + d.create("/api/v1/users", map[string]any{"username": "erin", "roles": []string{}}) + "/reset-two-factor", nil, nil}
	}},

	{"create webhook", 201, 0, "", func(*desk) request { return request{"POST", "/api/v1/webhooks", hook("new", true), nil} }},
	{"update webhook", 200, 0, "", func(d *desk) request {
		p := "/api/v1/webhooks/" + d.create("/api/v1/webhooks", hook("one", true))
		return request{"PUT", p, hook("other", true), d.etag(p)}
	}},
	{"delete webhook", 204, 0, "", func(d *desk) request {
		return request{"DELETE", "/api/v1/webhooks/" + d.create("/api/v1/webhooks", hook("one", true)), nil, nil}
	}},
	{"rotate webhook secret", 200, 0, "", func(d *desk) request {
		return request{"POST", "/api/v1/webhooks/" + d.create("/api/v1/webhooks", hook("one", true)) + "/rotate-secret", nil, nil}
	}},
	{"test webhook", 200, 1, "", func(d *desk) request {
		return request{"POST", "/api/v1/webhooks/" + d.create("/api/v1/webhooks", hook("one", true)) + "/test", nil, nil}
	}},
	{"redeliver", 200, 1, "", func(d *desk) request {
		var sent createdItem
		d.admin.Want(http.StatusOK, "POST", "/api/v1/webhooks/"+d.create("/api/v1/webhooks", hook("one", true))+"/test", nil, &sent)
		return request{"POST", "/api/v1/webhook-deliveries/" + sent.ID + "/redeliver", nil, nil}
	}},

	{"create MCP client", 201, 0, "", func(*desk) request {
		return request{"POST", "/api/v1/mcp-clients", map[string]any{"name": "new", "enabled": true}, nil}
	}},
	{"update MCP client", 200, 0, "", func(d *desk) request {
		p := "/api/v1/mcp-clients/" + d.create("/api/v1/mcp-clients", map[string]any{"name": "one", "enabled": true})
		return request{"PUT", p, map[string]any{"name": "other", "enabled": true}, d.etag(p)}
	}},
	{"delete MCP client", 204, 0, "", func(d *desk) request {
		return request{"DELETE", "/api/v1/mcp-clients/" + d.create("/api/v1/mcp-clients", map[string]any{"name": "one", "enabled": true}), nil, nil}
	}},
	{"set MCP client grants", 200, 0, "", func(d *desk) request {
		_, cal := d.connected()
		p := "/api/v1/mcp-clients/" + d.create("/api/v1/mcp-clients", map[string]any{"name": "one", "enabled": true})
		return request{"PUT", p + "/grants", map[string]any{"grants": []map[string]string{{"calendar": cal, "access": "write"}}}, d.etag(p)}
	}},
	{"issue MCP client token", 201, 0, "", func(d *desk) request {
		return request{"POST", "/api/v1/mcp-clients/" + d.create("/api/v1/mcp-clients", map[string]any{"name": "one", "enabled": true}) + "/tokens",
			map[string]any{"name": "second"}, nil}
	}},
	{"rename MCP client token", 200, 0, "", func(d *desk) request {
		return request{"PATCH", d.clientToken(), map[string]any{"name": "renamed"}, nil}
	}},
	{"revoke MCP client token", 204, 0, "", func(d *desk) request { return request{"DELETE", d.clientToken(), nil, nil} }},

	{"change approval settings", 200, 0, "", func(d *desk) request {
		const p = "/api/v1/settings/approvals"
		return request{"PUT", p, d.with(p, map[string]any{"expire_past": false}), d.etag(p)}
	}},
	{"add Google client", 200, 0, "", func(*desk) request {
		return request{"PUT", "/api/v1/settings/google/clients/extra", map[string]any{"client_id": "999-x.apps.googleusercontent.com", "client_secret": "made-up"}, nil}
	}},
	{"remove Google client", 204, 0, "", func(d *desk) request {
		const p = "/api/v1/settings/google/clients/extra"
		d.admin.Want(http.StatusOK, "PUT", p, map[string]any{"client_id": "999-x.apps.googleusercontent.com", "client_secret": "made-up"}, nil)
		return request{"DELETE", p, nil, nil}
	}},

	{"connect CalDAV account", 201, 0, "", func(d *desk) request {
		return request{"POST", "/api/v1/accounts/caldav", map[string]string{"name": "Home", "url": d.dav.URL + "/", "username": "alice", "password": "made-up"}, nil}
	}},
	{"start connecting Google", 200, 0, "session", func(*desk) request { return request{"POST", "/api/v1/accounts/google/start", nil, nil} }},
	{"update account", 200, 0, "", func(d *desk) request {
		acc, _ := d.connected()
		return request{"PUT", "/api/v1/accounts/" + acc, map[string]any{"name": "Renamed", "email": "me@example.com", "enabled": true}, d.etag("/api/v1/accounts/" + acc)}
	}},
	{"delete account", 204, 1, "", func(d *desk) request {
		acc, _ := d.connected()
		return request{"DELETE", "/api/v1/accounts/" + acc, nil, nil}
	}},
	{"set account policy", 200, 0, "", func(d *desk) request {
		acc, _ := d.connected()
		var a struct {
			Restrictions any `json:"restrictions"`
		}
		d.admin.Want(http.StatusOK, "GET", "/api/v1/accounts/"+acc, nil, &a)
		return request{"PUT", "/api/v1/accounts/" + acc + "/policy", map[string]any{"policy": "read_only", "restrictions": a.Restrictions}, d.etag("/api/v1/accounts/" + acc)}
	}},
	{"refresh account", 200, 0, "", func(d *desk) request {
		acc, _ := d.connected()
		return request{"POST", "/api/v1/accounts/" + acc + "/refresh", nil, nil}
	}},
	{"synchronize account", 202, 0, "", func(d *desk) request {
		acc, cal := d.connected()
		d.configure(cal, map[string]any{"sync_enabled": true})
		return request{"POST", "/api/v1/accounts/" + acc + "/sync", nil, nil}
	}},
	{"configure calendar", 200, 0, "", func(d *desk) request {
		_, cal := d.connected()
		return d.calendar(cal, map[string]any{"policy": "read_only"})
	}},
	{"synchronize calendar", 202, 0, "", func(d *desk) request {
		_, cal := d.connected()
		return request{"POST", "/api/v1/calendars/" + cal + "/sync", nil, nil}
	}},
	{"synchronize every calendar", 202, 0, "", func(d *desk) request {
		_, cal := d.connected()
		d.configure(cal, map[string]any{"sync_enabled": true})
		return request{"POST", "/api/v1/calendars/sync", nil, nil}
	}},

	{"approve proposal", 200, 1, "", func(d *desk) request {
		p := d.proposal()
		return request{"POST", p + "/approve", map[string]any{}, d.etag(p)}
	}},
	{"edit and approve proposal", 200, 1, "", func(d *desk) request {
		p := d.proposal()
		return request{"POST", p + "/edit-approve", map[string]any{"patch": map[string]any{"title": "Edited"}}, d.etag(p)}
	}},
	{"reject proposal", 200, 0, "", func(d *desk) request {
		p := d.proposal()
		return request{"POST", p + "/reject", map[string]any{}, d.etag(p)}
	}},
	{"retry proposal", 200, 1, "", func(d *desk) request {
		p := d.proposal()
		d.google.failing.Store(true)
		var got struct {
			Status string `json:"status"`
		}
		d.admin.Want(http.StatusOK, "POST", p+"/approve", map[string]any{}, &got, d.etag(p))
		d.google.failing.Store(false)
		if got.Status != "failed" {
			d.t.Fatalf("status %s, want failed", got.Status)
		}
		return request{"POST", p + "/retry", nil, nil}
	}},

	{"Terraform settings", 200, 0, "token", func(d *desk) request {
		frozen, err := terralink.New(terralink.Services{Store: d.Store, Catalog: d.Catalog, Clients: d.Clients, Webhooks: d.Webhooks, Publisher: d.Publisher})
		if err != nil {
			d.t.Fatal(err)
		}
		return request{"POST", "/terralink/v1/links/chronicle/resources/settings/create", map[string]any{
			"protocol": "1", "contract": frozen.Contract(), "config": map[string]any{"section": "general", "values": `{"meeting_minutes":45}`},
			"planned":       map[string]any{"section": "general", "values": `{"meeting_minutes":45}`, "effective": nil, "secret_wo": nil, "secret_version": nil},
			"unknown_paths": []string{"/effective"}}, nil}
	}},
}

func (d *desk) clientToken() string {
	d.t.Helper()
	p := "/api/v1/mcp-clients/" + d.create("/api/v1/mcp-clients", map[string]any{"name": "one", "enabled": true})
	var c struct {
		Tokens []createdItem `json:"tokens"`
	}
	d.admin.Want(http.StatusOK, "GET", p, nil, &c)
	return p + "/tokens/" + c.Tokens[0].ID
}

// A change is stored only while its caller's session or API token works, the
// account is enabled and the permission is held at the moment of writing.
// Otherwise it is refused and audited, stores nothing, returns nothing of its
// result and sends nothing out. Whoever keeps access is answered as usual.
func TestChangesNeedAccessAtTheWrite(t *testing.T) {
	for _, op := range operations {
		t.Run(op.name, func(t *testing.T) {
			d := newDesk(t)
			r := op.prepare(d)
			for _, by := range []struct {
				kind   string
				client func(caller) *apptest.Client
				losses []loss
			}{
				{"session", func(c caller) *apptest.Client { return c.browser }, sessionLosses},
				{"token", func(c caller) *apptest.Client { return c.token }, tokenLosses},
			} {
				if op.only != "" && op.only != by.kind {
					continue
				}
				for _, l := range by.losses {
					c := d.caller()
					sent, audited := d.sent(), len(d.refusals())
					var before map[string]string
					got := d.atWrite(by.client(c), r, func(tx *sqlitedb.Tx) (err error) {
						if err = l.apply(t.Context(), tx, c.id); err == nil {
							before, err = contents(t.Context(), tx)
						}
						return err
					})

					if got.status != l.status {
						t.Errorf("%s: got %d, want %d: %s", l.name, got.status, l.status, got.body)
					}
					if l.reason == "session_ended" && !strings.Contains(got.body, "renewed or ended; send the request again") {
						t.Errorf("%s: %s", l.name, got.body)
					}
					for _, result := range []string{`"secret":`, `"token":`, `"url":`} {
						if strings.Contains(got.body, result) {
							t.Errorf("%s: the refusal holds a result: %s", l.name, got.body)
						}
					}
					for table, rows := range d.contents() {
						if rows != before[table] {
							t.Errorf("%s: %s changed:\n%s\nwas\n%s", l.name, table, rows, before[table])
						}
					}
					if n := d.sent() - sent; n != 0 {
						t.Errorf("%s: %d requests sent out", l.name, n)
					}
					refused := d.refusals()
					if len(refused) != audited+1 || refused[0].Event.Reason != l.reason || refused[0].Event.Outcome != audit.OutcomeDenied || refused[0].Event.Actor.ID != c.id {
						t.Errorf("%s: audit entries: %+v", l.name, refused)
					}
				}
			}

			c, sent, audited := d.caller(), d.sent(), len(d.refusals())
			client := c.browser
			if op.only == "token" {
				client = c.token
			}
			if got := d.atWrite(client, r, func(*sqlitedb.Tx) error { return nil }); got.status != op.status {
				t.Errorf("with access: got %d, want %d: %s", got.status, op.status, got.body)
			}
			if n := d.sent() - sent; n != op.sends {
				t.Errorf("with access: %d requests sent out, want %d", n, op.sends)
			}
			if n := len(d.refusals()) - audited; n != 0 {
				t.Errorf("with access: %d refusals", n)
			}
		})
	}
}

// Creating or revoking one's own API token needs a live session and an enabled
// account at the write.
func TestOwnTokenChangesNeedAccessAtTheWrite(t *testing.T) {
	for _, l := range sessionLosses[:2] {
		t.Run(l.name, func(t *testing.T) {
			d := newDesk(t)
			for _, revoke := range []bool{false, true} {
				c := d.caller()
				r := request{"POST", "/api/v1/auth/tokens", map[string]any{"name": "second"}, nil}
				if revoke {
					var id string
					if err := d.Store.Read().QueryRowContext(t.Context(), `SELECT id FROM auth_api_tokens WHERE owner_id = ?`, c.id).Scan(&id); err != nil {
						t.Fatal(err)
					}
					r = request{method: "DELETE", path: "/api/v1/auth/tokens/" + id}
				}
				var before map[string]string
				got := d.atWrite(c.browser, r, func(tx *sqlitedb.Tx) (err error) {
					if err = l.apply(t.Context(), tx, c.id); err == nil {
						before, err = contents(t.Context(), tx)
					}
					return err
				})
				if got.status != http.StatusUnauthorized || strings.Contains(got.body, `"token":`) {
					t.Errorf("%s: got %d: %s", r.method, got.status, got.body)
				}
				if after := d.contents()["auth_api_tokens"]; after != before["auth_api_tokens"] {
					t.Errorf("%s: tokens:\n%s\nwere\n%s", r.method, after, before["auth_api_tokens"])
				}
			}
		})
	}
}

// Access that ends while a provider is asked ends the connection too: no
// account or password is stored, and Google's consent is left alone.
func TestAccessEndsDuringAProviderRequest(t *testing.T) {
	for _, l := range sessionLosses {
		lose := func(d *desk, c caller) func() {
			return func() {
				err := d.Store.DB.Tx(context.Background(), "test.lose", func(tx *sqlitedb.Tx) error { return l.apply(context.Background(), tx, c.id) })
				if err != nil {
					d.t.Error(err)
				}
			}
		}
		accounts := func(d *desk) string { return d.contents()["accounts"] }

		t.Run("Google/"+l.name, func(t *testing.T) {
			d := newDesk(t)
			c := d.caller()
			var start struct {
				URL string `json:"url"`
			}
			c.browser.Want(http.StatusOK, "POST", "/api/v1/accounts/google/start", nil, &start)
			consent, err := url.Parse(start.URL)
			if err != nil {
				t.Fatal(err)
			}
			d.google.during = lose(d, c)
			callback := "/api/v1/accounts/google/callback?code=one&state=" + url.QueryEscape(consent.Query().Get("state"))
			// The browser is sent to the calendars page, which says why.
			returns := func(client *apptest.Client, want string) {
				t.Helper()
				to := client.NoRedirects().Want(http.StatusSeeOther, "GET", callback, nil, nil).Get("Location")
				dest, err := url.Parse(to)
				if err != nil || dest.Host != "" || dest.Path != "/calendars" || !strings.Contains(dest.Query().Get("google_error"), want) {
					t.Errorf("sent to %q, want google_error with %q", to, want)
				}
			}
			want := map[string]string{"session_ended": "renewed or ended", "account_disabled": "disabled", "permission_missing": "accounts:manage"}
			returns(c.browser, want[l.reason])
			if accounts(d) != "" || d.sent() != 0 || len(d.refusals()) != 1 {
				t.Errorf("accounts %q, %d sent, %d refusals", accounts(d), d.sent(), len(d.refusals()))
			}
			returns(d.Anonymous(), "you were signed out")
		})
		t.Run("CalDAV/"+l.name, func(t *testing.T) {
			d := newDesk(t)
			c := d.caller()
			body := map[string]string{"name": "Home", "url": d.dav.URL + "/", "username": "alice", "password": "made-up"}
			d.dav.next(lose(d, c))
			got := send(t.Context(), c.browser, request{method: "POST", path: "/api/v1/accounts/caldav", body: body})
			if got.status != l.status || accounts(d) != "" || len(d.refusals()) != 1 {
				t.Errorf("got %d: %s; accounts %q, %d refusals", got.status, got.body, accounts(d), len(d.refusals()))
			}
		})
		t.Run("CalDAV password/"+l.name, func(t *testing.T) {
			d := newDesk(t)
			c := d.caller()
			p := "/api/v1/accounts/" + d.create("/api/v1/accounts/caldav", map[string]string{"name": "Home", "url": d.dav.URL + "/", "username": "alice", "password": "made-up"})
			credentials := func() (out string) {
				if err := d.Store.Read().QueryRowContext(t.Context(), `SELECT hex(credentials) FROM accounts`).Scan(&out); err != nil {
					t.Fatal(err)
				}
				return out
			}
			before, r := credentials(), request{"PUT", p, map[string]any{"name": "Home", "email": "", "enabled": true, "password": "another"}, d.etag(p)}
			d.dav.next(lose(d, c))
			got := send(t.Context(), c.browser, r)
			if got.status != l.status || credentials() != before || len(d.refusals()) != 1 {
				t.Errorf("got %d: %s; password changed %v, %d refusals", got.status, got.body, credentials() != before, len(d.refusals()))
			}
		})
	}
}

// What an account creates while it is being disabled is not stored, or is
// turned off with the rest, whichever of the two is stored first.
func TestCreatedWhileTheCreatorIsDisabled(t *testing.T) {
	for _, what := range []struct {
		path string
		body map[string]any
	}{
		{"/api/v1/mcp-clients", map[string]any{"name": "new", "enabled": true}},
		{"/api/v1/webhooks", hook("new", true)},
	} {
		for _, createFirst := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/create sent first %v", what.path, createFirst), func(t *testing.T) {
				d := newDesk(t)
				c := d.caller()
				user := "/api/v1/users/" + c.id
				create := request{method: "POST", path: what.path, body: what.body}
				disable := request{"PUT", user, map[string]any{"username": "caller1", "roles": []string{"admin"}, "disabled": true}, d.etag(user)}
				first, second := func() response { return send(t.Context(), d.admin, disable) }, func() response { return send(t.Context(), c.browser, create) }
				if createFirst {
					first, second = second, first
				}
				answers := [2]chan response{make(chan response, 1), make(chan response, 1)}
				err := d.Store.DB.Tx(t.Context(), "test.hold", func(*sqlitedb.Tx) error {
					for i, do := range []func() response{first, second} {
						go func() { answers[i] <- do() }()
						for deadline := time.Now().Add(20 * time.Second); d.Store.WriterQueue() <= i; time.Sleep(time.Millisecond) {
							if time.Now().After(deadline) {
								return fmt.Errorf("request %d does not reach a write", i)
							}
						}
					}
					return nil
				})
				if err != nil {
					t.Fatal(err)
				}
				a, b := <-answers[0], <-answers[1]
				if createFirst {
					a, b = b, a
				}
				if a.status != http.StatusOK {
					t.Fatalf("disable: %d %s", a.status, a.body)
				}

				var list struct {
					Items []createdItem `json:"items"`
				}
				d.admin.Want(http.StatusOK, "GET", what.path, nil, &list)
				switch b.status {
				case http.StatusUnauthorized:
					if len(list.Items) != 0 {
						t.Errorf("a refused create is stored: %+v", list.Items)
					}
				case http.StatusCreated:
					if len(list.Items) != 1 || list.Items[0].Enabled {
						t.Errorf("created by a disabled account: %+v", list.Items)
					}
				default:
					t.Errorf("create: %d %s", b.status, b.body)
				}
			})
		}
	}
}

// Callers who keep access are answered as usual while others lose theirs.
func TestCallersWhoKeepAccessUnderLoad(t *testing.T) {
	const each = 12
	d := newDesk(t)
	var wg sync.WaitGroup
	for i := range 6 {
		c := d.caller()
		client := c.browser
		if i%2 == 1 {
			client = c.token
		}
		keeps := i < 4
		wg.Go(func() {
			for n := range each {
				if !keeps && n == each/2 {
					err := d.Store.DB.Tx(t.Context(), "test.disable", func(tx *sqlitedb.Tx) error { return sessionLosses[1].apply(t.Context(), tx, c.id) })
					if err != nil {
						t.Error(err)
					}
				}
				want := http.StatusCreated
				if !keeps && n >= each/2 {
					want = http.StatusUnauthorized
				}
				got := send(t.Context(), client, request{method: "POST", path: "/api/v1/webhooks", body: hook(fmt.Sprintf("hook-%d-%d", i, n), true)})
				if got.status != want {
					t.Errorf("caller %d, request %d: got %d, want %d: %s", i, n, got.status, want, got.body)
				}
			}
		})
	}
	wg.Wait()
	var list struct {
		Items []createdItem `json:"items"`
	}
	d.admin.Want(http.StatusOK, "GET", "/api/v1/webhooks", nil, &list)
	if want := 4*each + 2*each/2; len(list.Items) != want {
		t.Errorf("%d webhooks, want %d", len(list.Items), want)
	}
}
