package publish

import (
	"context"
	"database/sql"
	"encoding/json"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/aurimasniekis/go-x/sqlitedb"
	"github.com/aurimasniekis/go-x/ulid"

	"github.com/aurimasniekis/go-chronicle/internal/calendar"
	"github.com/aurimasniekis/go-chronicle/internal/catalog"
	"github.com/aurimasniekis/go-chronicle/internal/store"
)

// Notifier publishes upcoming, started and ended events of occurrences. It
// plans notifications for occurrences in the near future, keyed by the
// occurrence's start, and checks each again when it is due: a moved or
// cancelled occurrence never fires a stale notification, and a moved one gets
// a new one at its new time.
type Notifier struct {
	st  *store.Store
	cat *catalog.Catalog
	pub *Publisher
	log *slog.Logger
	// Now is the clock (tests).
	Now func() time.Time
	// Late is how late a notification may still fire (after downtime);
	// older ones are recorded as missed.
	Late time.Duration
}

// NewNotifier returns a notifier.
func NewNotifier(st *store.Store, cat *catalog.Catalog, pub *Publisher, log *slog.Logger) *Notifier {
	return &Notifier{st: st, cat: cat, pub: pub, log: log, Now: time.Now, Late: 10 * time.Minute}
}

// Run plans and fires until ctx ends.
func (n *Notifier) Run(ctx context.Context) {
	t := time.NewTicker(20 * time.Second)
	defer t.Stop()
	for {
		if err := n.Tick(ctx); err != nil && ctx.Err() == nil {
			n.log.Warn("notifications", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// Tick plans and fires once, as the server's own work.
func (n *Notifier) Tick(ctx context.Context) error {
	ctx = store.OwnWork(ctx)
	if err := n.plan(ctx); err != nil {
		return err
	}
	return n.fire(ctx)
}

const horizon = 26 * time.Hour

func (n *Notifier) plan(ctx context.Context) error {
	cals, err := n.cat.Calendars(ctx, catalog.CalendarFilter{Active: true})
	if err != nil {
		return err
	}
	now := n.Now()
	for _, cal := range cals {
		nt := cal.Publishing.Notifications
		if !cal.Publishing.Enabled || len(nt.OffsetsMinutes) == 0 && !nt.AtStart && !nt.AtEnd {
			continue
		}
		maxOffset := 0
		for _, m := range nt.OffsetsMinutes {
			maxOffset = max(maxOffset, m)
		}
		from := now.Add(-n.Late)
		to := now.Add(horizon + time.Duration(maxOffset)*time.Minute)
		rows, err := n.st.Read().QueryContext(ctx, `SELECT event_id, recurrence_id, start_at, end_at FROM calendar_occurrences
			WHERE calendar_id = ? AND status != 'cancelled' AND all_day = 0 AND end_at >= ? AND start_at <= ?`, cal.ID, from.UnixMilli(), to.UnixMilli())
		type occ struct {
			event, rid string
			start, end int64
		}
		list, err := store.Collect(rows, err, func(r *sql.Rows) (occ, error) {
			var o occ
			return o, r.Scan(&o.event, &o.rid, &o.start, &o.end)
		})
		if err != nil {
			return err
		}
		if len(list) == 0 {
			continue
		}
		err = n.st.Tx(ctx, "notifications.plan", func(tx *sqlitedb.Tx) error {
			add := func(o occ, kind string, fire int64) error {
				if fire < from.UnixMilli() || fire > now.Add(horizon).UnixMilli() {
					return nil
				}
				id, err := ulid.NewPrefixed("ntf")
				if err != nil {
					return err
				}
				_, err = tx.ExecContext(ctx, `INSERT INTO notifications (id, calendar_id, event_id, recurrence_id, kind, occurrence_start, fire_at, status,
					created_at) VALUES (?, ?, ?, ?, ?, ?, ?, 'pending', ?)
					ON CONFLICT (event_id, recurrence_id, kind, occurrence_start) DO UPDATE SET fire_at = excluded.fire_at
					WHERE notifications.status = 'pending' AND notifications.fire_at != excluded.fire_at`, id, cal.ID, o.event, o.rid, kind, o.start, fire, tx.NowMillis())
				return err
			}
			for _, o := range list {
				for _, m := range nt.OffsetsMinutes {
					if err := add(o, "upcoming:"+strconv.Itoa(m), o.start-int64(m)*60_000); err != nil {
						return err
					}
				}
				if nt.AtStart {
					if err := add(o, "started", o.start); err != nil {
						return err
					}
				}
				if nt.AtEnd {
					if err := add(o, "ended", o.end); err != nil {
						return err
					}
				}
			}
			return nil
		})
		if err != nil {
			return err
		}
	}
	return nil
}

func (n *Notifier) fire(ctx context.Context) error {
	now := n.Now()
	rows, err := n.st.Read().QueryContext(ctx, `SELECT id, calendar_id, event_id, recurrence_id, kind, occurrence_start, fire_at FROM notifications
		WHERE status = 'pending' AND fire_at <= ? ORDER BY fire_at LIMIT 200`, now.UnixMilli())
	type due struct {
		id, cal, event, rid, kind string
		start, fire               int64
	}
	list, err := store.Collect(rows, err, func(r *sql.Rows) (due, error) {
		var d due
		return d, r.Scan(&d.id, &d.cal, &d.event, &d.rid, &d.kind, &d.start, &d.fire)
	})
	if err != nil {
		return err
	}
	for _, d := range list {
		cal, err := n.cat.Calendar(ctx, d.cal)
		if err != nil {
			continue
		}
		err = n.st.Tx(ctx, "notifications.fire", func(tx *sqlitedb.Tx) error {
			set := func(status string) error {
				_, err := tx.ExecContext(ctx, `UPDATE notifications SET status = ?, done_at = ? WHERE id = ? AND status = 'pending'`, status, tx.NowMillis(), d.id)
				return err
			}
			action, offset := d.kind, 0
			if m, ok := strings.CutPrefix(d.kind, "upcoming:"); ok {
				action = "upcoming"
				offset, _ = strconv.Atoi(m)
			}
			if !cal.Active() || !cal.Publishing.Publishes(action) {
				return set("cancelled")
			}
			var startAt, endAt int64
			var data sql.NullString
			var status string
			err := tx.QueryRowContext(ctx, `SELECT o.start_at, o.end_at, o.status, COALESCE(ov.data, e.data) FROM calendar_occurrences o
				JOIN calendar_events e ON e.id = o.event_id LEFT JOIN calendar_events ov ON ov.id = o.override_id
				WHERE o.event_id = ? AND o.recurrence_id = ?`, d.event, d.rid).Scan(&startAt, &endAt, &status, &data)
			if err == sql.ErrNoRows || err == nil && (startAt != d.start || status == calendar.StatusCancelled) {
				return set("cancelled")
			}
			if err != nil {
				return err
			}
			if now.UnixMilli()-d.fire > n.Late.Milliseconds() {
				return set("missed")
			}
			var ev calendar.Event
			if err := json.Unmarshal([]byte(data.String), &ev); err != nil {
				return set("cancelled")
			}
			if err := n.pub.Occurrence(ctx, tx, action, cal, d.event, &ev, sqlitedb.FromMillis(startAt), sqlitedb.FromMillis(endAt), offset); err != nil {
				return err
			}
			return set("sent")
		})
		if err != nil {
			return err
		}
	}
	return nil
}
