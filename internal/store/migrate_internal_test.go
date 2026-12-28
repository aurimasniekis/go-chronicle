package store

import (
	"log/slog"
	"path/filepath"
	"strconv"
	"strings"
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

// A disabled account holds no API token after the upgrade, and a webhook that
// is off has no delivery waiting.
func TestMigrationDisabledAccountsAndWebhooks(t *testing.T) {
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
	for id, disabled := range map[string]int{"usr_on": 0, "usr_off": 1} {
		exec(`INSERT INTO users (id, username, disabled, created_at, updated_at) VALUES (?, ?, ?, 1, 1)`, id, id, disabled)
	}
	for _, tok := range []struct {
		table, id, owner string
		revoked          int
	}{
		{"auth_api_tokens", "of_enabled", "usr_on", 0},
		{"auth_api_tokens", "of_disabled", "usr_off", 0},
		{"auth_api_tokens", "revoked_before", "usr_off", 5},
		{MCPTables.APITokens, "mcp", "usr_off", 0},
	} {
		exec(`INSERT INTO `+tok.table+` VALUES (?, ?, '', ?, '', '', '', '{}', '', 1, 0, 0, '', ?)`, tok.id, []byte(tok.id), tok.owner, tok.revoked)
	}
	for id, enabled := range map[string]int{"on": 1, "off": 0} {
		exec(`INSERT INTO webhooks (id, slug, name, url, secret, enabled, created_at, updated_at) VALUES (?, ?, ?, 'https://hooks.example.com/', x'00', ?, 1, 1)`, id, id, id, enabled)
		for _, status := range []string{"pending", "failed", "succeeded", "dead"} {
			exec(`INSERT INTO webhook_deliveries (id, webhook_id, event_id, event_type, payload, status, next_attempt_at, created_at)
				VALUES (?, ?, ?, 'webhook.test', x'00', ?, 1, 1)`, id+" "+status, id, status, status)
		}
	}
	if err := migrate(ctx, db, log); err != nil {
		t.Fatal(err)
	}

	value := func(query string, args ...any) (v string) {
		t.Helper()
		if err := db.Read().QueryRowContext(ctx, query, args...).Scan(&v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	for id, want := range map[string]string{"of_enabled": "live", "of_disabled": "revoked now", "revoked_before": "5"} {
		got := value(`SELECT CASE WHEN revoked_at = 0 THEN 'live' WHEN revoked_at > (unixepoch() - 60) * 1000 THEN 'revoked now'
			ELSE revoked_at END FROM auth_api_tokens WHERE id = ?`, id)
		if got != want {
			t.Errorf("API token %s: %s, want %s", id, got, want)
		}
	}
	if got := value(`SELECT revoked_at FROM ` + MCPTables.APITokens + ` WHERE id = 'mcp'`); got != "0" {
		t.Errorf("MCP token revoked at %s", got)
	}
	for id, want := range map[string]string{
		"on pending": "pending", "on failed": "failed", "on succeeded": "succeeded", "on dead": "dead",
		"off pending": "dead", "off failed": "dead", "off succeeded": "succeeded", "off dead": "dead",
	} {
		if got := value(`SELECT status FROM webhook_deliveries WHERE id = ?`, id); got != want {
			t.Errorf("delivery %s: %s, want %s", id, got, want)
		}
	}
}

// Events from before the owner was stored belong to the client whose applied
// create made them, also after a move or a split, and to nobody without proof.
func TestMigrationEventOwner(t *testing.T) {
	ctx := t.Context()
	db, err := sqlitedb.Open(ctx, filepath.Join(t.TempDir(), "chronicle.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	log := slog.New(slog.DiscardHandler)
	if err := migrateTo(ctx, db, log, 9); err != nil {
		t.Fatal(err)
	}
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := db.Write().ExecContext(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO accounts (id, slug, provider, name, created_at, updated_at) VALUES ('acc', 'dav', 'caldav', 'dav', 1, 1)`)
	exec(`INSERT INTO calendars (id, account_id, provider_id, created_at, updated_at) VALUES ('cal', 'acc', 'home', 1, 1)`)
	// The proposals: the event each names, and the one it made or changed. The
	// client is NULL for a person's.
	number := 0
	proposal := func(op, scope string, client any, status, from, to string) {
		t.Helper()
		number++
		exec(`INSERT INTO proposals (id, number, operation, calendar_id, event_id, scope, client_id, requester, status, request, result_event_id, created_at, updated_at)
			VALUES (?1, ?1, ?2, 'cal', nullif(?3, ''), ?4, ?5, '{}', ?6, '{}', ?7, 1, 1)`, number, op, from, scope, client, status, to)
	}
	execution := func(op, client, state, result string) {
		t.Helper()
		number++
		exec(`INSERT INTO change_executions (id, client_id, calendar_id, operation, state, request, result, started_at) VALUES (?, ?, 'cal', ?, ?, '{}', ?, 1)`,
			number, client, op, state, result)
	}
	const later, series, one = "this_and_future", "entire_series", "this_occurrence"
	want := map[string]string{}

	want["created"] = "a"
	proposal("create", "", "a", "applied", "", "created")
	proposal("update", "", "b", "applied", "created", "created")
	proposal("respond", "", "b", "applied", "created", "created")
	want["by a person"] = ""
	proposal("create", "", nil, "applied", "", "by a person")
	want["only changed"] = ""
	proposal("update", "", "b", "applied", "only changed", "only changed")
	proposal("respond", "", "b", "applied", "only changed", "only changed")
	want["not applied"] = ""
	proposal("create", "", "a", "failed", "", "not applied")

	want["moved twice"] = "a"
	proposal("create", "", "a", "applied", "", "gone 1")
	proposal("move", "", "b", "applied", "gone 1", "gone 2")
	proposal("move", "", nil, "applied", "gone 2", "moved twice")
	want["moved from elsewhere"] = ""
	proposal("move", "", "b", "applied", "gone 3", "moved from elsewhere")
	want["copy of a failed move"] = ""
	proposal("create", "", "a", "applied", "", "gone 4")
	proposal("move", "", "a", "failed", "gone 4", "copy of a failed move")

	want["series"], want["new part"], want["newer part"] = "a", "a", "a"
	proposal("create", "", "a", "applied", "", "series")
	proposal("update", series, "b", "applied", "series", "series")
	proposal("update", later, "b", "applied", "series", "new part")
	proposal("respond", later, "b", "applied", "new part", "newer part")
	want["new part of someone else's"] = ""
	proposal("update", later, "b", "applied", "only changed", "new part of someone else's")
	// A change of one occurrence names the row of that occurrence.
	want["series/changed"] = ""
	proposal("update", one, "b", "applied", "series", "series/changed")

	// Retention removes proposals; the executions stay.
	want["proposal gone"] = "a"
	execution("create", "a", "succeeded", `{"event_id": "proposal gone"}`)
	want["proposal gone, then moved"] = "a"
	execution("create", "a", "succeeded", `{"event_id": "gone 5"}`)
	proposal("move", "", "b", "applied", "gone 5", "proposal gone, then moved")
	want["both gone"] = ""
	execution("create", "a", "succeeded", `{"event_id": "gone 6"}`)
	execution("move", "a", "succeeded", `{"event_id": "both gone"}`)
	want["uncertain"], want["failed"], want["execution of an update"] = "", "", ""
	execution("create", "a", "uncertain", `{"event_id": "uncertain"}`)
	execution("create", "a", "failed", `{"event_id": "failed"}`)
	execution("update", "a", "succeeded", `{"event_id": "execution of an update"}`)
	execution("create", "a", "succeeded", `{}`)
	want["claimed twice"] = ""
	execution("create", "a", "succeeded", `{"event_id": "claimed twice"}`)
	execution("create", "b", "succeeded", `{"event_id": "claimed twice"}`)
	// Stored again under another ID after a sync removed it.
	want["restored"] = ""
	proposal("create", "", "a", "applied", "", "removed")

	for id := range want {
		uid, rid, _ := strings.Cut(id, "/")
		exec(`INSERT INTO calendar_objects (id, calendar_id, provider_ref, raw, synced_at) VALUES (?1, 'cal', ?1, x'00', 1)`, id)
		exec(`INSERT INTO calendar_events (id, calendar_id, object_id, uid, recurrence_id, start_at, end_at, data, content_hash, origin, created_at, updated_at)
			VALUES (?1, 'cal', ?1, ?2, ?3, 1, 1, '{}', '', '{"client_id": "b"}', 1, 1)`, id, uid, rid)
	}
	if err := migrate(ctx, db, log); err != nil {
		t.Fatal(err)
	}
	for id, owner := range want {
		var got, origin string
		if err := db.Read().QueryRowContext(ctx, `SELECT owner, origin FROM calendar_events WHERE id = ?`, id).Scan(&got, &origin); err != nil || got != owner || origin != `{"client_id": "b"}` {
			t.Errorf("%s: owner %q, origin %s (%v), want owner %q and the origin as it was", id, got, origin, err, owner)
		}
	}
}
