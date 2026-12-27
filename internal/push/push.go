// Package push keeps Google watch channels open for synchronized Google
// calendars and turns Google's notifications into immediate synchronization.
//
// Google POSTs to Path whenever an event of a watched calendar changes. The
// notification says only that something changed; Chronicle checks the
// channel's token and asks the syncer to synchronize that calendar now.
// Polling continues as a safety net: a lost notification costs at most one
// polling interval.
package push

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/aurimasniekis/go-x/sqlitedb"
	"github.com/aurimasniekis/go-x/ulid"

	"github.com/aurimasniekis/go-chronicle/internal/catalog"
	"github.com/aurimasniekis/go-chronicle/internal/provider"
	"github.com/aurimasniekis/go-chronicle/internal/settings"
	"github.com/aurimasniekis/go-chronicle/internal/store"
)

// Path is where Google delivers notifications.
const Path = "/hooks/google"

// Watcher is a provider that can open watch channels (the Google client).
type Watcher interface {
	Watch(ctx context.Context, calendarID, channelID, address, token string, ttl time.Duration) (resourceID string, expires time.Time, err error)
	StopWatch(ctx context.Context, channelID, resourceID string) error
}

// Service opens, renews and closes channels, and receives notifications.
type Service struct {
	st  *store.Store
	cat *catalog.Catalog
	// Provider gives an account's provider client (connector.Provider).
	Provider func(context.Context, catalog.Account) (provider.Provider, error)
	// Synced wakes the syncer after a calendar was asked to synchronize.
	Synced func()
	// Public is Chronicle's public URL; channels need it to be https.
	Public string
	Log    *slog.Logger
	Now    func() time.Time

	// TTL is how long a channel is asked to live (Google may shorten it);
	// RenewBefore is how long before expiry it is replaced; Every is how
	// often channels are checked.
	TTL, RenewBefore, Every time.Duration

	wake  chan struct{}
	mu    sync.Mutex
	retry map[string]time.Time // calendar ID → no new attempt before
}

// New returns a service with Google's usual limits: channels of a week,
// renewed a day before they end, checked every 10 minutes.
func New(st *store.Store, cat *catalog.Catalog, public string, log *slog.Logger) *Service {
	return &Service{st: st, cat: cat, Public: strings.TrimSuffix(public, "/"), Log: log, Now: time.Now,
		TTL: 7 * 24 * time.Hour, RenewBefore: 24 * time.Hour, Every: 10 * time.Minute,
		wake: make(chan struct{}, 1), retry: map[string]time.Time{}}
}

// Wake checks the channels soon, after settings or calendars changed.
func (s *Service) Wake() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// Run keeps the channels in order until ctx ends.
func (s *Service) Run(ctx context.Context) {
	t := time.NewTicker(s.Every)
	defer t.Stop()
	for {
		if err := s.Reconcile(ctx); err != nil && ctx.Err() == nil {
			s.Log.Warn("google push: checking channels failed", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-s.wake:
		}
	}
}

// Available reports whether channels can be opened at all: Google delivers
// only to https addresses.
func (s *Service) Available() bool { return strings.HasPrefix(s.Public, "https://") }

type channel struct {
	calendarID, channelID, resourceID, address string
	// client is the Google OAuth client the channel was opened with.
	client  string
	expires time.Time
}

func (s *Service) channels(ctx context.Context) (map[string]channel, error) {
	rows, err := s.st.Read().QueryContext(ctx, `SELECT calendar_id, channel_id, resource_id, address, google_client, expires_at FROM google_channels`)
	list, err := store.Collect(rows, err, func(r *sql.Rows) (channel, error) {
		var c channel
		var exp int64
		err := r.Scan(&c.calendarID, &c.channelID, &c.resourceID, &c.address, &c.client, &exp)
		c.expires = time.UnixMilli(exp)
		return c, err
	})
	out := make(map[string]channel, len(list))
	for _, c := range list {
		out[c.calendarID] = c
	}
	return out, err
}

// clientOf is the name of the OAuth client an account's credentials belong to.
func clientOf(acc catalog.Account) string {
	if acc.GoogleClient == "" {
		return settings.DefaultGoogleClient
	}
	return acc.GoogleClient
}

// Reconcile opens a channel for every synchronized Google calendar that has
// none, renews those about to expire, pointing at an old address or opened
// with another client than the account's now (the account was reconnected
// through another client; the old channel is stopped), and
// closes those of calendars that should no longer be watched.
func (s *Service) Reconcile(ctx context.Context) error {
	ctx = store.OwnWork(ctx)
	cfg, err := settings.Effective[settings.Google](ctx, s.st)
	if err != nil {
		return err
	}
	have, err := s.channels(ctx)
	if err != nil {
		return err
	}
	want := map[string]catalog.Calendar{}
	if cfg.Push && s.Available() {
		cals, err := s.cat.Calendars(ctx, catalog.CalendarFilter{Active: true})
		if err != nil {
			return err
		}
		for _, c := range cals {
			if c.Provider == provider.Google && c.Active() {
				want[c.ID] = c
			}
		}
	}
	accounts := map[string]*catalog.Account{}
	account := func(id string) *catalog.Account {
		if a, ok := accounts[id]; ok {
			return a
		}
		var ap *catalog.Account
		if a, err := s.cat.Account(ctx, id); err == nil {
			ap = &a
		}
		accounts[id] = ap
		return ap
	}
	now := s.Now()
	address := s.Public + Path
	var errs []error
	for id, cal := range want {
		ch, ok := have[id]
		acc := account(cal.AccountID)
		if acc == nil || !acc.Enabled || acc.Status == "needs_reauth" {
			continue
		}
		if ok && ch.address == address && ch.client == clientOf(*acc) && ch.expires.Sub(now) > s.RenewBefore {
			continue
		}
		s.mu.Lock()
		wait := s.retry[id]
		s.mu.Unlock()
		if now.Before(wait) {
			continue
		}
		if err := s.open(ctx, *acc, cal, address, ok, ch); err != nil {
			s.mu.Lock()
			s.retry[id] = now.Add(time.Hour)
			s.mu.Unlock()
			s.Log.Warn("google push: opening a channel failed; polling continues", "calendar", id, "error", err)
		}
	}
	for id, ch := range have {
		if _, ok := want[id]; ok {
			continue
		}
		var cal *catalog.Calendar
		if cs, err := s.cat.Calendars(ctx, catalog.CalendarFilter{IDs: []string{id}}); err == nil && len(cs) == 1 {
			cal = &cs[0]
		}
		if cal != nil {
			if acc := account(cal.AccountID); acc != nil {
				s.stop(ctx, *acc, ch)
			}
		}
		if err := s.st.Exec(ctx, "google-push.close", `DELETE FROM google_channels WHERE calendar_id = ? AND channel_id = ?`, id, ch.channelID); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// open opens a channel for cal and then stops the one it replaces.
func (s *Service) open(ctx context.Context, acc catalog.Account, cal catalog.Calendar, address string, replacing bool, old channel) error {
	w, err := s.watcher(ctx, acc)
	if err != nil {
		return err
	}
	id, err := ulid.NewPrefixed("gch")
	if err != nil {
		return err
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return err
	}
	token := base64.RawURLEncoding.EncodeToString(raw)
	resource, expires, err := w.Watch(ctx, cal.ProviderID, id, address, token, s.TTL)
	if err != nil {
		return err
	}
	sum := sha256.Sum256([]byte(token))
	err = s.st.Tx(ctx, "google-push.open", func(tx *sqlitedb.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO google_channels (calendar_id, channel_id, resource_id, token_hash, address, google_client, expires_at, created_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?) ON CONFLICT (calendar_id) DO UPDATE SET channel_id = excluded.channel_id, resource_id = excluded.resource_id,
			token_hash = excluded.token_hash, address = excluded.address, google_client = excluded.google_client, expires_at = excluded.expires_at, created_at = excluded.created_at, notified_at = 0`,
			cal.ID, id, resource, sum[:], address, clientOf(acc), expires.UnixMilli(), tx.NowMillis())
		return err
	})
	if err != nil {
		// Not recorded: close it again rather than leave it delivering.
		_ = w.StopWatch(ctx, id, resource)
		return err
	}
	s.Log.Info("google push: channel open", "calendar", cal.ID, "until", expires)
	if replacing {
		s.stop(ctx, acc, old)
	}
	return nil
}

// stop closes a channel at Google with the account's client (a channel of
// another client is tried the same way: the call fails if Google refuses it);
// failures are logged only, as Google ends
// it by itself at expiry and unknown channels are ignored on delivery.
func (s *Service) stop(ctx context.Context, acc catalog.Account, ch channel) {
	w, err := s.watcher(ctx, acc)
	if err == nil {
		err = w.StopWatch(ctx, ch.channelID, ch.resourceID)
	}
	if err != nil {
		s.Log.Info("google push: stopping a channel failed; it ends by itself", "calendar", ch.calendarID, "until", ch.expires, "error", err)
	}
}

func (s *Service) watcher(ctx context.Context, acc catalog.Account) (Watcher, error) {
	p, err := s.Provider(ctx, acc)
	if err != nil {
		return nil, err
	}
	w, ok := p.(Watcher)
	if !ok {
		return nil, provider.Errorf(provider.KindUnsupported, "the provider has no push notifications")
	}
	return w, nil
}

// Handler receives Google's notifications. It answers 2xx to everything it
// can attribute or ignore, so Google does not retry, and 403 to a known
// channel with the wrong token.
func (s *Service) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", http.MethodPost)
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		id := r.Header.Get("X-Goog-Channel-ID")
		var calID, resource string
		var hash []byte
		err := s.st.Read().QueryRowContext(r.Context(), `SELECT calendar_id, resource_id, token_hash FROM google_channels WHERE channel_id = ?`, id).
			Scan(&calID, &resource, &hash)
		if errors.Is(err, sql.ErrNoRows) {
			// A channel replaced or closed: Google keeps delivering until it ends.
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if err != nil {
			s.Log.Warn("google push: reading a channel failed", "error", err)
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		sum := sha256.Sum256([]byte(r.Header.Get("X-Goog-Channel-Token")))
		if subtle.ConstantTimeCompare(sum[:], hash) != 1 || r.Header.Get("X-Goog-Resource-ID") != resource {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		// "sync" only confirms that the channel works.
		if r.Header.Get("X-Goog-Resource-State") != "sync" {
			// The channel token is checked: asking for a sync is the server's own work.
			ctx := store.OwnWork(r.Context())
			if err := s.cat.RequestSync(ctx, calID); err != nil {
				s.Log.Warn("google push: requesting a sync failed", "calendar", calID, "error", err)
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			_ = s.st.Exec(ctx, "google-push.notified", `UPDATE google_channels SET notified_at = ? WHERE channel_id = ?`, s.Now().UnixMilli(), id)
			if s.Synced != nil {
				s.Synced()
			}
		}
		w.WriteHeader(http.StatusNoContent)
	})
}
