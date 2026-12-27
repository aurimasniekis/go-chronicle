package store

import (
	"log/slog"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/aurimasniekis/go-x/sqlitedb"
)

// A database from before several Google clients: its Google accounts, pending
// sign-ins and watch channels belong to the client named default.
func TestMigrationGoogleClients(t *testing.T) {
	ctx := t.Context()
	db, err := sqlitedb.Open(ctx, filepath.Join(t.TempDir(), "chronicle.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	log := slog.New(slog.DiscardHandler)
	if err := migrateTo(ctx, db, log, 7); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`INSERT INTO accounts (id, slug, provider, name, identity, created_at, updated_at)
			VALUES ('acc_g', 'me', 'google', 'me@example.com', 'me@example.com', 1, 1)`,
		`INSERT INTO accounts (id, slug, provider, name, identity, created_at, updated_at)
			VALUES ('acc_d', 'dav', 'caldav', 'dav', 'me@dav.example.com/home/', 1, 1)`,
		`INSERT INTO calendars (id, account_id, provider_id, created_at, updated_at) VALUES ('cal_g', 'acc_g', 'primary', 1, 1)`,
		`INSERT INTO google_channels (calendar_id, channel_id, resource_id, token_hash, address, expires_at, created_at)
			VALUES ('cal_g', 'gch_1', 'res-1', x'00', 'https://chronicle.example.com/hooks/google', 1, 1)`,
		`INSERT INTO oauth_states (state_hash, user_id, session_id, verifier, expires_at, created_at) VALUES ('s', 'u', 'x', x'00', 1, 1)`,
	} {
		if _, err := db.Write().ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	if err := migrate(ctx, db, log); err != nil {
		t.Fatal(err)
	}

	for id, want := range map[string]string{"acc_g": "default", "acc_d": ""} {
		var client string
		if err := db.Read().QueryRowContext(ctx, `SELECT google_client FROM accounts WHERE id = ?`, id).Scan(&client); err != nil || client != want {
			t.Fatalf("account %s client %q (%v), want %q", id, client, err, want)
		}
	}
	for _, q := range []string{`SELECT google_client FROM google_channels`, `SELECT google_client FROM oauth_states`} {
		var client string
		if err := db.Read().QueryRowContext(ctx, q).Scan(&client); err != nil || client != "default" {
			t.Fatalf("%s: %q %v", q, client, err)
		}
	}

	// Stored clients: names as in configuration, default reserved.
	for name, ok := range map[string]bool{"work": true, "work_2-eu": true, "default": false, "Work": false, "-work": false,
		"wo rk": false, "": false, "a23456789012345678901234567890123": false} {
		_, err := db.Write().ExecContext(ctx, `INSERT INTO google_clients (name, client_id, created_at, updated_at)
			VALUES (?, '1234-abc.apps.googleusercontent.com', 1, 1)`, name)
		if (err == nil) != ok {
			t.Errorf("client name %q: %v", name, err)
		}
	}
}

// MCP clients and webhooks from before the creator was stored take it from the
// one audit entry about their creation, if that names a person.
func TestMigrationCreators(t *testing.T) {
	ctx := t.Context()
	db, err := sqlitedb.Open(ctx, filepath.Join(t.TempDir(), "chronicle.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	log := slog.New(slog.DiscardHandler)
	if err := migrateTo(ctx, db, log, 8); err != nil {
		t.Fatal(err)
	}
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := db.Write().ExecContext(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	type entry struct{ action, outcome, actorKind, actorID, via string }
	seq := 0
	var checks []func()
	for _, kind := range []struct{ table, name string }{{"mcp_clients", "mcp_client"}, {"webhooks", "webhook"}} {
		cases := map[string]struct {
			entries []entry
			want    string
		}{
			"session":    {[]entry{{"create", "success", "user", "usr_a", ""}, {"update", "success", "user", "usr_b", ""}}, "usr_a"},
			"token":      {[]entry{{"create", "success", "user", "usr_a", "token tok_1"}}, "usr_a"},
			"system":     {[]entry{{"create", "success", "system", "cli", ""}}, ""},
			"pruned":     {[]entry{{"update", "success", "user", "usr_b", ""}}, ""},
			"unrecorded": {nil, ""},
			"refused":    {[]entry{{"create", "denied", "user", "usr_b", ""}}, ""},
			"ambiguous":  {[]entry{{"create", "success", "user", "usr_a", ""}, {"create", "success", "user", "usr_b", ""}}, ""},
		}
		for id, c := range cases {
			if kind.table == "webhooks" {
				exec(`INSERT INTO webhooks (id, slug, name, url, secret, created_at, updated_at) VALUES (?, ?, ?, 'https://hooks.example.com/', x'00', 1, 1)`, id, id, id)
			} else {
				exec(`INSERT INTO mcp_clients (id, slug, name, created_at, updated_at) VALUES (?, ?, ?, 1, 1)`, id, id, id)
			}
			for _, e := range c.entries {
				seq++
				exec(`INSERT INTO audit_events VALUES (?, ?, 1, ?, ?, '', ?, ?, '', ?, '', '', ?, ?, '', '', '', '', '', '', '{}', x'', x'', x'')`,
					seq, strconv.Itoa(seq), kind.name+"."+e.action, e.outcome, e.actorKind, e.actorID, e.via, kind.name, id)
			}
		}
		checks = append(checks, func() {
			for id, c := range cases {
				var got string
				var enabled bool
				err := db.Read().QueryRowContext(ctx, `SELECT created_by, enabled FROM `+kind.table+` WHERE id = ?`, id).Scan(&got, &enabled)
				if err != nil || got != c.want || !enabled {
					t.Errorf("%s %s: creator %q, enabled %v (%v), want %q and enabled", kind.table, id, got, enabled, err, c.want)
				}
			}
		})
	}
	if err := migrate(ctx, db, log); err != nil {
		t.Fatal(err)
	}
	for _, check := range checks {
		check()
	}
}
