package clients_test

import (
	"context"
	"net/netip"
	"slices"
	"testing"
	"time"

	"github.com/aurimasniekis/go-x/apperr"
	"github.com/aurimasniekis/go-x/auditchain"
	"github.com/aurimasniekis/go-x/auth/sqlstore"
	"github.com/aurimasniekis/go-x/auth/token"
	"github.com/aurimasniekis/go-x/sqlitedb"
	"github.com/aurimasniekis/go-x/sqlitedb/sqlitetest"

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
	// "test.hold" keeps the writer while other writes line up.
	db := storetest.Open(t, sqlitetest.Exempt("test.hold"))
	svc, err := clients.New(db, catalog.New(db))
	if err != nil {
		t.Fatal(err)
	}
	created, err := svc.Create(own(t), clients.Input{Name: "Assistant", Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	f := fixture{svc, db, created.Client, created.Token}
	f.exec(t, `INSERT INTO accounts (id, slug, provider, name, identity, created_at, updated_at) VALUES ('acc_1', 'home', 'caldav', 'Home', 'alice', 1, 1)`)
	f.exec(t, `INSERT INTO calendars (id, account_id, provider_id, created_at, updated_at) VALUES ('cal_1', 'acc_1', 'home', 1, 1)`)
	f.exec(t, `INSERT INTO proposals (id, number, operation, calendar_id, client_id, requester, status, request, created_at, updated_at)
		VALUES ('prp_1', 1, 'create', 'cal_1', ?, '{}', 'pending', '{}', 1, 1)`, created.Client.ID)
	return f
}

func (f fixture) exec(t *testing.T, query string, args ...any) {
	t.Helper()
	if _, err := f.db.Write().ExecContext(own(t), query, args...); err != nil {
		t.Fatal(err)
	}
}

// proposal is the status of the proposal the client has waiting.
func (f fixture) proposal(t *testing.T) (status string) {
	t.Helper()
	if err := f.db.Write().QueryRowContext(own(t), `SELECT status FROM proposals`).Scan(&status); err != nil {
		t.Fatal(err)
	}
	return status
}

// tokenChanges are the changes of a client's tokens, with the audit action of
// each.
func tokenChanges(t *testing.T, f fixture) map[string]func() error {
	t.Helper()
	ctx, id, tokenID := own(t), f.client.ID, f.client.Tokens[0].ID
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
			events, err := f.db.Chain.Query(own(t), auditchain.Filter{Action: action})
			if err != nil || len(events) != 1 {
				t.Fatalf("audit log: %d entries, %v", len(events), err)
			}
			want := "pending"
			if action == "mcp_client.delete" {
				want = "withdrawn"
			}
			if got := f.proposal(t); got != want {
				t.Errorf("the waiting proposal is %s, want %s", got, want)
			}
		})
	}
}

// A change of tokens and its audit entry are one change: when the entry cannot
// be written, the client and its tokens stay as they were.
func TestTokenChangesNeedTheirAuditEntry(t *testing.T) {
	for _, action := range []string{"mcp_client.issue_token", "mcp_client.update_token", "mcp_client.revoke_token", "mcp_client.delete"} {
		t.Run(action, func(t *testing.T) {
			f, ctx := newFixture(t), own(t)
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
			if got := f.proposal(t); got != "pending" {
				t.Errorf("the waiting proposal is %s", got)
			}
		})
	}
}

// between runs write and, after it read what it needs and before it stores
// anything, change.
func (f fixture) between(t *testing.T, write func(), change func(*sqlitedb.Tx) error) {
	t.Helper()
	done := make(chan struct{})
	err := f.db.DB.Tx(own(t), "test.hold", func(tx *sqlitedb.Tx) error {
		go func() {
			defer close(done)
			write()
		}()
		for deadline := time.Now().Add(20 * time.Second); f.db.WriterQueue() == 0; time.Sleep(time.Millisecond) {
			if time.Now().After(deadline) {
				return context.DeadlineExceeded
			}
		}
		return change(tx)
	})
	if err != nil {
		t.Fatal(err)
	}
	<-done
}

// Deleting a client revokes a token issued while the delete is on its way.
func TestDeleteRevokesATokenIssuedMeanwhile(t *testing.T) {
	f, ctx := newFixture(t), own(t)
	tokens, err := token.NewManager[clients.Scope](token.MustFormat("chronicle", "mcp"),
		sqlstore.Tokens[clients.Scope](f.db.DB, sqlstore.WithTables(store.MCPTables)), token.WithHasher(f.db.Keys.Hasher(store.KeyMCPToken)),
		token.WithNeverExpires(true))
	if err != nil {
		t.Fatal(err)
	}
	var issued token.Record[clients.Scope]
	f.between(t, func() {
		if err := f.clients.Delete(ctx, f.client.ID); err != nil {
			t.Error(err)
		}
	}, func(tx *sqlitedb.Tx) (err error) {
		_, issued, err = tokens.IssueTx(ctx, tx, token.IssueInput[clients.Scope]{OwnerID: f.client.ID, Name: "second", NeverExpires: true})
		return err
	})
	for _, id := range []string{issued.ID, f.client.Tokens[0].ID} {
		if rec, err := tokens.Get(ctx, id); err != nil || !rec.Revoked() {
			t.Errorf("token %s: %+v, %v", id, rec, err)
		}
	}
}

// A token is issued only for a client that exists when it is stored.
func TestIssueForAClientDeletedMeanwhile(t *testing.T) {
	f := newFixture(t)
	f.between(t, func() {
		raw, tok, err := f.clients.IssueToken(own(t), f.client.ID, "second", 0)
		if apperr.CodeOf(err) != apperr.CodeNotFound || raw != "" || tok.ID != "" {
			t.Errorf("issued %+v, %v", tok, err)
		}
	}, func(tx *sqlitedb.Tx) error {
		_, err := tx.ExecContext(own(t), `DELETE FROM mcp_clients`)
		return err
	})
	var count int
	if err := f.db.Read().QueryRowContext(own(t), `SELECT count(*) FROM mcp_auth_tokens`).Scan(&count); err != nil || count != 1 {
		t.Errorf("%d tokens, want the first alone: %v", count, err)
	}
}

// A token works for the client with its owner's ID alone, not for one whose
// slug is that ID. An ID names its client before a slug does.
func TestClientWhoseSlugIsAnotherID(t *testing.T) {
	f, ctx := newFixture(t), own(t)
	if _, err := f.clients.Create(ctx, clients.Input{Name: "Other", Slug: f.client.ID, Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if c, err := f.clients.Get(ctx, f.client.ID); err != nil || c.ID != f.client.ID {
		t.Errorf("read %s, %v", c.ID, err)
	}
	if c, err := f.clients.Authenticate(ctx, f.raw, netip.Addr{}); err != nil || c.ID != f.client.ID {
		t.Errorf("the token is of %s, %v", c.ID, err)
	}
	f.exec(t, `DELETE FROM mcp_clients WHERE id = ?`, f.client.ID)
	if c, err := f.clients.Authenticate(ctx, f.raw, netip.Addr{}); err == nil {
		t.Errorf("the token is accepted for %s", c.Name)
	}
}

// A stored change of a token is answered with the token, also when nothing can
// be read afterwards.
func TestUpdateTokenAnswersWhatIsStored(t *testing.T) {
	f, name := newFixture(t), "laptop"
	f.between(t, func() {
		tok, err := f.clients.UpdateToken(own(t), f.client.ID, f.client.Tokens[0].ID, clients.TokenChange{Name: &name})
		if err != nil || tok.Name != name {
			t.Errorf("answered %+v, %v", tok, err)
		}
	}, func(*sqlitedb.Tx) error { return f.db.Read().Close() })
	var stored string
	if err := f.db.Write().QueryRowContext(own(t), `SELECT name FROM mcp_auth_tokens`).Scan(&stored); err != nil || stored != name {
		t.Errorf("stored %q, %v", stored, err)
	}
}

// own is the context of the test's own writes.
func own(t testing.TB) context.Context { return store.OwnWork(t.Context()) }
