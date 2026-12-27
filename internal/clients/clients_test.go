package clients_test

import (
	"net/netip"
	"slices"
	"testing"

	"github.com/aurimasniekis/go-x/auditchain"
	"github.com/aurimasniekis/go-x/sqlitedb"

	"github.com/aurimasniekis/go-chronicle/internal/catalog"
	"github.com/aurimasniekis/go-chronicle/internal/clients"
	"github.com/aurimasniekis/go-chronicle/internal/store"
	"github.com/aurimasniekis/go-chronicle/internal/storetest"
)

type fixture struct {
	clients *clients.Service
	db      *store.Store
	// client is a client with its first token; raw is that token's secret.
	client clients.Client
	raw    string
}

func newFixture(t *testing.T) fixture {
	t.Helper()
	db := storetest.Open(t)
	svc, err := clients.New(db, catalog.New(db))
	if err != nil {
		t.Fatal(err)
	}
	created, err := svc.Create(t.Context(), clients.Input{Name: "Assistant", Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	return fixture{svc, db, created.Client, created.Token}
}

// tokenChanges are the changes of a client's tokens, with the audit action of
// each.
func tokenChanges(t *testing.T, f fixture) map[string]func() error {
	t.Helper()
	ctx, id, tokenID := t.Context(), f.client.ID, f.client.Tokens[0].ID
	name, days := "laptop", 30
	return map[string]func() error{
		"mcp_client.issue_token": func() error {
			raw, tok, err := f.clients.IssueToken(ctx, id, "second", 0)
			if err != nil && (raw != "" || tok.ID != "") {
				t.Errorf("a failed issue returned a token: %+v", tok)
			}
			return err
		},
		"mcp_client.update_token": func() error {
			_, err := f.clients.UpdateToken(ctx, id, tokenID, clients.TokenChange{Name: &name, TTLDays: &days})
			return err
		},
		"mcp_client.revoke_token": func() error { return f.clients.RevokeToken(ctx, id, tokenID) },
		"mcp_client.delete":       func() error { return f.clients.Delete(ctx, id) },
	}
}

func TestTokenChangesAreAudited(t *testing.T) {
	for _, action := range []string{"mcp_client.issue_token", "mcp_client.update_token", "mcp_client.revoke_token", "mcp_client.delete"} {
		t.Run(action, func(t *testing.T) {
			f := newFixture(t)
			if err := tokenChanges(t, f)[action](); err != nil {
				t.Fatal(err)
			}
			events, err := f.db.Chain.Query(t.Context(), auditchain.Filter{Action: action})
			if err != nil || len(events) != 1 {
				t.Fatalf("audit log: %d entries, %v", len(events), err)
			}
		})
	}
}

// A change of tokens and its audit entry are one change: when the entry cannot
// be written, the client and its tokens stay as they were.
func TestTokenChangesNeedTheirAuditEntry(t *testing.T) {
	for _, action := range []string{"mcp_client.issue_token", "mcp_client.update_token", "mcp_client.revoke_token", "mcp_client.delete"} {
		t.Run(action, func(t *testing.T) {
			f, ctx := newFixture(t), t.Context()
			err := f.db.Tx(ctx, "test.audit_down", func(tx *sqlitedb.Tx) error {
				_, err := tx.ExecContext(ctx, `CREATE TRIGGER audit_down BEFORE INSERT ON audit_events BEGIN SELECT RAISE(ABORT, 'audit is unavailable'); END`)
				return err
			})
			if err != nil {
				t.Fatal(err)
			}
			before, err := f.clients.Get(ctx, f.client.ID)
			if err != nil {
				t.Fatal(err)
			}

			if err := tokenChanges(t, f)[action](); err == nil {
				t.Fatal("the change succeeded without its audit entry")
			}
			after, err := f.clients.Get(ctx, f.client.ID)
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(after.Tokens, before.Tokens) {
				t.Errorf("tokens changed: %+v, before %+v", after.Tokens, before.Tokens)
			}
			if _, err := f.clients.Authenticate(ctx, f.raw, netip.Addr{}); err != nil {
				t.Errorf("the token does not work: %v", err)
			}
		})
	}
}
