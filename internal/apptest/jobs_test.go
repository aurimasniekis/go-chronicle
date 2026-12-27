package apptest_test

import (
	"context"
	"encoding/base64"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	gxconfig "github.com/aurimasniekis/go-x/config"

	gcfg "github.com/aurimasniekis/go-chronicle/internal/config"
)

// Every background job writes what it has to do, with no request behind it, on
// a new installation and on a database from the last release.
func TestBackgroundJobsWrite(t *testing.T) {
	listen := func(c *gcfg.Config) { c.HTTP.Listen = "127.0.0.1:0" }
	t.Run("first start", func(t *testing.T) { jobsWrite(t, newAgency(t, "Google", listen)) })
	t.Run("upgraded database", func(t *testing.T) {
		jobsWrite(t, newAgency(t, "Google", listen, func(c *gcfg.Config) {
			c.Secrets.MasterKey = gxconfig.NewSecret(base64.StdEncoding.EncodeToString([]byte("fixture-only-key-not-a-secret!!!")))
			loadReleasedDatabase(t, c.DatabasePath())
		}))
	})
}

func jobsWrite(t *testing.T, a *agency) {
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := a.Store.Write().ExecContext(t.Context(), query, args...); err != nil {
			t.Fatal(err)
		}
	}
	read := func(query string, args ...any) (v string) {
		t.Helper()
		if err := a.Store.Read().QueryRowContext(t.Context(), query, args...).Scan(&v); err != nil {
			t.Fatalf("%s: %v", query, err)
		}
		return v
	}

	// A reminder is due: an event starts now in a calendar that publishes it.
	a.configure(a.calendars[0], map[string]any{"publishing": map[string]any{"enabled": true, "privacy": "basic", "events": []string{},
		"notifications": map[string]any{"offsets_minutes": []int{}, "at_start": true, "at_end": false}}})
	now := time.Now().UTC().Truncate(time.Second)
	g := a.google.events
	g.set(func() {
		g.calendars[firstGoogle]["soon"] = map[string]any{"id": "soon", "iCalUID": "soon@google.com", "etag": "\"1\"", "status": "confirmed",
			"summary": "Soon", "start": map[string]any{"dateTime": now.Format(time.RFC3339), "timeZone": "UTC"},
			"end": map[string]any{"dateTime": now.Add(time.Hour).Format(time.RFC3339), "timeZone": "UTC"}}
	})
	a.sync(0)

	// Two proposals wait: one is past its time, the other is approved and not
	// yet written.
	a.policy(0, "approval_required")
	by := a.agent()
	expiring := a.http(by, a.call("create")).change(t).Proposal.ID
	approved := a.http(by, a.call("create")).change(t).Proposal.ID
	a.policy(0, "auto_approve")

	// Two webhook deliveries are due again, one of a webhook that is off.
	for _, name := range []string{"one", "off"} {
		id := a.create("/api/v1/webhooks", hook(name, true))
		a.admin.Want(http.StatusOK, "POST", "/api/v1/webhooks/"+id+"/test", nil, nil)
	}

	exec(`UPDATE proposals SET expires_at = 1 WHERE id = ?`, expiring)
	exec(`UPDATE proposals SET status = 'approved', updated_at = 1 WHERE id = ?`, approved)
	exec(`UPDATE webhooks SET enabled = 0 WHERE slug = 'off'`)
	exec(`UPDATE webhook_deliveries SET next_attempt_at = 0`)
	// The provider holds changes: an event and a calendar.
	a.retitle()
	g.set(func() { g.calendars["third@example.com"] = map[string]map[string]any{} })
	exec(`UPDATE calendar_sync_state SET request = 1, next_sync_at = 0, window_start = 0`)
	// Retention first runs ten minutes after the start, so it is called as Run
	// calls it.
	exec(`INSERT INTO mcp_requests (at, client_id, tool, outcome) VALUES (1, 'c', 'list_events', 'ok')`)
	if err := a.Retain(t.Context()); err != nil {
		t.Fatal(err)
	}
	if n := read(`SELECT count(*) FROM mcp_requests WHERE at = 1`); n != "0" {
		t.Errorf("retention left %s old requests", n)
	}

	// The calendars are listed again after 12 hours: the syncer's clock moves
	// on after its start.
	var started atomic.Bool
	a.Syncer.Now = func() time.Time {
		if started.CompareAndSwap(false, true) {
			return time.Now()
		}
		return time.Now().Add(13 * time.Hour)
	}

	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- a.Run(ctx) }()
	defer func() {
		cancel()
		if err := <-done; err != nil {
			t.Error(err)
		}
	}()

	jobs := []struct {
		name string
		done func() bool
	}{
		{"synchronization", func() bool {
			return read(`SELECT count(*) FROM calendar_events WHERE calendar_id = ? AND data LIKE '%Renamed%'`, a.calendars[0]) != "0"
		}},
		{"window", func() bool {
			return read(`SELECT window_start FROM calendar_sync_state WHERE calendar_id = ?`, a.calendars[0]) != "0"
		}},
		{"calendar discovery", func() bool {
			return read(`SELECT count(*) FROM calendars WHERE provider_id = 'third@example.com'`) == "1"
		}},
		{"reminder", func() bool { return read(`SELECT count(*) FROM notifications WHERE status = 'sent'`) != "0" }},
		{"proposal expiry", func() bool { return a.stored(expiring).Status == "expired" }},
		{"proposal reconciling", func() bool { return a.stored(approved).Status == "applied" }},
		{"webhook delivery", func() bool {
			return read(`SELECT min(d.attempts) FROM webhook_deliveries d JOIN webhooks h ON h.id = d.webhook_id
				WHERE h.slug = 'one' AND d.event_type = 'webhook.test'`) == "2"
		}},
		{"dropping a delivery", func() bool {
			return read(`SELECT d.status FROM webhook_deliveries d JOIN webhooks h ON h.id = d.webhook_id
				WHERE h.slug = 'off' AND d.event_type = 'webhook.test'`) == "dead"
		}}}
	var waiting []string
	for deadline := time.Now().Add(60 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		waiting = waiting[:0]
		for _, j := range jobs {
			if !j.done() {
				waiting = append(waiting, j.name)
			}
		}
		if len(waiting) == 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("not done: %s; deliveries: %s", strings.Join(waiting, ", "), read(`SELECT group_concat(h.slug || ' ' || d.event_type || ' ' ||
				d.status || ' ' || d.attempts || ' ' || d.last_error, '; ') FROM webhook_deliveries d JOIN webhooks h ON h.id = d.webhook_id`))
		}
	}
}
