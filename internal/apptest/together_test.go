package apptest_test

import (
	"context"
	"net/http"
	"net/netip"
	"testing"

	"github.com/aurimasniekis/go-x/auth/rbac"
	"github.com/aurimasniekis/go-x/sqlitedb"

	"github.com/aurimasniekis/terraform-provider-terralink/sdk/linktest"
	"github.com/aurimasniekis/terraform-provider-terralink/sdk/protocol"

	"github.com/aurimasniekis/go-chronicle/internal/catalog"
	"github.com/aurimasniekis/go-chronicle/internal/clients"
	"github.com/aurimasniekis/go-chronicle/internal/policy"
	"github.com/aurimasniekis/go-chronicle/internal/publish"
	"github.com/aurimasniekis/go-chronicle/internal/store"
)

// atEveryWrite sends r while its caller loses access right before the first
// write of the request, then before the second, and so on until the request
// ends before it gets there. A refused request stores nothing at all. It
// returns the answer of the request that went through and how many writes it
// made.
func (d *desk) atEveryWrite(c caller, l loss, r request) (response, int) {
	t := d.t
	t.Helper()
	authorize := d.Store.Authorize
	defer func() { d.Store.Authorize = authorize }()
	for n := 1; ; n++ {
		writes := 0
		d.Store.Authorize = func(ctx context.Context, tx *sqlitedb.Tx, need []rbac.Permission) error {
			if writes++; writes == n {
				if err := l.apply(ctx, tx, c.id); err != nil {
					return err
				}
			}
			return authorize(ctx, tx, need)
		}
		before := d.contents()
		got := send(t.Context(), c.token, r)
		if writes < n {
			return got, writes
		}
		if got.status != l.status {
			t.Fatalf("%s before write %d: got %d, want %d: %s", l.name, n, got.status, l.status, got.body)
		}
		for table, rows := range d.contents() {
			if rows != before[table] {
				t.Errorf("%s before write %d: %s changed:\n%s\nwas\n%s", l.name, n, table, rows, before[table])
			}
		}
	}
}

// What Terraform changes in one operation is stored in one transaction: a
// caller who loses access before any write of it leaves what was there.
func TestTerraformStoresAnOperationTogether(t *testing.T) {
	d := newDesk(t)
	tf := newTerraform(d)
	account, calendar := d.connected()
	admin := d.WithToken(issueToken(d.admin))
	create := func(typeID string, config map[string]any) *linktest.State {
		t.Helper()
		r := tf.resource(typeID, protocol.OpCreate, config, nil, "")
		got := send(t.Context(), admin, r)
		return tf.apply(&got, r)
	}
	// check runs r for a fresh caller and returns the state of the answer.
	check := func(l loss, r request) *linktest.State {
		t.Helper()
		got, writes := d.atEveryWrite(d.caller(), l, r)
		if writes != 1 {
			t.Errorf("%s: %d writes, want 1", r.path, writes)
		}
		return tf.apply(&got, r)
	}
	ctx := t.Context()
	ip := netip.MustParseAddr("127.0.0.1")

	for _, l := range tokenLosses {
		client := map[string]any{
			"name": "Created " + l.name, "grants": map[string]any{calendar: "write"}, "account_grants": map[string]any{account: "read"},
		}
		st := check(l, tf.resource("mcp_client", protocol.OpCreate, client, nil, ""))
		c, err := d.Clients.Authenticate(ctx, st.Values["token"].(string), ip)
		if err != nil || len(c.Grants) != 1 || len(c.AccountGrants) != 1 {
			t.Errorf("%s: created %+v, %v", l.name, c, err)
		}

		// Turned on with less access than it had, and with a new token.
		client = map[string]any{"name": "Changed " + l.name, "enabled": false, "grants": map[string]any{calendar: "write"},
			"account_grants": map[string]any{account: "write"}}
		old := create("mcp_client", client)
		client["enabled"], client["token_version"] = true, 1
		client["grants"], client["account_grants"] = map[string]any{calendar: "read"}, map[string]any{}
		st = check(l, tf.resource("mcp_client", protocol.OpUpdate, client, old, ""))
		c, err = d.Clients.Authenticate(ctx, st.Values["token"].(string), ip)
		if err != nil || len(c.Grants) != 1 || c.Grants[0].Access != policy.GrantRead || len(c.AccountGrants) != 0 || len(c.Tokens) != 1 {
			t.Errorf("%s: changed %+v, %v", l.name, c, err)
		}
		if _, err := d.Clients.Authenticate(ctx, old.Values["token"].(string), ip); err == nil {
			t.Errorf("%s: the replaced token works", l.name)
		}

		hook := map[string]any{"name": "Created " + l.name, "url": "https://hooks.example.com/a"}
		check(l, tf.resource("webhook", protocol.OpCreate, hook, nil, ""))

		hook = map[string]any{"name": "Changed " + l.name, "url": "https://hooks.example.com/a"}
		old = create("webhook", hook)
		hook["url"], hook["secret_version"] = "https://hooks.example.com/b", 1
		st = check(l, tf.resource("webhook", protocol.OpUpdate, hook, old, ""))
		w, err := d.Webhooks.Get(ctx, st.Values["id"].(string))
		secret, _ := st.Values["secret"].(string)
		if err != nil || w.URL != "https://hooks.example.com/b" || secret == "" || secret == old.Values["secret"] || st.Values["secret_hint"] != w.SecretHint {
			t.Errorf("%s: changed %+v, %v", l.name, w, err)
		}
	}
}

// A stored change is answered from its own transaction: a request that ends
// right after the commit gets the answer, not an error.
func TestAStoredChangeIsAnswered(t *testing.T) {
	d := newDesk(t)
	_, calendar := d.connected()
	// ends is a request that is over as soon as its write commits.
	ends := func() (context.Context, context.Context) {
		ctx, cancel := context.WithCancel(t.Context())
		t.Cleanup(cancel)
		return store.ForClient(ctx, "test", func(_ context.Context, tx *sqlitedb.Tx) error {
			tx.AfterCommit(cancel)
			return nil
		}), ctx
	}
	answered := func(what string, request context.Context, err error) {
		t.Helper()
		if err != nil || request.Err() == nil {
			t.Fatalf("%s: %v, request over: %v", what, err, request.Err() != nil)
		}
	}
	cal, err := d.Catalog.Calendar(t.Context(), calendar)
	if err != nil {
		t.Fatal(err)
	}
	ctx, request := ends()
	account, err := d.Catalog.UpdateAccount(ctx, cal.AccountID, catalog.AccountUpdate{Name: "Renamed", Enabled: true}, nil)
	answered("change an account", request, err)
	if account.Name != "Renamed" {
		t.Errorf("changed: %+v", account)
	}

	ctx, request = ends()
	configured, err := d.Catalog.UpdateCalendar(ctx, calendar, catalog.CalendarUpdate{Alias: "renamed", PolicySource: catalog.PolicyFromAccount,
		Publishing: cal.Publishing}, nil)
	answered("configure a calendar", request, err)
	if configured.Alias != "renamed" || configured.Version != cal.Version+1 {
		t.Errorf("configured: %+v", configured)
	}

	ctx, request = ends()
	account, changed, err := d.Catalog.UpdateAccountPolicy(ctx, cal.AccountID, catalog.AccountPolicy{Policy: policy.ReadOnly, Restrictions: cal.Restrictions}, nil)
	answered("set an account's policy", request, err)
	if account.Policy != policy.ReadOnly || len(changed) != 1 {
		t.Errorf("policy set: %+v, %+v", account, changed)
	}

	grants := &clients.Grants{Calendars: []clients.GrantInput{{Calendar: calendar, Access: policy.GrantRead}}}

	ctx, request = ends()
	made, err := d.Clients.CreateWith(ctx, clients.Input{Name: "Agent", Enabled: true}, grants, "")
	answered("create a client", request, err)
	if c := made.Client; made.Token == "" || len(c.Grants) != 1 || c.Grants[0].Calendar == "" || len(c.Tokens) != 1 || c.Version != 1 {
		t.Errorf("created: %+v", c)
	}

	ctx, request = ends()
	c, issued, err := d.Clients.UpdateWith(ctx, made.Client.ID, clients.Input{Name: "Renamed", Enabled: true}, nil, grants,
		&clients.NewToken{Name: "next", Replaces: made.Client.Tokens[0].ID})
	answered("change a client", request, err)
	if c.Name != "Renamed" || c.Version != 2 || issued.Raw == "" || len(c.Tokens) != 1 || c.Tokens[0].ID != issued.ID {
		t.Errorf("changed: %+v", c)
	}

	ctx, request = ends()
	c, err = d.Clients.SetGrants(ctx, c.ID, nil, nil, nil)
	answered("set grants", request, err)
	if c.Version != 3 || len(c.Grants) != 0 {
		t.Errorf("grants set: %+v", c)
	}

	in := publish.WebhookInput{Name: "Hook", URL: "https://hooks.example.com/a", Privacy: "basic"}
	ctx, request = ends()
	w, secret, err := d.Webhooks.Create(ctx, in)
	answered("create a webhook", request, err)
	if w.ID == "" || secret == "" {
		t.Errorf("created: %+v", w)
	}

	in.URL = "https://hooks.example.com/b"
	ctx, request = ends()
	w, err = d.Webhooks.Update(ctx, w.ID, in, nil)
	answered("change a webhook", request, err)
	if w.URL != in.URL || w.Version != 2 {
		t.Errorf("changed: %+v", w)
	}

	ctx, request = ends()
	w, secret, err = d.Webhooks.UpdateAndRotate(ctx, w.ID, in, nil)
	answered("change a webhook and its secret", request, err)
	if secret == "" || secret[len(secret)-4:] != w.SecretHint || w.Version != 4 {
		t.Errorf("rotated: %+v", w)
	}
}

// Saving the status of an account whose calendars are listed and stored is
// Chronicle's own work: the request confirms its caller once.
func TestRefreshSavesTheStatusAsOwnWork(t *testing.T) {
	d := newDesk(t)
	account, _ := d.connected()
	d.sqlDo(`UPDATE accounts SET status = 'error', last_error = 'before' WHERE id = ?`, account)
	got, writes := d.atEveryWrite(d.caller(), tokenLosses[0], request{method: "POST", path: "/api/v1/accounts/" + account + "/refresh"})
	if n := d.count(`SELECT COUNT(*) FROM accounts WHERE status = 'ok' AND id = ?`, account); got.status != http.StatusOK || writes != 1 || n != 1 {
		t.Errorf("got %d: %s; %d writes, status ok %d", got.status, got.body, writes, n)
	}
}

// An account's fields and its new password are stored in one transaction: a
// caller who loses access before any write of it, or whose password is refused,
// leaves what was there.
func TestAccountAndPasswordAreStoredTogether(t *testing.T) {
	d := newDesk(t)
	p := "/api/v1/accounts/" + d.create("/api/v1/accounts/caldav",
		map[string]string{"name": "Home", "url": d.dav.URL + "/", "username": "alice", "password": "made-up"})
	d.admin.Want(http.StatusOK, "PUT", p, map[string]any{"name": "Home", "email": "", "enabled": false}, nil, d.etag(p))
	stored := func() (name, password string, enabled bool) {
		t.Helper()
		err := d.Store.Read().QueryRowContext(t.Context(), `SELECT name, hex(credentials), enabled FROM accounts`).Scan(&name, &password, &enabled)
		if err != nil {
			t.Fatal(err)
		}
		return name, password, enabled
	}
	_, old, _ := stored()
	body := map[string]any{"name": "Work", "email": "", "enabled": true, "password": "another"}

	authorize := d.Store.Authorize
	for _, l := range tokenLosses {
		c, writes := d.caller(), 0
		d.Store.Authorize = func(ctx context.Context, tx *sqlitedb.Tx, need []rbac.Permission) error {
			writes++
			if err := l.apply(ctx, tx, c.id); err != nil {
				return err
			}
			return authorize(ctx, tx, need)
		}
		got := send(t.Context(), c.token, request{"PUT", p, body, d.etag(p)})
		d.Store.Authorize = authorize
		if name, password, enabled := stored(); got.status != l.status || writes != 1 || name != "Home" || password != old || enabled {
			t.Errorf("%s: %d %s; %d writes, name %q, enabled %v, password changed %v", l.name, got.status, got.body, writes, name, enabled, password != old)
		}
	}

	// A password the server refuses, and a change of an account that changed
	// meanwhile, leave what was there.
	wrong := map[string]any{"name": "Work", "email": "", "enabled": true, "password": "wrong"}
	for _, refused := range []struct {
		body   map[string]any
		match  http.Header
		status int
	}{
		{wrong, d.etag(p), http.StatusUnprocessableEntity},
		{body, http.Header{"If-Match": {`"0"`}}, http.StatusPreconditionFailed},
	} {
		got := send(t.Context(), d.admin, request{"PUT", p, refused.body, refused.match})
		if name, password, enabled := stored(); got.status != refused.status || name != "Home" || password != old || enabled {
			t.Errorf("got %d, want %d: %s; name %q, enabled %v, password changed %v", got.status, refused.status, got.body, name, enabled, password != old)
		}
	}

	got := send(t.Context(), d.caller().token, request{"PUT", p, body, d.etag(p)})
	if name, password, enabled := stored(); got.status != http.StatusOK || name != "Work" || password == old || !enabled {
		t.Errorf("got %d: %s; name %q, enabled %v, password changed %v", got.status, got.body, name, enabled, password != old)
	}

	// Only CalDAV accounts have a password.
	account, _ := d.connected()
	p = "/api/v1/accounts/" + account
	before := d.count(`SELECT version FROM accounts WHERE id = ?`, account)
	got = send(t.Context(), d.admin, request{"PUT", p, body, d.etag(p)})
	if after := d.count(`SELECT version FROM accounts WHERE id = ?`, account); got.status != http.StatusUnprocessableEntity || after != before {
		t.Errorf("Google account: %d %s; version %d, was %d", got.status, got.body, after, before)
	}
}
