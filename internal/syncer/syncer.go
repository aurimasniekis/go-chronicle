// Package syncer keeps the local copy of calendars up to date: it runs due
// synchronizations (scheduled, requested, after failures with backoff),
// reconciles with full listings periodically, rolls the occurrence window
// forward and records the health of each calendar.
//
// A calendar's first synchronization takes a baseline and publishes nothing,
// so connecting a calendar never floods subscribers with its history.
package syncer

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"slices"
	"sync"
	"time"

	"github.com/aurimasniekis/go-x/sqlitedb"

	"github.com/aurimasniekis/go-chronicle/internal/catalog"
	"github.com/aurimasniekis/go-chronicle/internal/connector"
	"github.com/aurimasniekis/go-chronicle/internal/eventstore"
	"github.com/aurimasniekis/go-chronicle/internal/provider"
	"github.com/aurimasniekis/go-chronicle/internal/publish"
	"github.com/aurimasniekis/go-chronicle/internal/settings"
	"github.com/aurimasniekis/go-chronicle/internal/store"
)

// Syncer runs synchronizations.
type Syncer struct {
	st   *store.Store
	cat  *catalog.Catalog
	conn *connector.Connector
	es   *eventstore.Store
	pub  *publish.Publisher
	log  *slog.Logger
	// Now is the clock (tests).
	Now func() time.Time

	wake    chan struct{}
	mu      sync.Mutex
	running map[string]bool
}

// New returns a syncer.
func New(st *store.Store, cat *catalog.Catalog, conn *connector.Connector, es *eventstore.Store, pub *publish.Publisher, log *slog.Logger) *Syncer {
	return &Syncer{st: st, cat: cat, conn: conn, es: es, pub: pub, log: log, Now: time.Now, wake: make(chan struct{}, 1), running: map[string]bool{}}
}

// Wake makes the syncer look for due calendars now.
func (s *Syncer) Wake() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// Request asks for a calendar's synchronization and wakes the syncer.
func (s *Syncer) Request(ctx context.Context, calendarID string) error {
	if err := s.cat.RequestSync(ctx, calendarID); err != nil {
		return err
	}
	s.Wake()
	return nil
}

// Run synchronizes due calendars until ctx ends.
func (s *Syncer) Run(ctx context.Context) {
	t := time.NewTicker(15 * time.Second)
	defer t.Stop()
	lastWindow := time.Time{}
	lastDiscovery := s.Now()
	for {
		if err := s.Round(ctx); err != nil && ctx.Err() == nil {
			s.log.Warn("sync round failed", "error", err)
		}
		if s.Now().Sub(lastWindow) > 6*time.Hour {
			if err := s.RollWindow(ctx); err != nil && ctx.Err() == nil {
				s.log.Warn("rolling the occurrence window failed", "error", err)
			}
			lastWindow = s.Now()
		}
		if s.Now().Sub(lastDiscovery) > 12*time.Hour {
			s.rediscover(ctx)
			lastDiscovery = s.Now()
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-s.wake:
		}
	}
}

func (s *Syncer) rediscover(ctx context.Context) {
	ctx = store.OwnWork(ctx)
	accs, err := s.cat.Accounts(ctx)
	if err != nil {
		return
	}
	for _, a := range accs {
		if a.Enabled && a.Status != catalog.StatusNeedsReauth {
			if err := s.conn.Refresh(ctx, a.ID); err != nil {
				s.log.Warn("listing calendars failed", "account", a.ID, "error", err)
			}
		}
	}
}

// Round synchronizes every due calendar, a few at a time.
func (s *Syncer) Round(ctx context.Context) error {
	cfg, err := settings.Get[settings.Sync](ctx, s.st.Read())
	if err != nil {
		return err
	}
	rows, err := s.st.Read().QueryContext(ctx, `SELECT c.id FROM calendars c JOIN accounts a ON a.id = c.account_id
		LEFT JOIN calendar_sync_state st ON st.calendar_id = c.id
		WHERE c.sync_enabled = 1 AND c.removed = 0 AND a.enabled = 1 AND a.status != 'needs_reauth'
		AND (st.calendar_id IS NULL OR st.request = 1 OR st.next_sync_at <= ?)
		ORDER BY COALESCE(st.request, 1) DESC, COALESCE(st.next_sync_at, 0)`, s.Now().UnixMilli())
	ids, err := store.Collect(rows, err, func(r *sql.Rows) (string, error) {
		var id string
		return id, r.Scan(&id)
	})
	if err != nil {
		return err
	}
	sem := make(chan struct{}, max(cfg.Concurrency, 1))
	var wg sync.WaitGroup
	for _, id := range ids {
		s.mu.Lock()
		busy := s.running[id]
		if !busy {
			s.running[id] = true
		}
		s.mu.Unlock()
		if busy {
			continue
		}
		sem <- struct{}{}
		wg.Add(1)
		go func() {
			defer func() {
				<-sem
				s.mu.Lock()
				delete(s.running, id)
				s.mu.Unlock()
				wg.Done()
			}()
			if err := s.Calendar(ctx, id); err != nil && ctx.Err() == nil {
				s.log.Info("calendar sync failed", "calendar", id, "error", err)
			}
		}()
	}
	wg.Wait()
	return nil
}

// Window returns the occurrence window of the settings.
func Window(cfg settings.Sync, now time.Time) eventstore.Window {
	return eventstore.Window{From: now.AddDate(0, 0, -cfg.HistoryDays), To: now.AddDate(0, 0, cfg.FutureDays)}
}

type state struct {
	token       string
	initialDone bool
	lastFull    int64
	failures    int
}

// Calendar synchronizes one calendar now. Its writes are the server's own work.
func (s *Syncer) Calendar(ctx context.Context, calendarID string) error {
	ctx = store.OwnWork(ctx)
	cal, err := s.cat.Calendar(ctx, calendarID)
	if err != nil {
		return err
	}
	if !cal.Active() {
		return nil
	}
	acc, err := s.cat.Account(ctx, cal.AccountID)
	if err != nil {
		return err
	}
	cfg, err := settings.Get[settings.Sync](ctx, s.st.Read())
	if err != nil {
		return err
	}
	unlock := s.es.Lock(cal.ID)
	defer unlock()
	start := s.Now()
	var st state
	err = s.st.Tx(ctx, "sync.begin", func(tx *sqlitedb.Tx) error {
		if _, err := tx.ExecContext(ctx, `INSERT INTO calendar_sync_state (calendar_id) VALUES (?) ON CONFLICT DO NOTHING`, cal.ID); err != nil {
			return err
		}
		if err := tx.QueryRowContext(ctx, `SELECT sync_token, initial_done, last_full_sync_at, failures FROM calendar_sync_state WHERE calendar_id = ?`, cal.ID).
			Scan(&st.token, &st.initialDone, &st.lastFull, &st.failures); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `UPDATE calendar_sync_state SET status = 'syncing', request = 0, last_attempt_at = ? WHERE calendar_id = ?`,
			tx.NowMillis(), cal.ID)
		if err != nil {
			return err
		}
		return s.st.Notify(ctx, tx, store.Change{Kind: "calendar", Action: "sync", ID: cal.ID})
	})
	if err != nil {
		return err
	}
	p, err := s.conn.Provider(ctx, acc)
	if err != nil {
		return s.failed(ctx, cal, acc, st, cfg, err)
	}
	full := st.token == "" || st.token == "etag:" ||
		start.Sub(sqlitedb.FromMillis(st.lastFull)) > time.Duration(cfg.ReconcileHours)*time.Hour
	token := st.token
	if full && token != "etag:" {
		token = ""
	}
	known, err := s.es.Known(ctx, cal.ID)
	if err != nil {
		return s.failed(ctx, cal, acc, st, cfg, err)
	}
	// A full listing goes back as far as history is kept (sync.history_days);
	// older events are dropped from the store without announcing a deletion.
	window := Window(cfg, start)
	res, err := p.Sync(ctx, provider.SyncRequest{CalendarID: cal.ProviderID, Token: token, Known: known, Since: window.From})
	if provider.KindOf(err) == provider.KindSyncTokenExpired {
		s.log.Info("sync token expired; listing everything", "calendar", cal.ID)
		res, err = p.Sync(ctx, provider.SyncRequest{CalendarID: cal.ProviderID, Known: known, Since: window.From})
	}
	if err != nil {
		return s.failed(ctx, cal, acc, st, cfg, err)
	}
	emit := st.initialDone || cfg.PublishInitialHistory
	opts := eventstore.Options{Emit: emit, Window: window}
	changed := 0
	err = s.st.Tx(ctx, "sync.apply", func(tx *sqlitedb.Tx) error {
		// One batch: a series with many changed occurrences is expanded once.
		err := s.es.Batch(ctx, tx, cal, opts, func(opts eventstore.Options) error {
			for _, obj := range inOrder(res.Changed) {
				ch, err := s.es.Put(ctx, tx, cal, obj, opts)
				if err != nil {
					return err
				}
				changed += len(ch)
			}
			for _, ref := range res.Deleted {
				ch, err := s.es.Remove(ctx, tx, cal, ref, opts)
				if err != nil {
					return err
				}
				changed += len(ch)
			}
			if res.Full {
				ch, err := s.es.Prune(ctx, tx, cal, res.Seen, window.From, opts)
				if err != nil {
					return err
				}
				changed += len(ch)
			}
			return nil
		})
		if err != nil {
			return err
		}
		now := tx.NowMillis()
		next := now + int64(cfg.IntervalMinutes)*60_000
		q := `UPDATE calendar_sync_state SET status = 'ok', sync_token = ?, initial_done = 1, last_sync_at = ?, next_sync_at = ?, failures = 0,
			last_error = '', retry_after = 0, last_duration_ms = ?, window_start = ?, window_end = ?`
		args := []any{res.Token, now, next, s.Now().Sub(start).Milliseconds(), opts.Window.From.UnixMilli(), opts.Window.To.UnixMilli()}
		if res.Full {
			q += `, last_full_sync_at = ?`
			args = append(args, now)
		}
		if _, err := tx.ExecContext(ctx, q+` WHERE calendar_id = ?`, append(args, cal.ID)...); err != nil {
			return err
		}
		if st.failures > 0 {
			if err := s.pub.CalendarEvent(ctx, tx, "sync_recovered", cal, "synchronization recovered: "+cal.Name, map[string]any{"failures": st.failures}); err != nil {
				return err
			}
		}
		return s.st.Notify(ctx, tx, store.Change{Kind: "calendar", Action: "synced", ID: cal.ID})
	})
	if err != nil {
		return s.failed(ctx, cal, acc, st, cfg, err)
	}
	if err := s.cat.SetAccountStatus(ctx, acc.ID, catalog.StatusOK, "", true); err != nil {
		return err
	}
	s.log.Debug("calendar synchronized", "calendar", cal.ID, "full", res.Full, "objects", len(res.Changed), "deleted", len(res.Deleted), "changes", changed)
	return nil
}

// inOrder is the order to store the objects of a listing in: of one listed twice
// only the last state, and series before the occurrences that came without a
// UID, which take theirs.
func inOrder(listed []provider.Object) []provider.Object {
	last := make(map[string]int, len(listed))
	for i, obj := range listed {
		last[obj.Ref] = i
	}
	out := make([]provider.Object, 0, len(last))
	for i, obj := range listed {
		if last[obj.Ref] == i {
			out = append(out, obj)
		}
	}
	slices.SortStableFunc(out, func(a, b provider.Object) int { return cmp.Compare(min(len(a.Series), 1), min(len(b.Series), 1)) })
	return out
}

// failed records a failure and schedules a retry with backoff.
func (s *Syncer) failed(ctx context.Context, cal catalog.Calendar, acc catalog.Account, st state, cfg settings.Sync, cause error) error {
	if errors.Is(cause, context.Canceled) {
		return cause
	}
	msg := cause.Error()
	var pe *provider.Error
	if errors.As(cause, &pe) {
		msg = pe.Error()
	}
	if len(msg) > 500 {
		msg = msg[:500]
	}
	failures := st.failures + 1
	interval := time.Duration(cfg.IntervalMinutes) * time.Minute
	backoff := min(interval*time.Duration(1<<min(failures-1, 10)), time.Duration(cfg.MaxBackoffMinutes)*time.Minute)
	if ra := provider.RetryAfterOf(cause); ra > backoff {
		backoff = ra
	}
	err := s.st.Tx(ctx, "sync.failed", func(tx *sqlitedb.Tx) error {
		if _, err := tx.ExecContext(ctx, `UPDATE calendar_sync_state SET status = 'error', failures = ?, last_error = ?, next_sync_at = ?, request = 0
			WHERE calendar_id = ?`, failures, msg, tx.NowMillis()+backoff.Milliseconds(), cal.ID); err != nil {
			return err
		}
		if failures == 1 {
			if err := s.pub.CalendarEvent(ctx, tx, "sync_failed", cal, "synchronization failing: "+cal.Name, map[string]any{"error": msg}); err != nil {
				return err
			}
		}
		return s.st.Notify(ctx, tx, store.Change{Kind: "calendar", Action: "sync", ID: cal.ID})
	})
	status := catalog.StatusError
	if provider.KindOf(cause) == provider.KindAuth {
		status = catalog.StatusNeedsReauth
		s.conn.Invalidate(acc.ID)
	}
	_ = s.cat.SetAccountStatus(ctx, acc.ID, status, msg, false)
	return errors.Join(cause, err)
}

// RollWindow expands series again for the current window.
func (s *Syncer) RollWindow(ctx context.Context) error {
	ctx = store.OwnWork(ctx)
	cfg, err := settings.Get[settings.Sync](ctx, s.st.Read())
	if err != nil {
		return err
	}
	cals, err := s.cat.Calendars(ctx, catalog.CalendarFilter{Active: true})
	if err != nil {
		return err
	}
	w := Window(cfg, s.Now())
	for _, cal := range cals {
		unlock := s.es.Lock(cal.ID)
		err := s.st.Tx(ctx, "sync.window", func(tx *sqlitedb.Tx) error {
			if err := s.es.Rematerialize(ctx, tx, cal, w); err != nil {
				return err
			}
			_, err := tx.ExecContext(ctx, `UPDATE calendar_sync_state SET window_start = ?, window_end = ? WHERE calendar_id = ?`,
				w.From.UnixMilli(), w.To.UnixMilli(), cal.ID)
			return err
		})
		unlock()
		if err != nil {
			return err
		}
	}
	return nil
}
