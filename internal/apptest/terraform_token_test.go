package apptest_test

import (
	"context"
	"fmt"
	"net/http"
	"net/netip"
	"reflect"
	"testing"

	"github.com/aurimasniekis/go-x/auditchain"
	"github.com/aurimasniekis/go-x/sqlitedb"

	"github.com/aurimasniekis/terraform-provider-terralink/sdk/linktest"
	"github.com/aurimasniekis/terraform-provider-terralink/sdk/protocol"
)

// sqlDo runs a statement on the database, around the services.
func (d *desk) sqlDo(query string, args ...any) {
	d.t.Helper()
	err := d.Store.DB.Tx(d.t.Context(), "test.sql", func(tx *sqlitedb.Tx) error {
		_, err := tx.ExecContext(d.t.Context(), query, args...)
		return err
	})
	if err != nil {
		d.t.Fatal(err)
	}
}

func (d *desk) count(query string, args ...any) (n int) {
	d.t.Helper()
	if err := d.Store.Read().QueryRowContext(d.t.Context(), query, args...).Scan(&n); err != nil {
		d.t.Fatal(err)
	}
	return n
}

// tokenWorks reports whether an MCP client authenticates with raw.
func (d *desk) tokenWorks(raw string) bool {
	_, err := d.Clients.Authenticate(context.WithoutCancel(d.t.Context()), raw, netip.MustParseAddr("127.0.0.1"))
	return err == nil
}

// A client has exactly one working Terraform token, also when the same update
// arrives more than once, and tokens issued in the web app keep working.
func TestOneTerraformTokenPerClient(t *testing.T) {
	d := newDesk(t)
	tf := newTerraform(d)
	admin := d.WithToken(issueToken(d.admin))
	ctx := t.Context()

	config := map[string]any{"name": "Agent"}
	r := tf.resource("mcp_client", protocol.OpCreate, config, nil, "")
	got := send(ctx, admin, r)
	created := tf.apply(&got, r)
	id := created.Values["id"].(string)
	var web struct {
		Token string `json:"token"`
	}
	d.admin.Want(http.StatusCreated, "POST", "/api/v1/mcp-clients/"+id+"/tokens", map[string]any{"name": "by hand"}, &web)

	issued := []string{created.Values["token"].(string)}
	// oneWorks checks the tokens Terraform got, the one a person issued and
	// the audit log: one entry for each revoked token.
	oneWorks := func(when string) {
		t.Helper()
		working := 0
		for _, raw := range issued {
			if d.tokenWorks(raw) {
				working++
			}
		}
		if working != 1 || !d.tokenWorks(web.Token) {
			t.Errorf("%s: %d Terraform tokens work, the web app's: %v", when, working, d.tokenWorks(web.Token))
		}
		if live := d.count(`SELECT count(*) FROM mcp_auth_tokens WHERE owner_id = ? AND coalesce(revoked_at, 0) = 0`, id); live != 2 {
			t.Errorf("%s: %d live tokens, want 2", when, live)
		}
		revoked := d.count(`SELECT count(*) FROM mcp_auth_tokens WHERE owner_id = ? AND revoked_at > 0`, id)
		entries, err := d.Store.Chain.Query(ctx, auditchain.Filter{Action: "mcp_client.revoke_token"})
		if err != nil || len(entries) != revoked {
			t.Errorf("%s: %d audit entries for %d revoked tokens, %v", when, len(entries), revoked, err)
		}
	}
	// took records the token of an update that went through.
	took := func(got response, r request) *linktest.State {
		t.Helper()
		st := tf.apply(&got, r)
		issued = append(issued, st.Values["token"].(string))
		return st
	}

	config["token_version"] = 1
	r = tf.resource("mcp_client", protocol.OpUpdate, config, created, "")
	took(send(ctx, admin, r), r)
	oneWorks("one update")
	second := took(send(ctx, admin, r), r)
	oneWorks("the same update again")

	answers := make(chan response)
	const copies = 6
	for range copies {
		go func() { answers <- send(ctx, admin, r) }()
	}
	done := 0
	for range copies {
		switch got := <-answers; got.status {
		case http.StatusOK:
			done++
			took(got, r)
		case http.StatusConflict: // another copy stored its change first
		default:
			t.Errorf("a copy: %d %s", got.status, got.body)
		}
	}
	if done == 0 {
		t.Error("no copy went through")
	}
	oneWorks(fmt.Sprintf("%d copies at once", copies))

	config["token_version"] = 2
	r = tf.resource("mcp_client", protocol.OpUpdate, config, second, "")
	took(send(ctx, admin, r), r)
	oneWorks("a raised token_version")
}

// A Terraform token without a purpose is replaced by the ID Terraform holds.
func TestTerraformTokenWithoutPurposeIsReplaced(t *testing.T) {
	d := newDesk(t)
	tf := newTerraform(d)
	admin := d.WithToken(issueToken(d.admin))
	config := map[string]any{"name": "Agent"}
	r := tf.resource("mcp_client", protocol.OpCreate, config, nil, "")
	got := send(t.Context(), admin, r)
	created := tf.apply(&got, r)
	d.sqlDo(`UPDATE mcp_auth_tokens SET purpose = ''`)

	config["token_version"] = 1
	r = tf.resource("mcp_client", protocol.OpUpdate, config, created, "")
	got = send(t.Context(), admin, r)
	st := tf.apply(&got, r)
	if d.tokenWorks(created.Values["token"].(string)) || !d.tokenWorks(st.Values["token"].(string)) {
		t.Error("the token was not replaced")
	}
}

// An update whose last change fails stores none of the earlier ones.
func TestAFailedClientUpdateStoresNothing(t *testing.T) {
	d := newDesk(t)
	tf := newTerraform(d)
	_, calendar := d.connected()
	admin := d.WithToken(issueToken(d.admin))
	ctx := t.Context()
	config := map[string]any{"name": "Agent", "enabled": false, "grants": map[string]any{calendar: "write"}}
	r := tf.resource("mcp_client", protocol.OpCreate, config, nil, "")
	got := send(ctx, admin, r)
	created := tf.apply(&got, r)

	config["enabled"], config["token_version"] = true, 1
	config["grants"] = map[string]any{calendar: "read"}
	r = tf.resource("mcp_client", protocol.OpUpdate, config, created, "")
	audit := func() []auditchain.Record {
		t.Helper()
		list, err := d.Store.Chain.Query(ctx, auditchain.Filter{Newest: true})
		if err != nil {
			t.Fatal(err)
		}
		return list
	}
	// Revoking the replaced token comes after every other change.
	d.sqlDo(`CREATE TRIGGER fail_revoke BEFORE UPDATE ON mcp_auth_tokens WHEN NEW.revoked_at > 0 BEGIN SELECT RAISE(ABORT, 'made to fail'); END`)
	before, entries := d.contents(), audit()
	if got := send(ctx, admin, r); got.status < http.StatusInternalServerError {
		t.Fatalf("got %d: %s", got.status, got.body)
	}
	for table, rows := range d.contents() {
		if rows != before[table] {
			t.Errorf("%s changed:\n%s\nwas\n%s", table, rows, before[table])
		}
	}
	if after := audit(); !reflect.DeepEqual(after, entries) {
		t.Errorf("the audit log changed: %d entries, was %d", len(after), len(entries))
	}

	d.sqlDo(`DROP TRIGGER fail_revoke`)
	got = send(ctx, admin, r)
	st := tf.apply(&got, r)
	if d.tokenWorks(created.Values["token"].(string)) || !d.tokenWorks(st.Values["token"].(string)) {
		t.Error("the token was not replaced")
	}
}
