package store_test

import (
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus/testutil"

	"github.com/aurimasniekis/go-chronicle/internal/store"
	"github.com/aurimasniekis/go-chronicle/internal/storetest"
)

func TestCollector(t *testing.T) {
	st := storetest.Open(t)
	now := time.Now().UnixMilli()
	for _, r := range []struct {
		at      int64
		outcome string
	}{{now, "ok"}, {now - 1000, "ok"}, {now, "denied"}, {now - 2*time.Hour.Milliseconds(), "ok"}} {
		if _, err := st.Write().ExecContext(t.Context(), `INSERT INTO mcp_requests (at, client_id, tool, outcome) VALUES (?, 'c', 'list_events', ?)`, r.at, r.outcome); err != nil {
			t.Fatal(err)
		}
	}
	for _, r := range []struct{ id, pub, dead string }{{"a", "NULL", "NULL"}, {"b", "NULL", "NULL"}, {"c", "1", "NULL"}, {"d", "NULL", "1"}} {
		if _, err := st.Write().ExecContext(t.Context(), `INSERT INTO event_outbox (id, subject, payload, created_at, next_attempt_at, published_at, dead_at)
			VALUES (?, 's', x'00', 1, 1, `+r.pub+`, `+r.dead+`)`, r.id); err != nil {
			t.Fatal(err)
		}
	}
	c := store.NewCollector(st, "chronicle", slog.New(slog.DiscardHandler))

	want := `
# HELP chronicle_mcp_requests_last_hour MCP and agent API calls in the last hour by outcome.
# TYPE chronicle_mcp_requests_last_hour gauge
chronicle_mcp_requests_last_hour{outcome="denied"} 1
chronicle_mcp_requests_last_hour{outcome="ok"} 2
# HELP chronicle_proposal_oldest_pending_seconds Age of the oldest proposal waiting for a decision (0 when none waits).
# TYPE chronicle_proposal_oldest_pending_seconds gauge
chronicle_proposal_oldest_pending_seconds 0
# HELP chronicle_change_executions_uncertain Provider writes whose outcome is not known yet; the reconciler resolves them.
# TYPE chronicle_change_executions_uncertain gauge
chronicle_change_executions_uncertain 0
# HELP chronicle_pulse_outbox_pending Events in the Pulse outbox that are neither published nor dead.
# TYPE chronicle_pulse_outbox_pending gauge
chronicle_pulse_outbox_pending 2
`
	if err := testutil.CollectAndCompare(c, strings.NewReader(want),
		"chronicle_mcp_requests_last_hour", "chronicle_proposal_oldest_pending_seconds", "chronicle_change_executions_uncertain", "chronicle_pulse_outbox_pending"); err != nil {
		t.Fatal(err)
	}
	problems, err := testutil.CollectAndLint(c)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range problems {
		t.Errorf("lint: %s: %s", p.Metric, p.Text)
	}
}
