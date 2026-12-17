package store

import (
	"context"
	"log/slog"
	"time"

	"github.com/prometheus/client_golang/prometheus"
)

// Collector reports Chronicle's state from the database at scrape time:
// proposals by status, calendars by sync status, webhook deliveries by status
// and MCP calls in the last hour. Every value is a gauge read on demand, so no
// service has to count anything.
type Collector struct {
	st  *Store
	log *slog.Logger

	proposals  *prometheus.Desc
	oldest     *prometheus.Desc
	calendars  *prometheus.Desc
	failures   *prometheus.Desc
	deliveries *prometheus.Desc
	mcpCalls   *prometheus.Desc
	uncertain  *prometheus.Desc
	outbox     *prometheus.Desc
}

// NewCollector reads from st; namespace prefixes every name.
func NewCollector(st *Store, namespace string, log *slog.Logger) *Collector {
	d := func(name, help string, labels ...string) *prometheus.Desc {
		return prometheus.NewDesc(prometheus.BuildFQName(namespace, "", name), help, labels, nil)
	}
	return &Collector{
		st:         st,
		log:        log,
		proposals:  d("proposals", "Change proposals by status.", "status"),
		oldest:     d("proposal_oldest_pending_seconds", "Age of the oldest proposal waiting for a decision (0 when none waits)."),
		calendars:  d("calendars", "Active calendars by sync status.", "status"),
		failures:   d("calendar_sync_failures", "Calendars whose last synchronization failed."),
		deliveries: d("webhook_deliveries", "Webhook deliveries by status.", "status"),
		mcpCalls:   d("mcp_requests_last_hour", "MCP and agent API calls in the last hour by outcome.", "outcome"),
		uncertain:  d("change_executions_uncertain", "Provider writes whose outcome is not known yet; the reconciler resolves them."),
		outbox:     d("pulse_outbox_pending", "Events in the Pulse outbox that are neither published nor dead."),
	}
}

// Describe implements prometheus.Collector.
func (c *Collector) Describe(ch chan<- *prometheus.Desc) {
	for _, d := range []*prometheus.Desc{c.proposals, c.oldest, c.calendars, c.failures, c.deliveries, c.mcpCalls, c.uncertain, c.outbox} {
		ch <- d
	}
}

// Collect implements prometheus.Collector. A query that fails is logged and
// its metric left out, so one broken table does not hide the others.
func (c *Collector) Collect(ch chan<- prometheus.Metric) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	now := time.Now()
	c.grouped(ctx, ch, c.proposals, `SELECT status, COUNT(*) FROM proposals GROUP BY status`)
	c.grouped(ctx, ch, c.calendars, `SELECT COALESCE(s.status, 'pending'), COUNT(*) FROM calendars c
		LEFT JOIN calendar_sync_state s ON s.calendar_id = c.id WHERE c.removed = 0 GROUP BY 1`)
	c.grouped(ctx, ch, c.deliveries, `SELECT status, COUNT(*) FROM webhook_deliveries GROUP BY status`)
	c.grouped(ctx, ch, c.mcpCalls, `SELECT outcome, COUNT(*) FROM mcp_requests WHERE at >= ? GROUP BY outcome`, now.Add(-time.Hour).UnixMilli())

	var oldest int64
	if c.scalar(ctx, &oldest, `SELECT COALESCE(MIN(created_at), 0) FROM proposals WHERE status = 'pending'`) {
		age := 0.0
		if oldest > 0 {
			age = now.Sub(time.UnixMilli(oldest)).Seconds()
		}
		ch <- prometheus.MustNewConstMetric(c.oldest, prometheus.GaugeValue, age)
	}
	var n int64
	if c.scalar(ctx, &n, `SELECT COUNT(*) FROM calendar_sync_state WHERE failures > 0`) {
		ch <- prometheus.MustNewConstMetric(c.failures, prometheus.GaugeValue, float64(n))
	}
	if c.scalar(ctx, &n, `SELECT COUNT(*) FROM change_executions WHERE state = 'uncertain'`) {
		ch <- prometheus.MustNewConstMetric(c.uncertain, prometheus.GaugeValue, float64(n))
	}
	if c.scalar(ctx, &n, `SELECT COUNT(*) FROM event_outbox WHERE published_at IS NULL AND dead_at IS NULL`) {
		ch <- prometheus.MustNewConstMetric(c.outbox, prometheus.GaugeValue, float64(n))
	}
}

func (c *Collector) grouped(ctx context.Context, ch chan<- prometheus.Metric, d *prometheus.Desc, q string, args ...any) {
	rows, err := c.st.Read().QueryContext(ctx, q, args...)
	if err != nil {
		c.log.Warn("metrics query failed", "metric", d.String(), "err", err)
		return
	}
	defer rows.Close()
	for rows.Next() {
		var label string
		var n int64
		if err := rows.Scan(&label, &n); err != nil {
			c.log.Warn("metrics query failed", "metric", d.String(), "err", err)
			return
		}
		ch <- prometheus.MustNewConstMetric(d, prometheus.GaugeValue, float64(n), label)
	}
	if err := rows.Err(); err != nil {
		c.log.Warn("metrics query failed", "metric", d.String(), "err", err)
	}
}

func (c *Collector) scalar(ctx context.Context, dst *int64, q string) bool {
	if err := c.st.Read().QueryRowContext(ctx, q).Scan(dst); err != nil {
		c.log.Warn("metrics query failed", "query", q, "err", err)
		return false
	}
	return true
}
