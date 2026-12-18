package push_test

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/aurimasniekis/go-chronicle/internal/app"
	"github.com/aurimasniekis/go-chronicle/internal/catalog"
	"github.com/aurimasniekis/go-chronicle/internal/provider"
	"github.com/aurimasniekis/go-chronicle/internal/push"
	"github.com/aurimasniekis/go-chronicle/internal/settings"
	"github.com/aurimasniekis/go-chronicle/internal/storetest"
)

// google is a provider that records watch channels.
type google struct {
	provider.Provider
	mu      sync.Mutex
	opened  []watch
	stopped []string
	fail    bool
}

type watch struct{ calendar, channel, address, token string }

func (g *google) Watch(_ context.Context, calendarID, channelID, address, token string, ttl time.Duration) (string, time.Time, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.fail {
		return "", time.Time{}, provider.Errorf(provider.KindInvalid, "push notifications are not supported for this resource")
	}
	g.opened = append(g.opened, watch{calendarID, channelID, address, token})
	return "res-" + channelID, time.Now().Add(ttl), nil
}

func (g *google) StopWatch(_ context.Context, channelID, _ string) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.stopped = append(g.stopped, channelID)
	return nil
}

func TestChannels(t *testing.T) {
	st := storetest.Open(t)
	cat := catalog.New(st)
	ctx := app.System(t.Context(), "test")
	acc, _, err := cat.CreateAccount(ctx, catalog.NewAccount{Provider: provider.Google, Name: "Me", Identity: "google:1", Email: "me@example.com",
		Credentials: []byte(`{"refresh_token":"r"}`), Hint: "me"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cat.Discovered(ctx, acc.ID, []provider.CalendarInfo{
		{ProviderID: "primary", Name: "Me", AccessRole: "owner", Primary: true, Capabilities: provider.Capabilities{Read: true}},
	}); err != nil {
		t.Fatal(err)
	}
	cals, err := cat.Calendars(t.Context(), catalog.CalendarFilter{AccountID: acc.ID})
	if err != nil || len(cals) != 1 {
		t.Fatalf("calendars: %v %v", cals, err)
	}
	cal := cals[0]

	g := &google{}
	synced := 0
	now := time.Now()
	s := push.New(st, cat, "https://chronicle.example.com/", slog.New(slog.DiscardHandler))
	s.Provider = func(context.Context, catalog.Account) (provider.Provider, error) { return g, nil }
	s.Synced = func() { synced++ }
	s.Now = func() time.Time { return now }

	// Without an https public URL nothing is opened.
	plain := push.New(st, cat, "http://chronicle.example.com", slog.New(slog.DiscardHandler))
	plain.Provider = s.Provider
	if err := plain.Reconcile(t.Context()); err != nil || len(g.opened) != 0 {
		t.Fatalf("http public URL opened %d channels (%v)", len(g.opened), err)
	}

	if err := s.Reconcile(t.Context()); err != nil {
		t.Fatal(err)
	}
	if len(g.opened) != 1 || g.opened[0].calendar != "primary" || g.opened[0].address != "https://chronicle.example.com/hooks/google" || g.opened[0].token == "" {
		t.Fatalf("opened: %+v", g.opened)
	}
	first := g.opened[0]
	// Nothing to do while the channel is fresh.
	if err := s.Reconcile(t.Context()); err != nil || len(g.opened) != 1 {
		t.Fatalf("a fresh channel was replaced: %+v (%v)", g.opened, err)
	}

	srv := httptest.NewServer(s.Handler())
	t.Cleanup(srv.Close)
	notify := func(channel, token, resource, state string) int {
		t.Helper()
		req, _ := http.NewRequestWithContext(t.Context(), http.MethodPost, srv.URL+push.Path, nil)
		req.Header.Set("X-Goog-Channel-ID", channel)
		req.Header.Set("X-Goog-Channel-Token", token)
		req.Header.Set("X-Goog-Resource-ID", resource)
		req.Header.Set("X-Goog-Resource-State", state)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		return resp.StatusCode
	}
	requested := func() bool {
		t.Helper()
		var r bool
		if err := st.Read().QueryRowContext(t.Context(), `SELECT request FROM calendar_sync_state WHERE calendar_id = ?`, cal.ID).Scan(&r); err != nil {
			t.Fatal(err)
		}
		return r
	}
	// A new calendar waits for its first synchronization: start from none.
	if _, err := st.Write().ExecContext(t.Context(), `UPDATE calendar_sync_state SET request = 0`); err != nil {
		t.Fatal(err)
	}
	if code := notify(first.channel, "wrong", "res-"+first.channel, "exists"); code != http.StatusForbidden || requested() {
		t.Fatalf("wrong token: %d, sync requested %v", code, requested())
	}
	if code := notify(first.channel, first.token, "res-"+first.channel, "sync"); code != http.StatusNoContent || requested() || synced != 0 {
		t.Fatalf("handshake: %d, sync requested %v", code, requested())
	}
	if code := notify(first.channel, first.token, "res-"+first.channel, "exists"); code != http.StatusNoContent || !requested() || synced != 1 {
		t.Fatalf("change: %d, sync requested %v, syncer woken %d times", code, requested(), synced)
	}
	if code := notify("gch_unknown", "x", "y", "exists"); code != http.StatusNoContent {
		t.Fatalf("unknown channel: %d", code)
	}

	// A day before expiry the channel is replaced and the old one stopped.
	now = now.Add(s.TTL - time.Hour)
	if err := s.Reconcile(t.Context()); err != nil {
		t.Fatal(err)
	}
	if len(g.opened) != 2 || len(g.stopped) != 1 || g.stopped[0] != first.channel {
		t.Fatalf("renewal: opened %+v, stopped %v", g.opened, g.stopped)
	}
	// The old channel's notifications are ignored now.
	if code := notify(first.channel, first.token, "res-"+first.channel, "exists"); code != http.StatusNoContent {
		t.Fatalf("old channel: %d", code)
	}

	// Push turned off: the channel is closed.
	g2 := g.opened[1].channel
	if _, err := settings.Put(ctx, st, settings.Google{Write: true, Push: false}, nil); err != nil {
		t.Fatal(err)
	}
	if err := s.Reconcile(t.Context()); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := st.Read().QueryRowContext(t.Context(), `SELECT COUNT(*) FROM google_channels`).Scan(&n); err != nil || n != 0 || g.stopped[len(g.stopped)-1] != g2 {
		t.Fatalf("after turning push off: %d channels, stopped %v (%v)", n, g.stopped, err)
	}

	// A calendar Google refuses to watch is retried an hour later, not on every check.
	if _, err := settings.Put(ctx, st, settings.Google{Write: true, Push: true}, nil); err != nil {
		t.Fatal(err)
	}
	g.fail = true
	_ = s.Reconcile(t.Context())
	g.fail = false
	if err := s.Reconcile(t.Context()); err != nil || len(g.opened) != 2 {
		t.Fatalf("retried at once: %d opened (%v)", len(g.opened), err)
	}
	now = now.Add(61 * time.Minute)
	if err := s.Reconcile(t.Context()); err != nil || len(g.opened) != 3 {
		t.Fatalf("not retried after an hour: %d opened (%v)", len(g.opened), err)
	}
}

// clientWatcher is the provider of an account on one Google client. It records
// the client each channel is opened with; stopping uses the account's client.
type clientWatcher struct {
	*google
	client     string
	openedWith *[]string
}

func (c clientWatcher) Watch(ctx context.Context, calendarID, channelID, address, token string, ttl time.Duration) (string, time.Time, error) {
	*c.openedWith = append(*c.openedWith, c.client)
	return c.google.Watch(ctx, calendarID, channelID, address, token, ttl)
}

// TestClientChange: a channel records the client it was opened with; when the
// account moves to another client the channel is reopened and the old one
// stopped; an account whose client is missing is skipped.
func TestClientChange(t *testing.T) {
	st := storetest.Open(t)
	cat := catalog.New(st)
	ctx := app.System(t.Context(), "test")
	acc, _, err := cat.CreateAccount(ctx, catalog.NewAccount{Provider: provider.Google, Name: "Me", Identity: "google:1", Email: "me@example.com",
		Credentials: []byte(`{"refresh_token":"r"}`), Hint: "me"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cat.Discovered(ctx, acc.ID, []provider.CalendarInfo{
		{ProviderID: "primary", Name: "Me", AccessRole: "owner", Primary: true, Capabilities: provider.Capabilities{Read: true}},
	}); err != nil {
		t.Fatal(err)
	}
	g := &google{}
	missing := false
	var openedWith []string
	s := push.New(st, cat, "https://chronicle.example.com", slog.New(slog.DiscardHandler))
	s.Provider = func(_ context.Context, a catalog.Account) (provider.Provider, error) {
		if missing {
			return nil, &provider.Error{Kind: provider.KindAuth, Msg: "the Google client \"work\" is not configured"}
		}
		return clientWatcher{google: g, client: a.GoogleClient, openedWith: &openedWith}, nil
	}
	client := func() string {
		t.Helper()
		var c string
		if err := st.Read().QueryRowContext(t.Context(), `SELECT google_client FROM google_channels`).Scan(&c); err != nil {
			t.Fatal(err)
		}
		return c
	}
	move := func(name string) {
		t.Helper()
		if _, err := st.Write().ExecContext(t.Context(), `UPDATE accounts SET google_client = ? WHERE id = ?`, name, acc.ID); err != nil {
			t.Fatal(err)
		}
	}
	reconcile := func() {
		t.Helper()
		if err := s.Reconcile(t.Context()); err != nil {
			t.Fatal(err)
		}
	}

	reconcile()
	if len(g.opened) != 1 || client() != "default" {
		t.Fatalf("opened %+v with client %q", g.opened, client())
	}
	reconcile()
	if len(g.opened) != 1 {
		t.Fatalf("an unchanged client reopened the channel: %+v", g.opened)
	}

	move("work")
	reconcile()
	if len(g.opened) != 2 || client() != "work" || len(g.stopped) != 1 || g.stopped[0] != g.opened[0].channel {
		t.Fatalf("after the client changed: opened %+v, stopped %v, client %q", g.opened, g.stopped, client())
	}
	if len(openedWith) != 2 || openedWith[1] != "work" {
		t.Fatalf("channels opened with clients %v, want the new one opened with work", openedWith)
	}

	// A client that is gone: skipped without an error, the channel kept.
	move("gone")
	missing = true
	reconcile()
	if len(g.opened) != 2 || len(g.stopped) != 1 || client() != "work" {
		t.Fatalf("a missing client: opened %+v, stopped %v, client %q", g.opened, g.stopped, client())
	}
}
