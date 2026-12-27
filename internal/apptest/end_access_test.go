package apptest_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/aurimasniekis/go-x/auditchain"

	"github.com/aurimasniekis/go-chronicle/internal/apptest"
)

const bobPassword = "bob has a long password"

type createdItem struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	Enabled       bool   `json:"enabled"`
	CreatedBy     string `json:"created_by"`
	CreatedByName string `json:"created_by_name"`
}

// office is a server where bob, a manager, and the administrator each have an
// API token and created an MCP client and a webhook. Bob created a second pair
// with his token. The creator of a third pair is unknown.
type office struct {
	*apptest.Server
	admin, bob         *apptest.Client
	bobID              string
	bobToken, admToken string
	// mcp holds the token of each client by the client's name.
	mcp map[string]string
}

func issueToken(c *apptest.Client) string {
	var out struct {
		Token string `json:"token"`
	}
	c.Want(http.StatusCreated, "POST", "/api/v1/auth/tokens", map[string]any{"name": "script"}, &out)
	return out.Token
}

func newOffice(t *testing.T) *office {
	t.Helper()
	o := &office{Server: apptest.New(t), mcp: map[string]string{}}
	o.admin = o.Admin()
	var bob createdItem
	o.admin.Want(http.StatusCreated, "POST", "/api/v1/users", map[string]any{"username": "bob", "password": bobPassword, "roles": []string{"manager"}}, &bob)
	o.bobID = bob.ID
	o.bob = o.SignIn("bob", bobPassword)
	o.bobToken, o.admToken = issueToken(o.bob), issueToken(o.admin)

	for name, c := range map[string]*apptest.Client{"bob": o.bob, "bob-token": o.WithToken(o.bobToken), "admin": o.admin, "unknown": o.admin} {
		var created struct {
			Token string `json:"token"`
		}
		c.Want(http.StatusCreated, "POST", "/api/v1/mcp-clients", map[string]any{"name": name, "enabled": true}, &created)
		o.mcp[name] = created.Token
		c.Want(http.StatusCreated, "POST", "/api/v1/webhooks", hook(name, true), nil)
	}
	for _, table := range []string{"mcp_clients", "webhooks"} {
		o.exec(t, `UPDATE `+table+` SET created_by = '' WHERE name = 'unknown'`)
	}
	return o
}

func hook(name string, enabled bool) map[string]any {
	return map[string]any{"name": name, "url": "https://hooks.example.com/" + name, "enabled": enabled, "calendars": []string{}, "event_types": []string{}, "privacy": "basic"}
}

func (o *office) exec(t *testing.T, query string, args ...any) {
	t.Helper()
	if _, err := o.Store.Write().ExecContext(t.Context(), query, args...); err != nil {
		t.Fatal(err)
	}
}

func (o *office) items(path string) map[string]createdItem {
	var list struct {
		Items []createdItem `json:"items"`
	}
	o.WithToken(o.admToken).Want(http.StatusOK, "GET", path, nil, &list)
	out := map[string]createdItem{}
	for _, i := range list.Items {
		out[i.Name] = i
	}
	return out
}

// status is what a GET answers.
func status(t *testing.T, c *apptest.Client, path string) int {
	t.Helper()
	res := c.Do(t.Context(), "GET", path, nil, nil)
	_ = res.Body.Close()
	return res.StatusCode
}

// check requires that bob's API token works, and what bob created is on, as
// said, and that everything of others is on.
func (o *office) check(t *testing.T, tokenWorks, createdOn bool) {
	t.Helper()
	answer := func(ok bool) int {
		if ok {
			return http.StatusOK
		}
		return http.StatusUnauthorized
	}
	if got := status(t, o.WithToken(o.bobToken), "/api/v1/calendars"); got != answer(tokenWorks) {
		t.Errorf("bob's API token: %d, want %d", got, answer(tokenWorks))
	}
	mcp, hooks := o.items("/api/v1/mcp-clients"), o.items("/api/v1/webhooks")
	for name, raw := range o.mcp {
		on := createdOn || name != "bob" && name != "bob-token"
		if mcp[name].Enabled != on {
			t.Errorf("MCP client %s: enabled %v, want %v", name, mcp[name].Enabled, on)
		}
		if got := status(t, o.WithToken(raw), "/agent/v1/calendars"); got != answer(on) {
			t.Errorf("token of MCP client %s: %d, want %d", name, got, answer(on))
		}
		if hooks[name].Enabled != on {
			t.Errorf("webhook %s: enabled %v, want %v", name, hooks[name].Enabled, on)
		}
	}
}

func (o *office) audited(t *testing.T, action string) int {
	t.Helper()
	events, err := o.Store.Chain.Query(t.Context(), auditchain.Filter{Action: action})
	if err != nil {
		t.Fatal(err)
	}
	return len(events)
}

// putBob changes bob's account as the administrator.
func (o *office) putBob(status int, change map[string]any) {
	body := map[string]any{"username": "bob", "roles": []string{"manager"}}
	for k, v := range change {
		body[k] = v
	}
	h := o.admin.Want(http.StatusOK, "GET", "/api/v1/users/"+o.bobID, nil, nil)
	o.admin.Want(status, "PUT", "/api/v1/users/"+o.bobID, body, nil, http.Header{"If-Match": {h.Get("ETag")}})
}

// accountChanges are the changes that end access by the administrator.
var accountChanges = []struct {
	name        string
	action      string
	ok          int
	disablesOwn bool
	do          func(o *office, status int)
}{
	{"disable", "user.update", http.StatusOK, true, func(o *office, s int) { o.putBob(s, map[string]any{"disabled": true}) }},
	{"delete", "user.delete", http.StatusNoContent, true, func(o *office, s int) { o.admin.Want(s, "DELETE", "/api/v1/users/"+o.bobID, nil, nil) }},
	{"password reset", "user.update", http.StatusOK, false, func(o *office, s int) { o.putBob(s, map[string]any{"password": "a password the admin chose"}) }},
	{"two-factor reset", "user.reset_two_factor", http.StatusNoContent, false, func(o *office, s int) {
		o.admin.Want(s, "POST", "/api/v1/users/"+o.bobID+"/reset-two-factor", nil, nil)
	}},
}

// Disabling or deleting an account and resetting its password or two-factor
// revoke its API tokens. Only the first two turn off what the account created.
func TestAccountChangesEndAccess(t *testing.T) {
	for _, tc := range accountChanges {
		t.Run(tc.name, func(t *testing.T) {
			o := newOffice(t)
			o.check(t, true, true)
			tc.do(o, tc.ok)
			o.check(t, false, !tc.disablesOwn)
			want := 0
			if tc.disablesOwn {
				want = 2
			}
			for _, action := range []string{"mcp_client.disable", "webhook.disable"} {
				if got := o.audited(t, action); got != want {
					t.Errorf("%s: %d audit entries, want %d", action, got, want)
				}
			}
		})
	}
}

// Changing one's own password keeps API tokens, MCP clients and webhooks.
func TestOwnPasswordChangeKeepsAccess(t *testing.T) {
	o := newOffice(t)
	o.bob.Want(http.StatusOK, "POST", "/api/v1/auth/password", map[string]any{"current_password": bobPassword, "new_password": "bob chose a new password"}, nil)
	o.SignIn("bob", "bob chose a new password")
	o.check(t, true, true)
}

// An account change, the revoked tokens, what is turned off and every audit
// entry are stored together or not at all.
func TestAccountChangesNeedTheirAuditEntries(t *testing.T) {
	for _, tc := range accountChanges {
		actions := []string{tc.action}
		if tc.disablesOwn {
			actions = append(actions, "mcp_client.disable", "webhook.disable")
		}
		for _, action := range actions {
			t.Run(tc.name+"/"+action, func(t *testing.T) {
				o := newOffice(t)
				o.exec(t, `CREATE TRIGGER audit_down BEFORE INSERT ON audit_events WHEN NEW.action = '`+action+`'
					BEGIN SELECT RAISE(ABORT, 'audit is unavailable'); END`)
				tc.do(o, http.StatusInternalServerError)
				o.check(t, true, true)
				if got := status(t, o.bob, "/api/v1/calendars"); got != http.StatusOK {
					t.Errorf("bob's session: %d", got)
				}
				o.SignIn("bob", bobPassword)
			})
		}
	}
}

// An account that is enabled again has no API tokens, and what it created
// stays off until someone turns it on. From then on it stays on.
func TestEnabledAccountStartsWithoutAccess(t *testing.T) {
	o := newOffice(t)
	o.putBob(http.StatusOK, map[string]any{"disabled": true})
	// A live token of a disabled account, as a restored row would be.
	o.exec(t, `UPDATE auth_api_tokens SET revoked_at = 0 WHERE owner_id = ?`, o.bobID)
	o.putBob(http.StatusOK, nil)
	o.check(t, false, false)

	turnOn := func(path string, body map[string]any, id string) {
		h := o.admin.Want(http.StatusOK, "GET", path+id, nil, nil)
		o.admin.Want(http.StatusOK, "PUT", path+id, body, nil, http.Header{"If-Match": {h.Get("ETag")}})
	}
	mcp, hooks := o.items("/api/v1/mcp-clients"), o.items("/api/v1/webhooks")
	o.putBob(http.StatusOK, map[string]any{"disabled": true})
	for _, name := range []string{"bob", "bob-token"} {
		turnOn("/api/v1/mcp-clients/", map[string]any{"name": name, "enabled": true}, mcp[name].ID)
		turnOn("/api/v1/webhooks/", hook(name, true), hooks[name].ID)
	}
	o.check(t, false, true)
	// Another change of the disabled account.
	o.putBob(http.StatusOK, map[string]any{"disabled": true, "display_name": "Bob"})
	o.check(t, false, true)
	if got := o.items("/api/v1/mcp-clients")["bob"].CreatedBy; got != o.bobID {
		t.Errorf("turning a client on changed its creator to %q", got)
	}
}

// The creator is shown by ID and name, for a creation through an API token
// too. After the account is deleted the ID stays, and what it created can
// still be changed and removed.
func TestCreatorIsShown(t *testing.T) {
	o := newOffice(t)
	for _, path := range []string{"/api/v1/mcp-clients", "/api/v1/webhooks"} {
		items := o.items(path)
		for name, want := range map[string][2]string{"bob": {o.bobID, "bob"}, "bob-token": {o.bobID, "bob"}, "unknown": {"", ""}} {
			if got := [2]string{items[name].CreatedBy, items[name].CreatedByName}; got != want {
				t.Errorf("%s: creator of %s is %q, want %q", path, name, got, want)
			}
		}
		if items["admin"].CreatedByName != apptest.AdminName {
			t.Errorf("%s: %+v", path, items["admin"])
		}
	}
	o.admin.Want(http.StatusNoContent, "DELETE", "/api/v1/users/"+o.bobID, nil, nil)
	for _, path := range []string{"/api/v1/mcp-clients", "/api/v1/webhooks"} {
		bob := o.items(path)["bob"]
		if bob.CreatedBy != o.bobID || bob.CreatedByName != "" {
			t.Errorf("%s: creator after the delete: %+v", path, bob)
		}
		o.admin.Want(http.StatusNoContent, "DELETE", path+"/"+bob.ID, nil, nil)
		if _, ok := o.items(path)["bob"]; ok {
			t.Errorf("%s: not removed", path)
		}
	}
}

// An administrator may disable or delete their own account while another one is
// left. The last one stays, with everything it created.
func TestAdministratorEndsOwnAccess(t *testing.T) {
	for _, way := range []string{"disable", "delete"} {
		t.Run(way, func(t *testing.T) {
			o := newOffice(t)
			var me struct {
				User struct {
					ID string `json:"id"`
				} `json:"user"`
			}
			o.admin.Want(http.StatusOK, "GET", "/api/v1/auth/me", nil, &me)
			path := "/api/v1/users/" + me.User.ID
			end := func(refused bool) {
				h := o.admin.Want(http.StatusOK, "GET", path, nil, nil)
				if way == "delete" {
					want := http.StatusNoContent
					if refused {
						want = http.StatusConflict
					}
					o.admin.Want(want, "DELETE", path, nil, nil)
					return
				}
				want := http.StatusOK
				if refused {
					want = http.StatusConflict
				}
				o.admin.Want(want, "PUT", path, map[string]any{"username": apptest.AdminName, "roles": []string{"admin"}, "disabled": true}, nil,
					http.Header{"If-Match": {h.Get("ETag")}})
			}
			end(true)
			o.check(t, true, true)

			o.admin.Want(http.StatusCreated, "POST", "/api/v1/users", map[string]any{"username": "carol", "password": bobPassword, "roles": []string{"admin"}}, nil)
			end(false)
			for what, c := range map[string]*apptest.Client{"session": o.admin, "API token": o.WithToken(o.admToken)} {
				if got := status(t, c, "/api/v1/calendars"); got != http.StatusUnauthorized {
					t.Errorf("%s: %d", what, got)
				}
			}
			o.admToken = issueToken(o.SignIn("carol", bobPassword))
			for _, list := range []string{"/api/v1/mcp-clients", "/api/v1/webhooks"} {
				for name, i := range o.items(list) {
					if i.Enabled != (name != "admin") {
						t.Errorf("%s %s: enabled %v", list, name, i.Enabled)
					}
				}
			}
		})
	}
}

// receiver is a webhook endpoint that answers 500 after calling during.
type receiver struct {
	hits   atomic.Int32
	during func()
}

func (r *receiver) RoundTrip(req *http.Request) (*http.Response, error) {
	r.hits.Add(1)
	if r.during != nil {
		r.during()
	}
	rec := httptest.NewRecorder()
	rec.WriteHeader(http.StatusInternalServerError)
	res := rec.Result()
	res.Request = req
	return res, nil
}

// Deliveries queued for a webhook that is turned off are dropped: they do not
// go out after it is turned on again. That holds for one being attempted
// meanwhile too.
func TestTurnedOffWebhookDropsQueuedDeliveries(t *testing.T) {
	type delivery struct {
		ID        string `json:"id"`
		Status    string `json:"status"`
		LastError string `json:"last_error"`
	}
	for _, way := range []string{"account disabled", "account deleted", "turned off by hand"} {
		for _, inFlight := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/in flight %v", way, inFlight), func(t *testing.T) {
				o, r := newOffice(t), &receiver{}
				o.Webhooks.Client = &http.Client{Transport: r}
				id := o.items("/api/v1/webhooks")["bob"].ID
				path := "/api/v1/webhooks/" + id
				set := func(on bool) {
					h := o.admin.Want(http.StatusOK, "GET", path, nil, nil)
					o.admin.Want(http.StatusOK, "PUT", path, hook("bob", on), nil, http.Header{"If-Match": {h.Get("ETag")}})
				}
				off := func() {
					switch way {
					case "account disabled":
						o.putBob(http.StatusOK, map[string]any{"disabled": true})
					case "account deleted":
						o.admin.Want(http.StatusNoContent, "DELETE", "/api/v1/users/"+o.bobID, nil, nil)
					default:
						set(false)
					}
				}
				var queued delivery
				if inFlight {
					r.during = off
				}
				o.admin.Want(http.StatusOK, "POST", path+"/test", nil, &queued)
				if !inFlight {
					if queued.Status != "failed" {
						t.Fatalf("the delivery is not waiting for another attempt: %+v", queued)
					}
					off()
				}
				set(true)

				var list struct {
					Items []delivery `json:"items"`
				}
				o.admin.Want(http.StatusOK, "GET", path+"/deliveries", nil, &list)
				want := delivery{queued.ID, "dead", "the webhook is disabled"}
				if !slices.Equal(list.Items, []delivery{want}) {
					t.Errorf("deliveries: %+v, want %+v", list.Items, want)
				}
				if got := r.hits.Load(); got != 1 {
					t.Errorf("%d requests, want the first attempt alone", got)
				}
			})
		}
	}
}

// held is a webhook endpoint that keeps the first request of the named webhook
// waiting until release is closed.
type held struct {
	name     string
	sending  chan struct{}
	release  chan struct{}
	mu       sync.Mutex
	requests map[string]int
}

func (h *held) RoundTrip(req *http.Request) (*http.Response, error) {
	name := strings.TrimPrefix(req.URL.Path, "/")
	h.mu.Lock()
	h.requests[name]++
	first := name == h.name && h.requests[name] == 1
	h.mu.Unlock()
	if first {
		close(h.sending)
		<-h.release
	}
	rec := httptest.NewRecorder()
	rec.WriteHeader(http.StatusInternalServerError)
	res := rec.Result()
	res.Request = req
	return res, nil
}

func (h *held) count(name string) int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.requests[name]
}

// Of the deliveries picked up together, those dropped while an earlier one is
// being sent do not go out, though the webhook is on again by their turn.
func TestDeliveriesDroppedDuringARoundAreNotSent(t *testing.T) {
	for _, way := range []string{"account disabled", "turned off by hand"} {
		t.Run(way, func(t *testing.T) {
			o := newOffice(t)
			hooks := o.items("/api/v1/webhooks")
			bob, other := hooks["bob"].ID, hooks["admin"].ID
			r := &held{name: "none", sending: make(chan struct{}), release: make(chan struct{}), requests: map[string]int{}}
			o.Webhooks.Client = &http.Client{Transport: r}
			// Two deliveries waiting for bob's webhook, and one of another that
			// comes after them.
			for i, id := range []string{bob, bob, other} {
				var queued struct {
					ID string `json:"id"`
				}
				o.admin.Want(http.StatusOK, "POST", "/api/v1/webhooks/"+id+"/test", nil, &queued)
				o.exec(t, `UPDATE webhook_deliveries SET next_attempt_at = ? WHERE id = ?`, i+1, queued.ID)
			}
			r.name, r.requests = "bob", map[string]int{}

			ctx, cancel := context.WithCancel(t.Context())
			done := make(chan struct{})
			go func() {
				defer close(done)
				o.Webhooks.Run(ctx)
			}()
			stop := sync.OnceFunc(func() {
				cancel()
				<-done
			})
			release := sync.OnceFunc(func() { close(r.release) })
			t.Cleanup(func() {
				release()
				stop()
			})
			wait := func(what string, ok func() bool) {
				t.Helper()
				for range 500 {
					if ok() {
						return
					}
					time.Sleep(10 * time.Millisecond)
				}
				t.Fatalf("%s did not happen", what)
			}
			wait("the first request", func() bool { return r.count("bob") == 1 })

			path := "/api/v1/webhooks/" + bob
			set := func(on bool) {
				h := o.admin.Want(http.StatusOK, "GET", path, nil, nil)
				o.admin.Want(http.StatusOK, "PUT", path, hook("bob", on), nil, http.Header{"If-Match": {h.Get("ETag")}})
			}
			if way == "account disabled" {
				o.putBob(http.StatusOK, map[string]any{"disabled": true})
			} else {
				set(false)
			}
			set(true)
			release()
			wait("the delivery of the other webhook", func() bool { return r.count("admin") == 1 })
			stop()

			if got := r.count("bob"); got != 1 {
				t.Errorf("%d requests to the webhook, want the one already being sent", got)
			}
		})
	}
}
