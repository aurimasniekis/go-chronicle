package apptest_test

import (
	"net/http"
	"testing"
	"time"

	"github.com/aurimasniekis/go-chronicle/internal/app"
	"github.com/aurimasniekis/go-chronicle/internal/apptest"
	"github.com/aurimasniekis/go-chronicle/internal/catalog"
	"github.com/aurimasniekis/go-chronicle/internal/provider"
)

// TestRetentionOfUnsyncedCalendars: the copy of a calendar no longer
// synchronized goes after retention.deleted_events_days; a synchronized one
// stays, however old its events.
func TestRetentionOfUnsyncedCalendars(t *testing.T) {
	s := apptest.New(t)
	ctx := app.System(t.Context(), "test")
	acc, _, err := s.Catalog.CreateAccount(ctx, catalog.NewAccount{
		Provider: "caldav", Name: "Office", Identity: "https://dav.example.com/office/", Email: "me@example.com",
		Config: catalog.AccountConfig{URL: "https://dav.example.com/", Username: "office"}, Credentials: []byte("secret"), Hint: "office",
	})
	if err != nil {
		t.Fatal(err)
	}
	caps := provider.Capabilities{Read: true, Write: true}
	if _, err := s.Catalog.Discovered(ctx, acc.ID, []provider.CalendarInfo{
		{ProviderID: "/office/off/", Name: "Off", Capabilities: caps},
		{ProviderID: "/office/on/", Name: "On", Capabilities: caps},
	}); err != nil {
		t.Fatal(err)
	}
	ids := map[string]string{}
	rows, err := s.Store.Read().QueryContext(t.Context(), `SELECT id, provider_id FROM calendars`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var id, pid string
		if err := rows.Scan(&id, &pid); err != nil {
			t.Fatal(err)
		}
		ids[pid] = id
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}

	old := time.Now().AddDate(0, 0, -60).UnixMilli()
	db := s.Store.Write()
	for pid, id := range ids {
		exec := func(q string, args ...any) {
			t.Helper()
			if _, err := db.ExecContext(t.Context(), q, args...); err != nil {
				t.Fatal(err)
			}
		}
		exec(`INSERT INTO calendar_objects (id, calendar_id, provider_ref, raw, synced_at) VALUES (?, ?, 'ev.ics', x'00', ?)`, "obj"+id, id, old)
		exec(`INSERT INTO calendar_sync_state (calendar_id) VALUES (?) ON CONFLICT DO NOTHING`, id)
		exec(`UPDATE calendar_sync_state SET initial_done = 1, sync_token = 'tok', last_sync_at = ?, last_attempt_at = ? WHERE calendar_id = ?`, old, old, id)
		exec(`UPDATE calendars SET sync_enabled = ? WHERE id = ?`, pid == "/office/on/", id)
	}
	if err := s.Retain(t.Context()); err != nil {
		t.Fatal(err)
	}
	count := func(id string) (objects int, initial bool, token string) {
		t.Helper()
		if err := s.Store.Read().QueryRowContext(t.Context(), `SELECT (SELECT COUNT(*) FROM calendar_objects WHERE calendar_id = ?), initial_done, sync_token
			FROM calendar_sync_state WHERE calendar_id = ?`, id, id).Scan(&objects, &initial, &token); err != nil {
			t.Fatal(err)
		}
		return
	}
	if n, initial, token := count(ids["/office/off/"]); n != 0 || initial || token != "" {
		t.Errorf("turned-off calendar: %d objects, initial_done %v, token %q; want its copy gone and a fresh start", n, initial, token)
	}
	if n, initial, token := count(ids["/office/on/"]); n != 1 || !initial || token != "tok" {
		t.Errorf("synchronized calendar: %d objects, initial_done %v, token %q; want it untouched", n, initial, token)
	}
}

// TestClientRateLimit: left out, a client gets the default limit; 0 is no limit.
func TestClientRateLimit(t *testing.T) {
	s := apptest.New(t)
	admin := s.Admin()
	var made struct {
		Client struct {
			ID   string `json:"id"`
			Rate int    `json:"rate_per_minute"`
		} `json:"client"`
	}
	admin.Want(201, "POST", "/api/v1/mcp-clients", map[string]any{"name": "Default", "enabled": true}, &made)
	if made.Client.Rate != 120 {
		t.Fatalf("default rate %d, want 120", made.Client.Rate)
	}
	admin.Want(201, "POST", "/api/v1/mcp-clients", map[string]any{"name": "Unlimited", "enabled": true, "rate_per_minute": 0}, &made)
	if made.Client.Rate != 0 {
		t.Fatalf("rate %d, want 0 (no limit)", made.Client.Rate)
	}
	if !s.Clients.Allow(must(s.Clients.Get(t.Context(), made.Client.ID))) {
		t.Fatal("an unlimited client was limited")
	}
}

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}

// TestGoogleHookIsReachable: Google's notifications reach the push handler
// without a session or CSRF token (an unknown channel is acknowledged).
func TestGoogleHookIsReachable(t *testing.T) {
	s := apptest.New(t)
	h := http.Header{"X-Goog-Channel-Id": {"gch_unknown"}, "X-Goog-Resource-State": {"exists"}}
	s.Anonymous().WithoutCSRF().Want(204, "POST", "/hooks/google", nil, nil, h)
	s.Anonymous().Want(405, "GET", "/hooks/google", nil, nil)
}

// TestClientTokenUpdate: a token is renamed and its expiry changed in place;
// the raw token keeps working, and an expired one is revived.
func TestClientTokenUpdate(t *testing.T) {
	s := apptest.New(t)
	admin := s.Admin()
	var made struct {
		Token  string `json:"token"`
		Client struct {
			ID     string `json:"id"`
			Tokens []struct {
				ID string `json:"id"`
			} `json:"tokens"`
		} `json:"client"`
	}
	admin.Want(201, "POST", "/api/v1/mcp-clients", map[string]any{"name": "Agent", "enabled": true}, &made)
	if len(made.Client.Tokens) != 1 {
		t.Fatalf("tokens: %+v", made.Client.Tokens)
	}
	path := "/api/v1/mcp-clients/" + made.Client.ID + "/tokens/" + made.Client.Tokens[0].ID
	var tok struct {
		Name      string    `json:"name"`
		ExpiresAt time.Time `json:"expires_at"`
	}
	admin.Want(200, "PATCH", path, map[string]any{"name": "laptop", "ttl_days": 30}, &tok)
	if tok.Name != "laptop" || time.Until(tok.ExpiresAt) < 29*24*time.Hour || time.Until(tok.ExpiresAt) > 31*24*time.Hour {
		t.Fatalf("after update: %+v", tok)
	}
	tok.ExpiresAt = time.Time{} // omitted when it never expires
	admin.Want(200, "PATCH", path, map[string]any{"ttl_days": 0}, &tok)
	if tok.Name != "laptop" || !tok.ExpiresAt.IsZero() {
		t.Fatalf("never expires: %+v", tok)
	}
	s.WithToken(made.Token).Want(200, "GET", "/agent/v1/calendars", nil, nil)
	admin.Want(422, "PATCH", path, map[string]any{"ttl_days": 5000}, nil)
	admin.Want(404, "PATCH", "/api/v1/mcp-clients/"+made.Client.ID+"/tokens/tok_unknown", map[string]any{"name": "x"}, nil)
}

// TestListETags: listed items carry the tag a single read sends as ETag, and
// it is accepted as If-Match.
func TestListETags(t *testing.T) {
	s := apptest.New(t)
	admin := s.Admin()
	admin.Want(201, "POST", "/api/v1/mcp-clients", map[string]any{"name": "Agent", "enabled": true}, nil)
	var list struct {
		Items []struct {
			ID   string `json:"id"`
			ETag string `json:"etag"`
		} `json:"items"`
	}
	admin.Want(200, "GET", "/api/v1/mcp-clients", nil, &list)
	if len(list.Items) != 1 || list.Items[0].ETag == "" {
		t.Fatalf("list: %+v", list.Items)
	}
	var one struct {
		ETag string `json:"etag"`
	}
	h := admin.Want(200, "GET", "/api/v1/mcp-clients/"+list.Items[0].ID, nil, &one)
	if h.Get("ETag") != list.Items[0].ETag || one.ETag != list.Items[0].ETag {
		t.Fatalf("header %s, body %s, list %s", h.Get("ETag"), one.ETag, list.Items[0].ETag)
	}
	admin.Want(200, "PUT", "/api/v1/mcp-clients/"+list.Items[0].ID, map[string]any{"name": "Agent 2", "enabled": true},
		nil, http.Header{"If-Match": {list.Items[0].ETag}})
}
