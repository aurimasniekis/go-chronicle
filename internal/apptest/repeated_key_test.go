package apptest_test

import (
	"maps"
	"net/http"
	"regexp"
	"strings"
	"testing"
)

// endpoints are the two ways an agent asks for a change.
func (a *agency) endpoints() map[string]func(agent, agentCall) response {
	return map[string]func(agent, agentCall) response{"/agent/v1": a.http, "/mcp": a.mcp}
}

// with is the call with one more or another argument.
func (c agentCall) with(name string, value any) agentCall {
	c.args = maps.Clone(c.args)
	c.args[name] = value
	return c
}

// of is the call for another event.
func (c agentCall) of(ref, other string) agentCall {
	c.path = strings.Replace(c.path, ref, other, 1)
	return c.with("ref", other)
}

// applied makes the change with a key, after which the event is gone.
func (a *agency) applied(op string, do func(agent, agentCall) response) (agent, agentCall, change) {
	a.t.Helper()
	by, call := a.agent(), a.call(op).with("idempotency_key", "once")
	first := do(by, call).change(a.t)
	if first.Outcome != "applied" {
		a.t.Fatalf("%+v", first)
	}
	return by, call, first
}

// A move or delete that is sent again with its key once it is applied returns
// the first proposal, though the event it names is gone. The same key with
// another request is refused.
func TestRepeatedKeyWhenTheEventIsGone(t *testing.T) {
	for provider := range providers {
		for _, op := range []string{"move", "delete"} {
			for _, endpoint := range []string{"/agent/v1", "/mcp"} {
				t.Run(provider+"/"+op+endpoint, func(t *testing.T) {
					a := newAgency(t, provider)
					do := a.endpoints()[endpoint]
					by, call, first := a.applied(op, do)
					state, proposals := a.state(), a.count("proposals")

					if again := do(by, call).change(t); again.Outcome != "applied" || again.Proposal.ID != first.Proposal.ID {
						t.Errorf("repeated: %+v", again)
					}
					status := func(want int) int {
						if endpoint == "/mcp" {
							return 0
						}
						return want
					}
					for name, c := range map[string]struct {
						call agentCall
						want int
						says string
					}{
						"another justification": {call.with("justification", "other"), http.StatusConflict, "different request"},
						"another event":         {call.of(a.event, "evt_none"), http.StatusNotFound, "not found"},
						"another key":           {call.with("idempotency_key", "twice"), http.StatusNotFound, "not found"},
					} {
						if r := do(by, c.call); r.status != status(c.want) || !strings.Contains(r.body, c.says) {
							t.Errorf("%s: %d %s", name, r.status, r.body)
						}
					}
					// The key is the client's own.
					if r := do(a.agent(), call); r.status != status(http.StatusNotFound) || !strings.Contains(r.body, "not found") {
						t.Errorf("another client: %d %s", r.status, r.body)
					}
					if a.state() != state || a.count("proposals") != proposals {
						t.Error("a repeated request changed something")
					}
				})
			}
		}
	}
}

// removeAccount removes the account of a calendar.
func (a *agency) removeAccount(calendar string) {
	a.t.Helper()
	var id string
	if err := a.Store.Read().QueryRowContext(a.t.Context(), `SELECT account_id FROM calendars WHERE id = ?`, calendar).Scan(&id); err != nil {
		a.t.Fatal(err)
	}
	p := "/api/v1/accounts/" + id
	a.admin.Want(http.StatusNoContent, "DELETE", p, nil, nil, a.etag(p))
}

// A move or delete that waits for approval, or was rejected, is returned for its
// key also when its event is gone in the meantime.
func TestRepeatedKeyOfAnUnappliedChangeWhenTheEventIsGone(t *testing.T) {
	for _, op := range []string{"move", "delete"} {
		for _, status := range []string{"pending", "rejected"} {
			t.Run(op+"/"+status, func(t *testing.T) {
				a := newAgency(t, "Google")
				a.policy(0, "approval_required")
				by, call := a.agent(), a.call(op).with("idempotency_key", "once")
				first := a.asked(by, call)
				if status == "rejected" {
					p := "/api/v1/proposals/" + first.Proposal.ID
					a.admin.Want(http.StatusOK, "POST", p+"/reject", map[string]any{}, nil, a.etag(p))
				}
				a.policy(0, "auto_approve")
				if got := a.asked(a.agent(), a.call("delete")); got.Outcome != "applied" {
					t.Fatalf("%+v", got)
				}
				if got := a.http(a.agent(), a.call(op)); got.status != http.StatusNotFound {
					t.Fatalf("the event is not gone: %d %s", got.status, got.body)
				}
				for endpoint, do := range a.endpoints() {
					if again := do(by, call).change(t); again.Proposal.ID != first.Proposal.ID || again.Proposal.Status != status {
						t.Errorf("%s: %+v", endpoint, again)
					}
				}
			})
		}
	}
}

var requestID = regexp.MustCompile(`"request_id":"[^"]*"`)

// A client that may no longer read a calendar of its move or delete gets the
// same answer for the key it used as for one it never used. A client that still
// may read gets the first proposal.
func TestRepeatedKeyWithoutAccess(t *testing.T) {
	for provider := range providers {
		for _, op := range []string{"move", "delete"} {
			t.Run(provider+"/"+op, func(t *testing.T) {
				for _, loss := range []struct {
					name, query string
					remove      bool // the account, through the API
					calendar    int
					reads       bool
				}{
					{name: "grant removed", query: `DELETE FROM mcp_grants WHERE client_id = ?1 AND calendar_id = ?2`},
					{name: "calendar hidden", query: `UPDATE calendars SET policy = 'hidden' WHERE ?1 <> '' AND id = ?2`},
					{name: "grant to the target removed", query: `DELETE FROM mcp_grants WHERE client_id = ?1 AND calendar_id = ?2`, calendar: 1},
					{name: "account removed", remove: true},
					{name: "grant lowered to busy time", query: `UPDATE mcp_grants SET access = 'availability' WHERE client_id = ?1 AND calendar_id = ?2`},
					{name: "grant to the target lowered to busy time", query: `UPDATE mcp_grants SET access = 'availability' WHERE client_id = ?1 AND calendar_id = ?2`, calendar: 1},
					{name: "grant lowered to read", query: `UPDATE mcp_grants SET access = 'read' WHERE client_id = ?1 AND calendar_id = ?2`, reads: true},
				} {
					if loss.calendar == 1 && op != "move" {
						continue
					}
					t.Run(loss.name, func(t *testing.T) {
						a := newAgency(t, provider)
						by, call, first := a.applied(op, a.http)
						if loss.remove {
							a.removeAccount(a.calendars[loss.calendar])
						} else if _, err := a.Store.Write().ExecContext(t.Context(), loss.query, by.id, a.calendars[loss.calendar]); err != nil {
							t.Fatal(err)
						}
						for endpoint, do := range a.endpoints() {
							got := do(by, call)
							if loss.reads {
								if again := got.change(t); again.Proposal.ID != first.Proposal.ID {
									t.Errorf("%s: %+v", endpoint, again)
								}
								continue
							}
							never := do(by, call.with("idempotency_key", "never"))
							if got.status != never.status || requestID.ReplaceAllString(got.body, "") != requestID.ReplaceAllString(never.body, "") ||
								!strings.Contains(got.body, "not found") {
								t.Errorf("%s: %d %s, a key never used: %d %s", endpoint, got.status, got.body, never.status, never.body)
							}
						}
					})
				}
			})
		}
	}
}
