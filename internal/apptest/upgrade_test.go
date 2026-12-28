package apptest_test

import (
	"database/sql"
	_ "embed"
	"encoding/base64"
	"net/http"
	"strings"
	"testing"
	"time"

	gxconfig "github.com/aurimasniekis/go-x/config"

	"github.com/aurimasniekis/go-chronicle/internal/apptest"
	"github.com/aurimasniekis/go-chronicle/internal/config"
)

//go:embed testdata/v0.2.1.sql
var releasedDatabase string

// The credentials issued by the server that wrote testdata/v0.2.1.sql. They
// open nothing but that made-up database.
const (
	releasedCookie   = "chronicle_session=kCCQVRME1GgaeMhOJMdfGZ3UXz3zj2bO4rgC8Oh4UFE"
	releasedAPIToken = "chronicle_at_ZIwjJjiObPx6UKieROiPDZa11ocTFo5Sp3wFXSYaHOA"
	releasedMCPToken = "chronicle_mcp_w_VCA7VcDL6ojfjclUK-6yqumyfKjp-9Mb7paEfKajY"
)

// A database from the last release opens without losing rows, ends up with the
// schema of a new one, and keeps its audit chain and credentials. MCP clients
// and webhooks get their creator from its audit log, where it names one, and events
// the client that created them.
func TestUpgradeFromReleasedDatabase(t *testing.T) {
	var path string
	var before map[string]int
	s := apptest.New(t, func(c *config.Config) {
		c.Secrets.MasterKey = gxconfig.NewSecret(base64.StdEncoding.EncodeToString([]byte("fixture-only-key-not-a-secret!!!")))
		path = c.DatabasePath()
		before = loadReleasedDatabase(t, path)
	})

	for name, want := range map[string][2]string{"Fixture agent": {"usr_01mavdrwrtzpxkh8ne3cpykznf", apptest.AdminName}, "Unrecorded agent": {}} {
		var got createdItem
		s.WithToken(releasedAPIToken).Want(http.StatusOK, "GET", "/api/v1/mcp-clients/"+strings.ToLower(strings.ReplaceAll(name, " ", "-")), nil, &got)
		if got.Name != name || !got.Enabled || [2]string{got.CreatedBy, got.CreatedByName} != want {
			t.Errorf("%s: %+v, want it on and created by %q", name, got, want)
		}
	}
	var hook createdItem
	s.WithToken(releasedAPIToken).Want(http.StatusOK, "GET", "/api/v1/webhooks/unrecorded-hook", nil, &hook)
	if !hook.Enabled || hook.CreatedBy != "" {
		t.Errorf("webhook: %+v, want it on and without a creator", hook)
	}

	db := openSQLite(t, path)
	if got := strings.Join(column(t, db, `SELECT id || '=' || owner FROM calendar_events ORDER BY id`), " "); got != "evt_changed= evt_theirs=mcp_01mavdrxfw5kqb6nnyky7d6pse" {
		t.Errorf("events and their owners: %s", got)
	}
	for table, n := range rowCounts(t, db) {
		if table == "schema_migrations" { // one row more for every migration since
			delete(before, table)
			continue
		}
		if was, ok := before[table]; ok && n != was {
			t.Errorf("table %s: %d rows, had %d", table, n, was)
		}
		delete(before, table)
	}
	if len(before) != 0 {
		t.Errorf("tables lost: %v", before)
	}

	fresh := apptest.New(t)
	if got, want := schema(t, db), schema(t, openSQLite(t, fresh.Store.Path())); got != want {
		t.Errorf("schema differs from a new database:\n%s\n---\n%s", got, want)
	}

	verifyChain := func() {
		t.Helper()
		res, err := s.Store.Chain.Verify(t.Context())
		if err != nil || !res.OK {
			t.Fatalf("audit chain: %+v %v", res, err)
		}
	}
	verifyChain()

	var me struct {
		Authenticated bool `json:"authenticated"`
	}
	s.Anonymous().Want(http.StatusOK, "GET", "/api/v1/auth/me", nil, &me, http.Header{"Cookie": {releasedCookie}})
	if !me.Authenticated {
		t.Error("the session is not accepted")
	}
	s.WithToken(releasedAPIToken).Want(http.StatusOK, "GET", "/api/v1/users", nil, nil)
	s.WithToken(releasedMCPToken).Want(http.StatusOK, "GET", "/agent/v1/calendars", nil, nil)

	// New entries chain onto the old ones.
	s.Admin().Want(http.StatusCreated, "POST", "/api/v1/mcp-clients", map[string]any{"name": "Added later", "enabled": true}, nil)
	verifyChain()
}

// loadReleasedDatabase writes the released database to path and returns its
// row counts. Sessions and tokens expire by the clock, so the live ones are
// dated to now.
func loadReleasedDatabase(t *testing.T, path string) map[string]int {
	t.Helper()
	db := openSQLite(t, path)
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := db.ExecContext(t.Context(), query, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(releasedDatabase)
	// Two whose creation the audit log does not hold.
	exec(`INSERT INTO mcp_clients (id, slug, name, created_at, updated_at) VALUES ('mcp_unrecorded', 'unrecorded-agent', 'Unrecorded agent', 1, 1)`)
	exec(`INSERT INTO webhooks (id, slug, name, url, secret, created_at, updated_at)
		VALUES ('whk_unrecorded', 'unrecorded-hook', 'Unrecorded hook', 'https://hooks.example.com/', x'00', 1, 1)`)
	// Two events that a client changed last. It created one of them.
	exec(`INSERT INTO accounts (id, slug, provider, name, enabled, created_at, updated_at) VALUES ('acc_1', 'home', 'caldav', 'Home', 0, 1, 1)`)
	exec(`INSERT INTO calendars (id, account_id, provider_id, created_at, updated_at) VALUES ('cal_1', 'acc_1', 'home', 1, 1)`)
	for i, id := range []string{"evt_theirs", "evt_changed"} {
		op := []string{"create", "update"}[i]
		exec(`INSERT INTO calendar_objects (id, calendar_id, provider_ref, raw, synced_at) VALUES (?1, 'cal_1', ?1, x'00', 1)`, id)
		exec(`INSERT INTO calendar_events (id, calendar_id, object_id, uid, start_at, end_at, data, content_hash, origin, created_at, updated_at)
			VALUES (?1, 'cal_1', ?1, ?1, 1, 1, '{}', '', '{"client_id": "mcp_01mavdrxfw5kqb6nnyky7d6pse"}', 1, 1)`, id)
		exec(`INSERT INTO proposals (id, number, operation, calendar_id, client_id, requester, status, request, result_event_id, created_at, updated_at)
			VALUES (?1, ?2, ?1, 'cal_1', 'mcp_01mavdrxfw5kqb6nnyky7d6pse', '{}', 'applied', '{}', ?3, 1, 1)`, op, i+1, id)
	}
	now, later := time.Now().UnixMilli(), time.Now().Add(time.Hour).UnixMilli()
	exec(`UPDATE auth_sessions SET auth_at = ?, created_at = ?, last_seen_at = ?, expires_at = ? WHERE revoked_at = 0`, now, now, now, later)
	exec(`UPDATE auth_api_tokens SET expires_at = ? WHERE expires_at <> 0`, later)
	return rowCounts(t, db)
}

func openSQLite(t *testing.T, path string) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

// column returns the only column of every row of query.
func column(t *testing.T, db *sql.DB, query string) []string {
	t.Helper()
	rows, err := db.QueryContext(t.Context(), query)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var v string
		if err := rows.Scan(&v); err != nil {
			t.Fatal(err)
		}
		out = append(out, v)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

func rowCounts(t *testing.T, db *sql.DB) map[string]int {
	t.Helper()
	counts := map[string]int{}
	for _, table := range column(t, db, `SELECT name FROM sqlite_master WHERE type = 'table'`) {
		var n int
		if err := db.QueryRowContext(t.Context(), `SELECT count(*) FROM "`+table+`"`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		counts[table] = n
	}
	return counts
}

func schema(t *testing.T, db *sql.DB) string {
	t.Helper()
	return strings.Join(column(t, db, `SELECT sql FROM sqlite_master WHERE sql IS NOT NULL ORDER BY type, name`), "\n")
}
