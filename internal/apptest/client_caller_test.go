package apptest_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aurimasniekis/go-x/audit"
	"github.com/aurimasniekis/go-x/auditchain"
	"github.com/aurimasniekis/go-x/sqlitedb"
)

// googleEvents holds the events of two Google calendars.
type googleEvents struct {
	mu        sync.Mutex
	calendars map[string]map[string]map[string]any
	// writes counts the requests that ask for a change.
	writes int
	// refuse answers 400 to changes. lose is a method whose answers are lost,
	// after the change is made when made is set.
	refuse bool
	lose   string
	made   bool
}

const firstGoogle, secondGoogle = "me@example.com", "second@example.com"

func (g *googleEvents) set(change func()) {
	g.mu.Lock()
	defer g.mu.Unlock()
	change()
}

func (g *googleEvents) RoundTrip(r *http.Request) (*http.Response, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	var body map[string]any
	if r.Body != nil {
		_ = json.NewDecoder(r.Body).Decode(&body)
		_ = r.Body.Close()
	}
	status, out := g.answer(r, body)
	if r.Method == g.lose {
		return nil, errors.New("the connection was reset")
	}
	rec := httptest.NewRecorder()
	rec.Header().Set("Content-Type", "application/json")
	rec.WriteHeader(status)
	if out != nil {
		_ = json.NewEncoder(rec).Encode(out)
	}
	res := rec.Result()
	res.Request = r
	return res, nil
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
	if r.Method != http.MethodGet {
		g.writes++
		if g.refuse {
			return fail(http.StatusBadRequest)
		}
		if r.Method == g.lose && !g.made {
			return 0, nil
		}
	}
	if id != "" && events[id] == nil {
		return fail(http.StatusNotFound)
	}
	switch r.Method {
	case http.MethodPost:
		id = fmt.Sprint(body["id"])
		if events[id] != nil {
			return fail(http.StatusConflict)
		}
		body["iCalUID"], body["status"] = id+"@google.com", "confirmed"
		events[id] = map[string]any{}
	case http.MethodPatch:
	case http.MethodDelete:
		delete(events, id)
		return http.StatusNoContent, nil
	default:
		if id != "" {
			return http.StatusOK, events[id]
		}
		return http.StatusOK, map[string]any{"items": slices.Collect(maps.Values(events)), "nextSyncToken": "next"}
	}
	maps.Copy(events[id], body)
	events[id]["etag"] = fmt.Sprintf("\"%d\"", g.writes)
	return http.StatusOK, events[id]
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
	calendars, aliases [2]string
	event              string
	// state is what the provider holds.
	state func() string
}

// providers are the two ways to set up an agency.
var providers = map[string]func(d *desk) (names [2]string, state func() string){
	"Google": func(d *desk) ([2]string, func() string) {
		at := time.Now().Add(48 * time.Hour).UTC().Truncate(time.Hour)
		d.google.events = &googleEvents{calendars: map[string]map[string]map[string]any{secondGoogle: {}, firstGoogle: {"meeting": {
			"id": "meeting", "iCalUID": "meeting@google.com", "etag": "\"0\"", "status": "confirmed", "summary": "Meeting",
			"start":     map[string]any{"dateTime": at.Format(time.RFC3339), "timeZone": "UTC"},
			"end":       map[string]any{"dateTime": at.Add(time.Hour).Format(time.RFC3339), "timeZone": "UTC"},
			"attendees": []any{map[string]any{"email": firstGoogle, "self": true, "responseStatus": "needsAction"}},
		}}}}
		signIn(d.t, d.admin, "", "one")
		return [2]string{firstGoogle, secondGoogle}, d.google.events.state
	},
	"CalDAV": func(d *desk) ([2]string, func() string) {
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
		d.create("/api/v1/accounts/caldav", map[string]string{"name": "Test", "url": base + "/", "username": davUser, "password": davPass, "email": "other@example.com"})
		return names, func() string {
			var out string
			for _, u := range urls {
				st, b := dav(d.t, "REPORT", u, `<?xml version="1.0"?><C:calendar-query xmlns:D="DAV:" xmlns:C="urn:ietf:params:xml:ns:caldav"><D:prop><D:getetag/><C:calendar-data/></D:prop>
<C:filter><C:comp-filter name="VCALENDAR"/></C:filter></C:calendar-query>`, map[string]string{"Depth": "1", "Content-Type": "application/xml"})
				if st != http.StatusMultiStatus {
					d.t.Fatalf("REPORT: %d %s", st, b)
				}
				out += b
			}
			return out
		}
	},
}

func newAgency(t *testing.T, provider string) *agency {
	t.Helper()
	if provider == "CalDAV" {
		caldavURL(t)
	}
	a := &agency{desk: newDesk(t)}
	names, state := providers[provider](a.desk)
	a.state = state
	var list struct{ Items []calendarDoc }
	a.admin.Want(http.StatusOK, "GET", "/api/v1/calendars", nil, &list)
	for i, name := range names {
		for _, c := range list.Items {
			if strings.Contains(c.ProviderID, name) {
				a.calendars[i], a.aliases[i] = c.ID, c.Alias
			}
		}
		a.policy(i, "auto_approve")
		if err := a.Syncer.Calendar(t.Context(), a.calendars[i]); err != nil {
			t.Fatal(err)
		}
	}
	if err := a.Store.Read().QueryRowContext(t.Context(), `SELECT id FROM calendar_events WHERE calendar_id = ?`, a.calendars[0]).Scan(&a.event); err != nil {
		t.Fatal(err)
	}
	return a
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
	losses := append(slices.Clone(clientLosses),
		clientLoss{"tool removed", `UPDATE mcp_clients SET tools = '["list_calendars"]' WHERE id = ?1`, false, 403, "tool_not_allowed"})
	for provider := range providers {
		for _, op := range agentOperations {
			t.Run(provider+"/"+op, func(t *testing.T) {
				a := newAgency(t, provider)
				call := a.call(op)
				call.args["idempotency_key"] = "once"
				for endpoint, do := range map[string]func(agent, agentCall) response{"/agent/v1": a.http, "/mcp": a.mcp} {
					a.eachLoss(losses, op, func(name string, l clientLoss, calendar string) {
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
// work and the policy would approve it, as stored right before the provider is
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
		{"not created", "create", http.MethodPost, false, "withdrawn", "the MCP client is turned off; nothing changed", 1, 0},
		{"copied, original not deleted", "move", http.MethodDelete, false, "withdrawn", "", 1, 1},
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
				reason = fmt.Sprintf("the MCP client is turned off; the event is in both calendars: the original stays in %s, and the extra copy in %s can be deleted", a.aliases[0], a.aliases[1])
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
